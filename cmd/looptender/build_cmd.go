package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/registry"
)

const (
	buildUsage     = "usage: looptender build replace|undo --loop NAME|ID|KEY [--expect VALUE] [--directory private-registry] [--panel-directory DIR] [--json]\n       looptender build list [--directory private-registry] [--panel-directory DIR] [--offline] [--json]"
	buildNotPerson = "build replacement and undo are a person's steps: they are accepted only from an ordinary terminal outside BB, with no BB thread identity and no loop supervisor marker in this process or any process that started it (a variable that is present counts, even empty). Nothing was changed."
)

var (
	buildChain         peerProcess = systemPeerProcess{}
	buildByPerson                  = func() bool { return enrollByPerson() && !peerChainAgent(buildChain, os.Getpid(), os.Getuid()) }
	buildNow                       = time.Now
	buildInspectDaemon             = inspectDaemon
)

func buildCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("build: %s", buildUsage)
		return exitUsage
	}
	if args[0] == "-h" || args[0] == "-help" || args[0] == "--help" {
		fmt.Fprintln(e.stdout, buildUsage)
		return exitOK
	}
	sub := args[0]
	var action string
	switch sub {
	case "list":
		return buildListCommand(e, args[1:])
	case "replace":
		action = buildReplaceAction
	case "undo":
		action = buildUndoAction
	default:
		e.errf("build: %s", buildUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("build "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	loopRef := fs.String("loop", "", "registered loop name, registration ID, or key")
	expect := fs.String("expect", "", "confirm and apply: the expect value from a build "+sub+" preview")
	directory := fs.String("directory", "", "private registry directory")
	panelDir := fs.String("panel-directory", "", "private directory for replacement backups and Undo receipts")
	asJSON := fs.Bool("json", false, "print JSON")
	help := func() int {
		fmt.Fprintln(e.stdout, buildUsage)
		fs.SetOutput(e.stdout)
		fs.PrintDefaults()
		return exitOK
	}
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return help()
		}
		e.errf("build %s: %s", sub, buildUsage)
		return exitUsage
	}
	if fs.NArg() != 0 || strings.TrimSpace(*loopRef) == "" {
		e.errf("build %s: %s", sub, buildUsage)
		return exitUsage
	}
	if *expect != "" && !clientExpectPattern.MatchString(*expect) {
		e.errf("build %s: invalid --expect value; run without --expect to preview first", sub)
		return exitUsage
	}
	if _, err := registryDirectory(*directory); err != nil {
		e.errf("build %s: registry directory unavailable", sub)
		return exitUsage
	}
	dir, err := buildPrivateDirectory(*panelDir)
	if err != nil {
		e.errf("build %s: %v", sub, err)
		return exitUsage
	}
	reply, code := buildRun(e.ctx, action, *directory, dir, *loopRef, *expect, buildNow(), time.Local)
	reply.SchemaVersion = 1
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(reply) != nil {
			return exitFailed
		}
		return code
	}
	if p := reply.Preview; p != nil {
		fmt.Fprintln(e.stdout, p.Title)
		for _, l := range p.Lines {
			fmt.Fprintln(e.stdout, l)
		}
		extra := ""
		if *directory != "" {
			extra += " --directory " + shellQuote(*directory)
		}
		if *panelDir != "" {
			extra += " --panel-directory " + shellQuote(*panelDir)
		}
		fmt.Fprintf(e.stdout, "To confirm before it expires: looptender build %s --loop %s --expect %s%s\n", sub, p.Key, p.Expect, extra)
	} else if reply.Result != nil {
		fmt.Fprintln(e.stdout, reply.Result.Text)
	}
	return code
}

func buildPrivateDirectory(path string) (string, error) {
	bad := errors.New("the panel directory must be a private path outside Git checkouts")
	if path == "" {
		base, err := panelStateBase()
		if err != nil {
			return "", bad
		}
		path = filepath.Join(base, panelDirName(), "panel")
		if other := panelRunningUnderOtherName(base); other != "" {
			path = other
		}
	}
	dir, err := canonicalFuturePath(path)
	if err != nil {
		return "", bad
	}
	for p := dir; ; p = filepath.Dir(p) {
		if _, err := os.Lstat(filepath.Join(p, ".git")); err == nil || !errors.Is(err, os.ErrNotExist) {
			return "", bad
		}
		if filepath.Dir(p) == p {
			break
		}
	}
	if registry.CheckDirectory(dir) != nil {
		return "", bad
	}
	return dir, nil
}

func buildRun(ctx context.Context, action, directory, panelDir, loopRef, expect string, now time.Time, loc *time.Location) (clientReviewReply, int) {
	if !buildByPerson() {
		return clientReviewReply{Result: &panelResult{Outcome: "refused", Text: buildNotPerson}}, exitFailed
	}
	key, err := panelLoopKey(directory, loopRef)
	if err != nil {
		return clientReviewReply{Result: &panelResult{Outcome: "refused", Text: err.Error() + ". Nothing was changed."}}, exitFailed
	}
	entry, _, _, ok := panelEntry(directory, key)
	if !ok {
		return clientReviewReply{Result: &panelResult{Outcome: "refused", Text: "This loop is no longer registered. Nothing was changed."}}, exitFailed
	}
	b := newBuildSession(panelDir, directory)
	defer b.close()
	nowUTC := now.UTC()
	if expect == "" {
		ctl, why := panelReadControl(entry.StateDir)
		if why != "" {
			return clientReviewReply{Result: &panelResult{Outcome: "refused", Text: why, Retry: true}}, exitFailed
		}
		ctx, cancel := context.WithTimeout(ctx, panelChangeTimeout)
		defer cancel()
		daemon := buildInspectDaemon(ctx, entry.StateDir, version, false)
		r, refused := b.review(ctx, entry, panelLoop{dockLoop{Name: clip(entry.Loop, dockMaxText)}}, ctl, action, daemon, nowUTC)
		if refused != nil {
			return clientReviewReply{Result: refused}, exitFailed
		}
		p := r.preview
		out := &clientReviewPreview{
			Action:    p.Action,
			Key:       p.Key,
			Title:     p.Title,
			Lines:     []string{},
			Confirm:   p.Confirm,
			Expect:    clientExpect(key, action, p.ExpiresAt, r.digest),
			ExpiresAt: p.ExpiresAt,
			Lost:      p.Lost,
			Refused:   p.Refused,
			Expired:   clientReviewExpired,
		}
		for _, l := range p.Lines {
			out.Lines = append(out.Lines, l.renderLocal(nowUTC, loc))
		}
		return clientReviewReply{Preview: out}, exitOK
	}
	digest, expires, ok := parseClientExpect(expect, key, action)
	switch {
	case !ok:
		return clientReviewReply{Result: &panelResult{Outcome: "review_again", Text: clientReviewOther, Retry: true}}, exitFailed
	case !nowUTC.Before(expires):
		return clientReviewReply{Result: &panelResult{Outcome: "review_again", Text: clientReviewExpired, Retry: true}}, exitFailed
	}
	ctx, cancel := context.WithTimeout(ctx, buildChangeTimeout)
	defer cancel()
	daemon := buildInspectDaemon(ctx, entry.StateDir, version, false)
	res := b.apply(ctx, entry, action, digest, daemon, func() time.Time { return buildNow().UTC() })
	switch {
	case res.Outcome == "done":
		return clientReviewReply{Result: &res}, exitOK
	case res.Outcome == "refused" && res.Retry:
		return clientReviewReply{Result: &res}, exitSkipped
	}
	return clientReviewReply{Result: &res}, exitFailed
}
