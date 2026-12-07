package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
)

const feedbackRecordsUsage = "usage: looptender feedback-records set --path FILE | clear | show [--private] [-c looptender.yaml] [--json]"

func feedbackRecordsCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("%s", feedbackRecordsUsage)
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("feedback-records "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	var path *string
	var private *bool
	switch sub {
	case "set":
		path = fs.String("path", "", "the feedback records file: an existing Markdown file outside any repository")
	case "clear":
	case "show":
		private = fs.Bool("private", false, "also print the file's path")
	default:
		e.errf("feedback-records: unknown subcommand; use set, clear or show")
		return exitUsage
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("feedback-records %s: invalid arguments; see feedback-records %s --help", sub, sub)
		return exitUsage
	}
	if fs.NArg() != 0 || (path != nil && *path == "") {
		e.errf("%s", feedbackRecordsUsage)
		return exitUsage
	}
	if !configDefault(e, "feedback-records", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("feedback-records: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if sub == "show" {
		return feedbackRecordsShow(e, cfg, *private, *asJSON)
	}
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("feedback-records: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("feedback-records: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("feedback-records: the control record could not be read; nothing written")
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
		e.errf("feedback-records %s refused, nothing written: %s", sub, strings.Replace(err.Error(), "its decisions record", "its feedback records file", 1))
		return exitFailed
	}
	outcome := "cleared"
	if sub == "clear" {
		current, loadErr := control.LoadFeedbackRecords(dir)
		if current == nil && loadErr == nil {
			outcome = "none"
		} else if err := control.ClearFeedbackRecords(dir); err != nil {
			e.errf("feedback-records clear: the reference could not be removed: %v", err)
			return exitFailed
		}
	} else {
		o, err := checkDecisionsRecordPath(*path, decisionsForbiddenRoots(cfg))
		if err != nil {
			e.errf("feedback-records set refused, nothing written: %v", err)
			return exitFailed
		}
		r := control.DecisionsRecord{Path: *path, By: c.by(), NamedAt: time.Now().UTC(), Baseline: o.Stamp}
		if err := control.SaveFeedbackRecords(dir, r); err != nil {
			e.errf("feedback-records set: the reference could not be saved: %v", err)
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
		fmt.Fprintf(e.stdout, "Loop %s names no feedback records file; nothing changed.\n", cfg.Loop.Name)
	case "cleared":
		fmt.Fprintf(e.stdout, "Loop %s no longer names a feedback records file. The file itself was not touched.\n", cfg.Loop.Name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s now names that file as its feedback records file. looptender never opens it; with prompt_goal each full wake points at it, and status shows only whether it is there and when it last changed.\n", cfg.Loop.Name)
	}
	return exitOK
}

func feedbackRecordsOf(cfg *config.Config) *decisionsRecordView {
	r, err := control.LoadFeedbackRecords(cfg.Loop.StateDir)
	if err != nil {
		return &decisionsRecordView{State: control.DecisionsRecordUnavailable, Reason: control.FeedbackRecordsFileName + " could not be read; name the file again with looptender feedback-records set, or clear it"}
	}
	if r == nil {
		return nil
	}
	o := observeDecisionsRecord(r.Path, decisionsForbiddenRoots(cfg))
	v := &decisionsRecordView{State: o.State, Reason: o.Reason, NamedAt: r.NamedAt, UnchangedSinceNamed: r.Unchanged(o)}
	if o.State == control.DecisionsRecordPresent {
		v.ChangedAt = o.Stamp.ModTime
	}
	return v
}

func feedbackRecordsLine(v *decisionsRecordView) string {
	return namedRecordLine("feedback records", v)
}

func feedbackRecordsShow(e env, cfg *config.Config, private, asJSON bool) int {
	v := feedbackRecordsOf(cfg)
	if v != nil && private {
		if r, err := control.LoadFeedbackRecords(cfg.Loop.StateDir); err == nil && r != nil {
			v.Path = r.Path
		}
	}
	if asJSON {
		out := struct {
			FeedbackRecords *decisionsRecordView `json:"feedbackRecords"`
		}{v}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if v == nil {
		fmt.Fprintf(e.stdout, "Loop %s names no feedback records file. Name one with looptender feedback-records set --path FILE.\n", cfg.Loop.Name)
		return exitOK
	}
	fmt.Fprintln(e.stdout, feedbackRecordsLine(v))
	if v.Path != "" {
		fmt.Fprintf(e.stdout, "path: %s\n", control.DecisionsRecordPathText(v.Path))
	}
	return exitOK
}

type initFeedbackRecordsPlan struct {
	Path  string
	From  string
	roots []string
}

func planInitFeedbackRecords(e env, o *initOptions, cfg *config.Config) {
	if o.succeeds == "" {
		return
	}
	pred, err := config.Load(o.succeeds)
	if err != nil {
		return
	}
	r, err := control.LoadFeedbackRecords(pred.Loop.StateDir)
	switch {
	case err != nil:
		e.errf("init: warning: loop %s's feedback records reference could not be read, so none is carried over; name one with looptender feedback-records set", pred.Loop.Name)
		return
	case r == nil:
		return
	}
	roots := decisionsForbiddenRoots(cfg, o.directory)
	if _, err := checkDecisionsRecordPath(r.Path, roots); err != nil {
		e.errf("init: warning: loop %s's feedback records file is not carried over: %v; name one with looptender feedback-records set", pred.Loop.Name, err)
		return
	}
	o.feedbackRecords = &initFeedbackRecordsPlan{Path: r.Path, From: pred.Loop.Name, roots: roots}
}

func initRecordFeedbackRecords(e env, o initOptions, stateDir string, tell io.Writer) {
	f := o.feedbackRecords
	if f == nil {
		return
	}
	ob, err := checkDecisionsRecordPath(f.Path, f.roots)
	if err == nil {
		err = control.SaveFeedbackRecords(stateDir, control.DecisionsRecord{Path: f.Path, By: "setup", NamedAt: time.Now().UTC(), Baseline: ob.Stamp})
	}
	if err != nil {
		e.errf("init: warning: the feedback records file was not carried over: %v; name it with looptender feedback-records set", err)
		return
	}
	fmt.Fprintf(tell, "This loop names loop %s's feedback records file.\n", f.From)
}

func init() {
	prompt.FeedbackRecordsObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
		return observeDecisionsRecord(path, decisionsForbiddenRootsFor(loop.StateDir, ""))
	}
}
