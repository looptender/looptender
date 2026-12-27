package supervise

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

type restrictedPair struct {
	t        *testing.T
	dir      string
	at       time.Time
	export   *world
	refused  *fakeAdapter
	docs     *world
	docsIdle *fakeAdapter
}

func newRestrictedPair(t *testing.T, turn string) *restrictedPair {
	t.Helper()
	p := &restrictedPair{t: t, dir: filepath.Join(t.TempDir(), "accounts"), at: t0}
	if err := os.MkdirAll(p.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p.export, p.refused = declinedWorld(t, decide.ErrRestricted)
	p.export.cfg.Loop.Name = "orchard-export"
	p.refused.obs.ErrorTurn = turn
	p.docs = newWorld(t, true, true)
	p.docs.cfg.Loop.Name = "orchard-docs"
	p.docsIdle = p.docs.primary(decide.Observation{State: decide.Idle})
	p.check(p.export, "await_user", decide.RestrictedReason)
	p.recorded(true)
	return p
}

func (p *restrictedPair) check(w *world, action, reason string) {
	p.t.Helper()
	p.at = p.at.Add(2 * time.Minute)
	opts := w.opts(p.at)
	opts.ProviderRestrictionsDir = p.dir
	res, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		p.t.Fatal(err)
	}
	if res.Action != action || (reason != "" && res.Reason != reason) || res.Handoff != nil {
		p.t.Fatalf("%s: got %s (%q), want %s (%q)", w.cfg.Loop.Name, res.Action, res.Reason, action, reason)
	}
}

func (p *restrictedPair) recorded(want bool) {
	p.t.Helper()
	f, err := accounts.LoadProviderRestrictions(p.dir)
	if err != nil {
		p.t.Fatal(err)
	}
	if _, got := accounts.ProviderRestrictionFor(f, "claude-code"); got != want {
		p.t.Fatalf("restriction recorded = %v, want %v", got, want)
	}
}

func (p *restrictedPair) clear() {
	p.t.Helper()
	if _, cleared, err := accounts.ClearProviderRestriction(p.dir, "claude-code"); err != nil || !cleared {
		p.t.Fatalf("clear: %v %v", cleared, err)
	}
}

var refusedTurns = map[string][2]string{
	"named turns":   {"thr_example_a/bb-turn-4", "thr_example_a/bb-turn-9"},
	"unnamed turns": {"", ""},
}

func TestClearedRestrictionStaysClearedAfterTheResume(t *testing.T) {
	for name, turns := range refusedTurns {
		t.Run(name, func(t *testing.T) {
			p := newRestrictedPair(t, turns[0])
			p.clear()
			resume(t, p.export)
			p.check(p.export, "reprompt", decide.DeclineAcknowledgedReason)
			p.recorded(false)
			p.refused.obs = decide.Observation{State: decide.Idle}
			p.check(p.export, "wake", "")
			p.check(p.docs, "wake", "")
			p.recorded(false)
		})
	}
}

func TestARefusalAfterTheClearIsRecorded(t *testing.T) {
	for name, turns := range refusedTurns {
		t.Run(name, func(t *testing.T) {
			p := newRestrictedPair(t, turns[0])
			p.clear()
			resume(t, p.export)
			p.check(p.export, "reprompt", decide.DeclineAcknowledgedReason)
			p.recorded(false)
			p.refused.obs.ErrorTurn = turns[1]
			p.check(p.export, "await_user", decide.RestrictedReason)
			p.recorded(true)
			p.check(p.docs, "await_user", decide.ProviderRestrictedReason)
			if len(p.refused.sent) != 1 || len(p.docsIdle.sent) != 0 {
				t.Fatalf("sent %v and %v", p.refused.sent, p.docsIdle.sent)
			}
		})
	}
}

func TestResumingBeforeTheClearDoesNotRecordTheOldRefusalAgain(t *testing.T) {
	for name, turns := range refusedTurns {
		t.Run(name, func(t *testing.T) {
			p := newRestrictedPair(t, turns[0])
			resume(t, p.export)
			p.check(p.export, "await_user", decide.ProviderRestrictedReason)
			p.clear()
			resume(t, p.export)
			p.check(p.export, "await_user", decide.RestrictedReason)
			p.recorded(false)
			p.check(p.docs, "wake", "")
			resume(t, p.export)
			p.check(p.export, "reprompt", decide.DeclineAcknowledgedReason)
			p.recorded(false)
		})
	}
}

func TestANewRefusedTurnStartedByHandIsRecorded(t *testing.T) {
	p := newRestrictedPair(t, "thr_example_a/bb-turn-4")
	p.clear()
	p.refused.obs.ErrorTurn = "thr_example_a/bb-turn-6"
	resume(t, p.export)
	p.check(p.export, "reprompt", decide.DeclineAcknowledgedReason)
	p.recorded(true)

	q := newRestrictedPair(t, "")
	q.clear()
	resume(t, q.export)
	restricted := q.refused.obs
	q.refused.obs = decide.Observation{State: decide.Active}
	q.check(q.export, "none", "")
	q.refused.obs = restricted
	q.check(q.export, "await_user", decide.RestrictedReason)
	q.recorded(true)
}

func TestUnreadableRecordOfTheRefusedTurnRecordsAgain(t *testing.T) {
	p := newRestrictedPair(t, "")
	p.clear()
	if err := os.WriteFile(filepath.Join(p.export.dir, state.RestrictionRecordedName), []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	resume(t, p.export)
	p.check(p.export, "reprompt", decide.DeclineAcknowledgedReason)
	p.recorded(true)
	p.refused.obs = decide.Observation{State: decide.Idle}
	p.check(p.export, "await_user", decide.ProviderRestrictedReason)
}

func TestARefusalThatCouldNotBeRecordedIsTriedAgain(t *testing.T) {
	p := newRestrictedPair(t, "thr_example_a/bb-turn-4")
	p.clear()
	path := filepath.Join(p.dir, accounts.ProviderRestrictionsFileName)
	if err := os.WriteFile(path, []byte("{corrupt"), 0o600); err != nil {
		t.Fatal(err)
	}
	p.refused.obs.ErrorTurn = "thr_example_a/bb-turn-9"
	resume(t, p.export)
	p.check(p.export, "await_user", decide.ProviderRestrictionUnreadableReason)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	resume(t, p.export)
	p.check(p.export, "await_user", decide.RestrictedReason)
	p.recorded(true)
}

func TestADryRunLeavesTheRecordOfTheRefusedTurnAlone(t *testing.T) {
	p := newRestrictedPair(t, "")
	before := state.LoadRestrictionRecorded(p.export.dir)
	if before == nil {
		t.Fatal("no refused turn was recorded")
	}
	resume(t, p.export)
	p.refused.obs = decide.Observation{State: decide.Idle}
	opts := p.export.opts(p.at.Add(2 * time.Minute))
	opts.ProviderRestrictionsDir, opts.DryRun = p.dir, true
	if _, err := Tick(context.Background(), p.export.cfg, opts); err != nil {
		t.Fatal(err)
	}
	if after := state.LoadRestrictionRecorded(p.export.dir); after == nil || *after != *before {
		t.Fatalf("dry run changed %+v to %+v", before, after)
	}
}
