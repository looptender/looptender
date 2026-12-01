package main

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// A new loop's decisions record, chosen at init:
//
//   - --decisions-record FILE names an existing file;
//   - with --create-decisions-record, init creates FILE empty (mode 0600),
//     only after the setup is written and only if nothing is there; it never
//     writes the file again;
//   - with --succeeds and neither, the earlier loop's record is carried over,
//     and the preview says so; --no-decisions-record declines it.
//
// The preview and the setup output show the path, because the person
// reviewing the setup chose it or inherits it. Nothing about the record
// sends, holds or refuses anything after setup.

// Sources of a new loop's decisions record.
const (
	decisionsNamed     = "named"
	decisionsCreated   = "created"
	decisionsInherited = "inherited"
)

type initDecisionsPlan struct {
	Path   string
	Source string
	From   string   // the earlier loop, for inherited
	roots  []string // folders the record may not be in (decisionsForbiddenRoots)
}

// initDecisionsReport is the record in init --json: where it is and how it
// was chosen.
type initDecisionsReport struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	From   string `json:"from,omitempty"`
}

// planInitDecisions checks the flags and the path before anything is
// written, in the preview too.
func planInitDecisions(e env, o *initOptions, cfg *config.Config) error {
	roots := decisionsForbiddenRoots(cfg, o.directory)
	switch {
	case o.createDecisions && o.decisionsPath == "":
		return errors.New("--create-decisions-record needs --decisions-record FILE")
	case o.noDecisions && (o.decisionsPath != "" || o.createDecisions):
		return errors.New("--no-decisions-record cannot be combined with --decisions-record")
	case o.noDecisions && o.succeeds == "":
		return errors.New("--no-decisions-record applies only with --succeeds")
	}
	if o.decisionsPath != "" {
		if o.createDecisions {
			if err := checkDecisionsRecordCreate(o.decisionsPath, roots); err != nil {
				return fmt.Errorf("--decisions-record: %w", err)
			}
			o.decisions = &initDecisionsPlan{Path: o.decisionsPath, Source: decisionsCreated, roots: roots}
			return nil
		}
		if _, err := checkDecisionsRecordPath(o.decisionsPath, roots); err != nil {
			return fmt.Errorf("--decisions-record: %w; add --create-decisions-record to have setup create it", err)
		}
		o.decisions = &initDecisionsPlan{Path: o.decisionsPath, Source: decisionsNamed, roots: roots}
		return nil
	}
	if o.succeeds == "" || o.noDecisions {
		return nil
	}
	pred, err := config.Load(o.succeeds)
	if err != nil {
		return nil // the succession itself reports this
	}
	r, err := control.LoadDecisionsRecord(pred.Loop.StateDir)
	switch {
	case err != nil:
		e.errf("init: warning: loop %s's decisions record reference could not be read, so none is carried over; name one with --decisions-record FILE", pred.Loop.Name)
	case r != nil:
		if _, err := checkDecisionsRecordPath(r.Path, roots); err != nil {
			e.errf("init: warning: loop %s's decisions record is not carried over: %v; name one with --decisions-record FILE", pred.Loop.Name, err)
			return nil
		}
		o.decisions = &initDecisionsPlan{Path: r.Path, Source: decisionsInherited, From: pred.Loop.Name, roots: roots}
	}
	return nil
}

// checkDecisionsRecordCreate is why setup cannot create the record there:
// a path that may not be named, an existing entry of any kind, a folder
// that is not there or is reached through a symbolic link, or a place inside
// a Git worktree, a loop's state or configuration directory (roots, the new
// setup's included) or looptender's own.
func checkDecisionsRecordCreate(path string, roots []string) error {
	if !filepath.IsAbs(path) || filepath.Clean(path) != path {
		return errors.New("the path must be absolute, with no . or .. parts")
	}
	if control.DecisionsRecordPathText(path) != path {
		return errors.New("the path may hold only graphic characters and spaces, at most 1024 bytes")
	}
	if _, err := os.Lstat(path); err == nil {
		return errors.New("something is already there; name an existing record without --create-decisions-record")
	} else if !errors.Is(err, fs.ErrNotExist) {
		return errors.New("the path could not be examined")
	}
	if p := control.DecisionsRecordFolderProblem(filepath.Dir(path)); p != "" {
		return errors.New(p)
	}
	if control.DecisionsRecordUnder(path, roots) {
		return errors.New("it is inside a loop's state or configuration directory, or looptender's own")
	}
	return nil
}

func printInitDecisions(w io.Writer, o initOptions) {
	d := o.decisions
	switch {
	case d == nil:
		return
	case d.Source == decisionsCreated:
		fmt.Fprintf(w, "Decisions record: %s, to be created empty (mode 0600) because --create-decisions-record was given; the reference is stored in state/%s (not %s), and looptender never writes it again and never opens it.\n", d.Path, control.DecisionsRecordFileName, config.FileName)
	case d.Source == decisionsInherited:
		fmt.Fprintf(w, "Decisions record: %s, carried over from loop %s. Reference stored in state/%s (not %s). Replace it with --decisions-record FILE, or decline it with --no-decisions-record.\n", d.Path, d.From, control.DecisionsRecordFileName, config.FileName)
	default:
		fmt.Fprintf(w, "Decisions record: %s (reference stored in state/%s, not %s); looptender only checks that it is there and when it changed, and never opens it.\n", d.Path, control.DecisionsRecordFileName, config.FileName)
	}
}

// inheritedDecisionsRecordBase returns the basename of a loop's saved
// decisions record reference without exposing full paths to the panel.
func inheritedDecisionsRecordBase(stateDir string) (string, bool) {
	rec, err := control.LoadDecisionsRecord(stateDir)
	if err != nil || rec == nil || rec.Path == "" {
		return "", false
	}
	return filepath.Base(rec.Path), true
}

// recordInitDecisions creates the record when asked, then names it for the
// new loop, returning any error instead of only logging warnings.
func recordInitDecisions(o initOptions, stateDir string) error {
	d := o.decisions
	if d == nil {
		return nil
	}
	if d.Source == decisionsCreated {
		if err := checkDecisionsRecordCreate(d.Path, d.roots); err != nil {
			return fmt.Errorf("create check: %w", err)
		}
		if err := createDecisionsRecordEmpty(d.Path); err != nil {
			return errors.New("could not create the decisions record without following a link")
		}
	}
	o2, err := checkDecisionsRecordPath(d.Path, d.roots)
	if err == nil {
		err = control.SaveDecisionsRecord(stateDir, control.DecisionsRecord{Path: d.Path, By: "setup", NamedAt: time.Now().UTC(), Baseline: o2.Stamp})
	}
	return err
}

// initRecordDecisions creates the record when asked, then names it for the
// new loop. Failures are warnings: the setup stands, and the record can be
// named later with looptender decisions set.
func initRecordDecisions(e env, o initOptions, stateDir string, tell io.Writer) {
	d := o.decisions
	if d == nil {
		return
	}
	if err := recordInitDecisions(o, stateDir); err != nil {
		if d.Source == decisionsCreated {
			if strings.HasPrefix(err.Error(), "create check: ") {
				e.errf("init: warning: the decisions record was not created: %s; nothing was written there", strings.TrimPrefix(err.Error(), "create check: "))
				return
			}
			if _, serr := os.Lstat(d.Path); errors.Is(serr, fs.ErrNotExist) {
				e.errf("init: warning: the decisions record could not be created without following a link; create it yourself and run looptender decisions set")
				return
			}
		}
		e.errf("init: warning: the decisions record was not named: %v; name it with looptender decisions set", err)
		return
	}
	refPath := filepath.Join(stateDir, control.DecisionsRecordFileName)
	switch d.Source {
	case decisionsCreated:
		fmt.Fprintf(tell, "Created an empty decisions record and named it for this loop. Reference saved in %s.\n", refPath)
	case decisionsInherited:
		fmt.Fprintf(tell, "This loop names loop %s's decisions record. Reference saved in %s.\n", d.From, refPath)
	default:
		fmt.Fprintf(tell, "This loop names its decisions record. Reference saved in %s.\n", refPath)
	}
}
