package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

func TestANarrowedRestrictionHoldsOnlyThatAccount(t *testing.T) {
	dir := holdsDir(t)
	bare := evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(403)}
	export, refused := refusedWorld(t, "orchard-export", northAccount, bare)
	docs, docsIdle := idleWorld(t, "orchard-docs", southAccount)
	notes, notesIdle := idleWorld(t, "orchard-notes", northAccount)

	holdsTick(t, export, dir, t0)
	if res := holdsTick(t, docs, dir, t0.Add(time.Minute)); res.Action != "await_user" || res.Reason != decide.ProviderRestrictedReason {
		t.Fatalf("before: %+v", res)
	}
	if n, err := accounts.NarrowProviderRestriction(dir, "claude-code", northAccount); err != nil || !n.Narrowed {
		t.Fatalf("narrow: %+v %v", n, err)
	}
	if res := holdsTick(t, export, dir, t0.Add(2*time.Minute)); res.Action == "reprompt" || res.Action == "wake" || res.Handoff != nil {
		t.Fatalf("the refused loop: %+v", res)
	}
	if res := holdsTick(t, notes, dir, t0.Add(3*time.Minute)); res.Action != "await_user" || res.Reason != decide.AccountHeldReason {
		t.Fatalf("another loop on the account: %+v", res)
	}
	resume(t, docs)
	if res := holdsTick(t, docs, dir, t0.Add(4*time.Minute)); res.Action != "wake" {
		t.Fatalf("a loop on another account: %+v", res)
	}
	if len(refused.sent) != 0 || len(notesIdle.sent) != 0 || len(docsIdle.sent) != 1 {
		t.Fatalf("sent %v %v %v", refused.sent, notesIdle.sent, docsIdle.sent)
	}

	second, _ := refusedWorld(t, "orchard-plans", southAccount, bare)
	holdsTick(t, second, dir, t0.Add(5*time.Minute))
	if res := holdsTick(t, docs, dir, t0.Add(6*time.Minute)); res.Reason != decide.ProviderRestrictedReason {
		t.Fatalf("a refusal on another account must hold the provider again: %+v", res)
	}
}

func TestASecondRefusedAccountStopsNarrowing(t *testing.T) {
	dir := holdsDir(t)
	bare := evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(403)}
	export, _ := refusedWorld(t, "orchard-export", northAccount, bare)
	docs, _ := refusedWorld(t, "orchard-docs", southAccount, bare)
	holdsTick(t, export, dir, t0)
	holdsTick(t, docs, dir, t0.Add(time.Minute))
	if n, err := accounts.NarrowProviderRestriction(dir, "claude-code", northAccount); err != nil || n.Narrowed || n.Verdict != decide.NarrowSeveralAccounts {
		t.Fatalf("%+v %v", n, err)
	}
}
