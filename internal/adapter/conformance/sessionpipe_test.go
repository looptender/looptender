package conformance

import (
	"context"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

type sessionpipeRig struct {
	file   string
	events map[Situation]string
}

func (r sessionpipeRig) Supports(s Situation) bool {
	_, ok := r.events[s]
	return ok
}

func (r sessionpipeRig) Sent() ([]Sent, error)                         { panic("observation only") }
func (r sessionpipeRig) Settle(context.Context, adapter.Adapter) error { return nil }
func (r sessionpipeRig) CodedClass() decide.ErrorClass                 { panic("no tier-0 error classes") }
func (r sessionpipeRig) ReportedSession() string                       { panic("no resume") }

func (r sessionpipeRig) Stage(_ context.Context, _ adapter.Adapter, s Situation) error {
	if !r.Supports(s) {
		return fmt.Errorf("unsupported situation %q", s)
	}
	return os.WriteFile(r.file, []byte(r.events[s]), 0o600)
}

func sessionpipeRun(t *testing.T, waitingKind string) *run {
	t.Helper()
	dir := t.TempDir()
	const id = "12345678-1234-4123-8123-123456789abc"
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	event := func(seq int, typ, data string) string {
		return fmt.Sprintf(`{"protocol":1,"tier":0,"id":"01JD000000000000000000000%d","type":%q,"time":%q,"harness":{"name":"claude-code","version":"2.1.0"},"session":{"id":%q,"seq":%d,"machine":"example-machine"},"privacy":{"rulesets":[],"pii":false},"data":%s}`+"\n",
			seq, typ, at.Format("2006-01-02T15:04:05.000Z"), id, seq, data)
	}
	idle := event(1, "session.started", `{"source":"startup"}`)
	active := idle + event(2, "turn.started", `{"turn_id":"turn-1","submitted_by":"user"}`)
	rig := sessionpipeRig{file: filepath.Join(dir, "events.jsonl"), events: map[Situation]string{
		Idle:    idle,
		Active:  active,
		Waiting: active + event(3, "attention.needed", fmt.Sprintf(`{"attention_id":"att-1","kind":%q}`, waitingKind)),
		Garbage: "{broken\n",
	}}
	agent := config.Agent{Adapter: "sessionpipe", Sessionpipe: &config.Sessionpipe{Session: "claude-code:" + id, EventsFile: rig.file}}
	a, err := factory.New(agent, filepath.Join(dir, "state"), "primary")
	if err != nil {
		t.Fatal(err)
	}
	a.(adapter.CheckTimer).CheckAt(at)
	s := Subject{Name: agent.Adapter, Declared: declaredBy(t, agent.Adapter), Rig: rig, CallLimit: 2 * time.Second}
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
		"structured-errors-only": Skipped, "failed-is-not-healthy": Skipped,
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
