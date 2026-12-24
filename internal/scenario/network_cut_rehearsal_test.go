package scenario

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/tools/networkcut/cut"
	"github.com/looptender/looptender/tools/networkcut/evidence"
)

const (
	rehearsalReply = "Use the fictional staging example."
	secondLane     = "thr_example_child_two"
)

type cutRehearsal struct {
	w         *World
	leg       evidence.Leg
	log       []byte
	snapshots []evidence.Snapshot
}

func (c *cutRehearsal) entry(e cut.Entry) {
	c.w.t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		c.w.t.Fatal(err)
	}
	c.log = append(append(c.log, b...), '\n')
}

func (c *cutRehearsal) snapshot(step string) {
	c.w.t.Helper()
	r := c.w.Must("status", "-c", c.w.Config, "--json", "--now", c.w.stamp())
	s, err := evidence.ReadStatus(step, []byte(r.Stdout), c.w.Now)
	if err != nil {
		c.w.t.Fatal(err)
	}
	c.snapshots = append(c.snapshots, s)
}

func (c *cutRehearsal) judge() evidence.Report {
	c.w.t.Helper()
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(c.w.Config), "state", "runs.jsonl"))
	if err != nil {
		c.w.t.Fatal(err)
	}
	checks, err := evidence.ReadChecks(raw)
	if err != nil {
		c.w.t.Fatal(err)
	}
	cuts, err := evidence.ReadCuts(c.log)
	if err != nil {
		c.w.t.Fatal(err)
	}
	report, err := evidence.Judge(c.leg, cuts, checks, c.snapshots)
	if err != nil {
		c.w.t.Fatal(err)
	}
	return report
}

func queueReply(w *World) {
	w.t.Helper()
	if _, err := reply.Update(filepath.Join(filepath.Dir(w.Config), "state"), func(f *reply.File) (bool, error) {
		r, err := reply.New(rehearsalReply, reply.SurfaceTerminal, reply.Binding{Target: "primary"}, w.Now)
		if err == nil {
			f.Replies = append(f.Replies, r)
		}
		return err == nil, err
	}); err != nil {
		w.t.Fatal(err)
	}
}

func rehearseCut(t *testing.T, leg evidence.Leg, network map[string]any) (*World, evidence.Report) {
	w := NewWorld(t, scenarioStart)
	w.Init("await_user")
	w.EditConfig(func(loop map[string]any) {
		loop["limits"] = map[string]any{"max_sends": 20}
		if progress, ok := loop["progress"].(map[string]any); ok {
			delete(progress, "idle_spacing")
		}
		if leg.RetryLanes {
			loop["bb"].(map[string]any)["children"] = map[string]any{"retry_errored": true}
		}
		if network != nil {
			loop["network"] = network
		}
	})
	primary := w.Thread(primaryThread)
	var lanes []*Thread
	for _, id := range []string{childThread, secondLane}[:leg.Lanes] {
		lanes = append(lanes, primary.Child(id))
	}
	w.Control("enable")
	w.Advance(time.Minute)
	w.Tick()
	for _, lane := range lanes {
		lane.StartTurn()
	}
	w.Advance(4 * time.Minute)
	if leg.Name == evidence.Idle {
		primary.FinishTurn()
	} else {
		w.Tick()
	}

	c := &cutRehearsal{w: w, leg: leg}
	c.snapshot(evidence.Before)
	w.Net.Offline()
	until := w.Now.Add(25 * time.Minute)
	c.entry(cut.Entry{At: w.Now, Event: "cut", Until: &until})
	w.Advance(time.Minute)
	if leg.Name == evidence.Idle {
		queueReply(w)
	} else {
		primary.NetworkError(false)
		for _, lane := range lanes {
			lane.NetworkError(false)
		}
	}
	for i := range 4 {
		w.Advance(5 * time.Minute)
		w.Tick()
		if i == 1 && (leg.Name == evidence.Pause || leg.Name == evidence.Stop) {
			w.Control(leg.Name)
		}
	}
	c.snapshot(evidence.During)

	w.At(until)
	w.Net.Online()
	c.entry(cut.Entry{At: w.Now, Event: "restored", By: cut.ByTimeLimit})
	w.Advance(time.Minute)
	w.Tick()
	for range 2 {
		w.Advance(5 * time.Minute)
		w.Tick()
	}
	c.snapshot(evidence.After)
	return w, c.judge()
}

func TestScenarioNetworkCutRehearsal(t *testing.T) {
	t.Parallel()
	for name, leg := range map[string]evidence.Leg{
		"idle with a reply":        {Name: evidence.Idle},
		"failed turn":              {Name: evidence.FailedTurn},
		"failed lanes, retried":    {Name: evidence.FailedTurn, Lanes: 2, RetryLanes: true},
		"failed lanes, one notice": {Name: evidence.FailedTurn, Lanes: 2},
		"paused during the cut":    {Name: evidence.Pause, Lanes: 2, RetryLanes: true},
		"stopped during the cut":   {Name: evidence.Stop, Lanes: 2, RetryLanes: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, report := rehearseCut(t, leg, nil)
			if !report.Pass {
				t.Fatalf("the evidence does not pass:\n%s", report.Text())
			}
			saved, err := json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{rehearsalReply, scenarioTask, primaryThread, childThread, secondLane, "example-loop", w.Root} {
				if strings.Contains(string(saved), private) {
					t.Fatalf("the report contains %q", private)
				}
			}
			if leg.Name != evidence.Idle {
				return
			}
			var carried int
			for _, s := range w.Journal {
				for _, m := range s.Sent {
					carried += strings.Count(m.Message, "| "+rehearsalReply)
				}
			}
			if carried != 1 {
				t.Fatalf("the reply arrived %d times", carried)
			}
		})
	}
}

func TestScenarioNetworkCutRehearsalFailsWithoutTheCheck(t *testing.T) {
	t.Parallel()
	for _, leg := range []evidence.Leg{{Name: evidence.Idle}, {Name: evidence.FailedTurn, Lanes: 2, RetryLanes: true}} {
		t.Run(leg.Name, func(t *testing.T) {
			t.Parallel()
			_, report := rehearseCut(t, leg, map[string]any{"check": "off"})
			failed := map[string]bool{}
			for _, f := range report.Findings {
				failed[f.Expect] = !f.Pass
			}
			if report.Pass || !failed["no check acted during the cut"] || !failed["no send was counted during the cut"] {
				t.Fatalf("a loop that sends into the outage passed:\n%s", report.Text())
			}
		})
	}
}
