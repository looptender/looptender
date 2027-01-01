package bb

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

func TestALimitWithNoWindowResetOrModelIsMarked(t *testing.T) {
	now := time.Date(2030, 11, 25, 0, 0, 0, 0, time.UTC)
	const requested = `{"type":"client/turn/requested","data":{"requestId":"creq_example","execution":{"model":"claude-example-large"}}}`
	limit := func(status, key string, reset time.Time) string {
		ms := int64(0)
		if !reset.IsZero() {
			ms = reset.UnixMilli()
		}
		return fmt.Sprintf(`{"type":"provider/rateLimits/updated","data":{"providerThreadId":"p1","rateLimits":{"providerId":"claude-code","status":%q,"reachedReason":%q,"windows":[{"providerKey":%q,"status":%q,"resetsAtMs":%d}]}}}`, status, key, key, status, ms)
	}
	failed := providerError("rate-limit", 429, "rate_limit_event", nil)
	for name, c := range map[string]struct {
		status string
		log    []string
		want   bool
	}{
		"nothing but the error":                {"error", []string{requested, turnStarted, failed, turnFailed}, true},
		"another window reads allowed later":   {"error", []string{requested, turnStarted, failed, turnFailed, limit("allowed", "seven_day", now.Add(time.Hour))}, true},
		"an earlier turn's limit has reset":    {"error", []string{limit("blocked", "seven_day", now.Add(-time.Hour)), requested, turnStarted, failed}, true},
		"an unlisted window with no reset":     {"error", []string{requested, turnStarted, limit("blocked", "example_monthly", time.Time{}), failed}, true},
		"control: a reset ahead":               {"error", []string{requested, turnStarted, limit("blocked", "example_monthly", now.Add(time.Hour)), failed}, false},
		"control: this turn's limit has reset": {"error", []string{requested, turnStarted, limit("blocked", "seven_day", now.Add(-time.Hour)), failed}, false},
		"control: all models with no reset":    {"error", []string{requested, turnStarted, limit("blocked", "seven_day", time.Time{}), failed}, false},
		"control: a newer request":             {"error", []string{requested, turnStarted, failed, requested}, false},
		"control: overloaded":                  {"error", []string{requested, turnStarted, providerError("overloaded", 529, "overloaded_error", nil)}, false},
		"control: a restriction with 429":      {"error", []string{requested, turnStarted, providerError("rate-limit", 429, "billing_error", nil)}, false},
		"control: an unknown error":            {"error", []string{requested, turnStarted, providerError("unknown", nil, "example_new_code", nil)}, false},
		"control: the thread is idle":          {"idle", []string{requested, turnStarted, failed}, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"`+c.status+`"}}`, "["+strings.Join(c.log, ",")+"]", false)
			a.CheckAt(now)
			obs, err := a.Observe(context.Background())
			if err != nil || obs.NoResetLimit != c.want || c.want && (obs.ErrorClass != decide.ErrRateLimit || obs.TurnModel != "claude-example-large" || obs.ErrorTurn == "") {
				t.Fatalf("%+v %v", obs, err)
			}
		})
	}
}
