package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/userdir"
)

// A loop's shared rules record is a file the person owns, outside every
// repository, holding rules that apply to every project. It is the decisions
// record's twin: the same reference shape (shared-rules-record.json), the
// same path checks and refusals, the same lstat-only observation, the same
// callers, and the same status line. looptender never opens, reads, copies or
// writes the record, never puts its path in a report or in status, and
// nothing about it sends, holds, refuses or clears anything. With prompt_goal
// a full wake points at it and carries one fixed line asking the agent to
// read it in full; `shared-rules show --private` is the one place the path is
// printed.

const sharedRulesUsage = "usage: looptender shared-rules set --path FILE | clear | show [--private] [-c looptender.yaml] [--json]"

func sharedRulesCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", sharedRulesUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("shared-rules "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	var path *string
	var private *bool
	switch sub {
	case "set":
		path = fs.String("path", "", "the shared rules record: an existing file outside any repository")
	case "clear":
	case "show":
		private = fs.Bool("private", false, "also print the record's path")
	default:
		e.errf("shared-rules: unknown subcommand; use set, clear or show")
		return exitUsage
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("shared-rules %s: invalid arguments; see shared-rules %s --help", sub, sub)
		return exitUsage
	}
	if fs.NArg() != 0 || (path != nil && *path == "") {
		e.errf("%s", sharedRulesUsage)
		return exitUsage
	}
	if !configDefault(e, "shared-rules", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("shared-rules: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if sub == "show" {
		return sharedRulesShow(e, cfg, *private, *asJSON)
	}
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("shared-rules: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("shared-rules: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("shared-rules: the control record could not be read; nothing written")
		return exitFailed
	}
	c := decisionsCaller{Caller: os.Getenv("BB_THREAD_ID"), OwnerErr: control.CheckOwner(ctl, os.Getenv("BB_THREAD_ID"), false), LoopThread: bbThreadOf(cfg)}
	if c.Caller == "" && os.Getenv(control.SupervisedLoopVar) != "" {
		c.Supervised = "other"
		if supervisedBy(dir) {
			c.Supervised = "this"
		}
	}
	if ctl.Ownership != nil {
		c.Owner = ctl.Ownership.ThreadID
	}
	if err := decideDecisionsCaller(c); err != nil {
		e.errf("shared-rules %s refused, nothing written: %s", sub, strings.Replace(err.Error(), "its decisions record", "its shared rules record", 1))
		return exitFailed
	}
	outcome := "cleared"
	if sub == "clear" {
		current, loadErr := control.LoadSharedRulesRecord(dir)
		if current == nil && loadErr == nil {
			outcome = "none"
		} else if err := control.ClearSharedRulesRecord(dir); err != nil {
			e.errf("shared-rules clear: the reference could not be removed: %v", err)
			return exitFailed
		}
	} else {
		o, err := checkSharedRulesRecordPath(*path, decisionsForbiddenRoots(cfg))
		if err != nil {
			e.errf("shared-rules set refused, nothing written: %v", err)
			return exitFailed
		}
		r := control.DecisionsRecord{Path: *path, By: c.by(), NamedAt: time.Now().UTC(), Baseline: o.Stamp}
		if err := control.SaveSharedRulesRecord(dir, r); err != nil {
			e.errf("shared-rules set: the reference could not be saved: %v", err)
			return exitFailed
		}
		outcome = "named"
	}
	if *asJSON {
		if json.NewEncoder(e.stdout).Encode(struct {
			Outcome string `json:"outcome"`
		}{outcome}) != nil {
			return exitFailed
		}
		return exitOK
	}
	switch outcome {
	case "none":
		fmt.Fprintf(e.stdout, "Loop %s names no shared rules record; nothing changed.\n", cfg.Loop.Name)
	case "cleared":
		fmt.Fprintf(e.stdout, "Loop %s no longer names a shared rules record. The record itself was not touched.\n", cfg.Loop.Name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s now names that file as its shared rules record. looptender never opens it; with prompt_goal each full wake points at it, and status shows only whether it is there and when it last changed.\n", cfg.Loop.Name)
	}
	return exitOK
}

// sharedRulesRecordOf is the loop's reference as observed now, nil when the
// loop names none: the decisions record's observation, location refusals
// included.
func sharedRulesRecordOf(cfg *config.Config) *decisionsRecordView {
	r, err := control.LoadSharedRulesRecord(cfg.Loop.StateDir)
	if err != nil {
		return &decisionsRecordView{State: control.DecisionsRecordUnavailable, Reason: control.SharedRulesRecordFileName + " could not be read; name the record again with looptender shared-rules set, or clear it"}
	}
	if r == nil {
		return nil
	}
	o := observeSharedRulesRecord(r.Path, decisionsForbiddenRoots(cfg))
	v := &decisionsRecordView{State: o.State, Reason: o.Reason, NamedAt: r.NamedAt, UnchangedSinceNamed: r.Unchanged(o)}
	if o.State == control.DecisionsRecordPresent {
		v.ChangedAt = o.Stamp.ModTime
	}
	return v
}

// sharedRulesRecordLine is the status line, never with the path.
func sharedRulesRecordLine(v *decisionsRecordView) string {
	return namedRecordLine("shared rules record", v)
}

func sharedRulesShow(e env, cfg *config.Config, private, asJSON bool) int {
	v := sharedRulesRecordOf(cfg)
	if v != nil && private {
		if r, err := control.LoadSharedRulesRecord(cfg.Loop.StateDir); err == nil && r != nil {
			v.Path = r.Path
		}
	}
	if asJSON {
		out := struct {
			SharedRulesRecord *decisionsRecordView `json:"sharedRulesRecord"`
		}{v}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if v == nil {
		fmt.Fprintf(e.stdout, "Loop %s names no shared rules record. Name one with looptender shared-rules set --path FILE.\n", cfg.Loop.Name)
		return exitOK
	}
	fmt.Fprintln(e.stdout, sharedRulesRecordLine(v))
	if v.Path != "" {
		fmt.Fprintf(e.stdout, "path: %s\n", control.DecisionsRecordPathText(v.Path))
	}
	return exitOK
}

// sharedMemoryBaseDir is the one folder under looptender's own config
// directory where a shared rules record may live: <config>/shared/memory,
// the sibling of projects/<slug>/memory.
func sharedMemoryBaseDir() (string, error) {
	return userdir.Config("shared", "memory")
}

// underSharedMemory reports whether path lies strictly inside
// <config>/shared/memory. As with projects/<slug>/memory, neither shared nor
// shared/memory may be a symbolic link or anything but a folder; nothing
// else under looptender's config directory is allowed. Never opens anything.
func underSharedMemory(path string) bool {
	base, err := sharedMemoryBaseDir()
	if err != nil {
		return false
	}
	for _, dir := range []string{filepath.Dir(base), base} {
		info, lerr := os.Lstat(dir)
		if lerr != nil || info.Mode()&iofs.ModeSymlink != 0 || !info.IsDir() {
			return false
		}
	}
	return control.MemoryDirStrictUnder(path, base)
}

// observeSharedRulesRecord is observeDecisionsRecord with the shared rules
// folder allowed. Every other refusal is the decisions record's, at every
// observation.
func observeSharedRulesRecord(path string, roots []string) control.DecisionsRecordObservation {
	o := control.ObserveDecisionsRecord(path)
	if o.State == control.DecisionsRecordPresent && pathInForbiddenRootsExcept(path, roots, true) {
		return control.DecisionsRecordObservation{State: control.DecisionsRecordUnsupported, Reason: decisionsRecordLocation}
	}
	return o
}

// checkSharedRulesRecordPath is checkDecisionsRecordPath with the shared
// rules folder allowed.
func checkSharedRulesRecordPath(path string, roots []string) (control.DecisionsRecordObservation, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return control.DecisionsRecordObservation{}, errors.New("the path must be absolute, with no . or .. parts")
	}
	o := observeSharedRulesRecord(path, roots)
	switch o.State {
	case control.DecisionsRecordPresent:
		return o, nil
	case control.DecisionsRecordMissing:
		return o, errors.New("no file is there; create it first (an empty file is fine), outside any repository")
	}
	return o, errors.New("the file is unsupported: " + o.Reason)
}

// The wake observes the record as status does.
func init() {
	prompt.SharedRulesRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
		return observeSharedRulesRecord(path, decisionsForbiddenRootsFor(loop.StateDir, ""))
	}
}
