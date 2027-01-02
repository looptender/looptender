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
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/state"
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
	if err != nil || !res.DryRun || len(p.sent) != 0 {
		t.Fatalf("%+v %v %q", res, err, p.sent)
	}
	if f, err := control.Load(w.dir); err != nil || f.AwaitingUser {
		t.Fatalf("a dry run held the loop: %+v %v", f, err)
	}
}

func holdsForGoalText(t *testing.T, w *world, res Result) {
	t.Helper()
	if res.Action != string(decide.AwaitUser) || res.Reason != GoalTextHoldReason || res.Target != state.Primary && res.Target != "claude-other" {
		t.Fatalf("result: %+v", res)
	}
	if f, err := control.Load(w.dir); err != nil || !f.AwaitingUser || f.Note != GoalTextHoldReason {
		t.Fatalf("control: %+v %v", f, err)
	}
	for id, a := range w.adapters {
		if len(a.sent) != 0 || a.activated != 0 {
			t.Fatalf("%s was sent %q and activated %d times", id, a.sent, a.activated)
		}
	}
}

func TestAHandoffWithAnUnusableGoalTextHoldsAndMovesNowhere(t *testing.T) {
	w := newWorld(t, true, true)
	w.cfg.Loop.PromptGoal = true
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", control.GoalSpec{Title: "fictional-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}, "", 0); err != nil {
		t.Fatal(err)
	}
	if _, err := goaltext.Capture(w.dir, fictionalConfirmedGoal, 1, t0); err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.GoalTextFile = goaltext.Path(w.dir)
	if err := os.WriteFile(w.cfg.Loop.GoalTextFile, []byte(fictionalConfirmedGoal+"\nAnd one more thing."), 0o600); err != nil {
		t.Fatal(err)
	}
	p := w.primary(limited)
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"same-account", "claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	reg.Save(w.dir)
	w.probeOK = map[string]bool{"codex-main": true}
	res, err := Tick(context.Background(), w.cfg, w.opts(t0))
	if err != nil {
		t.Fatalf("the check ended with an error instead of a hold: %v", err)
	}
	if len(p.sent) != 0 || res.Handoff != nil && res.Target != state.Primary {
		t.Fatalf("moved: %+v %+v", res, res.Handoff)
	}
	holdsForGoalText(t, w, res)
	st, _ := state.Load(w.dir)
	if st.Target() != state.Primary || st.NewThreadIntent != nil {
		t.Fatalf("state: %+v", st)
	}
}

func TestASwitchBackWithAnUnusableGoalTextHoldsAndStaysPut(t *testing.T) {
	w, p, fb := switchBackWorld(t)
	w.cfg.Loop.PromptGoal = true
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", control.GoalSpec{Title: "fictional-title", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}, "", 0); err != nil {
		t.Fatal(err)
	}
	if res := runTick(t, w, t0.Add(time.Hour)); res.Action != "wake" || res.Target != "claude-other" {
		t.Fatalf("before reset: %+v", res)
	}
	sentBefore := len(fb.sent)
	w.cfg.Loop.GoalTextFile = goaltext.Path(w.dir)
	w.probeOK["primary"] = true
	p.obs = decide.Observation{State: decide.Idle}
	res, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(2*time.Hour+time.Minute)))
	if err != nil {
		t.Fatalf("the check ended with an error instead of a hold: %v", err)
	}
	if res.Action != string(decide.AwaitUser) || res.Reason != GoalTextHoldReason {
		t.Fatalf("result: %+v", res)
	}
	if f, err := control.Load(w.dir); err != nil || !f.AwaitingUser || f.Note != GoalTextHoldReason {
		t.Fatalf("control: %+v %v", f, err)
	}
	if len(p.sent) != 0 || len(fb.sent) != sentBefore {
		t.Fatalf("sent: primary %q fallback %q", p.sent, fb.sent[sentBefore:])
	}
	if st, _ := state.Load(w.dir); st.Target() != "claude-other" {
		t.Fatalf("moved to %s", st.Target())
	}
}
