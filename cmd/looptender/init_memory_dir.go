package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// A new loop's project memory directory pointer, chosen at init:
//
//   - --memory-dir DIR names an existing private directory outside any Git
//     worktree and outside loop state/config directories;
//   - --no-memory-dir declines both predecessor carry-over and automatic
//     Cortex binding;
//   - with --succeeds and no --memory-dir, the earlier loop's project memory
//     directory is carried over automatically;
//   - otherwise, if tracked repositories match a single registered Cortex
//     project, its canonical memory directory is bound automatically.
//
// looptender only lstats the directory and never opens or reads any file
// inside it.

const (
	memoryDirNamed     = "named"
	memoryDirInherited = "inherited"
	memoryDirCortex    = "cortex"
)

type initMemoryDirPlan struct {
	Path   string
	Source string
	From   string
	roots  []string
}

type initMemoryDirReport struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	From   string `json:"from,omitempty"`
}

func planInitMemoryDir(e env, o *initOptions, cfg *config.Config) error {
	roots := memoryDirForbiddenRoots(cfg, o.directory)
	if o.noMemoryDir && o.memoryDirPath != "" {
		return errors.New("--no-memory-dir cannot be combined with --memory-dir")
	}
	if o.memoryDirPath != "" {
		if _, err := checkMemoryDirPath(o.memoryDirPath, roots); err != nil {
			return fmt.Errorf("--memory-dir: %w", err)
		}
		o.memoryDir = &initMemoryDirPlan{Path: o.memoryDirPath, Source: memoryDirNamed, roots: roots}
		return nil
	}
	if o.noMemoryDir {
		return nil
	}
	if o.succeeds != "" {
		pred, err := config.Load(o.succeeds)
		if err != nil {
			return nil
		}
		r, err := control.LoadMemoryDir(pred.Loop.StateDir)
		switch {
		case err != nil:
			e.errf("init: warning: loop %s's project memory directory reference could not be read, so none is carried over; name one with --memory-dir DIR", pred.Loop.Name)
			return nil
		case r != nil:
			if _, err := checkMemoryDirPath(r.Path, roots); err != nil {
				e.errf("init: warning: loop %s's project memory directory is not carried over: %v; name one with --memory-dir DIR", pred.Loop.Name, err)
				return nil
			}
			o.memoryDir = &initMemoryDirPlan{Path: r.Path, Source: memoryDirInherited, From: pred.Loop.Name, roots: roots}
			return nil
		}
		// Predecessor had no memory-dir.json; fall through to Cortex auto-bind.
	}

	ent, projectsBase, ambiguous, err := lookupCortexForRepos(cfg.Loop.Progress.Repositories)
	switch {
	case err != nil:
		e.errf("init: warning: Cortex projects registry could not be read (%s); skipping automatic project memory binding", formatCortexErr(err, false, "unavailable"))
		return nil
	case len(ambiguous) > 1:
		e.errf("init: warning: tracked repositories match multiple Cortex projects (%s); skipping automatic project memory binding — choose one with --memory-dir DIR", strings.Join(ambiguous, ", "))
		return nil
	case ent == nil:
		return nil
	}
	expectedMemDir := filepath.Join(projectsBase, ent.Slug, "memory")
	if filepath.Clean(ent.MemoryDir) != expectedMemDir {
		e.errf("init: warning: Cortex project %s's registered memory directory is outside its canonical location; skipping automatic project memory binding — name one with --memory-dir DIR", ent.Slug)
		return nil
	}
	if _, err := checkMemoryDirPath(ent.MemoryDir, roots); err != nil {
		e.errf("init: warning: Cortex project %s's memory directory is not usable: %v; name one with --memory-dir DIR", ent.Slug, err)
		return nil
	}
	o.memoryDir = &initMemoryDirPlan{Path: ent.MemoryDir, Source: memoryDirCortex, From: ent.Slug, roots: roots}
	return nil
}

func printInitMemoryDir(w io.Writer, o initOptions) {
	m := o.memoryDir
	switch {
	case m == nil:
		return
	case m.Source == memoryDirInherited:
		fmt.Fprintf(w, "Project memory directory: %s, carried over from loop %s. Replace it with --memory-dir DIR, or decline it with --no-memory-dir.\n", m.Path, m.From)
	case m.Source == memoryDirCortex:
		fmt.Fprintf(w, "Project memory directory (Cortex %s): %s; looptender only checks that it is there and never opens files inside it. Decline it with --no-memory-dir.\n", m.From, m.Path)
	default:
		fmt.Fprintf(w, "Project memory directory: %s; looptender only checks that it is there and never opens files inside it.\n", m.Path)
	}
}

func initRecordMemoryDir(e env, o initOptions, stateDir string, tell io.Writer) {
	m := o.memoryDir
	if m == nil {
		return
	}
	o2, err := checkMemoryDirPath(m.Path, m.roots)
	if err == nil {
		err = control.SaveMemoryDir(stateDir, control.MemoryDir{Path: m.Path, By: "setup", NamedAt: time.Now().UTC(), Baseline: o2.Stamp})
	}
	if err != nil {
		e.errf("init: warning: the project memory directory was not named: %v; name it with looptender memory-dir set", err)
		return
	}
	switch m.Source {
	case memoryDirInherited:
		fmt.Fprintf(tell, "This loop names loop %s's project memory directory.\n", m.From)
	case memoryDirCortex:
		fmt.Fprintf(tell, "This loop names Cortex project %s's memory directory.\n", m.From)
	default:
		fmt.Fprintln(tell, "This loop names its project memory directory.")
	}
}
