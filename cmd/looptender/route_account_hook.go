package main

import (
	"errors"
	"flag"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

const (
	routeAccountHookClaude  = "claude-code"
	routeAccountHookRenewal = 10 * time.Minute
)

func routeAccountHook(args []string, now time.Time) (code int) {
	defer func() {
		if recover() != nil {
			code = exitOK
		}
	}()
	fs := flag.NewFlagSet("route-account note", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	harness := fs.String("hook", "", "run as a harness hook: claude-code")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *harness != routeAccountHookClaude {
		return exitOK
	}
	_ = recordHookRoute(*harness, now)
	return exitOK
}

func recordHookRoute(provider string, now time.Time) error {
	loop, err := loopRecordedFor(os.Getenv("BB_THREAD_ID"))
	if err != nil {
		return err
	}
	if loop.Agent.Provider != provider {
		return errors.New("the loop runs on another provider")
	}
	dir, err := threadRouteDirectory(loop.Agent)
	if err != nil {
		return err
	}
	rec, err := state.LoadRouteAccount(loop.StateDir)
	if err != nil || routeNotedRecently(rec, provider, dir, now) {
		return err
	}
	return noteThreadRoute(loop.StateDir, provider, dir, now)
}

func loopRecordedFor(thread string) (*config.Loop, error) {
	if thread == "" {
		return nil, errors.New("not a BB thread")
	}
	dir, exists, err := session.Lookup()
	if err != nil {
		return nil, err
	}
	if !exists {
		return nil, errors.New("no session records")
	}
	recorded, err := session.Recorded(dir, session.Identity{Kind: "bb", ID: thread})
	if err != nil {
		return nil, err
	}
	if len(recorded) != 1 {
		return nil, errors.New("not exactly one loop recorded this thread")
	}
	cfg, err := config.Load(recorded[0].Config)
	if err != nil {
		return nil, err
	}
	if session.CleanPath(cfg.Loop.StateDir) != session.CleanPath(recorded[0].StateDir) {
		return nil, errors.New("the loop's configuration names another state directory")
	}
	return &cfg.Loop, nil
}

func routeNotedRecently(rec *state.RouteAccount, provider, dir string, now time.Time) bool {
	o, ok := rec.For(provider)
	if !ok || o.Source != state.RouteAccountFromThread || now.Sub(o.ObservedAt) >= routeAccountHookRenewal || o.ObservedAt.After(now) {
		return false
	}
	if dir == "" {
		return o.Selection == state.RouteAccountInherited
	}
	return o.Selection == state.RouteAccountExplicit && o.DirectoryDigest == state.RouteDirectoryDigest(rec.Key, provider, dir)
}
