package main

import (
	"bufio"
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
	"github.com/looptender/looptender/internal/notes"
	"github.com/looptender/looptender/internal/state"
)

const notesGoalFile = "note-goal.md"

var notesConfirmInput io.Reader = os.Stdin

func notesCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("notes: choose link or sync")
		return exitUsage
	}
	switch args[0] {
	case "link":
		return notesLinkCommand(e, args[1:])
	case "sync":
		return notesSyncCommand(e, args[1:])
	}
	e.errf("notes: unknown subcommand %q; choose link or sync", args[0])
	return exitUsage
}

type notesFlags struct {
	cfg     *config.Config
	project string
	note    notes.Ref
}

func parseNotesFlags(e env, name string, args []string) (notesFlags, int) {
	fs := flag.NewFlagSet("notes "+name, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	project := fs.String("project", "", "the project folder the agent works in")
	standIn := fs.String("stand-in-note", "", "a text file that stands in for the note (trial only)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return notesFlags{}, exitOK
		}
		return notesFlags{}, exitUsage
	}
	if fs.NArg() != 0 || *project == "" {
		e.errf("notes %s: give --project, with no positional arguments", name)
		return notesFlags{}, exitUsage
	}
	if *standIn == "" {
		e.errf("notes %s: only --stand-in-note is available in this trial; the Apple Notes writer is not built yet", name)
		return notesFlags{}, exitUsage
	}
	resolved, err := configPath(fs, *path)
	if err != nil {
		e.errf("notes %s: %v", name, err)
		return notesFlags{}, exitUsage
	}
	cfg, err := config.Load(resolved)
	if err != nil {
		e.errf("notes %s: configuration cannot be read or validated; run doctor for diagnostics", name)
		return notesFlags{}, exitUsage
	}
	noteFile, err := filepath.Abs(*standIn)
	if err != nil {
		e.errf("notes %s: cannot resolve the stand-in note's path", name)
		return notesFlags{}, exitUsage
	}
	return notesFlags{cfg: cfg, project: *project, note: notes.Ref{Kind: notes.StandInKind, ID: noteFile}}, -1
}

func notesLinkCommand(e env, args []string) int {
	f, code := parseNotesFlags(e, "link", args)
	if code >= 0 {
		return code
	}
	if !startFirstSessionByPerson() {
		e.errf("notes link refused, nothing changed: starting a loop from a note is a person's act. Run it from an ordinary terminal outside BB, with no supervised-loop marker. This check is cooperative.")
		return exitFailed
	}
	if existing, err := notes.LoadLink(f.cfg.Loop.StateDir); err != nil || existing != nil {
		e.errf("notes link refused, nothing changed: loop %s already has a note, or its note record cannot be read. A note is read once, at the start.", f.cfg.Loop.Name)
		return exitFailed
	}
	text, err := notes.StandIn{}.Read(e.ctx, f.note)
	if err != nil {
		e.errf("notes link: the note cannot be read: %v", err)
		return exitFailed
	}
	goal, err := notes.ParseGoal(text)
	if err != nil {
		e.errf("notes link refused, nothing changed: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Start with Looptender\n\n  Goal:     %s\n", goal.Title)
	for _, step := range goal.Steps {
		fmt.Fprintf(e.stdout, "            %d. %s\n", step.Number, step.Text)
	}
	fmt.Fprintf(e.stdout, "  Project:  %s\n  Agent:    %s\n  Loop:     %s\n", f.project, f.cfg.Loop.Agent.Adapter, f.cfg.Loop.Name)
	fmt.Fprintf(e.stdout, "  The note: read once, now. Afterwards Looptender only ticks these steps and adds its own status lines at the end.\n            The agent gets no access to the note; it records finished step numbers in %s.\n\nStart? Type yes: ", notes.ProgressFile)
	answer, _ := bufio.NewReader(notesConfirmInput).ReadString('\n')
	if strings.TrimSpace(answer) != "yes" {
		fmt.Fprintln(e.stdout, "\nNot started. Nothing changed.")
		return exitFailed
	}
	if _, err := notes.CreateLink(f.cfg.Loop.StateDir, f.note, goal, time.Now()); err != nil {
		e.errf("notes link: the note record cannot be saved: %v", err)
		return exitFailed
	}
	goalPath := filepath.Join(f.cfg.Loop.StateDir, notesGoalFile)
	if err := os.WriteFile(goalPath, []byte(goal.Brief()), 0o600); err != nil {
		e.errf("notes link: the goal cannot be saved: %v", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "\nLinked. The goal is in %s.\n", goalPath)
	return exitOK
}

func notesStatus(stateDir string) (notes.Status, error) {
	ctl, err := control.Load(stateDir)
	if err != nil {
		return notes.Status{}, err
	}
	switch {
	case ctl.Stop:
		return notes.Status{Kind: notes.StatusStopped}, nil
	case ctl.Completed:
		return notes.Status{Kind: notes.StatusDone}, nil
	case ctl.Paused:
		return notes.Status{Kind: notes.StatusPaused}, nil
	case ctl.AwaitingUser:
		return notes.Status{Kind: notes.StatusNeedsPerson}, nil
	}
	st, err := state.Load(stateDir)
	if err != nil {
		return notes.Status{}, err
	}
	if st.LimitResetsAt.After(time.Now()) {
		return notes.Status{Kind: notes.StatusLimit, ResetsAt: st.LimitResetsAt}, nil
	}
	return notes.Status{Kind: notes.StatusWorking}, nil
}

func notesSyncCommand(e env, args []string) int {
	f, code := parseNotesFlags(e, "sync", args)
	if code >= 0 {
		return code
	}
	status, err := notesStatus(f.cfg.Loop.StateDir)
	if err != nil {
		e.errf("notes sync: the loop's records cannot be read; nothing was written to the note")
		return exitFailed
	}
	link, err := notes.LoadLink(f.cfg.Loop.StateDir)
	if err != nil || link == nil || link.Note != f.note {
		e.errf("notes sync refused, nothing was written: this is not the note loop %s was started from", f.cfg.Loop.Name)
		return exitFailed
	}
	result, err := notes.Sync(e.ctx, f.cfg.Loop.StateDir, f.project, notes.StandIn{}, status, time.Local)
	fmt.Fprintf(e.stdout, "ticked %d step(s)", len(result.Ticked))
	if result.Line != "" {
		fmt.Fprintf(e.stdout, ", wrote the %s line", result.Line)
	}
	fmt.Fprintln(e.stdout)
	if err != nil {
		e.errf("notes sync: %v", err)
		return exitFailed
	}
	return exitOK
}
