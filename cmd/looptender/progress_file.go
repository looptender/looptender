package main

import (
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	progressFileName     = "progress.md"
	progressFileMaxBytes = 256 << 10
	progressChecksKept   = 40
	progressChecksHead   = "Checks, newest first"
	progressLineTime     = "2006-01-02 15:04"
)

func progressFilePath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), progressFileName)
}

type progressFacts struct {
	Loop        string
	Project     string
	GoalFile    string
	ConfigPath  string
	Control     string
	State       string
	Did         string
	GitChangeAt time.Time
	LimitResets time.Time
	Now         time.Time
	Earlier     []string
}

func progressFileNow(f progressFacts) string {
	resume := "looptender resume -c " + shellQuote(f.ConfigPath)
	switch f.Control {
	case "completed":
		return "Done. The agent marked the goal complete, so no more wakes come. To give it more work, change the goal file, then run: " + resume
	case "awaiting user":
		return "Waiting for you. The loop is held for a person, so no more wakes come. Read the agent's last message, then run: " + resume
	case "paused":
		return "Paused. No wake comes until you run: " + resume
	case "stop requested":
		return "Stopping. The agent was asked to stop. To start again, run: " + resume
	case "disabled":
		return "Not started. No wake comes until the loop is started."
	case "superseded":
		return "Another loop has taken over this work."
	}
	now := "Running. The agent's state at the last check: " + f.State + "."
	if f.LimitResets.After(f.Now) {
		now += " A usage limit was reported; it resets at " + clock(f.LimitResets, f.Now) + ", and the loop waits until then."
	}
	return now
}

func progressChecks(f progressFacts) []string {
	line := f.Now.Local().Format(progressLineTime) + "  " + oneLine(f.State+": "+f.Did)
	if len(f.Earlier) > 0 && progressLineText(f.Earlier[0]) == progressLineText(line) {
		return f.Earlier
	}
	lines := append([]string{line}, f.Earlier...)
	if len(lines) > progressChecksKept {
		lines = lines[:progressChecksKept]
	}
	return lines
}

func progressLineText(line string) string {
	if len(line) <= len(progressLineTime) {
		return ""
	}
	return strings.TrimSpace(line[len(progressLineTime):])
}

func progressLineValid(line string) bool {
	if len(line) <= len(progressLineTime)+2 {
		return false
	}
	_, err := time.ParseInLocation(progressLineTime, line[:len(progressLineTime)], time.Local)
	return err == nil
}

func progressEarlier(text string) []string {
	_, rest, found := strings.Cut(text, "\n"+progressChecksHead)
	if !found {
		return nil
	}
	var out []string
	for _, line := range strings.Split(rest, "\n") {
		if line = strings.TrimRight(line, "\r"); progressLineValid(line) {
			out = append(out, line)
		}
	}
	return out
}

func progressText(f progressFacts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Progress of %s\n\n", f.Loop)
	b.WriteString("Looptender rewrites this file when a check finds something new. It is made only from Looptender's own records: the agent's state, what a check did, changes Git shows, holds and usage limits. Nothing the agent wrote is copied here, and the goal file is never written.\n\n")
	if f.GoalFile != "" {
		fmt.Fprintf(&b, "Goal file: %s\n", f.GoalFile)
	}
	if f.Project != "" {
		fmt.Fprintf(&b, "Project: %s\n", f.Project)
	}
	fmt.Fprintf(&b, "\nNow: %s\n", progressFileNow(f))
	if f.GitChangeAt.IsZero() {
		b.WriteString("Last change seen in Git: none yet\n")
	} else {
		fmt.Fprintf(&b, "Last change seen in Git: %s\n", f.GitChangeAt.Local().Format(progressLineTime))
	}
	fmt.Fprintf(&b, "\nIf this file looks old, this says whether checks still run: looptender status -c %s\n", shellQuote(f.ConfigPath))
	fmt.Fprintf(&b, "\n%s (a line is added when a check saw or did something different from the check before; at most %d are kept)\n", progressChecksHead, progressChecksKept)
	for _, line := range progressChecks(f) {
		b.WriteString(line + "\n")
	}
	return b.String()
}

func progressGoalFile(stateDir, loop string) string {
	g, err := control.LoadGoal(stateDir)
	if err != nil || g == nil || g.OwningLoop != loop || len(g.Revisions) == 0 {
		return ""
	}
	refs := g.Revisions[len(g.Revisions)-1].Spec.ObjectiveRefs
	if len(refs) != 1 {
		return ""
	}
	return refs[0]
}

func progressFactsOf(cfg *config.Config, res supervise.Result, tickErr error, now time.Time) progressFacts {
	f := progressFacts{Loop: cfg.Loop.Name, ConfigPath: cfg.Path(), Control: res.Control, State: checkState(res), Did: checkDone(res, tickErr), Now: now}
	if ctl, err := control.Load(cfg.Loop.StateDir); err == nil {
		f.Control = ctl.Summary()
	}
	if st, err := state.Load(cfg.Loop.StateDir); err == nil {
		f.LimitResets = st.LimitResetsAt
		if !st.ProgressBaseline {
			f.GitChangeAt = st.ProgressChangedAt
		}
	}
	if repos := cfg.Loop.Progress.Repositories; len(repos) > 0 {
		f.Project = repos[0]
	}
	f.GoalFile = progressGoalFile(cfg.Loop.StateDir, cfg.Loop.Name)
	return f
}

func refreshProgressFile(cfg *config.Config, res supervise.Result, tickErr error, now time.Time) {
	if cfg.Path() == "" {
		return
	}
	path := progressFilePath(cfg.Path())
	info, err := snapshot.Lstat(path)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	old, err := snapshot.ReadRegular(path, progressFileMaxBytes)
	if err != nil {
		return
	}
	f := progressFactsOf(cfg, res, tickErr, now)
	f.Earlier = progressEarlier(string(old))
	if text := progressText(f); text != string(old) {
		_ = snapshot.WriteRegular(path, []byte(text), 0o600)
	}
}

func createProgressFile(cfgPath string, f progressFacts) (string, error) {
	path := progressFilePath(cfgPath)
	if info, err := snapshot.Lstat(path); err == nil {
		if !info.Mode().IsRegular() {
			return path, fmt.Errorf("%s exists and is not a regular file", path)
		}
		return path, nil
	}
	return path, snapshot.WriteRegular(path, []byte(progressText(f)), 0o600)
}
