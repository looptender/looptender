package supervise

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const (
	currentOnlyPolicy = "Keep each lane to one pull request or bounded task."
	fictionalTaskText = "Finish the fictional-private-task and keep its tests green."
)

func versionOnePrompt(t *testing.T) string {
	t.Helper()
	text := prompt.GeneratedPromptVersion(1, `'/fictional/bin/looptender'`, `'/fictional/loop/looptender.yaml'`, fictionalTaskText)
	if v, ok := prompt.MatchPolicy(text); !ok || v.Version != 1 || v.Task != fictionalTaskText || strings.Contains(text, currentOnlyPolicy) {
		t.Fatalf("not version 1: %+v %v", v, ok)
	}
	return text
}

func TestGeneratedOldPromptSendsCurrentPolicyWithGoalAndTrueSize(t *testing.T) {
	w := newWorld(t, true, false)
	file := filepath.Join(t.TempDir(), "prompt.md")
	old := versionOnePrompt(t)
	if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.Prompt, w.cfg.Loop.PromptFile, w.cfg.Loop.PromptGoal = "", file, true
	if err := prompt.RecordPolicy(file, []byte(old)); err != nil {
		t.Fatal(err)
	}
	p := w.primary(decide.Observation{State: decide.Idle})
	if _, err := control.WriteGoal(w.dir, w.cfg.Loop.Name, "", control.GoalSpec{Title: "fictional goal", ObjectiveRefs: []string{"objective"}, AcceptanceRefs: []string{"acceptance"}}, "", 0); err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0)
	if len(p.sent) != 1 {
		t.Fatalf("sent %d", len(p.sent))
	}
	sent := p.sent[0]
	if !strings.Contains(sent, currentOnlyPolicy) || !strings.Contains(sent, "Task:\n"+fictionalTaskText) || !strings.Contains(sent, "Current keepgoing goal context") {
		t.Fatalf("sent:\n%s", sent)
	}
	if strings.Index(sent, currentOnlyPolicy) > strings.Index(sent, fictionalTaskText) || strings.Index(sent, fictionalTaskText) > strings.Index(sent, "Current keepgoing goal context") {
		t.Fatal("policy, task and goal out of order")
	}
	st, err := state.Load(w.dir)
	if err != nil || st.LastPromptSend == nil || st.LastPromptSend.Bytes != len(sent) || st.LastPromptSend.GoalRevision != 1 {
		t.Fatalf("recorded send: %+v %v (sent %d bytes)", st.LastPromptSend, err, len(sent))
	}
	if b, _ := os.ReadFile(file); string(b) != old {
		t.Fatal("prompt file was rewritten")
	}
}

func TestReconcileGuidanceFollowsTheLoopsChildren(t *testing.T) {
	const reconcile = "For a coordinator, reconcile existing direct children"
	for _, c := range []struct {
		name  string
		obs   decide.Observation
		setup func(*testing.T, *world)
		want  bool
	}{
		{name: "no children"},
		{name: "a complete empty child list", obs: decide.Observation{DirectChildren: &decide.DirectChildren{Complete: true}}},
		{name: "an idle child", obs: decide.Observation{HealthyChildren: []string{"thr_fictional"}}, want: true},
		{name: "an errored child", obs: decide.Observation{ErroredChildren: []string{"thr_fictional"}}, want: true},
		{name: "lanes enabled", setup: func(t *testing.T, w *world) {
			if err := nativelane.Enable(w.dir, 1, 1, "codex"); err != nil {
				t.Fatal(err)
			}
		}, want: true},
		{name: "assignments enabled", setup: func(_ *testing.T, w *world) {
			w.cfg.Loop.AssignmentCoordination = &config.AssignmentCoordination{Enabled: true}
		}, want: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			file := filepath.Join(t.TempDir(), "prompt.md")
			raw := []byte(versionOnePrompt(t))
			if err := os.WriteFile(file, raw, 0o600); err != nil {
				t.Fatal(err)
			}
			if err := prompt.RecordPolicy(file, raw); err != nil {
				t.Fatal(err)
			}
			w.cfg.Loop.Prompt, w.cfg.Loop.PromptFile = "", file
			if c.setup != nil {
				c.setup(t, w)
			}
			c.obs.State = decide.Idle
			p := w.primary(c.obs)
			runTick(t, w, t0)
			if len(p.sent) != 1 {
				t.Fatalf("sent %d", len(p.sent))
			}
			if !strings.Contains(p.sent[0], currentOnlyPolicy) || strings.Contains(p.sent[0], reconcile) != c.want {
				t.Fatalf("reconcile guidance sent %v, want %v", !c.want, c.want)
			}
		})
	}
}

func TestUnverifiedChildrenKeepTheReconcileGuidance(t *testing.T) {
	for _, unverified := range []bool{false, true} {
		x := &tick{decisionInput: decide.Input{Obs: decide.Observation{ChildrenUnverified: unverified}}}
		if x.wakeFacts().NoChildren == unverified {
			t.Fatalf("unverified %v: %+v", unverified, x.wakeFacts())
		}
	}
}

func TestHandEditedPromptIsSentExactlyAsWritten(t *testing.T) {
	w := newWorld(t, true, false)
	file := filepath.Join(t.TempDir(), "prompt.md")
	edited := strings.Replace(versionOnePrompt(t), "Continue the authorized task below.", "Continue the authorized task below, in small steps.", 1)
	if err := os.WriteFile(file, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	w.cfg.Loop.Prompt, w.cfg.Loop.PromptFile = "", file
	if err := prompt.RecordPolicy(file, []byte(versionOnePrompt(t))); err != nil {
		t.Fatal(err)
	}
	p := w.primary(decide.Observation{State: decide.Idle})
	runTick(t, w, t0)
	if len(p.sent) != 1 || p.sent[0] != strings.TrimSpace(edited) || strings.Contains(p.sent[0], currentOnlyPolicy) {
		t.Fatalf("sent:\n%v", p.sent)
	}
	st, err := state.Load(w.dir)
	if err != nil || st.LastPromptSend == nil || st.LastPromptSend.Bytes != len(p.sent[0]) {
		t.Fatalf("recorded send: %+v %v", st.LastPromptSend, err)
	}
	if b, _ := os.ReadFile(file); string(b) != edited {
		t.Fatal("prompt file was rewritten")
	}
}

func TestHeldFollowingLoopSendsNoNewPolicy(t *testing.T) {
	for _, hold := range []string{"pause", "stop"} {
		t.Run(hold, func(t *testing.T) {
			w := newWorld(t, true, false)
			file := filepath.Join(t.TempDir(), "prompt.md")
			old := prompt.GeneratedPromptVersion(10, `'/fictional/bin/looptender'`, `'/fictional/loop/looptender.yaml'`, fictionalTaskText)
			if err := os.WriteFile(file, []byte(old), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := prompt.RecordPolicy(file, []byte(old)); err != nil {
				t.Fatal(err)
			}
			w.cfg.Loop.Prompt, w.cfg.Loop.PromptFile = "", file
			p := w.primary(decide.Observation{State: decide.Idle})
			if _, err := control.Update(w.dir, func(f *control.File) { f.Paused, f.Stop = hold == "pause", hold == "stop" }); err != nil {
				t.Fatal(err)
			}
			runTick(t, w, t0)
			if len(p.sent) != 0 {
				t.Fatalf("held loop sent %d", len(p.sent))
			}
			if b, _ := os.ReadFile(file); string(b) != old {
				t.Fatal("prompt file was rewritten")
			}
		})
	}
}
