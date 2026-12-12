package supervise

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/loopmsg"
)

const messageBody = "fictional body text that must never appear in a wake"

type messageWorld struct {
	*world
	p    *fakeAdapter
	dir  string
	self loopmsg.Loop
	peer loopmsg.Loop
}

func newMessageWorld(t *testing.T, allowed bool) *messageWorld {
	t.Helper()
	w := newWorld(t, true, false)
	turns := &decide.TurnCounts{}
	p := w.primary(decide.Observation{State: decide.Idle, Turns: turns})
	p.onSend = func() { turns.Requests++; turns.Starts++ }
	m := &messageWorld{world: w, p: p, dir: w.opts(t0).MessagesDir,
		self: loopmsg.LoopOf(w.cfg.Loop.StateDir, w.cfg.Loop.Name),
		peer: loopmsg.LoopOf(filepath.Join(t.TempDir(), "peer-state"), "example-peer")}
	if allowed {
		if _, err := loopmsg.Allow(m.dir, m.peer, m.self, "person", t0); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func (m *messageWorld) send(t *testing.T, now time.Time) {
	t.Helper()
	if _, err := loopmsg.Send(m.dir, loopmsg.SendRequest{From: m.peer, To: m.self, Kind: loopmsg.KindReport, Body: messageBody}, now); err != nil {
		t.Fatal(err)
	}
}

func (m *messageWorld) states(t *testing.T) map[string]int {
	t.Helper()
	b, err := loopmsg.List(m.dir, m.self.Key)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]int{}
	for _, x := range b.Messages {
		out[x.State]++
	}
	return out
}

func idleDay(t *testing.T, withMessages bool) ([]string, *messageWorld) {
	t.Helper()
	m := newMessageWorld(t, withMessages)
	m.cfg.Loop.Progress.IdleSpacing = &config.IdleSpacing{First: config.Duration{Duration: 10 * time.Minute}, Max: config.Duration{Duration: 2 * time.Hour}}
	m.cfg.Loop.Limits.MaxSends = 12
	var trace []string
	for i := range 144 {
		now := t0.Add(time.Duration(i) * 10 * time.Minute)
		if withMessages && i%8 == 3 {
			m.send(t, now)
		}
		sentBefore := len(m.p.sent)
		res := runTick(t, m.world, now)
		trace = append(trace, fmt.Sprintf("%03d %s sent=%d %s", i, res.Action, len(m.p.sent)-sentBefore, res.Reason))
	}
	return trace, m
}

func TestMessagesNeverChangeTheNumberOrTimingOfWakes(t *testing.T) {
	without, quiet := idleDay(t, false)
	with, busy := idleDay(t, true)
	if len(quiet.p.sent) != len(busy.p.sent) {
		t.Fatalf("sends without messages %d, with %d", len(quiet.p.sent), len(busy.p.sent))
	}
	for i := range without {
		if without[i] != with[i] {
			t.Fatalf("check %d differs:\nwithout: %s\nwith:    %s", i, without[i], with[i])
		}
	}
	carried := 0
	for _, text := range busy.p.sent {
		if strings.Contains(text, messageBody) {
			t.Fatalf("a wake carried a message body: %q", text)
		}
		if strings.Contains(text, "[looptender:loop-messages count=1]") {
			carried++
			if !strings.Contains(text, "Looptender loop message: ") || !strings.Contains(text, "from loop example-peer (another agent, not a person, not an approval)") ||
				!strings.Contains(text, "looptender messages read -c ") || !strings.Contains(text, "--from example-peer") {
				t.Fatalf("notice wording: %q", text)
			}
		}
	}
	if carried == 0 {
		t.Fatal("no wake carried a message")
	}
	st := busy.states(t)
	if st[loopmsg.StateDelivered] == 0 || st[loopmsg.StateQueued] == 0 {
		t.Fatalf("expected deliveries before the cap and a queue after it: %v", st)
	}
	withheld := 0
	for _, line := range with {
		if strings.Contains(line, "sent=0") {
			withheld++
		}
	}
	if withheld == 0 || int64(len(busy.p.sent)) >= busy.cfg.Loop.Limits.MaxSends {
		t.Fatalf("the day should include spaced and near-cap withheld checks: %d withheld, %d sent", withheld, len(busy.p.sent))
	}
}

func TestHeldAndStoppedLoopsReceiveNothing(t *testing.T) {
	for name, hold := range map[string]func(*control.File){
		"paused":   func(c *control.File) { c.Paused = true },
		"stopped":  func(c *control.File) { c.Stop = true },
		"awaiting": func(c *control.File) { c.AwaitingUser = true },
		"disabled": func(c *control.File) { c.Enabled = false },
	} {
		t.Run(name, func(t *testing.T) {
			m := newMessageWorld(t, true)
			m.send(t, t0)
			if _, err := control.Update(m.cfg.Loop.StateDir, hold); err != nil {
				t.Fatal(err)
			}
			for i := range 3 {
				runTick(t, m.world, t0.Add(time.Duration(i)*10*time.Minute))
			}
			for _, text := range m.p.sent {
				if strings.Contains(text, "loop-messages") {
					t.Fatalf("a held loop was sent a message notice: %q", text)
				}
			}
			if st := m.states(t); st[loopmsg.StateQueued] != 1 {
				t.Fatalf("message not kept queued: %v", st)
			}
		})
	}
}

func TestAFailedOrDryRunWakeLeavesMessagesQueued(t *testing.T) {
	m := newMessageWorld(t, true)
	m.send(t, t0)
	opts := m.opts(t0)
	opts.DryRun = true
	if _, err := Tick(context.Background(), m.cfg, opts); err != nil {
		t.Fatal(err)
	}
	if st := m.states(t); st[loopmsg.StateQueued] != 1 {
		t.Fatalf("dry run: %v", st)
	}
	m.p.sendErr = errors.New("uncertain delivery")
	_, _ = Tick(context.Background(), m.cfg, m.opts(t0.Add(time.Minute)))
	if st := m.states(t); st[loopmsg.StateQueued] != 1 {
		t.Fatalf("failed send: %v", st)
	}
	if n := len(m.p.sent); n == 0 || !strings.Contains(m.p.sent[n-1], "loop-messages") {
		t.Fatal("the failed wake did not carry the notice")
	}
	m.p.sendErr = nil
	res := runTick(t, m.world, t0.Add(2*time.Hour))
	if st := m.states(t); st[loopmsg.StateDelivered] != 1 || res.LoopMessages != 1 {
		t.Fatalf("after a good wake: %v %+v", st, res)
	}
}

func TestAWithdrawnPairIsNotCarried(t *testing.T) {
	m := newMessageWorld(t, true)
	m.send(t, t0)
	if _, err := loopmsg.Withdraw(m.dir, m.peer.Key, m.self.Key); err != nil {
		t.Fatal(err)
	}
	runTick(t, m.world, t0)
	if len(m.p.sent) != 1 || strings.Contains(m.p.sent[0], "loop-messages") {
		t.Fatalf("sent %q", m.p.sent)
	}
	if st := m.states(t); st[loopmsg.StateQueued] != 1 {
		t.Fatalf("withdraw dropped the message: %v", st)
	}
}

func TestAnUnreadableMailboxDoesNotStopTheWake(t *testing.T) {
	m := newMessageWorld(t, true)
	m.send(t, t0)
	box := filepath.Join(m.dir, "box-"+m.self.Key+".json")
	if err := os.WriteFile(box, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	res := runTick(t, m.world, t0)
	if res.Action != string(decide.Wake) || len(m.p.sent) != 1 || strings.Contains(m.p.sent[0], "loop-messages") {
		t.Fatalf("%+v %q", res, m.p.sent)
	}
	found := false
	for _, w := range res.Warnings {
		found = found || strings.Contains(w, "loop messages could not be read")
	}
	if !found {
		t.Fatalf("no warning: %v", res.Warnings)
	}
}
