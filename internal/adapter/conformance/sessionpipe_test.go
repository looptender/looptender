package conformance

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type sessionpipeRig struct {
	file    string
	events  map[Situation]string
	limits  string
	classes map[Situation]string
}

func (r sessionpipeRig) Supports(s Situation) bool {
	_, ok := r.events[s]
	return ok
}

func (r sessionpipeRig) Sent() ([]Sent, error)                         { panic("observation only") }
func (r sessionpipeRig) Settle(context.Context, adapter.Adapter) error { return nil }
func (r sessionpipeRig) CodedClass() decide.ErrorClass                 { return decide.ErrRateLimit }
func (r sessionpipeRig) ReportedSession() string                       { panic("no resume") }

func (r sessionpipeRig) Stage(_ context.Context, _ adapter.Adapter, s Situation) error {
	if !r.Supports(s) {
		return fmt.Errorf("unsupported situation %q", s)
	}
	if lines, ok := r.classes[s]; ok {
		if err := os.WriteFile(r.limits, []byte(lines), 0o600); err != nil {
			return err
		}
	}
	return os.WriteFile(r.file, []byte(r.events[s]), 0o600)
}

func sessionpipeRun(t *testing.T, waitingKind string) *run {
	return newSessionpipeRun(t, waitingKind, "")
}

func sessionpipeLimitsRun(t *testing.T) *run {
	return buildSessionpipeRun(t, "permission", "", true)
}

func newSessionpipeRun(t *testing.T, waitingKind, cli string) *run {
	return buildSessionpipeRun(t, waitingKind, cli, false)
}

func buildSessionpipeRun(t *testing.T, waitingKind, cli string, limits bool) *run {
	t.Helper()
	dir := t.TempDir()
	const id = "12345678-1234-4123-8123-123456789abc"
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	eventAt := func(tier, seq int, typ, data string) string {
		return fmt.Sprintf(`{"protocol":1,"tier":%d,"id":"01JD000000000000000000000%d","type":%q,"time":%q,"harness":{"name":"claude-code","version":"2.1.0"},"session":{"id":%q,"seq":%d,"machine":"example-machine"},"privacy":{"rulesets":[],"pii":false},"data":%s}`+"\n",
			tier, seq, typ, at.Add(time.Duration(seq)*time.Second).Format("2006-01-02T15:04:05.000Z"), id, seq, data)
	}
	event := func(seq int, typ, data string) string { return eventAt(0, seq, typ, data) }
	idle := event(1, "session.started", `{"source":"startup"}`)
	active := idle + event(2, "turn.started", `{"turn_id":"turn-1","submitted_by":"user"}`)
	rig := sessionpipeRig{file: filepath.Join(dir, "events.jsonl"), events: map[Situation]string{
		Idle:    idle,
		Active:  active,
		Waiting: active + event(3, "attention.needed", fmt.Sprintf(`{"attention_id":"att-1","kind":%q}`, waitingKind)),
		Garbage: "{broken\n",
	}}
	agent := config.Agent{Adapter: "sessionpipe", Sessionpipe: &config.Sessionpipe{Session: "claude-code:" + id, EventsFile: rig.file}}
	if limits {
		rig.limits = filepath.Join(dir, "limits.jsonl")
		if err := os.WriteFile(rig.limits, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		agent.Sessionpipe.LimitsFile = rig.limits
		rig.classes = map[Situation]string{}
		zero, one := active, eventAt(1, 1, "session.started", `{"source":"startup"}`)+eventAt(1, 2, "turn.started", `{"turn_id":"turn-1","prompt_chars":40}`)
		seq := 3
		for _, failed := range []struct {
			situation Situation
			class     string
		}{
			{FailedCoded, "rate_limit"},
			{FailedProse, "The usage limit was reached. Try again later."},
			{FailedUnmapped, "server_error"},
		} {
			if failed.situation != FailedCoded {
				zero += event(seq, "turn.started", `{"submitted_by":"user"}`)
				one += eventAt(1, seq, "turn.started", `{"prompt_chars":40}`)
				seq++
			}
			zero += event(seq, "turn.ended", `{"reason":"error"}`)
			one += eventAt(1, seq, "turn.ended", fmt.Sprintf(`{"reason":"error","error":%q}`, failed.class))
			seq++
			rig.events[failed.situation], rig.classes[failed.situation] = zero, one
		}
	}
	state := filepath.Join(dir, "state")
	s := Subject{Name: agent.Adapter, Declared: declaredBy(t, agent.Adapter), Rig: rig, CallLimit: 2 * time.Second, StateDir: state}
	if cli != "" {
		agent.Sessionpipe.CLI = cli
		agent.Sessionpipe.Send = config.SessionpipeSendWakeOnly
		s.Rig = wakeRig{rig, filepath.Dir(cli), state}
	}
	s.New = func() (adapter.Adapter, error) {
		a, err := factory.New(agent, state, "primary")
		if err == nil {
			a.(adapter.CheckTimer).CheckAt(at)
		}
		return a, err
	}
	a, err := s.New()
	if err != nil {
		t.Fatal(err)
	}
	return &run{ctx: t.Context(), s: s, a: a}
}

func TestSessionpipeObservation(t *testing.T) {
	verdict := map[string]Outcome{}
	for _, c := range cases {
		switch c.id {
		case "one-state", "known-situations", "waiting-on-person", "never-guess":
			r := sessionpipeRun(t, "permission")
			if c.sends {
				t.Fatalf("%s requires sending", c.id)
			}
			if c.id == "one-state" {
				if err := r.s.Rig.Stage(r.ctx, r.a, Idle); err != nil {
					t.Fatal(err)
				}
			}
			err := c.run(r)
			if c.id == "one-state" {
				if err != note("read as idle") {
					t.Fatalf("one-state: want idle, got %v", err)
				}
			} else if err != nil {
				t.Fatalf("%s: %v", c.id, err)
			}
			verdict[c.id] = Pass
		case "structured-errors-only":
			if err := c.run(sessionpipeLimitsRun(t)); err != nil {
				t.Fatalf("%s: %v", c.id, err)
			}
			verdict[c.id] = Pass
		default:
			verdict[c.id] = Skipped
		}
	}
	verdict["writes-stay-inside"] = Skipped
	match := declared(Subject{Declared: declaredBy(t, "sessionpipe")}, verdict)
	verdict[match.ID] = match.Outcome
	want := map[string]Outcome{
		"one-state": Pass, "known-situations": Pass, "never-guess": Pass,
		"waiting-on-person": Pass, "declared-matches": Pass,
		"structured-errors-only": Pass, "failed-is-not-healthy": Skipped,
		"send-once": Skipped, "send-while-working": Skipped, "observe-during-send": Skipped,
		"state-unwritable": Skipped, "exact-resume": Skipped, "hang-is-cut": Skipped,
		"stop-own-work": Skipped, "bounded-output": Skipped, "writes-stay-inside": Skipped,
	}
	if !maps.Equal(verdict, want) || len(Cases()) != len(want) {
		t.Fatalf("got %v (%s), want %v", verdict, match.Detail, want)
	}
}

func TestSessionpipeMissingPermissionFailsWaiting(t *testing.T) {
	r := sessionpipeRun(t, "idle")
	err := caseWaiting(r)
	if _, skipped := err.(skip); skipped || err == nil || !strings.Contains(err.Error(), "was not reported as awaiting input") {
		t.Fatalf("want missing waiting signal, got %v", err)
	}
}

const sessionpipeStandIn = "fictional-conformance-ask.exe"

type wakeRig struct {
	sessionpipeRig
	dir   string
	state string
}

func (w wakeRig) Settle(ctx context.Context, _ adapter.Adapter) error {
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	path := filepath.Join(w.state, "targets", "primary", sessionpipe.AskRecordFile)
	for {
		if err := ctx.Err(); err != nil {
			return fmt.Errorf("waiting for sessionpipe ask: %w", err)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var rec struct {
			Outcome string `json:"outcome"`
		}
		if err := json.Unmarshal(data, &rec); err != nil {
			return err
		}
		switch rec.Outcome {
		case "answered":
			return nil
		case "delivering":
			select {
			case <-ctx.Done():
			case <-time.After(10 * time.Millisecond):
			}
		default:
			return fmt.Errorf("expected sessionpipe ask to be answered, got %q", rec.Outcome)
		}
	}
}

func (w wakeRig) Sent() ([]Sent, error) {
	if savedUnder(w.state, Token) {
		return nil, fmt.Errorf("the adapter saved the wake prompt")
	}
	return (&rig{dir: w.dir}).Sent()
}

func (w wakeRig) Stage(ctx context.Context, a adapter.Adapter, s Situation) error {
	if err := w.sessionpipeRig.Stage(ctx, a, s); err != nil {
		return err
	}
	obs, err := a.Observe(ctx)
	if err != nil || obs.State != decide.Idle || obs.Gone {
		return fmt.Errorf("expected an idle session before wake, got %s (gone %t), error %v", obs.State, obs.Gone, err)
	}
	return nil
}

func sessionpipeWakeRun(t *testing.T) *run {
	t.Helper()
	dir, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	cli := filepath.Join(dir, sessionpipeStandIn)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(exe)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cli, data, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir)
	t.Setenv("SESSIONPIPE_STATE", dir)
	return newSessionpipeRun(t, "permission", cli)
}

func TestSessionpipeWakeOnlySendOnce(t *testing.T) {
	r := sessionpipeWakeRun(t)
	if err := caseSendOnce(r); err != nil {
		t.Fatal(err)
	}
	sent, err := r.sent()
	if err != nil || len(sent) != 1 {
		t.Fatalf("want one ask, got %d, error %v", len(sent), err)
	}
	want := []string{"ask", "claude-code:12345678-1234-4123-8123-123456789abc", "--quiet", "--json", "--text", "-"}
	if !slices.Equal(sent[0].Argv, want) {
		t.Fatalf("unexpected ask arguments %q", sent[0].Argv)
	}
}

func TestSessionpipeWakeOnlyReplayFailsSendOnce(t *testing.T) {
	r := sessionpipeWakeRun(t)
	rebuild := r.s.New
	r.s.New = func() (adapter.Adapter, error) {
		a, err := rebuild()
		if err != nil {
			return nil, err
		}
		return a, a.Send(r.ctx, CheckPrompt, adapter.ModeAuto)
	}
	err := caseSendOnce(r)
	if err == nil || !strings.Contains(err.Error(), "delivered again without a new send (2 deliveries, want 1)") {
		t.Fatalf("want replay detected after rebuild, got %v", err)
	}
}
