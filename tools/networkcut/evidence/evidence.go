package evidence

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const (
	Before = "before"
	During = "during"
	After  = "after"

	Idle       = "idle"
	FailedTurn = "failed-turn"
	Pause      = "pause"
	Stop       = "stop"

	CauseNetworkDown = "network_down"
	CauseOther       = "other"

	RecoverWithin = 3 * time.Minute
)

var (
	Steps = []string{Before, During, After}
	Legs  = []string{Idle, FailedTurn, Pause, Stop}

	actions  = []string{"none", "wake", "reprompt", "nudge", "handoff", "switch_back", "await_user", "stop"}
	outcomes = []string{"succeeded", "failed", "unknown", "skipped"}
	states   = []string{"idle", "active", "error", "unknown", "stopping", "pending"}
	controls = []string{"enabled", "disabled", "paused", "stop requested", "awaiting user", "completed"}
)

type Snapshot struct {
	Step           string    `json:"step"`
	At             time.Time `json:"at"`
	Control        string    `json:"control"`
	SendsRecorded  int64     `json:"sendsRecorded"`
	Reprompts      int       `json:"reprompts"`
	NetworkDown    bool      `json:"networkDown"`
	RepliesWaiting int       `json:"repliesWaiting"`
	RepliesSent    int       `json:"repliesSent"`
}

type Check struct {
	At       time.Time `json:"at"`
	Action   string    `json:"action"`
	Cause    string    `json:"cause"`
	State    string    `json:"state"`
	Outcome  string    `json:"outcome"`
	Restored bool      `json:"restored,omitempty"`
}

type Cut struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
	By   string    `json:"by"`
}

type Leg struct {
	Name       string `json:"name"`
	Lanes      int    `json:"lanes"`
	RetryLanes bool   `json:"retryLanes"`
}

type Finding struct {
	Expect string `json:"expect"`
	Pass   bool   `json:"pass"`
	Saw    string `json:"saw"`
}

type Report struct {
	Leg       Leg        `json:"leg"`
	Cut       Cut        `json:"cut"`
	Snapshots []Snapshot `json:"snapshots"`
	Checks    []Check    `json:"checks"`
	Findings  []Finding  `json:"findings"`
	Pass      bool       `json:"pass"`
}

func known(value string, list []string) string {
	if slices.Contains(list, value) {
		return value
	}
	return CauseOther
}

func ReadStatus(step string, raw []byte, at time.Time) (Snapshot, error) {
	if !slices.Contains(Steps, step) {
		return Snapshot{}, fmt.Errorf("the step must be one of %s", strings.Join(Steps, ", "))
	}
	var s struct {
		ControlState string `json:"controlState"`
		Replies      struct {
			Pending   int `json:"pending"`
			SentToday int `json:"sentToday"`
		} `json:"replies"`
		State *struct {
			SendsRecorded    int64     `json:"sendsRecorded"`
			Reprompts        int       `json:"reprompts"`
			NetworkDownSince time.Time `json:"networkDownSince"`
		} `json:"state"`
	}
	if err := json.Unmarshal(raw, &s); err != nil {
		return Snapshot{}, errors.New("the status output is not the expected JSON")
	}
	if s.ControlState == "" || s.State == nil {
		return Snapshot{}, errors.New("the status output has no control state or no loop state")
	}
	return Snapshot{Step: step, At: at.UTC(), Control: known(s.ControlState, controls), SendsRecorded: s.State.SendsRecorded, Reprompts: s.State.Reprompts,
		NetworkDown: !s.State.NetworkDownSince.IsZero(), RepliesWaiting: s.Replies.Pending, RepliesSent: s.Replies.SentToday}, nil
}

func lines(raw []byte, each func([]byte) error) error {
	in := bufio.NewScanner(bytes.NewReader(raw))
	in.Buffer(nil, 4<<20)
	for n := 1; in.Scan(); n++ {
		if len(bytes.TrimSpace(in.Bytes())) == 0 {
			continue
		}
		if err := each(in.Bytes()); err != nil {
			return fmt.Errorf("line %d is not a readable record", n)
		}
	}
	return in.Err()
}

func ReadChecks(raw []byte) ([]Check, error) {
	var checks []Check
	err := lines(raw, func(line []byte) error {
		var e struct {
			At      time.Time `json:"at"`
			Event   string    `json:"event"`
			Action  string    `json:"action"`
			Reason  string    `json:"reason"`
			State   string    `json:"state"`
			Outcome string    `json:"outcome"`
			Extra   struct {
				Warnings []string `json:"warnings"`
			} `json:"extra"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		if e.Event != "tick" {
			return nil
		}
		c := Check{At: e.At, Action: known(e.Action, actions), Cause: CauseOther, State: known(e.State, states), Outcome: known(e.Outcome, outcomes)}
		if e.Reason == decide.NetworkDownReason {
			c.Cause = CauseNetworkDown
		}
		for _, w := range e.Extra.Warnings {
			c.Restored = c.Restored || strings.HasPrefix(w, "network back: ")
		}
		checks = append(checks, c)
		return nil
	})
	return checks, err
}

func ReadCuts(raw []byte) ([]Cut, error) {
	var cuts []Cut
	err := lines(raw, func(line []byte) error {
		var e struct {
			At    time.Time `json:"at"`
			Event string    `json:"event"`
			By    string    `json:"by"`
		}
		if err := json.Unmarshal(line, &e); err != nil {
			return err
		}
		switch e.Event {
		case "cut":
			cuts = append(cuts, Cut{From: e.At})
		case "restored":
			if n := len(cuts); n > 0 && cuts[n-1].To.IsZero() {
				cuts[n-1].To, cuts[n-1].By = e.At, known(e.By, []string{"time_limit", "stop", "failed_start"})
			}
		}
		return nil
	})
	return cuts, err
}

func ReadSnapshots(raw []byte) ([]Snapshot, error) {
	var all []Snapshot
	err := lines(raw, func(line []byte) error {
		var s Snapshot
		if err := json.Unmarshal(line, &s); err != nil {
			return err
		}
		all = append(all, s)
		return nil
	})
	return all, err
}

func Judge(leg Leg, cuts []Cut, checks []Check, snapshots []Snapshot) (Report, error) {
	r := Report{Leg: leg, Snapshots: snapshots}
	if !slices.Contains(Legs, leg.Name) {
		return r, fmt.Errorf("the leg must be one of %s", strings.Join(Legs, ", "))
	}
	if leg.Lanes < 0 || (leg.Lanes > 0 && leg.Name == Idle) {
		return r, errors.New("only a failed-turn, pause or stop leg has failed lanes")
	}
	if len(snapshots) != 3 || snapshots[0].Step != Before || snapshots[1].Step != During || snapshots[2].Step != After {
		return r, errors.New("the evidence needs exactly one before, one during and one after snapshot, in that order")
	}
	before, during, after := snapshots[0], snapshots[1], snapshots[2]
	var within []Cut
	for _, c := range cuts {
		if !c.From.Before(before.At) && !c.From.After(after.At) {
			within = append(within, c)
		}
	}
	if len(within) != 1 || within[0].To.IsZero() {
		return r, errors.New("the evidence needs exactly one finished cut between the before and after snapshots")
	}
	r.Cut = within[0]
	if during.At.Before(r.Cut.From) || during.At.After(r.Cut.To) || after.At.Before(r.Cut.To) {
		return r, errors.New("the during snapshot must fall inside the cut and the after snapshot must follow it")
	}
	var offline, online []Check
	for _, c := range checks {
		switch {
		case c.At.Before(r.Cut.From) || c.At.After(after.At):
			continue
		case c.At.Before(r.Cut.To):
			offline = append(offline, c)
		default:
			online = append(online, c)
		}
		r.Checks = append(r.Checks, c)
	}
	r.add("the restore is recorded", r.Cut.By == "stop" || r.Cut.By == "time_limit", "restored by %s after %s", r.Cut.By, r.Cut.To.Sub(r.Cut.From).Round(time.Second))
	held := leg.Name == Pause || leg.Name == Stop
	quiet := func(c Check) bool { return c.Action == "none" || (leg.Name == Stop && c.Action == "stop") }
	down := count(offline, func(c Check) bool { return c.Cause == CauseNetworkDown })
	need := 2
	if held {
		need = 1
	}
	r.add(fmt.Sprintf("at least %d checks waited for the network", need), down >= need, "%d of %d checks during the cut", down, len(offline))
	r.add("no check acted during the cut", count(offline, quiet) == len(offline), "%d of %d checks sent nothing", count(offline, quiet), len(offline))
	r.add("no send was counted during the cut", during.SendsRecorded == before.SendsRecorded && during.Reprompts == before.Reprompts,
		"sends %d to %d, re-prompts %d to %d", before.SendsRecorded, during.SendsRecorded, before.Reprompts, during.Reprompts)
	r.add("the outage is shown as such", during.NetworkDown, "network down: %t", during.NetworkDown)
	if held {
		want := map[string]string{Pause: "paused", Stop: "stop requested"}[leg.Name]
		r.add("the control was in force before the network returned", during.Control == want, "control %s", during.Control)
		r.add("at least two checks ran after the network returned", len(online) >= 2, "%d checks", len(online))
		r.add("nothing was sent after the network returned", count(online, quiet) == len(online) && after.SendsRecorded == before.SendsRecorded,
			"%d of %d checks sent nothing, sends %d to %d", count(online, quiet), len(online), before.SendsRecorded, after.SendsRecorded)
		r.add("the control still holds", after.Control == want, "control %s", after.Control)
		return r.finish(), nil
	}
	r.add("the loop was never held", before.Control == "enabled" && during.Control == "enabled" && after.Control == "enabled", "control %s, %s, %s", before.Control, during.Control, after.Control)
	action, sends := "wake", int64(1)
	if leg.Name == FailedTurn {
		action = "reprompt"
		switch {
		case leg.Lanes > 0 && leg.RetryLanes:
			sends += int64(leg.Lanes)
		case leg.Lanes > 0:
			sends++
		}
	}
	first := Check{Action: "no check"}
	if len(online) > 0 {
		first = online[0]
	}
	r.add("the first check after the return acted", first.Action == action && first.Outcome == "succeeded" && first.Restored, "%s, %s, network restored: %t", first.Action, first.Outcome, first.Restored)
	delay := first.At.Sub(r.Cut.To).Round(time.Second)
	r.add(fmt.Sprintf("it came within %s", RecoverWithin), len(online) > 0 && delay <= RecoverWithin, "after %s", map[bool]string{true: delay.String(), false: "no check"}[len(online) > 0])
	acted := len(online) - count(online, quiet)
	gained := after.SendsRecorded - before.SendsRecorded
	if leg.Name == FailedTurn {
		retries := count(online, func(c Check) bool { return c.Action == "reprompt" })
		wakes := count(online, idleWake)
		r.add("the turn was retried once", retries == 1, "%d re-prompts", retries)
		r.add("any later action was a wake of an idle thread", acted == retries+wakes, "%d wakes of an idle thread, %d other actions", wakes, acted-retries-wakes)
		r.add(fmt.Sprintf("the recovery counted %d send(s), and each later wake one", sends), gained == sends+int64(wakes),
			"sends %d to %d, %d wakes", before.SendsRecorded, after.SendsRecorded, wakes)
	} else {
		r.add("the loop acted once", acted == 1, "%d checks acted", acted)
		r.add(fmt.Sprintf("the recovery counted %d send(s)", sends), gained == sends, "sends %d to %d", before.SendsRecorded, after.SendsRecorded)
	}
	r.add("the outage is no longer shown", !after.NetworkDown, "network down: %t", after.NetworkDown)
	if leg.Name == Idle {
		r.add("the reply was kept during the cut", during.RepliesWaiting == 1 && during.RepliesSent == before.RepliesSent, "%d waiting, sent today %d to %d", during.RepliesWaiting, before.RepliesSent, during.RepliesSent)
		r.add("the reply went once", after.RepliesWaiting == 0 && after.RepliesSent == before.RepliesSent+1, "%d waiting, sent today %d to %d", after.RepliesWaiting, before.RepliesSent, after.RepliesSent)
	}
	return r.finish(), nil
}

func idleWake(c Check) bool {
	return c.Action == "wake" && c.State == "idle" && c.Outcome == "succeeded"
}

func count(checks []Check, is func(Check) bool) int {
	n := 0
	for _, c := range checks {
		if is(c) {
			n++
		}
	}
	return n
}

func (r *Report) add(expect string, pass bool, saw string, args ...any) {
	r.Findings = append(r.Findings, Finding{Expect: expect, Pass: pass, Saw: fmt.Sprintf(saw, args...)})
}

func (r Report) finish() Report {
	r.Pass = true
	for _, f := range r.Findings {
		r.Pass = r.Pass && f.Pass
	}
	return r
}

func (r Report) Text() string {
	var b strings.Builder
	for _, f := range r.Findings {
		word := "FAIL"
		if f.Pass {
			word = "pass"
		}
		fmt.Fprintf(&b, "%s  %s (%s)\n", word, f.Expect, f.Saw)
	}
	return b.String()
}
