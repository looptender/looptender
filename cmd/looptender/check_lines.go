package main

import (
	"fmt"
	"io"
	"os"
	"strings"
	"time"
	"unicode"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

var outputIsTerminal = func(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

type checkLines struct{ io.Writer }

const checkLinesIntro = "One line follows for each check. Add --json to print each check as JSON instead."

func plainChecks(e env) env {
	if outputIsTerminal(e.stdout) {
		e.stdout = &checkLines{e.stdout}
	}
	return e
}

func (c *checkLines) print(cfg *config.Config, res supervise.Result, tickErr error, now time.Time) {
	ctl := res.Control
	if f, err := control.Load(cfg.Loop.StateDir); err == nil {
		ctl = f.Summary()
	}
	var st state.File
	if saved, err := state.Load(cfg.Loop.StateDir); err == nil {
		st = saved
	}
	line := fmt.Sprintf("%s  %s: %s. %s", now.Local().Format(time.TimeOnly), checkState(res), checkDone(res, tickErr), checkNext(ctl, cfg.Loop.Adapter == config.SessionpipeAdapter, st, planWait(cfg, now).deadline, now))
	if len(res.Warnings) > 0 {
		line += " Warning: " + strings.Join(res.Warnings, "; ")
	}
	fmt.Fprintln(c.Writer, oneLine(line))
}

func oneLine(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return unicode.IsControl(r) }), " ")
}

func checkState(res supervise.Result) string {
	if res.State == "" {
		return "not observed"
	}
	return res.State
}

func checkDone(res supervise.Result, tickErr error) string {
	reason := strings.TrimSuffix(res.Reason, ".")
	did, ok := map[string]string{
		string(decide.Wake):       "woke the agent",
		string(decide.Nudge):      "nudged the agent",
		string(decide.Reprompt):   "prompted the agent again after an error",
		string(decide.AwaitUser):  "held the loop for a person",
		string(decide.Stop):       "asked the agent to stop",
		string(decide.Handoff):    "moved the loop to another route",
		string(decide.SwitchBack): "moved the loop back to a more preferred route",
	}[res.Action]
	switch {
	case tickErr != nil && ok:
		return "the check did not finish; it had tried this: " + did + " (" + reason + ")"
	case tickErr != nil:
		return "the check did not finish (" + reason + ")"
	case !ok:
		return "nothing sent (" + reason + ")"
	}
	return did + " (" + reason + ")"
}

func checkNext(ctl string, observed bool, st state.File, nextCheck, now time.Time) string {
	switch ctl {
	case "completed":
		return "The loop is complete, so no more wakes come. Press Ctrl-C to end this command."
	case "superseded":
		return "Another loop has taken over, so no more wakes come. Press Ctrl-C to end this command."
	case "disabled":
		return "No wake comes until the loop is enabled."
	case "paused", "awaiting user", "stop requested":
		return "No wake comes until the loop is resumed."
	}
	if observed {
		return "The next check comes by " + clock(nextCheck, now) + "; this session is only observed, never woken."
	}
	if s := st.IdleSpacing; s != nil && s.Wait != "" && s.WaitUntil.After(now) {
		return "The next idle wake can come from " + clock(s.WaitUntil, now) + ", or sooner if something looptender watches changes."
	}
	next := "The next wake can come at the next check, by " + clock(nextCheck, now) + "."
	if st.LimitResetsAt.After(now) {
		next += " The usage limit resets at " + clock(st.LimitResetsAt, now) + "."
	}
	return next
}

func clock(t, now time.Time) string {
	t, now = t.Local(), now.Local()
	if t.Format(time.DateOnly) != now.Format(time.DateOnly) {
		return t.Format("2 Jan 15:04")
	}
	return t.Format("15:04")
}
