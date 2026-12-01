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

// A loop's project memory directory is a private folder the person owns,
// outside every repository and outside any loop's state/config directory, where
// coordinators across providers (Antigravity, Claude, Codex, Cursor) keep
// shared project memory, ledgers, and handoff notes. looptender keeps only a
// pointer (state/memory-dir.json) and what lstat says about the directory: it
// never opens, lists, reads, copies, or writes any file inside it during
// supervision, and never prints its path in status or reports. Only
// `looptender memory-dir show --private` prints the path.

const memoryDirLocation = "it is inside a loop's state or configuration directory, or looptender's own internal directories"

// projectMemoryBaseDir returns the canonical per-user root for migrated
// project-scoped memory directories: <userConfigDir>/<looptender|keepgoing>/project-memory.
func projectMemoryBaseDir() (string, error) {
	return userdir.Config("project-memory")
}

// underProjectMemory reports whether path is a subfolder or file strictly
// inside the user's canonical project-memory directory (not the root itself).
func underProjectMemory(path string) bool {
	base, err := projectMemoryBaseDir()
	if err != nil {
		return false
	}
	if r, err := filepath.EvalSymlinks(base); err == nil {
		base = r
	}
	rel, err := filepath.Rel(filepath.Clean(base), path)
	return err == nil && rel != "." && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func memoryDirForbiddenRoots(cfg *config.Config, extra ...string) []string {
	return memoryDirForbiddenRootsFor(cfg.Loop.StateDir, filepath.Dir(cfg.Path()), extra...)
}

func memoryDirForbiddenRootsFor(stateDir, configDir string, extra ...string) []string {
	roots := append([]string{stateDir, configDir}, extra...)
	cfgHome, cfgErr := userdir.Config()
	if cfgErr == nil {
		// Forbid looptender's managed subdirectories (loops, registry, accounts,
		// sessions, panel) while allowing userdir.Config("project-memory", <slug>).
		for _, sub := range []string{"loops", "registry", "accounts", "sessions", "panel"} {
			roots = append(roots, filepath.Join(cfgHome, sub))
		}
	}
	if stHome, err := userdir.State(); err == nil {
		// On macOS, State() and Config() are the same directory; avoid forbidding
		// project-memory/<slug> under that shared directory.
		if cfgErr != nil || filepath.Clean(stHome) != filepath.Clean(cfgHome) {
			roots = append(roots, stHome)
		}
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

func observeMemoryDir(path string, roots []string) control.MemoryDirObservation {
	o := control.ObserveMemoryDir(path)
	if o.State == control.MemoryDirPresent {
		if d, err := userdir.Config(); err == nil {
			if r, err := filepath.EvalSymlinks(d); err == nil {
				d = r
			}
			if filepath.Clean(path) == filepath.Clean(d) {
				return control.MemoryDirObservation{State: control.MemoryDirUnsupported, Reason: memoryDirLocation}
			}
		}
		if base, err := projectMemoryBaseDir(); err == nil {
			if r, err := filepath.EvalSymlinks(base); err == nil {
				base = r
			}
			if filepath.Clean(path) == filepath.Clean(base) {
				return control.MemoryDirObservation{State: control.MemoryDirUnsupported, Reason: "name a project-specific subfolder under project-memory, not the shared root"}
			}
		}
		if control.MemoryDirUnder(path, roots) {
			return control.MemoryDirObservation{State: control.MemoryDirUnsupported, Reason: memoryDirLocation}
		}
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
