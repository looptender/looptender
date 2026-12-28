package scenario

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/tools/networkcut/cut"
	"github.com/looptender/looptender/tools/networkcut/live"
)

const (
	cutRunPoll      = 30 * time.Second
	cutRunFailAfter = 6 * time.Minute
)

type cutRun struct {
	w        *World
	leg      live.Leg
	network  map[string]any
	primary  *Thread
	lanes    []*Thread
	log      []byte
	started  bool
	closed   bool
	next     time.Time
	failAt   time.Time
	turnEnds time.Time
}

func (c *cutRun) Now() time.Time              { return c.w.Now }
func (c *cutRun) Virtual() bool               { return true }
func (c *cutRun) Supervised() string          { return "" }
func (c *cutRun) Missing([]live.Leg) []string { return nil }
func (c *cutRun) Versions() string            { return "looptender: example\n" }
func (c *cutRun) Cuts() ([]byte, error)       { return c.log, nil }

func (c *cutRun) Open(leg live.Leg, dir string) live.Session {
	c.leg = leg
	return c
}

func (c *cutRun) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for end := c.w.Now.Add(d); c.w.Now.Before(end); {
		c.w.Advance(min(time.Second, end.Sub(c.w.Now)))
		if !c.failAt.IsZero() && !c.w.Now.Before(c.failAt) {
			c.failAt = time.Time{}
			c.primary.NetworkError(false)
			for _, lane := range c.lanes {
				lane.NetworkError(false)
			}
		}
		if !c.turnEnds.IsZero() && !c.w.Now.Before(c.turnEnds) {
			c.turnEnds = time.Time{}
			c.primary.FinishTurn()
		}
		if c.started && !c.closed && !c.w.Now.Before(c.next) {
			c.next = c.next.Add(live.Interval)
			c.w.Tick()
		}
	}
	return nil
}

func (c *cutRun) entry(e cut.Entry) {
	c.w.t.Helper()
	b, err := json.Marshal(e)
	if err != nil {
		c.w.t.Fatal(err)
	}
	c.log = append(append(c.log, b...), '\n')
}

func (c *cutRun) Cut(limit time.Duration) error {
	c.w.Net.Offline()
	until := c.w.Now.Add(limit)
	c.entry(cut.Entry{At: c.w.Now, Event: "cut", Until: &until})
	if c.leg.WithLanes() {
		c.failAt = c.w.Now.Add(cutRunFailAfter)
	}
	return nil
}

func (c *cutRun) Restore() error {
	if !c.w.Net.Reachable() {
		c.entry(cut.Entry{At: c.w.Now, Event: "restored", By: cut.ByStop})
	}
	c.w.Net.Online()
	return nil
}

func (c *cutRun) Start(context.Context) error {
	w := c.w
	w.Init("await_user")
	w.EditConfig(func(loop map[string]any) {
		loop["limits"] = map[string]any{"max_sends": live.MaxSends}
		if progress, ok := loop["progress"].(map[string]any); ok {
			delete(progress, "idle_spacing")
		}
		if c.leg.Judge.RetryLanes {
			loop["bb"].(map[string]any)["children"] = map[string]any{"retry_errored": true}
		}
		if c.network != nil {
			loop["network"] = c.network
		}
	})
	c.primary = w.Thread(primaryThread)
	if c.leg.WithLanes() {
		c.primary.StartTurn()
	} else {
		c.primary.OnSend = func(th *Thread, m Send) {
			reactToNetwork(th, m)
			if th.Status() == "active" {
				c.turnEnds = w.Now.Add(10 * time.Second)
			}
		}
	}
	w.Control("enable")
	c.started, c.next = true, w.Now.Add(7*time.Second)
	return nil
}

func (c *cutRun) StartLane(_ context.Context, n int) error {
	if n < 1 || n > 2 {
		return errors.New("the rehearsal has two lanes")
	}
	lane := c.primary.Child([]string{childThread, secondLane}[n-1])
	lane.StartTurn()
	c.lanes = append(c.lanes, lane)
	return nil
}

func (c *cutRun) Threads() ([]live.Thread, error) {
	if c.primary == nil {
		return nil, nil
	}
	threads := []live.Thread{{State: c.primary.Status()}}
	for _, lane := range c.lanes {
		threads = append(threads, live.Thread{State: lane.Status()})
	}
	return threads, nil
}

func (c *cutRun) Status() ([]byte, error) {
	return []byte(c.w.Must("status", "-c", c.w.Config, "--json", "--now", c.w.stamp()).Stdout), nil
}

func (c *cutRun) Runs() ([]byte, error) {
	raw, err := os.ReadFile(filepath.Join(filepath.Dir(c.w.Config), "state", "runs.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (c *cutRun) Reply(context.Context, time.Duration) error {
	queueReply(c.w)
	return nil
}

func (c *cutRun) Control(verb string) error {
	c.w.Control(verb)
	return nil
}

func (c *cutRun) Close() []string {
	c.closed = true
	return nil
}

func runCutLeg(t *testing.T, leg live.Leg, network map[string]any) (*cutRun, live.Outcome, string, string) {
	t.Helper()
	c := &cutRun{w: NewWorld(t, scenarioStart), network: network}
	var out bytes.Buffer
	dir := filepath.Join(t.TempDir(), "run")
	r := &live.Runner{Bench: c, Out: &out, Dir: dir, Poll: cutRunPoll}
	outcomes, err := r.Run(context.Background(), []live.Leg{leg})
	if err != nil || len(outcomes) != 1 {
		t.Fatalf("run: %v %+v\n%s", err, outcomes, &out)
	}
	if !c.w.Net.Reachable() || !c.closed {
		t.Errorf("the network is back: %t, the loop is closed: %t", c.w.Net.Reachable(), c.closed)
	}
	return c, outcomes[0], out.String(), dir
}

func TestScenarioNetworkCutRunJudgesEveryLeg(t *testing.T) {
	t.Parallel()
	for _, leg := range live.All {
		t.Run(leg.Name, func(t *testing.T) {
			t.Parallel()
			c, o, out, dir := runCutLeg(t, leg, nil)
			if o.Result != live.Pass || o.Passed != o.Findings || o.Findings == 0 {
				t.Fatalf("%+v\n%s", o, out)
			}
			if leg.WithLanes() && time.Duration(o.CutSeconds)*time.Second < cutRunFailAfter+live.Interval {
				t.Errorf("the cut ended after %ds, before a check had waited for the network", o.CutSeconds)
			}
			report, err := os.ReadFile(filepath.Join(dir, leg.Name, "report.json"))
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{rehearsalReply, scenarioTask, primaryThread, childThread, secondLane, "example-loop", c.w.Root} {
				if strings.Contains(string(report), private) {
					t.Errorf("the report contains %q", private)
				}
			}
			if leg.WithLanes() {
				return
			}
			var carried int
			for _, s := range c.w.Journal {
				for _, m := range s.Sent {
					carried += strings.Count(m.Message, "| "+rehearsalReply)
				}
			}
			if carried != 1 {
				t.Errorf("the reply arrived %d times", carried)
			}
		})
	}
}

func TestScenarioNetworkCutRunStopsALoopThatSendsIntoTheOutage(t *testing.T) {
	t.Parallel()
	_, o, out, dir := runCutLeg(t, live.All[0], map[string]any{"check": "off"})
	if o.Result != live.Stopped || !strings.Contains(o.Note, "during the cut") || !strings.Contains(o.Saw, "1 acted") {
		t.Fatalf("a loop that sends into the outage was not stopped: %+v\n%s", o, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "idle", "report.json")); err == nil {
		t.Error("the stopped leg was judged")
	}
}

func TestScenarioNetworkCutRunReadsTheRealDoctor(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		network map[string]any
		offline bool
		ready   bool
	}{
		"reached":      {ready: true},
		"not reached":  {offline: true},
		"check is off": {network: map[string]any{"check": "off"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := NewWorld(t, scenarioStart)
			w.Init("await_user")
			if c.network != nil {
				w.EditConfig(func(loop map[string]any) { loop["network"] = c.network })
			}
			if c.offline {
				w.Net.Offline()
			}
			r := w.Run("doctor", "-c", w.Config, "--json")
			if !strings.Contains(r.Stdout, `"network.check"`) {
				t.Fatalf("doctor has no network.check:\n%s%s", r.Stdout, r.Stderr)
			}
			if got := live.NetworkCheckOK([]byte(r.Stdout)); got != c.ready {
				t.Errorf("networkcut run reads this doctor report as ready: %t, want %t. It matches the start of doctor's network.check message, so a reworded message in cmd/looptender/doctor.go needs the same change in tools/networkcut/live/host.go:\n%s", got, c.ready, r.Stdout)
			}
		})
	}
}
