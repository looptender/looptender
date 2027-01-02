package main

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

type scheduleStatus struct {
	Overdue     bool           `json:"overdue"`
	Judging     bool           `json:"judging"`
	NotJudged   string         `json:"notJudged,omitempty"`
	Basis       string         `json:"basis,omitempty"`
	GapsSeen    int            `json:"gapsSeen"`
	LastCheckAt *time.Time     `json:"lastCheckAt,omitempty"`
	For         string         `json:"for,omitempty"`
	Usual       string         `json:"usual,omitempty"`
	Threshold   string         `json:"threshold,omitempty"`
	Slept       bool           `json:"slept,omitempty"`
	Blocked     bool           `json:"blocked,omitempty"`
	NotRecorded bool           `json:"notRecorded,omitempty"`
	StartedBy   *state.Routine `json:"startedBy,omitempty"`
	Message     string         `json:"message,omitempty"`
	Since       *time.Time     `json:"since,omitempty"`
	CheckedBy   string         `json:"checkedBy,omitempty"`
	Cadence     string         `json:"cadence,omitempty"`
	sch         state.Schedule
}

func describeSchedule(l *config.Loop, st state.File, ctl control.File, d *daemonStatus, now time.Time) scheduleStatus {
	var info supervise.DaemonInfo
	if d != nil && d.State == "responsive" && d.StartedAt != nil {
		info.StartedAt = *d.StartedAt
		if d.LastPassAt != nil {
			info.LastPassAt = *d.LastPassAt
		}
		if d.LastPassStartedAt != nil {
			info.LastPassStartedAt = *d.LastPassStartedAt
		}
		if d.NextCheckAt != nil {
			info.NextCheckAt = *d.NextCheckAt
		}
	}
	s := state.ScheduleOf(st, supervise.ScheduleInput(l, ctl, info), now)
	out := scheduleStatus{Overdue: s.Overdue, Judging: s.NotJudged == "", NotJudged: s.NotJudged, Basis: s.Basis, GapsSeen: s.GapsSeen,
		Slept: s.Slept, Blocked: s.Blocked, NotRecorded: s.NotRecorded, StartedBy: s.StartedBy, sch: s}
	if !s.LastCheckAt.IsZero() {
		at := s.LastCheckAt
		out.LastCheckAt = &at
	}
	if s.Basis == "never_checked" {
		since := s.From
		out.Since = &since
	}
	if s.Recent > 0 && (d == nil || d.State != "responsive") && !s.LastCheckAt.IsZero() && !s.LastCheckAt.After(now.Add(time.Minute)) &&
		now.Sub(s.LastCheckAt) <= max(state.MinOverdue, state.OverdueFactor*s.Recent) {
		if byAutomation(s.StartedBy) || !daemonRunsLoop(l.StateDir, s.LastCheckAt) {
			out.CheckedBy, out.Cadence = "ticks", state.ShortDuration(s.Recent)
		}
	}
	if out.Judging {
		out.For, out.Threshold = state.ShortDuration(s.For), state.ShortDuration(s.Threshold)
		if s.Usual > 0 {
			out.Usual = state.ShortDuration(s.Usual)
		}
	}
	if s.Overdue {
		out.Message = overdueSentence(s)
	}
	return out
}

func byAutomation(r *state.Routine) bool {
	return r != nil && r.Source == state.RoutineBBAutomation && r.Routine != ""
}

var scheduleServiceHost = localServiceHost

func serviceInstalledFor(stateDir string) bool {
	p, exists, err := readServicePlan(scheduleServiceHost(), stateDir)
	return err == nil && exists && p.Label != ""
}

func daemonRunsLoop(stateDir string, lastCheck time.Time) bool {
	return stateDir != "" && (serviceInstalledFor(stateDir) || daemonRanAt(stateDir, lastCheck))
}

func daemonRanAt(stateDir string, at time.Time) bool {
	data, err := awayTail(filepath.Join(stateDir, state.LogName))
	if err != nil {
		return false
	}
	running := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 64<<10), awayTailBytes)
	for sc.Scan() {
		var ev state.Event
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Event != "daemon" || ev.At.After(at) {
			continue
		}
		switch ev.Reason {
		case "started":
			running = true
		case "stopped":
			running = false
		}
	}
	return running
}

func overdueSentence(s state.Schedule) string {
	if s.Basis == "never_checked" {
		since := fmt.Sprintf("since it was enabled, resumed or moved at %s (%s ago)", s.From.UTC().Format(time.RFC3339), state.ShortDuration(s.For))
		if s.NotRecorded {
			return "it is on, and its daemon is running passes but no check has been recorded " + since
		}
		return "it is on and not held, but nothing has checked it " + since + ", and no supervisor is running it: start supervision (`looptender start -c CONFIG`, or a service), or it will send nothing. If an external scheduler runs its ticks less often than that, its first tick clears this"
	}
	measure := fmt.Sprintf("checks normally run every %s", state.ShortDuration(s.Usual))
	if s.Basis == "fallback" {
		measure = fmt.Sprintf("its usual interval is not known yet, so it is called stopped after %s", state.ShortDuration(s.Threshold))
	}
	if s.Blocked {
		return fmt.Sprintf("no check has finished for %s (%s): checks are being started, but each finds an earlier check still running, which may be hung", state.ShortDuration(s.For), measure)
	}
	if s.NotRecorded {
		return fmt.Sprintf("no check has been recorded for %s (%s): checks are running but not being recorded", state.ShortDuration(s.For), measure)
	}
	text := fmt.Sprintf("no check has run for %s (%s): the computer may have slept, or ", state.ShortDuration(s.For), measure)
	if r := s.StartedBy; r != nil && r.Source == state.RoutineBBAutomation && r.Routine != "" {
		return text + "the BB automation that runs this loop (" + r.Routine + ") may have disabled itself; check it in BB's Automations"
	}
	return text + "the scheduler that runs `looptender tick` for this loop may have stopped"
}

func scheduleDoctorLine(s scheduleStatus) (level, text, fix string, ok bool) {
	sch := s.sch
	switch {
	case s.Overdue && sch.Basis == "never_checked":
		return "error", "Unsupervised: " + s.Message + ".", "Start supervision for this loop: `looptender start --background -c CONFIG`, or `looptender service install`. A loop that is moved or transferred starts with no check record, so its supervisor has to be started again.", true
	case s.Overdue && sch.NotRecorded:
		return "warning", "Checks are not being recorded: " + s.Message + ".", "The daemon is running passes that end without recording a check. Its error output (the terminal running looptender start, or the service's log) says why: an unwritable state directory, a held lock or a failed source check.", true
	case s.Overdue && sch.Blocked:
		return "warning", "Checks are not finishing: " + s.Message + ".", "Look for a looptender tick that has been running for a long time and end it; the next check then runs.", true
	case s.Overdue:
		return "warning", "No check may be running: " + s.Message + ".", "If the computer was not asleep, start the scheduler again. A BB automation that failed repeatedly may have disabled itself (doctor --bb-automation <id> --bb-project <id> inspects one); `looptender service install` runs checks from a service the operating system restarts.", true
	case s.NotJudged == "held":
		return "ok", "Not judged while the loop is held (paused, waiting for a person or complete): its scheduler may have been stopped on purpose.", "", true
	case !s.Judging:
		return "", "", "", false
	case sch.Basis == "never_checked":
		return "ok", "No check is recorded since the loop was enabled, resumed or moved " + s.For + " ago; it is called unsupervised after " + s.Threshold + ".", "", true
	case sch.Slept:
		return "ok", "The last check was " + s.For + " ago, but the daemon that runs this loop has been running since before it: the computer probably slept.", "", true
	case s.Basis == "fallback":
		return "ok", fmt.Sprintf("Not judged against its usual interval yet: %d of %d gaps between checks seen. Until then it is called stopped only after %s without a check; the last one was %s ago.", s.GapsSeen, state.CadenceMinGaps, s.Threshold, s.For), "", true
	default:
		return "ok", "Checks are running: the last one was " + s.For + " ago, and they normally run every " + s.Usual + ".", "", true
	}
}

func tickCadenceSentence(s scheduleStatus, now time.Time) string {
	if s.CheckedBy != "ticks" || s.LastCheckAt == nil {
		return ""
	}
	by := "an external scheduler or ticks run by hand"
	if byAutomation(s.StartedBy) {
		by = "a BB automation (" + s.StartedBy.Routine + ")"
	}
	return fmt.Sprintf("not scheduled by a daemon: checks are run by %s; recent checks ran about every %s, the last %s ago (past checks, not a forecast)", by, s.Cadence, state.ShortDuration(now.Sub(*s.LastCheckAt)))
}

func noteTickCadence(d *daemonStatus, rt *runtimeStatus, s scheduleStatus, now time.Time) {
	if d == nil || d.State == "responsive" {
		return
	}
	t := tickCadenceSentence(s, now)
	if t == "" {
		return
	}
	d.NextCheck, d.CheckedBy, d.Cadence = t, "ticks", s.Cadence
	if rt != nil {
		rt.NextCheck = t
	}
}
