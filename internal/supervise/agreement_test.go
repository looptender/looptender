package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func TestAChangedWorkingAgreementIsSentInFullOnce(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.PromptGoal, w.cfg.Loop.PromptGoalOnChange = true, true
	p := w.primary(decide.Observation{State: decide.Idle})
	p.convKey, p.convKnown = "example-session-1", true
	spec := control.GoalSpec{Title: "Fictional goal", ObjectiveRefs: []string{"o"}, AcceptanceRefs: []string{"a"}}
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", spec, "", 0); err != nil {
		t.Fatal(err)
	}
	var agreement prompt.WorkingAgreement
	previous := prompt.WorkingAgreementObserver
	prompt.WorkingAgreementObserver = func(string) prompt.WorkingAgreement { return agreement }
	t.Cleanup(func() { prompt.WorkingAgreementObserver = previous })
	at := t0
	step := func(form, carries string, changed bool) {
		t.Helper()
		at = at.Add(time.Minute)
		n := len(p.sent)
		if _, err := Tick(context.Background(), w.cfg, w.opts(at)); err != nil && p.sendErr == nil {
			t.Fatal(err)
		}
		if len(p.sent) != n+1 {
			t.Fatalf("no send at %s", at)
		}
		st, err := state.Load(w.dir)
		if err != nil || st.LastPromptSend == nil || st.LastPromptSend.GoalForm != form {
			t.Fatalf("%+v %v, want form %s", st.LastPromptSend, err, form)
		}
		text := p.sent[n]
		if got := strings.Contains(text, prompt.AgreementChangedLine); got != changed {
			t.Fatalf("change notice %v, want %v:\n%s", got, changed, text)
		}
		if carries == "" && strings.Contains(strings.ToLower(text), "agreement") || !strings.Contains(text, carries) {
			t.Fatalf("send %d should carry %q:\n%s", n+1, carries, text)
		}
	}
	step("full", "", false)
	step("short", "", false)
	agreement = prompt.WorkingAgreement{Project: "example-app", Items: "  Pushing: batched\n"}
	step("full", "Pushing: batched", false)
	step("short", "", false)
	agreement.Items = "  Pushing: on_request\n"
	p.sendErr = errors.New("example failure")
	step("full", "Pushing: on_request", true)
	p.sendErr = nil
	at = at.Add(time.Hour)
	step("full", "Pushing: on_request", true)
	step("short", "", false)
	agreement.Unusable = "changed outside a person's review"
	step("full", "workingAgreementUnusable: changed outside a person's review", false)
	step("short", "", false)
}
