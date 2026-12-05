package supervise

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func proposeAt(n int64) *config.ContextWindow {
	v := config.Tokens(n)
	return &config.ContextWindow{ProposeHandoffAtTokens: &v}
}

// loop.context_window.propose_handoff_at_tokens is shown by status only. A
// check decides, sends and reads exactly the same with it set or unset, on
// an estimated reading above the threshold, as BB marks a Claude thread's
// readings; the only difference in what it
// saves is the proposal on the context record.
func TestHandoffThresholdChangesNoCheck(t *testing.T) {
	steps := []decide.Observation{
		{State: decide.Idle},
		{State: decide.Active},
		{State: decide.Idle},
		{State: decide.Error, ErrorClass: decide.ErrUnknown},
		{State: decide.Error, ErrorClass: decide.ErrRateLimit},
		{State: decide.Idle},
	}
	run := func(cw *config.ContextWindow) (string, *state.ContextHandoff) {
		w := newWorld(t, true, false)
		w.cfg.Loop.Progress.Repositories = []string{"/fictional/repo"}
		w.cfg.Loop.ContextWindow = cw
		p := w.primary(decide.Observation{})
		a := &contextFake{fakeAdapter: p, reading: adapter.ContextReading{UsedTokens: 360_000, WindowTokens: 1_000_000, Estimated: true}}
		var results []Result
		for i, obs := range steps {
			p.obs = obs
			o := w.opts(t0.Add(time.Duration(i) * 40 * time.Minute))
			o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return a, nil }
			o.Fingerprint = func([]string) (string, error) { return "unchanged", nil }
			res, err := Tick(context.Background(), w.cfg, o)
			if err != nil {
				t.Fatalf("step %d: %v", i, err)
			}
			res.At = time.Time{}
			results = append(results, res)
		}
		st := loadState(t, w)
		st.CheckFinishedAt = time.Time{} // wall time
		if st.Context == nil {
			t.Fatal("no reading was recorded, so the comparison proves nothing")
		}
		proposed := st.Context.HandoffProposed
		st.Context.HandoffProposed = nil
		b, _ := json.Marshal(results)
		s, _ := json.Marshal(st)
		return string(b) + "\n" + string(s) + "\n" + jsonString(p.sent) + "\n" + jsonString(a.calls), proposed
	}
	unset, none := run(nil)
	if none != nil {
		t.Fatalf("a loop without the key recorded a proposal: %+v", none)
	}
	set, proposed := run(proposeAt(350_000))
	if proposed == nil || proposed.Threshold != 350_000 || proposed.UsedTokens != 360_000 {
		t.Fatalf("the crossing was not recorded, so the comparison proves nothing: %+v", proposed)
	}
	if set != unset {
		t.Errorf("the checks differ\nunset: %s\n  set: %s", unset, set)
	}
}

// The record keeps one proposal per crossing: the first reading at or
// above the threshold, until a reading falls to 10% under it. A loop
// without the key keeps none, and a new target starts with none.
func TestHandoffProposalOnTheContextRecord(t *testing.T) {
	threshold := int64(350_000)
	st := state.File{}
	note := func(i int, used int64, th *int64) *state.ContextHandoff {
		at := t0.Add(time.Duration(i) * time.Minute)
		st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, At: at})
		noteHandoffProposal(st.Context, th, at)
		return st.Context.HandoffProposed
	}
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
	if h := note(0, 349_999, &threshold); h != nil {
		t.Fatalf("below the threshold: %+v", h)
	}
	if h := note(1, 350_000, &threshold); h == nil || !h.At.Equal(at(1)) || h.UsedTokens != 350_000 {
		t.Fatalf("at the threshold: %+v", h)
	}
	if h := note(2, 380_000, &threshold); h == nil || !h.At.Equal(at(1)) {
		t.Fatalf("a second reading above made a new crossing: %+v", h)
	}
	if h := note(3, 315_001, &threshold); h == nil || !h.At.Equal(at(1)) {
		t.Fatalf("315,001 re-armed: %+v", h)
	}
	if h := note(4, 360_000, &threshold); h == nil || !h.At.Equal(at(1)) {
		t.Fatalf("a crossing without re-arming made a new proposal: %+v", h)
	}
	if h := note(5, 314_999, &threshold); h != nil {
		t.Fatalf("314,999 did not re-arm: %+v", h)
	}
	if h := note(6, 352_000, &threshold); h == nil || !h.At.Equal(at(6)) {
		t.Fatalf("the crossing after re-arming: %+v", h)
	}
	if h := note(7, 400_000, nil); h != nil {
		t.Fatalf("a loop without the key kept a proposal: %+v", h)
	}
	note(8, 400_000, &threshold)
	st.NoteContext("fallback-a", state.ContextReading{UsedTokens: 10_000, WindowTokens: 1_000_000, At: at(9)})
	if st.Context.HandoffProposed != nil {
		t.Fatalf("a reading of another target kept the proposal: %+v", st.Context.HandoffProposed)
	}
	note(10, 400_000, &threshold)
	st.ClearChildErrors()
	if st.Context != nil {
		t.Fatal("the proposal survived a change of target")
	}
}

// Unsetting propose_handoff_at_tokens and setting it again to the same
// value keeps a crossing when no check took a reading in between: no
// reading has fallen to the re-arm level, so the crossing was already
// proposed. A check that takes a reading while the key is unset drops it,
// and the next crossing proposes again.
func TestHandoffProposalWhenTheKeyIsSetAgain(t *testing.T) {
	threshold := int64(350_000)
	st := state.File{}
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
	note := func(i int, used int64, th *int64) *state.ContextHandoff {
		st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, At: at(i)})
		noteHandoffProposal(st.Context, th, at(i))
		return st.Context.HandoffProposed
	}
	note(0, 360_000, &threshold)
	// Unset, then set again, with no reading taken: the next reading keeps
	// the crossing of minute 0.
	if h := note(1, 370_000, &threshold); h == nil || !h.At.Equal(at(0)) {
		t.Fatalf("the key set again without a reading in between: %+v", h)
	}
	// A reading taken while the key is unset drops it.
	if h := note(2, 370_000, nil); h != nil {
		t.Fatalf("a reading with the key unset kept the crossing: %+v", h)
	}
	if h := note(3, 380_000, &threshold); h == nil || !h.At.Equal(at(3)) {
		t.Fatalf("the crossing after the key was set again: %+v", h)
	}
}
