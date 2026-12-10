package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/userdir"
)

type decisionsCaller struct {
	Caller     string
	Supervised string
	Owner      string
	OwnerErr   error
	LoopThread string
}

var errDecisionsNotOwner = errors.New("only the thread that owns the loop, or a person from an ordinary terminal outside BB, can name or clear its decisions record")

func decideDecisionsCaller(c decisionsCaller) error {
	if c.Caller == "" {
		if c.Supervised == "other" {
			return errDecisionsNotOwner
		}
		return nil
	}
	if c.OwnerErr != nil {
		return fmt.Errorf("%w (%v)", errDecisionsNotOwner, c.OwnerErr)
	}
	if c.Owner == "" && c.Caller != c.LoopThread {
		return errDecisionsNotOwner
	}
	return nil
}

func (c decisionsCaller) by() string {
	switch {
	case c.Caller != "":
		return c.Caller
	case c.Supervised == "this":
		return "supervised session"
	}
	return "person"
}

func checkDecisionsRecordPath(path string, roots []string) (control.DecisionsRecordObservation, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return control.DecisionsRecordObservation{}, errors.New("the path must be absolute, with no . or .. parts")
	}
	o := observeDecisionsRecord(path, roots)
	switch o.State {
	case control.DecisionsRecordPresent:
		return o, nil
	case control.DecisionsRecordMissing:
		return o, errors.New("no file is there; create it first (an empty file is fine), outside any repository")
	}
	return o, errors.New("the file is unsupported: " + o.Reason)
}

func decisionsCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("usage: looptender decisions set --path FILE | clear | show [--private] [-c looptender.yaml] [--json]")
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("decisions "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	var path *string
	var private *bool
	switch sub {
	case "set":
		path = fs.String("path", "", "the decisions record: an existing file outside any repository")
	case "clear":
	case "show":
		private = fs.Bool("private", false, "also print the record's path")
	default:
		e.errf("decisions: unknown subcommand; use set, clear or show")
		return exitUsage
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("decisions %s: invalid arguments; see decisions %s --help", sub, sub)
		return exitUsage
	}
	if fs.NArg() != 0 || (path != nil && *path == "") {
		e.errf("usage: looptender decisions set --path FILE | clear | show [--private] [-c looptender.yaml] [--json]")
		return exitUsage
	}
	if !configDefault(e, "decisions", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("decisions: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if sub == "show" {
		return decisionsShow(e, cfg, *private, *asJSON)
	}
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("decisions: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("decisions: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("decisions: the control record could not be read; nothing written")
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
		e.errf("decisions %s refused, nothing written: %v", sub, err)
		return exitFailed
	}
	outcome := "cleared"
	if sub == "clear" {
		current, loadErr := control.LoadDecisionsRecord(dir)
		if current == nil && loadErr == nil {
			outcome = "none"
		} else if err := control.ClearDecisionsRecord(dir); err != nil {
			e.errf("decisions clear: the reference could not be removed: %v", err)
			return exitFailed
		}
	} else {
		o, err := checkDecisionsRecordPath(*path, decisionsForbiddenRoots(cfg))
		if err != nil {
			e.errf("decisions set refused, nothing written: %v", err)
			return exitFailed
		}
		r := control.DecisionsRecord{Path: *path, By: c.by(), NamedAt: time.Now().UTC(), Baseline: o.Stamp}
		if err := control.SaveDecisionsRecord(dir, r); err != nil {
			e.errf("decisions set: the reference could not be saved: %v", err)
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
		fmt.Fprintf(e.stdout, "Loop %s names no decisions record; nothing changed.\n", cfg.Loop.Name)
	case "cleared":
		fmt.Fprintf(e.stdout, "Loop %s no longer names a decisions record. The record itself was not touched.\n", cfg.Loop.Name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s now names that file as its decisions record. looptender never opens it; status shows only whether it is there and when it last changed.\n", cfg.Loop.Name)
	}
	return exitOK
}

type decisionsRecordView struct {
	State               string    `json:"state"`
	Reason              string    `json:"reason,omitempty"`
	NamedAt             time.Time `json:"namedAt,omitzero"`
	ChangedAt           time.Time `json:"changedAt,omitzero"`
	UnchangedSinceNamed bool      `json:"unchangedSinceNamed"`
	Path                string    `json:"path,omitempty"`
}

const decisionsRecordLocation = "it is inside a loop's state or configuration directory, or looptender's own"

func observeDecisionsRecord(path string, roots []string) control.DecisionsRecordObservation {
	o := control.ObserveDecisionsRecord(path)
	if o.State == control.DecisionsRecordPresent && pathInForbiddenRoots(path, roots) {
		return control.DecisionsRecordObservation{State: control.DecisionsRecordUnsupported, Reason: decisionsRecordLocation}
	}
	return o
}

func decisionsRecordOf(cfg *config.Config) *decisionsRecordView {
	stateDir := cfg.Loop.StateDir
	r, err := control.LoadDecisionsRecord(stateDir)
	if err != nil {
		return &decisionsRecordView{State: control.DecisionsRecordUnavailable, Reason: control.DecisionsRecordFileName + " could not be read; name the record again with looptender decisions set, or clear it"}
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

func decisionsRecordLine(v *decisionsRecordView) string {
	return namedRecordLine("decisions record", v)
}

func namedRecordLine(label string, v *decisionsRecordView) string {
	switch {
	case v.State == control.DecisionsRecordPresent && v.UnchangedSinceNamed:
		return fmt.Sprintf("%s: present, unchanged since it was named %s", label, when(v.NamedAt))
	case v.State == control.DecisionsRecordPresent:
		return fmt.Sprintf("%s: present, changed %s", label, when(v.ChangedAt))
	case v.State == control.DecisionsRecordMissing:
		return label + ": missing; the named file is not there (looptender never recreates it)"
	}
	return fmt.Sprintf("%s: %s: %s", label, v.State, v.Reason)
}

func decisionsShow(e env, cfg *config.Config, private, asJSON bool) int {
	v := decisionsRecordOf(cfg)
	if v != nil && private {
		if r, err := control.LoadDecisionsRecord(cfg.Loop.StateDir); err == nil && r != nil {
			v.Path = r.Path
		}
	}
	if asJSON {
		out := struct {
			DecisionsRecord *decisionsRecordView `json:"decisionsRecord"`
		}{v}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if v == nil {
		fmt.Fprintf(e.stdout, "Loop %s names no decisions record. Name one with looptender decisions set --path FILE.\n", cfg.Loop.Name)
		return exitOK
	}
	fmt.Fprintln(e.stdout, decisionsRecordLine(v))
	if v.Path != "" {
		fmt.Fprintf(e.stdout, "path: %s\n", control.DecisionsRecordPathText(v.Path))
	}
	return exitOK
}

func decisionsForbiddenRoots(cfg *config.Config, extra ...string) []string {
	return decisionsForbiddenRootsFor(cfg.Loop.StateDir, filepath.Dir(cfg.Path()), extra...)
}

func decisionsForbiddenRootsFor(stateDir, configDir string, extra ...string) []string {
	roots := append([]string{stateDir, configDir}, extra...)
	if dir, err := userdir.Config(); err == nil {
		roots = append(roots, dir)
	}
	if dir, err := userdir.State(); err == nil {
		roots = append(roots, dir)
	}
	if dir, err := registryDirectory(""); err == nil {
		roots = append(roots, dir)
		if f, err := registry.Load(dir); err == nil {
			for _, entry := range f.Entries {
				roots = append(roots, entry.StateDir, filepath.Dir(entry.ConfigPath))
			}
		}
	}
	return roots
}

func init() {
	prompt.DecisionsRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
		return observeDecisionsRecord(path, decisionsForbiddenRootsFor(loop.StateDir, ""))
	}
}

func decisionsNotice(cfg *config.Config, moment string) string {
	return decisionsNoticeFor(cfg.Loop.StateDir, decisionsForbiddenRoots(cfg), moment)
}

func decisionsNoticeFor(stateDir string, roots []string, moment string) string {
	r, err := control.LoadDecisionsRecord(stateDir)
	if err != nil {
		return fmt.Sprintf("note: %s, and this loop's decisions record cannot be used: %s could not be read. Name the record again with looptender decisions set. Nothing was sent, held or refused because of this.", moment, control.DecisionsRecordFileName)
	}
	if r == nil {
		return ""
	}
	o := observeDecisionsRecord(r.Path, roots)
	switch {
	case o.State == control.DecisionsRecordUnsupported || o.State == control.DecisionsRecordUnavailable:
		return fmt.Sprintf("note: %s, and this loop's decisions record is %s: %s. Name one in a private folder of its own with looptender decisions set. looptender has not read it; nothing was sent, held or refused because of this.", moment, o.State, o.Reason)
	case o.State == control.DecisionsRecordMissing:
		return fmt.Sprintf("note: %s, and this loop's decisions record is missing: the named file is not there. Make sure every standing decision is in a record the person owns, and name it with looptender decisions set. looptender has not read it; nothing was sent, held or refused because of this.", moment)
	case r.Unchanged(o):
		return fmt.Sprintf("note: %s, and this loop's decisions record is unchanged since it was named %s. Check that every standing decision is in it before the work moves on. looptender has not read it; nothing was sent, held or refused because of this.", moment, when(r.NamedAt))
	}
	return ""
}

func printDecisionsNotice(e env, cfg *config.Config, moment string) {
	if n := decisionsNotice(cfg, moment); n != "" {
		e.errf("%s", n)
	}
}

func transferConfigArg(args []string) string {
	for i, a := range args {
		switch {
		case (a == "-c" || a == "--c") && i+1 < len(args):
			return args[i+1]
		case strings.HasPrefix(a, "-c="):
			return strings.TrimPrefix(a, "-c=")
		case strings.HasPrefix(a, "--c="):
			return strings.TrimPrefix(a, "--c=")
		}
	}
	p, err := config.DefaultPath()
	if err != nil {
		return ""
	}
	return p
}
