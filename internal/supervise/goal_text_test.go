package supervise

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/goaltext"
)

const fictionalConfirmedGoal = "Add a fictional-private greeting page.\nIt greets the visitor by name."

func TestConfirmedGoalTextRidesEveryFullCopyAndAChangedTextHolds(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.PromptGoal, w.cfg.Loop.PromptGoalOnChange = true, true
	p := w.primary(decide.Observation{State: decide.Idle})
	p.convKey, p.convKnown = "example-session-1", true
	spec := control.GoalSpec{Title: "fictional-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	rec, err := goaltext.Capture(w.dir, fictionalConfirmedGoal, 1, t0)
	if err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.GoalTextFile = goaltext.Path(w.dir)
	at := t0
	tick := func() Result {
		t.Helper()
		at = at.Add(time.Minute)
		res, err := Tick(context.Background(), w.cfg, w.opts(at))
		if err != nil {
			t.Fatalf("tick: %v", err)
		}
		return res
	}
	tick()
	if len(p.sent) != 1 || !strings.HasSuffix(p.sent[0], "\n"+goaltext.Heading(rec)+"\n"+fictionalConfirmedGoal+"\n") {
		t.Fatalf("first send: %q", p.sent)
	}
	tick()
	if len(p.sent) != 2 || strings.Contains(p.sent[1], "greeting page") {
		t.Fatalf("second send should be the short line: %q", p.sent[1:])
	}
	for _, name := range []string{"runs.jsonl", "state.json", "incidents.json"} {
		b, err := os.ReadFile(filepath.Join(w.dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), "fictional-private") {
			t.Fatalf("goal text in %s", name)
		}
	}
	if b, _ := json.Marshal(w.reports); strings.Contains(string(b), "fictional-private") {
		t.Fatal("goal text in reports")
	}
	if err := os.WriteFile(w.cfg.Loop.GoalTextFile, []byte(fictionalConfirmedGoal+"\nAnd one more thing."), 0o600); err != nil {
		t.Fatal(err)
	}
	res := tick()
	if len(p.sent) != 2 {
		t.Fatalf("a changed goal text was sent: %q", p.sent[2:])
	}
	if res.Action != string(decide.AwaitUser) || res.Reason != GoalTextHoldReason {
		t.Fatalf("result: %+v", res)
	}
	f, err := control.Load(w.dir)
	if err != nil || !f.AwaitingUser || f.Note != GoalTextHoldReason {
		t.Fatalf("control: %+v %v", f, err)
	}
	if strings.Contains(GoalTextHoldReason, "greeting") {
		t.Fatal("the reason carries text")
	}
	tick()
	if len(p.sent) != 2 {
		t.Fatalf("a held loop sent: %q", p.sent[2:])
	}
}

func TestADryRunDoesNotHoldForGoalText(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.PromptGoal = true
	p := w.primary(decide.Observation{State: decide.Idle})
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", control.GoalSpec{Title: "fictional-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}, "", 0); err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.GoalTextFile = goaltext.Path(w.dir)
	opts := w.opts(t0)
	opts.DryRun = true
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil || res.Reason != GoalTextHoldReason || len(p.sent) != 0 {
		t.Fatalf("%+v %v %q", res, err, p.sent)
	}
	if f, err := control.Load(w.dir); err != nil || f.AwaitingUser {
		t.Fatalf("a dry run held the loop: %+v %v", f, err)
	}
}
