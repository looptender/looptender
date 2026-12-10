package supervise

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/contextwindow"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func proposeAt(n int64) *config.ContextWindow {
	v := config.Tokens(n)
	return &config.ContextWindow{ProposeHandoffAtTokens: &v}
}

func withoutAutoCompaction(t *testing.T, host string) {
	previous := hostCompaction
	hostCompaction = func(h string) string {
		if h == host {
			return contextwindow.CompactionNo
		}
		return previous(h)
	}
	t.Cleanup(func() { hostCompaction = previous })
}

func TestHandoffThresholdChangesNoCheck(t *testing.T) {
	withoutAutoCompaction(t, "example-agent")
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
		a := &contextFake{fakeAdapter: p, reading: adapter.ContextReading{UsedTokens: 360_000, WindowTokens: 1_000_000, Estimated: true, Provider: "example-agent"}}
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
		st.CheckFinishedAt = time.Time{}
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

func TestHandoffProposalOnTheContextRecord(t *testing.T) {
	withoutAutoCompaction(t, "example-agent")
	threshold := int64(350_000)
	st := state.File{}
	note := func(i int, used int64, th *int64) *state.ContextHandoff {
		at := t0.Add(time.Duration(i) * time.Minute)
		st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, At: at, Provider: "example-agent"})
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

func TestHandoffProposalWhenTheKeyIsSetAgain(t *testing.T) {
	withoutAutoCompaction(t, "example-agent")
	threshold := int64(350_000)
	st := state.File{}
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
	note := func(i int, used int64, th *int64) *state.ContextHandoff {
		st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, At: at(i), Provider: "example-agent"})
		noteHandoffProposal(st.Context, th, at(i))
		return st.Context.HandoffProposed
	}
	note(0, 360_000, &threshold)
	if h := note(1, 370_000, &threshold); h == nil || !h.At.Equal(at(0)) {
		t.Fatalf("the key set again without a reading in between: %+v", h)
	}
	if h := note(2, 370_000, nil); h != nil {
		t.Fatalf("a reading with the key unset kept the crossing: %+v", h)
	}
	if h := note(3, 380_000, &threshold); h == nil || !h.At.Equal(at(3)) {
		t.Fatalf("the crossing after the key was set again: %+v", h)
	}
}

func TestNoHandoffProposalWhereTheHostCompacts(t *testing.T) {
	withoutAutoCompaction(t, "example-agent")
	threshold := int64(350_000)
	at := func(i int) time.Time { return t0.Add(time.Duration(i) * time.Minute) }
	for _, host := range []string{"claude-code", "example-other", ""} {
		st := state.File{}
		st.NoteContext(state.Primary, state.ContextReading{UsedTokens: 360_000, WindowTokens: 1_000_000, At: at(0), Provider: "example-agent"})
		noteHandoffProposal(st.Context, &threshold, at(0))
		if st.Context.HandoffProposed == nil {
			t.Fatalf("%q: no crossing on a host without automatic compaction, so the rest proves nothing", host)
		}
		for i, used := range []int64{370_000, 400_000, 300_000, 360_000} {
			st.NoteContext(state.Primary, state.ContextReading{UsedTokens: used, WindowTokens: 1_000_000, At: at(i + 1), Provider: host})
			noteHandoffProposal(st.Context, &threshold, at(i+1))
			if h := st.Context.HandoffProposed; h != nil {
				t.Fatalf("%q: reading %d at %d kept or made a crossing: %+v", host, i, used, h)
			}
		}
	}
}
