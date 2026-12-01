package main

import (
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// A new loop's project memory directory pointer, chosen at init:
//
//   - --memory-dir DIR names an existing private directory outside any Git
//     worktree and outside loop state/config directories;
//   - with --succeeds and no --memory-dir, the earlier loop's project memory
//     directory is carried over automatically; --no-memory-dir declines it.
//
// looptender only lstats the directory and never opens or reads any file
// inside it.

const (
	memoryDirNamed     = "named"
	memoryDirInherited = "inherited"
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
	switch {
	case o.noMemoryDir && o.memoryDirPath != "":
		return errors.New("--no-memory-dir cannot be combined with --memory-dir")
	case o.noMemoryDir && o.succeeds == "":
		return errors.New("--no-memory-dir applies only with --succeeds")
	}
	if o.memoryDirPath != "" {
		if _, err := checkMemoryDirPath(o.memoryDirPath, roots); err != nil {
			return fmt.Errorf("--memory-dir: %w", err)
		}
		o.memoryDir = &initMemoryDirPlan{Path: o.memoryDirPath, Source: memoryDirNamed, roots: roots}
		return nil
	}
	if o.succeeds == "" || o.noMemoryDir {
		return nil
	}
	pred, err := config.Load(o.succeeds)
	if err != nil {
		return nil
	}
	r, err := control.LoadMemoryDir(pred.Loop.StateDir)
	switch {
	case err != nil:
		e.errf("init: warning: loop %s's project memory directory reference could not be read, so none is carried over; name one with --memory-dir DIR", pred.Loop.Name)
	case r != nil:
		if _, err := checkMemoryDirPath(r.Path, roots); err != nil {
			e.errf("init: warning: loop %s's project memory directory is not carried over: %v; name one with --memory-dir DIR", pred.Loop.Name, err)
			return nil
		}
		o.memoryDir = &initMemoryDirPlan{Path: r.Path, Source: memoryDirInherited, From: pred.Loop.Name, roots: roots}
	}
	return nil
}

func printInitMemoryDir(w io.Writer, o initOptions) {
	m := o.memoryDir
	switch {
	case m == nil:
		return
	case m.Source == memoryDirInherited:
		fmt.Fprintf(w, "Project memory directory: %s, carried over from loop %s. Replace it with --memory-dir DIR, or decline it with --no-memory-dir.\n", m.Path, m.From)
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
	if m.Source == memoryDirInherited {
		fmt.Fprintf(tell, "This loop names loop %s's project memory directory.\n", m.From)
	} else {
		fmt.Fprintln(tell, "This loop names its project memory directory.")
	}
}
