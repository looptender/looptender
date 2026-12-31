package bb

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestRateLimitsKeepTheWindow(t *testing.T) {
	raw := []byte(`{"providerThreadId":"x","rateLimits":{"kind":"subscription-window","providerId":"claude-code","reachedReason":"seven_day","status":"blocked",
		"windows":[{"label":"5-hour limit","providerKey":"five_hour","resetsAtMs":1795000000000,"status":"blocked"},{"label":"Weekly limit","providerKey":"seven_day","resetsAtMs":1795813200000,"status":"blocked"}]}}`)
	blocked, at, w := rateLimits(raw)
	if !blocked || !at.Equal(time.UnixMilli(1795813200000)) || w.Key != "seven_day" || w.Label != "Weekly limit" || w.Reason != "seven_day" || w.Kind() != "weekly" {
		t.Fatalf("%v %v %+v", blocked, at, w)
	}
	if blocked, _, w := rateLimits([]byte(`{"rateLimits":{"status":"allowed","windows":[{"providerKey":"seven_day","status":"allowed","resetsAtMs":1}]}}`)); blocked || w.Known() {
		t.Fatalf("allowed read as blocked: %+v", w)
	}
}

func TestALimitThatNamesNoModelKeepsTheModelOfTheTurnThatReachedIt(t *testing.T) {
	now := time.Date(2030, 11, 25, 0, 0, 0, 0, time.UTC)
	requested := func(model string) string {
		return fmt.Sprintf(`{"type":"client/turn/requested","data":{"requestId":"creq_example","execution":{"model":%q}}}`, model)
	}
	limit := func(status string) string {
		return fmt.Sprintf(`{"type":"provider/rateLimits/updated","data":{"providerThreadId":"p1","rateLimits":{"providerId":"claude-code","status":%q,"kind":"subscription-window",
			"windows":[{"providerKey":"seven_day_overage_included","label":"Weekly included overage","status":%q,"resetsAtMs":%d}],
			"reachedReason":"seven_day_overage_included","overageStatus":"rejected","overageReason":"org_level_disabled"}}}`, status, status, now.Add(40*time.Hour).UnixMilli())
	}
	failed := providerError("rate-limit", 429, "rate_limit_event", nil)
	unlisted := decide.LimitWindow{Key: "seven_day_overage_included", Label: "Weekly included overage", Reason: "seven_day_overage_included"}
	for name, c := range map[string]struct {
		status      string
		log         []string
		limit, turn string
		window      decide.LimitWindow
	}{
		"the failed turn":           {"error", []string{requested("claude-example-large"), turnStarted, limit("blocked"), failed}, "claude-example-large", "claude-example-large", unlisted},
		"a later turn on another":   {"idle", []string{requested("claude-example-large"), turnStarted, limit("blocked"), failed, requested("claude-example-small"), turnStarted}, "claude-example-large", "claude-example-small", unlisted},
		"no model in the request":   {"error", []string{`{"type":"client/turn/requested","data":{"requestId":"creq_example"}}`, turnStarted, limit("blocked"), failed}, "", "", unlisted},
		"control: the limit lifted": {"idle", []string{requested("claude-example-large"), turnStarted, limit("blocked"), limit("allowed")}, "", "claude-example-large", decide.LimitWindow{}},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"`+c.status+`"}}`, "["+strings.Join(c.log, ",")+"]", false)
			a.CheckAt(now)
			obs, err := a.Observe(context.Background())
			if err != nil || obs.LimitModel != c.limit || obs.TurnModel != c.turn || obs.LimitWindow != c.window {
				t.Fatalf("limit model %q turn model %q window %+v %v", obs.LimitModel, obs.TurnModel, obs.LimitWindow, err)
			}
		})
	}
}
