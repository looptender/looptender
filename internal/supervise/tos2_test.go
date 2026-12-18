package supervise

import (
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

func TestTOS2AccountCategoriesHoldAndNeverFailOver(t *testing.T) {
	for _, tc := range []struct {
		name       string
		codes      []string
		failoverOn []string
		wantClass  decide.ErrorClass
		wantReason string
	}{
		{
			name:       "account_on_hold",
			codes:      []string{"account_on_hold"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
		{
			name:       "account_on_hold paired with 429",
			codes:      []string{"rate-limit", "429", "account_on_hold"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
		{
			name:       "oauth_org_not_allowed paired with 429",
			codes:      []string{"rate-limit", "429", "oauth_org_not_allowed"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
		{
			name:       "billing_error on subscription",
			codes:      []string{"billing_error"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
		{
			name:       "billing_error paired with 429 on subscription",
			codes:      []string{"rate-limit", "429", "billing_error"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
		{
			name:       "authentication_failed with default failover_on",
			codes:      []string{"authentication_failed"},
			failoverOn: []string{"rate_limit"},
			wantClass:  decide.ErrAuth,
			wantReason: "auth error",
		},
		{
			name:       "authentication_failed paired with 429 with default failover_on",
			codes:      []string{"rate-limit", "429", "authentication_failed"},
			failoverOn: []string{"rate_limit"},
			wantClass:  decide.ErrAuth,
			wantReason: "auth error",
		},
		{
			name:       "authentication_failed paired with 403",
			codes:      []string{"unauthorized", "403", "authentication_failed"},
			failoverOn: []string{"rate_limit", "auth", "overloaded", "network"},
			wantClass:  decide.ErrRestricted,
			wantReason: decide.RestrictedReason,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			class := adapter.Classify(tc.codes...)
			if class != tc.wantClass {
				t.Fatalf("Classify(%v) = %s, want %s", tc.codes, class, tc.wantClass)
			}
			w, p := declinedWorld(t, class)
			w.cfg.Loop.Errors.FailoverOn = tc.failoverOn
			res := runTick(t, w, t0)
			if res.Action != "await_user" || res.Reason != tc.wantReason || res.Handoff != nil || res.Target != "primary" || len(p.sent) != 0 {
				t.Fatalf("got %+v sent=%v, want await_user (%q) on primary", res, p.sent, tc.wantReason)
			}
			touched(t, w)
		})
	}
}

func TestTOS2BillingErrorOnMeteredRouteHoldsAndNeverFailsOver(t *testing.T) {
	t.Run("billing_error with 402 holds as restricted", func(t *testing.T) {
		w, f := newMeteredFirst(t)
		w.check(t, t0)
		f.cost, f.ended = dollars(0), t0.Add(time.Minute)
		f.obs = decide.Observation{
			State:      decide.Error,
			ErrorClass: adapter.Classify("402", "billing_error"),
			Evidence:   evidence.Detail{Source: "claude_result", Code: "billing_error", HTTPStatus: evidence.Number(402)},
		}
		res := w.check(t, t0.Add(2*time.Minute))
		if res.Action != "await_user" || res.Reason != decide.RestrictedReason || res.ErrorClass != string(decide.ErrRestricted) || res.Handoff != nil {
			t.Fatalf("%+v", res)
		}
	})
	t.Run("402 alone on metered route still holds as spend", func(t *testing.T) {
		w, f := newMeteredFirst(t)
		w.check(t, t0)
		f.cost, f.ended = dollars(0), t0.Add(time.Minute)
		f.obs = decide.Observation{
			State:      decide.Error,
			ErrorClass: adapter.Classify("402"),
			Evidence:   evidence.Detail{Source: "claude_result", HTTPStatus: evidence.Number(402)},
		}
		res := w.check(t, t0.Add(2*time.Minute))
		if res.Action != "await_user" || res.Reason != decide.SpendClassReason || res.ErrorClass != string(decide.ErrSpend) || res.Handoff != nil {
			t.Fatalf("%+v", res)
		}
	})
}
