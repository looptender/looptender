package supervise

import (
	"context"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func closedChatWorld(t *testing.T, send string) (*world, *fakeAdapter) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Daemon.Interval = config.Duration{Duration: 5 * time.Minute}
	w.cfg.Loop.Prompt = ""
	if send != "" {
		w.cfg.Loop.Prompt = "Fictional wake text."
	}
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", Send: send}}
	return w, w.primary(decide.Observation{State: decide.Idle})
}

var (
	openChat   = decide.Observation{State: decide.Idle}
	closedChat = decide.Observation{State: decide.Idle, Gone: true}
)

func TestTimeWithTheChatClosedIsLeftOutOfTheNoProgressLimit(t *testing.T) {
	const step = 5 * time.Minute
	for _, send := range []string{"", config.SessionpipeSendWakeOnly} {
		w, p := closedChatWorld(t, send)
		at := t0
		check := func(obs decide.Observation, fingerprint string) Result {
			t.Helper()
			p.obs = obs
			res := progressTick(t, w, at, fingerprint)
			at = at.Add(step)
			return res
		}
		for range 5 {
			if res := check(openChat, "same"); res.Action == string(decide.AwaitUser) {
				t.Fatalf("send %q, open: %+v", send, res)
			}
		}
		for i := range 120 {
			if res := check(closedChat, "same"); res.Action != string(decide.None) || res.Reason != decide.ChatClosedReason {
				t.Fatalf("send %q, closed check %d: %s (%q)", send, i, res.Action, res.Reason)
			}
		}
		saved, err := state.LoadProgress(w.dir)
		if err != nil || saved == nil || !saved.ChangedAt.Equal(t0) || saved.Held != 119*step {
			t.Fatalf("send %q: saved %+v (%v), want the last Git change kept and %s left out", send, saved, err, 119*step)
		}
		for i := range 6 {
			if res := check(openChat, "same"); res.Action == string(decide.AwaitUser) {
				t.Fatalf("send %q: held %d checks after the chat was opened again: %q", send, i, res.Reason)
			}
		}
		if res := check(openChat, "same"); res.Action != string(decide.AwaitUser) {
			t.Fatalf("send %q: not held once the remaining time ran out: %s (%q)", send, res.Action, res.Reason)
		}
	}
}

func TestOnlyTimeBetweenTwoClosedChecksIsLeftOut(t *testing.T) {
	const step = 5 * time.Minute
	type check struct {
		after time.Duration
		obs   decide.Observation
	}
	for _, tc := range []struct {
		name   string
		checks []check
		held   time.Duration
	}{
		{"closed at both", []check{{step, closedChat}, {step, closedChat}}, step},
		{"closed at the later check only", []check{{step, openChat}, {step, closedChat}}, 0},
		{"closed at the earlier check only", []check{{step, closedChat}, {step, openChat}}, 0},
		{"opened in between", []check{{step, closedChat}, {step, openChat}, {step, closedChat}}, 0},
		{"no check ran for hours, first gaps", []check{{step, closedChat}, {8 * time.Hour, closedChat}}, 0},
		{"no check ran for hours, interval known", []check{{step, closedChat}, {step, closedChat}, {step, closedChat}, {step, closedChat}, {8 * time.Hour, closedChat}}, 3 * step},
	} {
		w, p := closedChatWorld(t, "")
		w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: 24 * time.Hour}
		tick := func(at time.Time) {
			opts := progressOptions(w, at, "same")
			w.cfg.Loop.Limits.NoProgressTimeout = config.Duration{Duration: 24 * time.Hour}
			if _, err := Tick(t.Context(), w.cfg, opts); err != nil {
				t.Fatal(err)
			}
		}
		at := t0
		tick(at)
		for _, c := range tc.checks {
			at, p.obs = at.Add(c.after), c.obs
			tick(at)
		}
		if saved, err := state.LoadProgress(w.dir); err != nil || saved == nil || saved.Held != tc.held {
			t.Errorf("%s: saved %+v (%v), want %s left out", tc.name, saved, err, tc.held)
		}
	}
}

func TestAnUnreadableClosedChatLeavesNothingOut(t *testing.T) {
	w, p := closedChatWorld(t, "")
	p.obs = closedChat
	progressTick(t, w, t0, "same")
	p.obsErr = context.DeadlineExceeded
	if _, err := Tick(t.Context(), w.cfg, progressOptions(w, t0.Add(5*time.Minute), "same")); err == nil {
		t.Fatal("the failed read was not reported")
	}
	if saved, err := state.LoadProgress(w.dir); err != nil || saved == nil || saved.Held != 0 {
		t.Fatalf("saved %+v (%v), want nothing left out", saved, err)
	}
}

func (f *fakeAdapter) Peek(context.Context) (decide.Observation, error) {
	return f.obs, f.obsErr
}

func TestClosedChatProgressDoesNotAdvanceTheReader(t *testing.T) {
	w, p := closedChatWorld(t, "")
	p.obs = closedChat
	progressTick(t, w, t0, "same")
	before := p.observed
	progressTick(t, w, t0.Add(5*time.Minute), "same")
	if got := p.observed - before; got != 1 {
		t.Fatalf("saving observations on the second closed check: got %d, want 1", got)
	}
}

func TestClosedChatProgressHoldLeavesTheReaderUntouched(t *testing.T) {
	w, p := closedChatWorld(t, "")
	for i := range 11 {
		progressTick(t, w, t0.Add(time.Duration(i)*5*time.Minute), "same")
	}
	p.obs = closedChat
	progressTick(t, w, t0.Add(55*time.Minute), "same")
	before := p.observed
	p.obs = openChat
	res := progressTick(t, w, t0.Add(time.Hour), "same")
	if res.Action != string(decide.AwaitUser) || p.observed != before {
		t.Fatalf("reopened at the progress limit: action %s, saving observations %d", res.Action, p.observed-before)
	}
}
