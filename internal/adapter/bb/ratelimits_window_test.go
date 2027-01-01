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
	blocked, at, w, _ := rateLimits(raw)
	if !blocked || !at.Equal(time.UnixMilli(1795813200000)) || w.Key != "seven_day" || w.Label != "Weekly limit" || w.Reason != "seven_day" || w.Kind() != "weekly" {
		t.Fatalf("%v %v %+v", blocked, at, w)
	}
	if blocked, _, w, _ := rateLimits([]byte(`{"rateLimits":{"status":"allowed","windows":[{"providerKey":"seven_day","status":"allowed","resetsAtMs":1}]}}`)); blocked || w.Known() {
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
		"a later turn on another":   {"idle", []string{requested("claude-example-large"), turnStarted, limit("blocked"), failed, requested("claude-example-small"), turnStarted}, "", "claude-example-small", decide.LimitWindow{}},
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

func TestABlockedReadingOfAnotherModelDoesNotLimitTheModelInUse(t *testing.T) {
	now := time.Date(2030, 11, 25, 0, 0, 0, 0, time.UTC)
	reset := now.Add(40 * time.Hour)
	requested := func(model string) string {
		return fmt.Sprintf(`{"type":"client/turn/requested","data":{"requestId":"creq_example","execution":{"model":%q}}}`, model)
	}
	blocked := func(key string) string {
		return fmt.Sprintf(`{"type":"provider/rateLimits/updated","data":{"providerThreadId":"p1","rateLimits":{"providerId":"claude-code","status":"blocked","windows":[{"providerKey":%q,"label":"Example","status":"blocked","resetsAtMs":%d}],"reachedReason":%q}}}`, key, reset.UnixMilli(), key)
	}
	const large, small, oneModel = "claude-example-large", "claude-example-small", "seven_day_example"
	unknown := `{"type":"system/error","data":{"code":"example_new_code"}}`
	for name, c := range map[string]struct {
		status string
		log    []string
		class  decide.ErrorClass
		reset  bool
	}{
		"the model that reached it":           {"idle", []string{requested(large), turnStarted, blocked(oneModel)}, decide.ErrRateLimit, true},
		"another model, idle":                 {"idle", []string{requested(large), turnStarted, blocked(oneModel), requested(small), turnStarted}, decide.ErrNone, false},
		"another model, unknown error":        {"error", []string{requested(large), turnStarted, blocked(oneModel), requested(small), turnStarted, unknown}, decide.ErrUnknown, false},
		"another model reaches one too":       {"idle", []string{requested(large), turnStarted, blocked(oneModel), requested(small), turnStarted, blocked(oneModel)}, decide.ErrRateLimit, true},
		"a limit on every model of the login": {"idle", []string{requested(large), turnStarted, blocked("seven_day"), requested(small), turnStarted}, decide.ErrRateLimit, true},
		"the same model, larger context":      {"idle", []string{requested(large), turnStarted, blocked(oneModel), requested(large + "[1m]"), turnStarted}, decide.ErrRateLimit, true},
		"no model named":                      {"idle", []string{turnStarted, blocked(oneModel), requested(small), turnStarted}, decide.ErrRateLimit, true},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newFake(`{"thread":{"status":"`+c.status+`"}}`, "["+strings.Join(c.log, ",")+"]", false)
			a.CheckAt(now)
			obs, err := a.Observe(context.Background())
			if err != nil || obs.ErrorClass != c.class || obs.ResetsAt.Equal(reset) != c.reset || (obs.State == decide.Idle) != (c.class == decide.ErrNone) {
				t.Fatalf("%s %q resets %s %v", obs.State, obs.ErrorClass, obs.ResetsAt, err)
			}
		})
	}
}

func TestAReadingThatAlsoCoversTheNewModelStillLimitsIt(t *testing.T) {
	now := time.Date(2030, 11, 25, 0, 0, 0, 0, time.UTC)
	soon, late := now.Add(3*time.Hour), now.Add(40*time.Hour)
	requested := func(model string) string {
		return fmt.Sprintf(`{"type":"client/turn/requested","data":{"requestId":"creq_example","execution":{"model":%q}}}`, model)
	}
	window := func(key string, reset time.Time) string {
		return fmt.Sprintf(`{"providerKey":%q,"label":"Example","status":"blocked","resetsAtMs":%d}`, key, reset.UnixMilli())
	}
	blocked := func(windows ...string) string {
		return `{"type":"provider/rateLimits/updated","data":{"providerThreadId":"p1","rateLimits":{"providerId":"claude-code","status":"blocked","windows":[` + strings.Join(windows, ",") + `]}}}`
	}
	for name, c := range map[string]struct {
		limit, next string
		reset       time.Time
		window      string
	}{
		"a window of the model's family":         {blocked(window("seven_day_opus", late)), "claude-opus-example-2", late, "seven_day_opus"},
		"another family":                         {blocked(window("seven_day_opus", late)), "claude-sonnet-example", time.Time{}, ""},
		"one model's window and the whole login": {blocked(window("seven_day_opus", late), window("five_hour", soon)), "claude-sonnet-example", soon, "five_hour"},
		"a window the provider gave no name":     {blocked(window("", late)), "claude-sonnet-example", time.Time{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			log := []string{requested("claude-opus-example-1"), turnStarted, c.limit, requested(c.next), turnStarted}
			a, _ := newFake(`{"thread":{"status":"idle"}}`, "["+strings.Join(log, ",")+"]", false)
			a.CheckAt(now)
			obs, err := a.Observe(context.Background())
			if err != nil || !obs.ResetsAt.Equal(c.reset) || obs.LimitWindow.Key != c.window || (obs.ErrorClass == decide.ErrRateLimit) != !c.reset.IsZero() {
				t.Fatalf("%s %q resets %s window %+v %v", obs.State, obs.ErrorClass, obs.ResetsAt, obs.LimitWindow, err)
			}
		})
	}
}
