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

// A loop's decisions record is a file the person owns, outside every
// repository, where the agent writes the person's standing decisions with
// their words, date and scope. looptender keeps only a reference to it
// (decisions-record.json) and what lstat says about it: whether it is
// there, whether it is a regular file outside any Git worktree, and when it
// last changed. It never opens, reads, copies or writes the record, never
// puts its path in a report or in status, and nothing about it sends,
// holds, refuses or clears anything. `decisions show --private` is the one
// place the path is printed.

// decisionsCaller is who asks to name or clear the reference, judged as
// the successor declaration is.
type decisionsCaller struct {
	Caller     string // BB_THREAD_ID; "" outside BB
	Supervised string // "", "this" or "other", as successorRequest
	Owner      string
	OwnerErr   error
	LoopThread string
}

var errDecisionsNotOwner = errors.New("only the thread that owns the loop, or a person from an ordinary terminal outside BB, can name or clear its decisions record")

// decideDecisionsCaller is the pure decision on who may change the reference.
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

// checkDecisionsRecordPath is why a path cannot be named, or nil. The file
// must already exist as a regular file, every folder on its path must be a
// real folder, and it must lie outside any Git worktree, any loop's state
// or configuration directory (roots), and looptender's own directories.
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

// decisionsRecordView is the reference as status and decisions show give
// it. Path is set only for decisions show --private.
type decisionsRecordView struct {
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	NamedAt   time.Time `json:"namedAt,omitzero"`
	ChangedAt time.Time `json:"changedAt,omitzero"`
	// UnchangedSinceNamed: the record has the modification time and size it
	// had when it was named. For a loop whose setup or succession named it,
	// that is since the loop started.
	UnchangedSinceNamed bool   `json:"unchangedSinceNamed"`
	Path                string `json:"path,omitempty"`
}

// decisionsRecordLocation is why a record inside a loop's state or
// configuration directory, or looptender's own, is unsupported.
const decisionsRecordLocation = "it is inside a loop's state or configuration directory, or looptender's own"

// observeDecisionsRecord is control.ObserveDecisionsRecord with the location
// refusals that need the loop and the registry: a present record inside one
// of roots is unsupported, at every observation, so a loop registered after
// the record was named is noticed and the record is not followed.
func observeDecisionsRecord(path string, roots []string) control.DecisionsRecordObservation {
	o := control.ObserveDecisionsRecord(path)
	if o.State == control.DecisionsRecordPresent && pathInForbiddenRoots(path, roots) {
		return control.DecisionsRecordObservation{State: control.DecisionsRecordUnsupported, Reason: decisionsRecordLocation}
	}
	return o
}

// decisionsRecordOf is the loop's reference as observed now, nil when the
// loop names none.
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

// decisionsRecordLine is the status line, never with the path.
func decisionsRecordLine(v *decisionsRecordView) string {
	return namedRecordLine("decisions record", v)
}

// namedRecordLine is the status line for a named record (the decisions
// record or the shared rules record), never with the path.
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

// decisionsForbiddenRoots are the folders a decisions record may not be in:
// this loop's state and configuration directories, every registered loop's,
// and looptender's own per-user directories. The registry gives names and
// paths only.
func decisionsForbiddenRoots(cfg *config.Config, extra ...string) []string {
	return decisionsForbiddenRootsFor(cfg.Loop.StateDir, filepath.Dir(cfg.Path()), extra...)
}

// decisionsForbiddenRootsFor is decisionsForbiddenRoots from a state
// directory and a configuration folder ("" when not known). Files placed in a
// project-specific subfolder under userdir.Config("project-memory", <slug>)
// are allowed (outside loop state/config dirs and Git worktrees).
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

// The wake uses the same observation as status, with the roots this loop's
// state directory and the registry give (a wake has no configuration path;
// a registered loop's configuration folder comes from the registry).
func init() {
	prompt.DecisionsRecordObserver = func(loop config.Loop, path string) control.DecisionsRecordObservation {
		return observeDecisionsRecord(path, decisionsForbiddenRootsFor(loop.StateDir, ""))
	}
}

// decisionsNotice is the one line a command that moves or ends the work
// prints when the loop names a decisions record that is missing, or that
// has not changed since it was named. It is the command's own output: it
// sends nothing, holds, clears and refuses nothing, and never names the
// path. moment says what the command just did. "" when there is nothing to
// say: no record named, or one that has changed.
func decisionsNotice(cfg *config.Config, moment string) string {
	return decisionsNoticeFor(cfg.Loop.StateDir, decisionsForbiddenRoots(cfg), moment)
}

// decisionsNoticeFor is decisionsNotice with the roots given: the same
// observation status uses, location refusals included. An unsupported or
// unavailable record gets a note too, with the reason's fixed text: that is
// when a person most needs to know the decisions are not in a safe place.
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

// printDecisionsNotice puts decisionsNotice on stderr, so JSON on stdout
// stays one object.
func printDecisionsNotice(e env, cfg *config.Config, moment string) {
	if n := decisionsNotice(cfg, moment); n != "" {
		e.errf("%s", n)
	}
}

// transferConfigArg is the -c a transfer subcommand was given, or the
// default, for the notice after a successful preview or apply. "" when it
// cannot be told; then no notice is printed.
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
