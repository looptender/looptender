package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

type archiveView struct {
	At          time.Time     `json:"at"`
	Note        string        `json:"note,omitempty"`
	Hold        string        `json:"hold,omitempty"`
	Unreadable  bool          `json:"unreadable,omitempty"`
	ContinuedIn *continuedRef `json:"continuedIn,omitempty"`
}

func loopArchive(stateDir string, ctl control.File) (archived, lapsed *archiveView) {
	a, err := control.LoadArchive(stateDir)
	if a == nil && err == nil {
		return nil, nil
	}
	v := &archiveView{At: a.At, Note: a.Note, Hold: a.Hold, Unreadable: err != nil}
	if c := a.ContinuedIn; c != nil {
		at := c.At
		v.ContinuedIn = &continuedRef{Loop: c.Loop, DisplayName: successorShownName(c), Thread: c.Thread, Key: refKey(c.RegistryID), At: &at}
	}
	if control.Archived(a, ctl) {
		return v, nil
	}
	return nil, v
}

func successorShownName(c *control.LoopRef) string {
	if c.Loop == "" || c.StateDir == "" {
		return ""
	}
	name := ""
	if cfg, err := config.Load(c.Config); c.Config != "" && err == nil && cfg.Loop.Name == c.Loop && samePath(cfg.Loop.StateDir, c.StateDir) {
		name = namingForConfig(cfg).DisplayName
	} else if coordinator, _, _ := recordedCoordinatorRole(c.StateDir); !coordinator {
		name = namingOf(config.Loop{Name: c.Loop, StateDir: c.StateDir}, c.Thread, "").DisplayName
	}
	if name == c.Loop {
		return ""
	}
	return name
}

func archivedRefusal(cfg *config.Config, cmd string, f control.File) error {
	a, err := control.LoadArchive(cfg.Loop.StateDir)
	if (a == nil && err == nil) || f.Supervising() {
		return nil
	}
	since := ""
	if !a.At.IsZero() {
		since = " since " + a.At.UTC().Format(time.RFC3339)
	}
	return fmt.Errorf("%s refused, nothing changed: loop %s is archived%s. Unarchive it first with `looptender unarchive -c %s`, which resumes nothing, then %s it: %w",
		cmd, cfg.Loop.Name, since, shellQuote(cfg.Path()), cmd, control.ErrArchived)
}

func archivedNow(stateDir string) (*archiveView, bool) {
	ctl, err := control.Load(stateDir)
	if err != nil {
		return nil, false
	}
	a, _ := loopArchive(stateDir, ctl)
	return a, a != nil
}

type archiveOut struct {
	Loop     string       `json:"loop"`
	Outcome  string       `json:"outcome"`
	Archived *archiveView `json:"archived,omitempty"`
	Hold     string       `json:"hold,omitempty"`
	Text     string       `json:"text"`
}

func printArchiveOut(e env, out archiveOut, asJSON bool) {
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(out)
		return
	}
	fmt.Fprintln(e.stdout, out.Text)
}

func archiveCmd(e env, cfg *config.Config, note string, now time.Time, asJSON bool) int {
	path := shellQuote(cfg.Path())
	a, ctl, err := control.ArchiveLoop(cfg.Loop.StateDir, note, now, archiveOwnerCheck("archive"))
	switch {
	case errors.Is(err, control.ErrArchiveSupervising):
		out := archiveOut{Loop: cfg.Loop.Name, Outcome: "refused", Hold: ctl.Summary(),
			Text: fmt.Sprintf("archive refused, nothing written: loop %s is supervising. Pause or stop it first (looptender pause -c %s), then archive it; archiving changes no hold.", cfg.Loop.Name, path)}
		printArchiveOut(e, out, asJSON)
		return exitFailed
	case err != nil:
		e.errf("archive: %v; nothing written", err)
		return exitFailed
	}
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "archive", Reason: ctl.Summary()})
	if err := closeArchivedReplies(cfg.Loop.StateDir, now); err != nil {
		e.errf("warning: waiting replies could not be marked not sent and their text removed: %v; run looptender reply --list to see them", err)
	}
	if err := releaseArchivedClaims(cfg.Loop.StateDir, now); err != nil {
		e.errf("warning: a person's claim on the session could not be released: %v; run looptender claim list to see it", err)
	}
	v := &archiveView{At: a.At, Note: a.Note, Hold: a.Hold}
	text := fmt.Sprintf("Archived loop %s (it is %s). Nothing else changed: its holds, owner, note and records are as they were. It is listed apart, needs nobody, and cannot be resumed until `looptender unarchive -c %s`, which resumes nothing.", cfg.Loop.Name, ctl.Summary(), path)
	if d := inspectDaemon(e.ctx, cfg.Loop.StateDir, version, false); d.State == "responsive" {
		text += " Its daemon exits at its next check."
	}
	if hasInstalledServiceRecord(cfg.Loop.StateDir) {
		text += fmt.Sprintf(" Its user service remains installed; remove it with `looptender service remove -c %s`.", path)
	}
	printArchiveOut(e, archiveOut{Loop: cfg.Loop.Name, Outcome: "archived", Archived: v, Hold: ctl.Summary(), Text: text}, asJSON)
	return exitOK
}

func hasInstalledServiceRecord(stateDir string) bool {
	for _, name := range []string{serviceRecordName, "service-systemd.json"} {
		if _, err := os.Stat(filepath.Join(stateDir, name)); err == nil {
			return true
		}
	}
	return false
}

func unarchiveCmd(e env, cfg *config.Config, asJSON bool) int {
	path := shellQuote(cfg.Path())
	a, err := control.UnarchiveLoop(cfg.Loop.StateDir, archiveOwnerCheck("unarchive"))
	if err != nil {
		e.errf("unarchive: %v; nothing changed", err)
		return exitFailed
	}
	ctl, _ := control.Load(cfg.Loop.StateDir)
	if a == nil {
		printArchiveOut(e, archiveOut{Loop: cfg.Loop.Name, Outcome: "not_archived", Hold: ctl.Summary(), Text: fmt.Sprintf("Loop %s is not archived; nothing changed.", cfg.Loop.Name)}, asJSON)
		return exitOK
	}
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "unarchive", Reason: ctl.Summary()})
	text := fmt.Sprintf("Unarchived loop %s: it is listed normally again. Nothing was resumed: it is still %s.", cfg.Loop.Name, ctl.Summary())
	if !ctl.Supervising() {
		text += " " + unarchivedRunAgain(cfg, path)
	}
	printArchiveOut(e, archiveOut{Loop: cfg.Loop.Name, Outcome: "unarchived", Archived: &archiveView{At: a.At, Note: a.Note, Hold: a.Hold}, Hold: ctl.Summary(), Text: text}, asJSON)
	return exitOK
}

func archiveSince(a *archiveView) string {
	if a.Unreadable {
		return "unreadable (archive.json could not be read; it counts as archived)"
	}
	s := "since " + a.At.UTC().Format(time.RFC3339)
	if a.Hold != "" {
		s += ", when it was " + a.Hold
	}
	if a.Note != "" {
		s += " (" + a.Note + ")"
	}
	return s
}

func displayNameCmd(e env, cfg *config.Config, name string, set bool, now time.Time) int {
	if set {
		clean := state.CleanDisplayName(name)
		if clean == "" {
			e.errf("display-name: the name is empty after cleaning; nothing changed")
			return exitUsage
		}
		if err := state.SaveDisplayName(cfg.Loop.StateDir, clean, state.DisplayNameSet, now); err != nil {
			e.errf("display-name: %v; nothing changed", err)
			return exitFailed
		}
		fmt.Fprintf(e.stdout, "Loop %s is shown as %q everywhere from its next read. Its slug, its BB thread and their titles are unchanged.\n", cfg.Loop.Name, clean)
		return exitOK
	}
	n := namingForConfig(cfg)
	fmt.Fprintf(e.stdout, "%s (%s)\n", n.DisplayName, n.NameSource)
	return exitOK
}

func withoutNote(a *archiveView) *archiveView {
	if a == nil {
		return nil
	}
	c := *a
	c.Note = ""
	if r := a.ContinuedIn; r != nil {
		c.ContinuedIn = nil
		if r.Key != "" {
			c.ContinuedIn = &continuedRef{Key: r.Key}
		}
	}
	return &c
}

func archiveOwnerCheck(cmd string) func(control.File) error {
	caller := os.Getenv("BB_THREAD_ID")
	return func(f control.File) error {
		if err := control.CheckOwner(f, caller, false); err != nil {
			return fmt.Errorf("%s refused: BB_THREAD_ID identifies a different thread from this loop's owner (%w); a person can run it from an ordinary terminal outside BB", cmd, err)
		}
		return nil
	}
}

func unarchivedRunAgain(cfg *config.Config, path string) string {
	if _, exists, _ := readServicePlan(localServiceHost(), cfg.Loop.StateDir); exists {
		return fmt.Sprintf("Supervision is not running: its service's daemon exited when the loop was archived, and the service does not restart a daemon that exits cleanly. To run it again, resume it (looptender resume -c %s), then start the service again: looptender service remove -c %s, then looptender service install -c %s (or log out and in). Do not use start for a loop with a service: its daemon would hold the lock the service needs.", path, path, path)
	}
	return fmt.Sprintf("Supervision is not running: its daemon exited when the loop was archived. To run it again, resume it (looptender resume -c %s) and start supervision (looptender start -c %s, or the scheduler that ticks it).", path, path)
}
