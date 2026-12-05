package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/userdir"
)

// A loop's project memory directory is a private folder the person owns,
// outside every repository and outside any loop's state/config directory, where
// coordinators across providers (Antigravity, Claude, Codex, Cursor) keep
// shared project memory, ledgers, and handoff notes. looptender keeps only a
// pointer (state/memory-dir.json) and what lstat says about the directory: it
// never opens, lists, reads, copies, or writes any file inside it during
// supervision, and never prints its path in status or reports. Only
// `looptender memory-dir show --private` prints the path.

const memoryDirLocation = "it is inside a loop's state or configuration directory, or looptender's own internal directories"

// projectMemoryBaseDir returns the legacy per-user root for migrated
// project-scoped memory directories: <userConfigDir>/<looptender|keepgoing>/project-memory.
func projectMemoryBaseDir() (string, error) {
	return userdir.Config("project-memory")
}

// cortexProjectsBaseDir returns the canonical per-user root for Cortex
// projects: <userConfigDir>/<looptender|keepgoing>/projects.
func cortexProjectsBaseDir() (string, error) {
	return userdir.Config("projects")
}

// underProjectMemory reports whether path is either:
//   - a subfolder or file strictly inside <userConfigDir>/<looptender|keepgoing>/project-memory/, or
//   - <userConfigDir>/<looptender|keepgoing>/projects/<slug>/memory (or a path strictly inside it).
//
// It never allowlists project-memory/, projects/, projects/registry.json, or
// projects/<slug> outside memory/.
func underProjectMemory(path string) bool {
	if base, err := projectMemoryBaseDir(); err == nil && control.MemoryDirStrictUnder(path, base) {
		return true
	}
	if base, err := cortexProjectsBaseDir(); err == nil && control.MemoryDirUnderCortexMemory(path, base) {
		return true
	}
	return false
}

// pathInForbiddenRoots reports whether path lies inside a forbidden root.
// ALL of userdir.Config() and userdir.State() remain forbidden by default
// (protecting routes.yaml, admission.yaml, accounts/, loops/, registry/,
// projects/registry.json, and any other internal config/state files), with
// narrow allowlist exceptions for paths strictly inside
// userdir.Config("project-memory") or userdir.Config("projects", <slug>, "memory")
// that do not also fall inside any loop stateDir, configDir, extra forbidden
// root, or registry directory.
func pathInForbiddenRoots(path string, roots []string) bool {
	return pathInForbiddenRootsExcept(path, roots, false)
}

// pathInForbiddenRootsExcept is pathInForbiddenRoots, with the shared
// rules folder (<config>/shared/memory) also allowed when sharedRules is
// set: only a shared rules record passes it. Only looptender's own config and state homes are dropped for such a
// path; every loop's state and configuration directory, and every other
// root, still refuses it.
func pathInForbiddenRootsExcept(path string, roots []string, sharedRules bool) bool {
	if !control.DecisionsRecordUnder(path, roots) {
		return false
	}
	if !underProjectMemory(path) && !(sharedRules && underSharedMemory(path)) {
		return true
	}
	cfgHome, cfgErr := userdir.Config()
	stHome, stErr := userdir.State()
	cfgClean := filepath.Clean(cfgHome)
	stClean := filepath.Clean(stHome)
	sameHome := cfgErr == nil && stErr == nil && cfgClean == stClean
	filtered := make([]string, 0, len(roots))
	for _, r := range roots {
		if r == "" {
			continue
		}
		rc := filepath.Clean(r)
		if cfgErr == nil && rc == cfgClean {
			continue
		}
		if sameHome && rc == stClean {
			continue
		}
		filtered = append(filtered, r)
	}
	return control.DecisionsRecordUnder(path, filtered)
}

func memoryDirForbiddenRoots(cfg *config.Config, extra ...string) []string {
	return memoryDirForbiddenRootsFor(cfg.Loop.StateDir, filepath.Dir(cfg.Path()), extra...)
}

func memoryDirForbiddenRootsFor(stateDir, configDir string, extra ...string) []string {
	return decisionsForbiddenRootsFor(stateDir, configDir, extra...)
}

func observeMemoryDir(path string, roots []string) control.MemoryDirObservation {
	o := control.ObserveMemoryDir(path)
	if o.State == control.MemoryDirPresent && pathInForbiddenRoots(path, roots) {
		return control.MemoryDirObservation{State: control.MemoryDirUnsupported, Reason: memoryDirLocation}
	}
	return o
}

func checkMemoryDirPath(path string, roots []string) (control.MemoryDirObservation, error) {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return control.MemoryDirObservation{}, errors.New("the path must be absolute, with no . or .. parts")
	}
	o := observeMemoryDir(path, roots)
	switch o.State {
	case control.MemoryDirPresent:
		return o, nil
	case control.MemoryDirMissing:
		return o, errors.New("no directory is there; create it first (or run looptender memory migrate), outside any repository")
	}
	return o, errors.New("the directory is unsupported: " + o.Reason)
}

func init() {
	prompt.MemoryDirObserver = func(loop config.Loop, path string) control.MemoryDirObservation {
		return observeMemoryDir(path, memoryDirForbiddenRootsFor(loop.StateDir, ""))
	}
}

type memoryDirView struct {
	State     string    `json:"state"`
	Reason    string    `json:"reason,omitempty"`
	NamedAt   time.Time `json:"namedAt,omitzero"`
	ChangedAt time.Time `json:"changedAt,omitzero"`
	Path      string    `json:"path,omitempty"`
}

func memoryDirOf(cfg *config.Config) *memoryDirView {
	r, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil {
		return &memoryDirView{State: control.MemoryDirUnavailable, Reason: control.MemoryDirFileName + " could not be read; name the directory again with looptender memory-dir set, or clear it"}
	}
	if r == nil {
		return nil
	}
	o := observeMemoryDir(r.Path, memoryDirForbiddenRoots(cfg))
	v := &memoryDirView{State: o.State, Reason: o.Reason, NamedAt: r.NamedAt}
	if o.State == control.MemoryDirPresent {
		v.ChangedAt = o.Stamp.ModTime
	}
	return v
}

func memoryDirLine(v *memoryDirView) string {
	switch v.State {
	case control.MemoryDirPresent:
		return fmt.Sprintf("memory directory: present, changed %s", when(v.ChangedAt))
	case control.MemoryDirMissing:
		return "memory directory: missing; the named directory is not there (looptender never recreates it)"
	}
	return fmt.Sprintf("memory directory: %s: %s", v.State, v.Reason)
}

func memoryDirCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("usage: looptender memory-dir set --path DIR | clear | show [--private] [-c looptender.yaml] [--json]")
		return exitUsage
	}
	sub, rest := args[0], args[1:]
	fs := flag.NewFlagSet("memory-dir "+sub, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", configFlagHelp("loop configuration path"))
	asJSON := fs.Bool("json", false, "machine-readable result")
	var path *string
	var private *bool
	switch sub {
	case "set":
		path = fs.String("path", "", "the project memory directory: an existing private folder outside any repository")
	case "clear":
	case "show":
		private = fs.Bool("private", false, "also print the directory's path")
	default:
		e.errf("memory-dir: unknown subcommand; use set, clear or show")
		return exitUsage
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fs.SetOutput(e.stdout)
			fs.PrintDefaults()
			return exitOK
		}
		e.errf("memory-dir %s: invalid arguments; see memory-dir %s --help", sub, sub)
		return exitUsage
	}
	if fs.NArg() != 0 || (path != nil && *path == "") {
		e.errf("usage: looptender memory-dir set --path DIR | clear | show [--private] [-c looptender.yaml] [--json]")
		return exitUsage
	}
	if !configDefault(e, "memory-dir", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("memory-dir: configuration unavailable; inspect it privately")
		return exitUsage
	}
	if sub == "show" {
		return memoryDirShow(e, cfg, *private, *asJSON)
	}
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("memory-dir: the loop's control record is being changed; nothing written, try again")
			return exitSkipped
		}
		e.errf("memory-dir: the control lock could not be taken; nothing written")
		return exitFailed
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		e.errf("memory-dir: the control record could not be read; nothing written")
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
		e.errf("memory-dir %s refused, nothing written: %v", sub, err)
		return exitFailed
	}
	outcome := "cleared"
	if sub == "clear" {
		current, loadErr := control.LoadMemoryDir(dir)
		if current == nil && loadErr == nil {
			outcome = "none"
		} else if err := control.ClearMemoryDir(dir); err != nil {
			e.errf("memory-dir clear: the reference could not be removed: %v", err)
			return exitFailed
		}
	} else {
		o, err := checkMemoryDirPath(*path, memoryDirForbiddenRoots(cfg))
		if err != nil {
			e.errf("memory-dir set refused, nothing written: %v", err)
			return exitFailed
		}
		m := control.MemoryDir{Path: *path, By: c.by(), NamedAt: time.Now().UTC(), Baseline: o.Stamp}
		if err := control.SaveMemoryDir(dir, m); err != nil {
			e.errf("memory-dir set: the reference could not be saved: %v", err)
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
		fmt.Fprintf(e.stdout, "Loop %s names no project memory directory; nothing changed.\n", cfg.Loop.Name)
	case "cleared":
		fmt.Fprintf(e.stdout, "Loop %s no longer names a project memory directory. The directory itself was not touched.\n", cfg.Loop.Name)
	default:
		fmt.Fprintf(e.stdout, "Loop %s now names that folder as its project memory directory. looptender never opens files inside it; status shows only whether it is there.\n", cfg.Loop.Name)
	}
	return exitOK
}

func memoryDirShow(e env, cfg *config.Config, private, asJSON bool) int {
	v := memoryDirOf(cfg)
	if v != nil && private {
		if r, err := control.LoadMemoryDir(cfg.Loop.StateDir); err == nil && r != nil {
			v.Path = r.Path
		}
	}
	if asJSON {
		out := struct {
			MemoryDir *memoryDirView `json:"memoryDir"`
		}{v}
		if json.NewEncoder(e.stdout).Encode(out) != nil {
			return exitFailed
		}
		return exitOK
	}
	if v == nil {
		fmt.Fprintf(e.stdout, "Loop %s names no project memory directory. Name one with looptender memory-dir set --path DIR.\n", cfg.Loop.Name)
		return exitOK
	}
	fmt.Fprintln(e.stdout, memoryDirLine(v))
	if v.Path != "" {
		fmt.Fprintf(e.stdout, "path: %s\n", control.MemoryDirPathText(v.Path))
	}
	return exitOK
}

// inspectLoopMemoryDirBinding reports a loop's memory-dir.json binding state
// relative to canonicalDir without opening or reading files inside the memory
// directory: "bound", "bound_other", "unbound", or "unavailable".
func inspectLoopMemoryDirBinding(stateDir, canonicalDir string) string {
	r, err := control.LoadMemoryDir(stateDir)
	if err != nil {
		return "unavailable"
	}
	if r == nil {
		return "unbound"
	}
	if filepath.Clean(r.Path) == filepath.Clean(canonicalDir) {
		return "bound"
	}
	return "bound_other"
}

// loopMemoryDirMatchesCortex returns memoryDirOf(cfg) and whether the loop's
// memory-dir.json pointer matches canonicalDir, strictly stat-only and without
// returning any filesystem path.
func loopMemoryDirMatchesCortex(cfg *config.Config, canonicalDir string) (*memoryDirView, bool) {
	v := memoryDirOf(cfg)
	if v == nil || canonicalDir == "" {
		return v, false
	}
	return v, inspectLoopMemoryDirBinding(cfg.Loop.StateDir, canonicalDir) == "bound"
}

// bindLoopMemoryDirToCortex binds an unbound loop's memory-dir.json to
// canonicalDir using the same control lock, caller check, path validation, and
// control.SaveMemoryDir path as `memory-dir set`. It never clobbers a loop
// bound to another directory.
func bindLoopMemoryDirToCortex(cfg *config.Config, canonicalDir string) (string, error) {
	dir := cfg.Loop.StateDir
	held, err := lock.AcquireNamed(dir, lock.Control)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return "locked", errors.New("the loop's control record is being changed; try again")
		}
		return "failed", errors.New("the control lock could not be taken")
	}
	defer held.Release()
	ctl, err := control.Load(dir)
	if err != nil {
		return "failed", errors.New("the control record could not be read")
	}
	c := decisionsCaller{
		Caller:     os.Getenv("BB_THREAD_ID"),
		OwnerErr:   control.CheckOwner(ctl, os.Getenv("BB_THREAD_ID"), false),
		LoopThread: bbThreadOf(cfg),
	}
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
		return "refused", err
	}
	current, loadErr := control.LoadMemoryDir(dir)
	if loadErr != nil {
		return "unavailable", loadErr
	}
	if current != nil {
		if filepath.Clean(current.Path) == filepath.Clean(canonicalDir) {
			return "already_bound", nil
		}
		return "bound_other", nil
	}
	o, err := checkMemoryDirPath(canonicalDir, memoryDirForbiddenRoots(cfg))
	if err != nil {
		return "failed", err
	}
	m := control.MemoryDir{
		Path:     canonicalDir,
		By:       c.by(),
		NamedAt:  time.Now().UTC(),
		Baseline: o.Stamp,
	}
	if err := control.SaveMemoryDir(dir, m); err != nil {
		return "failed", err
	}
	return "bound", nil
}
