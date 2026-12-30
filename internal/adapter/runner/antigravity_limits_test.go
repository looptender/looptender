package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const acpModelOptions = `"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"},{"id":"thought_level","currentValue":"high"}]`

func acpOpenedGate(t *testing.T, want AntigravityACPSettings, open string) (*AntigravityACPGate, error) {
	t.Helper()
	g, err := NewAntigravityACPGateWith("", want)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Initialize(); err != nil {
		t.Fatal(err)
	}
	acpTestReceive(t, g, acpInitResponse)
	if _, err := g.OpenSession(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	_, err = g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-open","result":{"sessionId":"` + acpFixtureSession + `",` + open + `}}`))
	return g, err
}

func TestAntigravityACPGateSetsModelAndEffortExactly(t *testing.T) {
	g, err := acpOpenedGate(t, AntigravityACPSettings{Model: "gemini-4-neon", Effort: "medium"}, acpModelOptions)
	if err != nil || g.phase != "configuring" {
		t.Fatalf("phase %s err %v", g.phase, err)
	}
	frame, err := g.Configure()
	if err != nil || !strings.Contains(string(frame), `"method":"session/set_config_option"`) || !strings.Contains(string(frame), `"configId":"model","sessionId":"`+acpFixtureSession+`","value":"gemini-4-neon"`) {
		t.Fatalf("model frame %s %v", frame, err)
	}
	if _, err := g.Prompt("too early"); err == nil {
		t.Fatal("prompted before the model was confirmed")
	}
	g, _ = acpOpenedGate(t, AntigravityACPSettings{Model: "gemini-4-neon", Effort: "medium"}, acpModelOptions)
	_, _ = g.Configure()
	acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-neon"},{"id":"thought_level","currentValue":"high"}]}}`)
	frame, err = g.Configure()
	if err != nil || !strings.Contains(string(frame), `"configId":"thought_level"`) {
		t.Fatalf("effort frame %s %v", frame, err)
	}
	acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-neon"},{"id":"thought_level","currentValue":"medium"}]}}`)
	if g.phase != "ready" || g.Outcome().Model != "gemini-4-neon" {
		t.Fatalf("phase %s outcome %+v", g.phase, g.Outcome())
	}
	if _, err := g.Prompt("fictional task"); err != nil {
		t.Fatal(err)
	}
}

func TestAntigravityACPGateSkipsOptionsAlreadySet(t *testing.T) {
	g, err := acpOpenedGate(t, AntigravityACPSettings{Model: "gemini-4-carbon", Effort: "high"}, acpModelOptions)
	if err != nil || g.phase != "ready" || g.Outcome().Model != "gemini-4-carbon" {
		t.Fatalf("phase %s err %v", g.phase, err)
	}
}

func TestAntigravityACPGateFailsClosedOnModel(t *testing.T) {
	for name, tc := range map[string]struct {
		want    AntigravityACPSettings
		open    string
		reply   string
		blocked bool
	}{
		"model not reported":        {open: `"configOptions":[]`},
		"no config options":         {open: `"modes":{}`},
		"opus default":              {open: `"configOptions":[{"id":"model","currentValue":"claude-opus-5-5"}]`, blocked: true},
		"opus default with effort":  {want: AntigravityACPSettings{Effort: "low"}, open: `"configOptions":[{"id":"model","currentValue":"claude-opus-5-5"},{"id":"thought_level","currentValue":"low"}]`, blocked: true},
		"model change not echoed":   {want: AntigravityACPSettings{Model: "gemini-4-neon"}, open: acpModelOptions, reply: `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"}]}}`},
		"model change refused":      {want: AntigravityACPSettings{Model: "gemini-4-neon"}, open: acpModelOptions, reply: `{"jsonrpc":"2.0","id":"keepgoing-config","error":{"code":-32602,"message":"fictional unknown model"}}`},
		"duplicate option":          {open: `"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"},{"id":"model","currentValue":"gemini-4-neon"}]`},
		"model changed to opus":     {want: AntigravityACPSettings{Effort: "low"}, open: acpModelOptions, reply: `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"claude-opus-5-5"},{"id":"thought_level","currentValue":"low"}]}}`, blocked: true},
		"unreadable model value":    {open: `"configOptions":[{"id":"model","currentValue":"Gemini 4 Carbon"}]`},
		"model value of wrong type": {open: `"configOptions":[{"id":"model","currentValue":7}]`},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := acpOpenedGate(t, tc.want, tc.open)
			if err == nil && tc.reply != "" {
				if _, cerr := g.Configure(); cerr != nil {
					t.Fatal(cerr)
				}
				_, err = g.Receive([]byte(tc.reply))
			}
			if err == nil {
				t.Fatalf("accepted: phase %s", g.phase)
			}
			if b, perr := g.Prompt("fictional task"); perr == nil || b != nil {
				t.Fatal("prompt allowed after a model failure")
			}
			out := g.End()
			if !out.Failed || out.TurnReturned || out.ModelBlocked != tc.blocked {
				t.Fatalf("outcome %+v", out)
			}
		})
	}
}

func TestAntigravityACPGateKeepsTheConfiguredModel(t *testing.T) {
	want := AntigravityACPSettings{Model: "gemini-4-neon", Effort: "medium"}
	update := func(model string) string {
		return `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"config_option_update","configOptions":[{"id":"model","currentValue":"` + model + `"}]}}}`
	}
	t.Run("an effort reply that reports another model", func(t *testing.T) {
		g, _ := acpOpenedGate(t, want, acpModelOptions)
		_, _ = g.Configure()
		acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-neon"},{"id":"thought_level","currentValue":"high"}]}}`)
		_, _ = g.Configure()
		if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-carbon"},{"id":"thought_level","currentValue":"medium"}]}}`)); err == nil {
			t.Fatalf("accepted a model change: phase %s", g.phase)
		}
		if _, err := g.Prompt("fictional task"); err == nil {
			t.Fatal("prompted on the wrong model")
		}
	})
	t.Run("a model update before the model is set", func(t *testing.T) {
		g, _ := acpOpenedGate(t, want, acpModelOptions)
		acpTestReceive(t, g, update("gemini-4-ion"))
		_, _ = g.Configure()
		acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"model","currentValue":"gemini-4-neon"}]}}`)
		_, _ = g.Configure()
		acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-config","result":{"configOptions":[{"id":"thought_level","currentValue":"medium"}]}}`)
		if g.phase != "ready" || g.Outcome().Model != "gemini-4-neon" {
			t.Fatalf("phase %s outcome %+v", g.phase, g.Outcome())
		}
	})
	for name, model := range map[string]string{"another model": "gemini-4-carbon", "an opus model": "claude-opus-5-5"} {
		t.Run(name+" while prompting", func(t *testing.T) {
			g, _ := acpOpenedGate(t, AntigravityACPSettings{Model: "gemini-4-carbon", Effort: "high"}, acpModelOptions)
			acpTestReceive(t, g, update("gemini-4-carbon"))
			if _, err := g.Prompt("fictional task"); err != nil {
				t.Fatal(err)
			}
			if model == "gemini-4-carbon" {
				model = "gemini-4-neon"
			}
			if _, err := g.Receive([]byte(update(model))); err == nil {
				t.Fatal("accepted a model change mid-turn")
			}
			if out := g.End(); !out.Failed || out.TurnReturned || out.ModelBlocked != (model == "claude-opus-5-5") {
				t.Fatalf("outcome %+v", out)
			}
		})
	}
	t.Run("an unreadable update", func(t *testing.T) {
		g, _ := acpOpenedGate(t, AntigravityACPSettings{}, acpModelOptions)
		if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"config_option_update","configOptions":7}}}`)); err == nil {
			t.Fatal("accepted an unreadable update")
		}
	})
}

func TestAntigravityACPGateRefusesOpusSettings(t *testing.T) {
	for _, want := range []AntigravityACPSettings{{Model: "claude-opus-5-5"}, {Model: "Claude-Opus"}, {Model: "bad value"}, {Effort: "very high"}} {
		if _, err := NewAntigravityACPGateWith("", want); err == nil {
			t.Fatalf("accepted %+v", want)
		}
	}
}

func TestAntigravityACPGateRecordsRefusal(t *testing.T) {
	for reason, refused := range map[string]bool{"refusal": true, "end_turn": false, "max_tokens": false, "cancelled": false} {
		g := acpTestGate(t, "")
		acpTestReceive(t, g, `{"jsonrpc":"2.0","id":"keepgoing-prompt","result":{"stopReason":"`+reason+`"}}`)
		if out := g.End(); out.Refused != refused || (refused && out.TurnReturned) {
			t.Fatalf("%s: %+v", reason, out)
		}
	}
}

func TestAntigravityFamilyLimit(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	soon, later, past := now.Add(time.Hour), now.Add(72*time.Hour), now.Add(-time.Minute)
	all := func(g5, gw, p5, pw float64, r5, rw time.Time) []AntigravityUsageBucket {
		return []AntigravityUsageBucket{{"gemini-5h", g5, r5}, {"gemini-weekly", gw, rw}, {"3p-5h", p5, r5}, {"3p-weekly", pw, rw}}
	}
	for name, tc := range map[string]struct {
		buckets []AntigravityUsageBucket
		family  string
		blocked bool
		reset   time.Time
		key     string
	}{
		"room everywhere":             {all(0.5, 0.5, 0.5, 0.5, soon, later), "gemini", false, time.Time{}, ""},
		"gemini 5h spent":             {all(0, 0.5, 1, 1, soon, later), "gemini", true, soon, "five_hour"},
		"gemini 5h spent, 3p route":   {all(0, 0.5, 1, 1, soon, later), "3p", false, time.Time{}, ""},
		"3p weekly spent":             {all(1, 1, 0.4, 0, soon, later), "3p", true, later, "seven_day"},
		"both 3p windows spent":       {all(1, 1, 0, 0, soon, later), "3p", true, later, "seven_day"},
		"almost spent is not spent":   {all(0.0001, 0.5, 1, 1, soon, later), "gemini", false, time.Time{}, ""},
		"spent but reset passed":      {all(0, 0.5, 1, 1, past, later), "gemini", false, time.Time{}, ""},
		"spent without a reset time":  {all(0, 0.5, 1, 1, time.Time{}, later), "gemini", false, time.Time{}, ""},
		"unknown family":              {all(0, 0, 0, 0, soon, later), "", false, time.Time{}, ""},
		"unlisted bucket is not used": {[]AntigravityUsageBucket{{"gemini-daily", 0, soon}}, "gemini", false, time.Time{}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := AntigravityFamilyLimit(tc.buckets, tc.family, now)
			if r.Spent != tc.blocked || !r.Resets.Equal(tc.reset) || r.Window.Key != tc.key {
				t.Fatalf("got %+v", r)
			}
		})
	}
}

func TestAntigravityRunnerReadsUsageOnceAfterAPromptErrorAndNeverInfersALimit(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}, {"gemini-weekly", 0.6, reset.Add(48 * time.Hour)}, {"3p-5h", 0, reset}, {"3p-weekly", 0, reset}}
	room := []AntigravityUsageBucket{{"gemini-5h", 0.2, reset}, {"gemini-weekly", 0.6, reset}}
	for name, tc := range map[string]struct {
		mode    string
		usage   []AntigravityUsageBucket
		readErr error
		class   decide.ErrorClass
		reads   int
		shown   bool
	}{
		"prompt error at a spent window":      {"prompt-error", spent, nil, decide.ErrUnknown, 1, true},
		"prompt error with room":              {"prompt-error", room, nil, decide.ErrUnknown, 1, false},
		"usage unavailable":                   {"prompt-error", nil, errors.New("fictional"), decide.ErrUnknown, 1, false},
		"crash at a spent window":             {"exit-early", spent, nil, decide.ErrUnknown, 0, false},
		"nonzero exit at a spent window":      {"nonzero", spent, nil, decide.ErrUnknown, 0, false},
		"max_tokens at a spent window":        {"max_tokens", spent, nil, decide.ErrUnknown, 0, false},
		"max_turn_requests at a spent window": {"max_turn_requests", spent, nil, decide.ErrUnknown, 0, false},
		"cancelled at a spent window":         {"cancelled", spent, nil, decide.ErrUnknown, 0, false},
		"error after a held permission":       {"permission-error", spent, nil, decide.ErrUnknown, 0, false},
		"refusal at a spent window":           {"refusal", spent, nil, decide.ErrRefused, 0, false},
		"opus default at a spent window":      {"opus-default", spent, nil, decide.ErrUnknown, 0, false},
		"garbage before a model is known":     {"garbage", spent, nil, decide.ErrUnknown, 0, false},
		"returned turn":                       {"ok", spent, nil, decide.ErrNone, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAntigravityWorld(t, tc.mode, false)
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return tc.usage, tc.readErr
			}
			w.send(t, "fictional task")
			waitFor(t, w.a.dir, Finished)
			var obs decide.Observation
			for i := 0; i < 3; i++ {
				obs = w.observe(t)
			}
			if obs.ErrorClass != tc.class || reads != tc.reads {
				t.Fatalf("class %s reads %d: %+v", obs.ErrorClass, reads, obs)
			}
			if !obs.ResetsAt.IsZero() {
				t.Fatalf("a reset would let the loop wait or hand off: %+v", obs)
			}
			shown := obs.Evidence.Source == "antigravity_usage" && obs.Evidence.Code == "usage_limit_reached" && obs.LimitWindow.Key == "five_hour"
			if shown != tc.shown {
				t.Fatalf("usage evidence shown %v: %+v", shown, obs)
			}
			if tc.mode == "opus-default" {
				if obs.Evidence.Source != "antigravity_acp" || obs.Evidence.Code != "model_not_allowed" {
					t.Fatalf("Opus block not shown: %+v", obs.Evidence)
				}
				for _, e := range w.events(t) {
					if e["event"] == "prompt" {
						t.Fatal("prompted an Opus session")
					}
				}
			}
		})
	}
}

func TestAntigravityUsageCheckIsBoundedAfterTheFailure(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}}
	for name, tc := range map[string]struct {
		ended time.Time
		reads int
	}{
		"just failed":       {time.Now().Add(-time.Second), 1},
		"failed long ago":   {time.Now().Add(-antigravityUsageCheckWait - time.Minute), 0},
		"failure in future": {time.Now().Add(time.Hour), 0},
	} {
		t.Run(name, func(t *testing.T) {
			dir := Dir(t.TempDir())
			facts := antigravityFacts{turn: "fictional-turn", model: "gemini-4-neon", promptError: true, errorCode: -32603, endedAt: tc.ended}
			if err := dir.saveAntigravityFacts(facts); err != nil {
				t.Fatal(err)
			}
			got, ok := dir.antigravityFacts("fictional-turn")
			if !ok || got.errorCode != -32603 || !got.promptError || got.endedAt.UnixMilli() != tc.ended.UnixMilli() {
				t.Fatalf("facts %+v %v", got, ok)
			}
			reads := 0
			a := &Antigravity{cfg: AntigravityConfig{ReadUsage: func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return spent, nil
			}}}
			for i := 0; i < 3; i++ {
				check, ok := a.usageAfterPromptError(context.Background(), dir, got)
				if ok != (tc.reads == 1) || (ok && (!check.spent || !check.readAt.After(got.endedAt))) {
					t.Fatalf("check %+v %v", check, ok)
				}
			}
			if reads != tc.reads {
				t.Fatalf("reads %d", reads)
			}
		})
	}
	t.Run("a claimed read that never finished is not repeated", func(t *testing.T) {
		dir := Dir(t.TempDir())
		facts := antigravityFacts{turn: "fictional-turn", model: "gemini-4-neon", promptError: true, endedAt: time.Now().Add(-time.Second)}
		if _, err := dir.saveAntigravityUsageCheck(antigravityUsageClaimName, antigravityUsageCheck{turn: facts.turn, readAt: time.Now()}); err != nil {
			t.Fatal(err)
		}
		a := &Antigravity{cfg: AntigravityConfig{ReadUsage: func(context.Context) ([]AntigravityUsageBucket, error) {
			t.Fatal("read again")
			return nil, nil
		}}}
		if _, ok := a.usageAfterPromptError(context.Background(), dir, facts); ok {
			t.Fatal("used an unfinished read")
		}
	})
}

func TestAntigravityRunnerSetsConfiguredModelEachTurn(t *testing.T) {
	w := newAntigravityWorld(t, "ok", false)
	w.a.cfg.Model, w.a.cfg.Effort = "gemini-4-neon", "medium"
	for i := 0; i < 2; i++ {
		w.send(t, "fictional task")
		waitFor(t, w.a.dir, Finished)
		if obs := w.observe(t); obs.State != decide.Idle {
			t.Fatalf("turn %d: %+v", i, obs)
		}
	}
	var configs []string
	for _, e := range w.events(t) {
		if e["event"] == "config" {
			configs = append(configs, e["id"].(string)+"="+e["value"].(string))
		}
	}
	if strings.Join(configs, ",") != "model=gemini-4-neon,thought_level=medium,model=gemini-4-neon,thought_level=medium" {
		t.Fatalf("config requests %v", configs)
	}
}

func TestAntigravityRunnerTakesACPQuotaExceededAsALimitWithoutAUsageRead(t *testing.T) {
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, time.Now().Add(time.Hour)}}
	for name, tc := range map[string]struct {
		mode         string
		class        decide.ErrorClass
		reset        bool
		resetUnknown bool
		code         string
	}{
		"quota exceeded with a future reset":                {"quota-exceeded", decide.ErrRateLimit, true, false, "quota_exceeded"},
		"quota exceeded with a past reset":                  {"quota-exceeded-past", decide.ErrRateLimit, false, true, "quota_exceeded"},
		"quota exceeded with no data":                       {"quota-exceeded-bare", decide.ErrRateLimit, false, true, "quota_exceeded"},
		"a quota snapshot then a clean turn":                {"quota-snapshot", decide.ErrNone, false, false, ""},
		"an internal error stays unknown":                   {"prompt-error", decide.ErrUnknown, false, false, "usage_limit_reached"},
		"-32003 without the quota capability stays unknown": {"private-32003", decide.ErrUnknown, false, false, "usage_limit_reached"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newAntigravityWorld(t, tc.mode, false)
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return spent, nil
			}
			started := time.Now()
			w.send(t, "fictional task")
			waitFor(t, w.a.dir, Finished)
			var obs decide.Observation
			for i := 0; i < 3; i++ {
				obs = w.observe(t)
			}
			if obs.ErrorClass != tc.class || obs.ResetUnknown != tc.resetUnknown {
				t.Fatalf("class %s resetUnknown %v: %+v", obs.ErrorClass, obs.ResetUnknown, obs)
			}
			if tc.reset != !obs.ResetsAt.IsZero() || (tc.reset && (!obs.ResetsAt.After(started.Add(2*time.Hour)) || obs.ResetsAt.After(started.Add(4*time.Hour)))) {
				t.Fatalf("reset %v: %+v", obs.ResetsAt, obs)
			}
			if tc.class != decide.ErrNone && obs.Evidence.Code != tc.code {
				t.Fatalf("evidence %+v", obs.Evidence)
			}
			if tc.class == decide.ErrRateLimit && (reads != 0 || obs.Evidence.Source != "antigravity_acp") {
				t.Fatalf("a structured quota error must not need a usage read: reads %d, %+v", reads, obs)
			}
		})
	}
}

func TestAntigravityFactsKeepAQuotaResetOnlyForQuotaExceeded(t *testing.T) {
	ended := time.Now().Add(-time.Minute).Truncate(time.Millisecond)
	reset := time.Now().Add(time.Hour).UTC().Truncate(time.Millisecond)
	for name, tc := range map[string]struct {
		facts   antigravityFacts
		limited bool
		want    time.Time
	}{
		"quota exceeded":                {antigravityFacts{turn: "fictional-turn", promptError: true, errorCode: acpQuotaExceededCode, endedAt: ended, quotaExceeded: true, quotaResetsAt: reset}, true, reset},
		"quota exceeded no time":        {antigravityFacts{turn: "fictional-turn", promptError: true, errorCode: acpQuotaExceededCode, endedAt: ended, quotaExceeded: true}, true, time.Time{}},
		"-32003 without the capability": {antigravityFacts{turn: "fictional-turn", promptError: true, errorCode: acpQuotaExceededCode, endedAt: ended, quotaResetsAt: reset}, false, time.Time{}},
		"another error":                 {antigravityFacts{turn: "fictional-turn", promptError: true, errorCode: -32603, endedAt: ended, quotaExceeded: true, quotaResetsAt: reset}, false, time.Time{}},
		"no prompt error":               {antigravityFacts{turn: "fictional-turn", errorCode: acpQuotaExceededCode, endedAt: ended, quotaExceeded: true, quotaResetsAt: reset}, false, time.Time{}},
	} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			if err := d.saveAntigravityFacts(tc.facts); err != nil {
				t.Fatal(err)
			}
			got, ok := d.antigravityFacts("fictional-turn")
			if !ok || got.quotaExceeded != tc.limited || !got.quotaResetsAt.Equal(tc.want) {
				t.Fatalf("facts %+v ok %v, want limited %v reset %v", got, ok, tc.limited, tc.want)
			}
		})
	}
	base := fmt.Sprintf(`"version":1,"turn":"fictional-turn","model":"","refused":false,"modelBlocked":false,"endedAtMs":%d`, ended.UnixMilli())
	for name, tc := range map[string]struct {
		body string
		ok   bool
	}{
		"an earlier build's eight fields":      {base + `,"promptError":true,"errorCode":-32003`, true},
		"quota exceeded with a reset":          {base + fmt.Sprintf(`,"promptError":true,"errorCode":-32003,"quotaExceeded":true,"resetsAtMs":%d`, reset.UnixMilli()), true},
		"quota exceeded with no reset":         {base + `,"promptError":true,"errorCode":-32003,"quotaExceeded":true,"resetsAtMs":0`, true},
		"a negative reset":                     {base + `,"promptError":true,"errorCode":-32003,"quotaExceeded":true,"resetsAtMs":-1`, false},
		"a reset without quota exceeded":       {base + fmt.Sprintf(`,"promptError":true,"errorCode":-32003,"quotaExceeded":false,"resetsAtMs":%d`, reset.UnixMilli()), false},
		"quota exceeded on another error":      {base + `,"promptError":true,"errorCode":-32603,"quotaExceeded":true,"resetsAtMs":0`, false},
		"quota exceeded with no prompt error":  {base + `,"promptError":false,"errorCode":0,"quotaExceeded":true,"resetsAtMs":0`, false},
		"a ninth field alone":                  {base + fmt.Sprintf(`,"promptError":true,"errorCode":-32003,"resetsAtMs":%d`, reset.UnixMilli()), false},
		"an unknown ninth field":               {base + `,"promptError":true,"errorCode":-32003,"other":1`, false},
		"ten fields with an unknown one":       {base + `,"promptError":true,"errorCode":-32003,"quotaExceeded":true,"other":1`, false},
		"quota exceeded that is not a boolean": {base + `,"promptError":true,"errorCode":-32003,"quotaExceeded":1,"resetsAtMs":0`, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			if err := os.WriteFile(d.path(antigravityFactsName), []byte("{"+tc.body+"}"), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, ok := d.antigravityFacts("fictional-turn"); ok != tc.ok {
				t.Fatalf("accepted %v, want %v", ok, tc.ok)
			}
		})
	}
}

func TestAntigravityACPGateRecordsSignInNeeded(t *testing.T) {
	opening := func(t *testing.T, saved string) *AntigravityACPGate {
		t.Helper()
		g, err := NewAntigravityACPGate(saved)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := g.Initialize(); err != nil {
			t.Fatal(err)
		}
		acpTestReceive(t, g, acpInitResponse)
		if _, err := g.OpenSession(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		return g
	}
	prompting := func(t *testing.T, _ string) *AntigravityACPGate { return acpTestGate(t, "") }
	held := func(t *testing.T, _ string) *AntigravityACPGate {
		g := acpTestGate(t, "")
		if _, err := g.Receive([]byte(acpPermission("7", acpFixtureSession))); err != nil {
			t.Fatal(err)
		}
		return g
	}
	for name, tc := range map[string]struct {
		gate        func(*testing.T, string) *AntigravityACPGate
		saved, id   string
		code        int
		auth, error bool
	}{
		"new session":             {opening, "", "keepgoing-open", -32000, true, false},
		"resumed session":         {opening, acpFixtureSession, "keepgoing-open", -32000, true, false},
		"prompt":                  {prompting, "", "keepgoing-prompt", -32000, true, false},
		"another code at setup":   {opening, "", "keepgoing-open", -32603, false, false},
		"another code at prompt":  {prompting, "", "keepgoing-prompt", -32603, false, true},
		"after a held permission": {held, "", "keepgoing-prompt", -32000, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			g := tc.gate(t, tc.saved)
			frame := fmt.Sprintf(`{"jsonrpc":"2.0","id":%q,"error":{"code":%d,"message":"fictional usage limit reached 429"}}`, tc.id, tc.code)
			if _, err := g.Receive([]byte(frame)); err == nil {
				t.Fatal("an error reply did not end the exchange")
			}
			out := g.End()
			if out.AuthRequired != tc.auth || out.PromptError != tc.error || out.TurnReturned || !out.Failed || out.QuotaExceeded || out.Refused {
				t.Fatalf("%+v", out)
			}
		})
	}
}

func TestAntigravityRunnerShowsSignInNeededAndNeverMoves(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}, {"gemini-weekly", 0, reset}, {"3p-5h", 0, reset}, {"3p-weekly", 0, reset}}
	for mode, reserved := range map[string]bool{"signed-out": false, "signed-out-prompt": true} {
		t.Run(mode, func(t *testing.T) {
			w := newAntigravityWorld(t, mode, false)
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return spent, nil
			}
			w.send(t, "fictional task")
			waitFor(t, w.a.dir, Finished)
			var obs decide.Observation
			for i := 0; i < 3; i++ {
				obs = w.observe(t)
			}
			if !unknownError(obs) || obs.Evidence.Source != "antigravity_acp" || obs.Evidence.Code != "unauthenticated" {
				t.Fatalf("%+v", obs)
			}
			if reads != 0 || !obs.ResetsAt.IsZero() || obs.ResetUnknown || obs.Retrying || obs.SessionLost {
				t.Fatalf("reads %d, invented provider evidence: %+v", reads, obs)
			}
			session, err := w.a.dir.antigravitySession()
			if err != nil || (session != "") != reserved {
				t.Fatalf("saved conversation %q %v", session, err)
			}
			w.send(t, "fictional retry")
			waitFor(t, w.a.dir, Finished)
			if len(w.turns(t)) != 2 {
				t.Fatalf("turns %v", w.turns(t))
			}
		})
	}
}

func TestAntigravityFactsKeepTheEarlierShapeUnlessSignInIsNeeded(t *testing.T) {
	ended := time.Now().Add(-time.Second)
	for name, tc := range map[string]struct {
		auth   bool
		fields int
	}{"sign-in needed": {true, 11}, "anything else": {false, 10}} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			if err := d.saveAntigravityFacts(antigravityFacts{turn: "fictional-turn", model: "gemini-4-neon", endedAt: ended, authRequired: tc.auth}); err != nil {
				t.Fatal(err)
			}
			raw, err := os.ReadFile(d.path(antigravityFactsName))
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(raw, &fields); err != nil || len(fields) != tc.fields {
				t.Fatalf("%d fields %v: %s", len(fields), err, raw)
			}
			if f, ok := d.antigravityFacts("fictional-turn"); !ok || f.authRequired != tc.auth || f.model != "gemini-4-neon" {
				t.Fatalf("%+v %v", f, ok)
			}
		})
	}
	t.Run("a false flag is refused", func(t *testing.T) {
		d := Dir(t.TempDir())
		body := fmt.Sprintf(`{"version":1,"turn":"fictional-turn","model":"","refused":false,"modelBlocked":false,"promptError":false,"errorCode":0,"endedAtMs":%d,"quotaExceeded":false,"resetsAtMs":0,"authRequired":false}`, ended.UnixMilli())
		if err := os.WriteFile(d.path(antigravityFactsName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if f, ok := d.antigravityFacts("fictional-turn"); ok {
			t.Fatalf("%+v", f)
		}
	})
}

func TestAntigravityACPGateConfirmsALostConversationWithOneLoad(t *testing.T) {
	const withLoad = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}}}}`
	const withLoadCapability = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"sessionCapabilities":{"resume":{},"load":{}}}}}`
	resumeError := func(code int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":"keepgoing-open","error":{"code":%d,"message":"Session not found"}}`, code)
	}
	loadError := func(code int) string {
		return fmt.Sprintf(`{"jsonrpc":"2.0","id":"keepgoing-load","error":{"code":%d,"message":"fictional usage limit reached 429"}}`, code)
	}
	replay := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"user_message_chunk"}}}`
	var flood []string
	for i := 0; i <= antigravityACPReadyUpdateLimit; i++ {
		flood = append(flood, replay)
	}
	for name, tc := range map[string]struct {
		init, saved string
		confirm     bool
		resume      string
		after       []string
		asked, lost bool
	}{
		"load says not found":             {withLoad, acpFixtureSession, true, resumeError(-32603), []string{loadError(-32002)}, true, true},
		"load capability object":          {withLoadCapability, acpFixtureSession, true, resumeError(-32603), []string{loadError(-32002)}, true, true},
		"not found after a replay":        {withLoad, acpFixtureSession, true, resumeError(-32603), []string{replay, loadError(-32002)}, true, true},
		"resume itself says not found":    {withLoad, acpFixtureSession, true, resumeError(-32002), nil, true, false},
		"load fails another way":          {withLoad, acpFixtureSession, true, resumeError(-32603), []string{loadError(-32603)}, true, false},
		"load succeeds":                   {withLoad, acpFixtureSession, true, resumeError(-32603), []string{replay, `{"jsonrpc":"2.0","id":"keepgoing-load","result":{}}`}, true, false},
		"replay past the bound":           {withLoad, acpFixtureSession, true, resumeError(-32603), append(flood, loadError(-32002)), true, false},
		"another conversation's replay":   {withLoad, acpFixtureSession, true, resumeError(-32603), []string{strings.Replace(replay, acpFixtureSession, "another-session", 1), loadError(-32002)}, true, false},
		"permission request while asking": {withLoad, acpFixtureSession, true, resumeError(-32603), []string{acpPermission("7", acpFixtureSession), loadError(-32002)}, true, false},
		"sign-in needed":                  {withLoad, acpFixtureSession, true, resumeError(-32000), nil, false, false},
		"no load capability":              {acpInitResponse, acpFixtureSession, true, resumeError(-32603), nil, false, false},
		"new conversation":                {withLoad, "", true, resumeError(-32603), nil, false, false},
		"another profile":                 {withLoad, acpFixtureSession, false, resumeError(-32603), nil, false, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := NewAntigravityACPGate(tc.saved)
			if err != nil {
				t.Fatal(err)
			}
			g.confirmLost = tc.confirm
			if _, err := g.Initialize(); err != nil {
				t.Fatal(err)
			}
			acpTestReceive(t, g, tc.init)
			cwd := t.TempDir()
			if _, err := g.OpenSession(cwd); err != nil {
				t.Fatal(err)
			}
			_, err = g.Receive([]byte(tc.resume))
			asked := err == nil && g.phase == "resume-failed"
			if asked != tc.asked {
				t.Fatalf("asked %v: %v %+v", asked, err, g.Outcome())
			}
			if asked {
				frame, err := g.ConfirmLost()
				var sent struct {
					ID, Method string
					Params     struct{ SessionID, Cwd string }
				}
				if err != nil || json.Unmarshal(frame, &sent) != nil || sent.ID != "keepgoing-load" || sent.Method != "session/load" || sent.Params.SessionID != tc.saved || sent.Params.Cwd != cwd {
					t.Fatalf("%s %v", frame, err)
				}
				if _, err := g.ConfirmLost(); err == nil {
					t.Fatal("a second load was encoded")
				}
				g.phase, g.out.Failed = "confirming", false
				for _, frame := range tc.after {
					if _, err := g.Receive([]byte(frame)); err != nil {
						break
					}
				}
			}
			if _, err := g.Prompt("fictional task"); err == nil {
				t.Fatal("a prompt was encoded after a failed resume")
			}
			out := g.End()
			if out.SessionNotFound != tc.lost || !out.Failed || out.TurnReturned || out.PromptError || out.QuotaExceeded || out.NeedsUser {
				t.Fatalf("%+v", out)
			}
		})
	}
}

func TestAntigravityRunnerHoldsALostConversationAndNeverStartsAnother(t *testing.T) {
	for mode, lost := range map[string]bool{"lost": true, "lost-load-error": false, "lost-load-ok": false, "lost-no-load": false} {
		t.Run(mode, func(t *testing.T) {
			w := newAntigravityWorld(t, "ok", false)
			reads := 0
			w.a.cfg.ReadUsage = func(context.Context) ([]AntigravityUsageBucket, error) {
				reads++
				return nil, errors.New("fictional")
			}
			w.send(t, "fictional task")
			waitFor(t, w.a.dir, Finished)
			if obs := w.observe(t); obs.State != decide.Idle {
				t.Fatalf("first turn: %+v", obs)
			}
			reads = 0
			w.a.cfg.Env["KEEPGOING_AGY_MODE"] = mode
			for turn := 2; turn <= 3; turn++ {
				w.send(t, "fictional follow-up")
				waitFor(t, w.a.dir, Finished)
				var obs decide.Observation
				for i := 0; i < 3; i++ {
					obs = w.observe(t)
				}
				if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.SessionLost != lost || !obs.ResetsAt.IsZero() || obs.ResetUnknown || obs.DeferredInteraction {
					t.Fatalf("turn %d: %+v", turn, obs)
				}
				if lost && (obs.Evidence.Source != "antigravity_acp" || obs.Evidence.Code != "not_found_error") {
					t.Fatalf("turn %d evidence: %+v", turn, obs.Evidence)
				}
				if unopenable := obs.Evidence.Source == "antigravity_acp" && obs.Evidence.Code == "conversation_unopenable"; unopenable != (mode == "lost-load-error") {
					t.Fatalf("turn %d evidence: %+v", turn, obs.Evidence)
				}
				loads := 0
				if mode != "lost-no-load" {
					loads = turn - 1
				}
				if len(w.named(t, "load")) != loads || len(w.named(t, "new")) != 1 || len(w.named(t, "prompt")) != 1 || reads != 0 {
					t.Fatalf("turn %d sent more than one load, a prompt or a new conversation, or read usage %d times: %v", turn, reads, w.events(t))
				}
				for _, e := range w.named(t, "load") {
					if e["session"] != antigravitySession {
						t.Fatalf("loaded another conversation: %v", e)
					}
				}
				if session, err := w.a.dir.antigravitySession(); err != nil || session != antigravitySession {
					t.Fatalf("saved conversation %q %v", session, err)
				}
			}
		})
	}
}

func TestAntigravityACPGateRecordsAConversationThatWillNotOpen(t *testing.T) {
	const withLoad = `{"jsonrpc":"2.0","id":"keepgoing-init","result":{"protocolVersion":1,"agentCapabilities":{"loadSession":true,"sessionCapabilities":{"resume":{}}}}}`
	loadError := func(code string) string {
		return `{"jsonrpc":"2.0","id":"keepgoing-load","error":{"code":` + code + `,"message":"fictional: file is not a database"}}`
	}
	replay := `{"jsonrpc":"2.0","method":"session/update","params":{"sessionId":"` + acpFixtureSession + `","update":{"sessionUpdate":"user_message_chunk"}}}`
	for name, tc := range map[string]struct {
		after      []string
		unopenable bool
	}{
		"internal error":           {[]string{loadError("-32603")}, true},
		"another code":             {[]string{loadError("-32099")}, true},
		"after a replay":           {[]string{replay, loadError("-32603")}, true},
		"not found":                {[]string{loadError("-32002")}, false},
		"sign-in needed":           {[]string{loadError("-32000")}, false},
		"a code that is no number": {[]string{loadError(`"busy"`)}, false},
		"load succeeds":            {[]string{`{"jsonrpc":"2.0","id":"keepgoing-load","result":{}}`}, false},
		"another conversation":     {[]string{strings.Replace(replay, acpFixtureSession, "another-session", 1), loadError("-32603")}, false},
		"no answer":                {nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			g, err := NewAntigravityACPGate(acpFixtureSession)
			if err != nil {
				t.Fatal(err)
			}
			g.confirmLost = true
			if _, err := g.Initialize(); err != nil {
				t.Fatal(err)
			}
			acpTestReceive(t, g, withLoad)
			if _, err := g.OpenSession(t.TempDir()); err != nil {
				t.Fatal(err)
			}
			if _, err := g.Receive([]byte(`{"jsonrpc":"2.0","id":"keepgoing-open","error":{"code":-32603,"message":"fictional"}}`)); err != nil {
				t.Fatal(err)
			}
			if _, err := g.ConfirmLost(); err != nil {
				t.Fatal(err)
			}
			for _, frame := range tc.after {
				if _, err := g.Receive([]byte(frame)); err != nil {
					break
				}
			}
			out := g.End()
			if out.Unopenable != tc.unopenable || !out.Failed || out.TurnReturned || (out.Unopenable && (out.SessionNotFound || out.AuthRequired)) {
				t.Fatalf("%+v", out)
			}
			if _, err := g.Prompt("fictional task"); err == nil {
				t.Fatal("a prompt was encoded")
			}
		})
	}
}

func TestAntigravityFactsRecordAnUnopenableConversationOnly(t *testing.T) {
	ended := time.Now().Add(-time.Second)
	d := Dir(t.TempDir())
	if err := d.saveAntigravityFacts(antigravityFacts{turn: "fictional-turn", endedAt: ended, unopenable: true}); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(d.path(antigravityFactsName))
	if err != nil || !strings.Contains(string(raw), `"sessionUnopenable":true`) || strings.Contains(string(raw), "sessionNotFound") || strings.Contains(string(raw), "authRequired") {
		t.Fatalf("%s %v", raw, err)
	}
	if f, ok := d.antigravityFacts("fictional-turn"); !ok || !f.unopenable || f.sessionNotFound || f.authRequired {
		t.Fatalf("%+v %v", f, ok)
	}
	plain := Dir(t.TempDir())
	if err := plain.saveAntigravityFacts(antigravityFacts{turn: "fictional-turn", endedAt: ended}); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(plain.path(antigravityFactsName)); err != nil || strings.Contains(string(raw), "sessionUnopenable") {
		t.Fatalf("an ordinary turn changed shape: %s %v", raw, err)
	}
	for name, extra := range map[string]string{"false flag": `"sessionUnopenable":false`, "with not found": `"sessionUnopenable":true,"sessionNotFound":true`, "with sign-in": `"sessionUnopenable":true,"authRequired":true`} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			body := fmt.Sprintf(`{"version":1,"turn":"fictional-turn","model":"","refused":false,"modelBlocked":false,"promptError":false,"errorCode":0,"endedAtMs":%d,"quotaExceeded":false,"resetsAtMs":0,%s}`, ended.UnixMilli(), extra)
			if err := os.WriteFile(d.path(antigravityFactsName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if f, ok := d.antigravityFacts("fictional-turn"); ok {
				t.Fatalf("%+v", f)
			}
		})
	}
}

func TestAntigravityFactsRecordALostConversationOnly(t *testing.T) {
	ended := time.Now().Add(-time.Second)
	d := Dir(t.TempDir())
	if err := d.saveAntigravityFacts(antigravityFacts{turn: "fictional-turn", endedAt: ended, sessionNotFound: true}); err != nil {
		t.Fatal(err)
	}
	if f, ok := d.antigravityFacts("fictional-turn"); !ok || !f.sessionNotFound || f.authRequired {
		t.Fatalf("%+v %v", f, ok)
	}
	for name, extra := range map[string]string{"false flag": `"sessionNotFound":false`, "both facts": `"sessionNotFound":true,"authRequired":true`} {
		t.Run(name, func(t *testing.T) {
			d := Dir(t.TempDir())
			body := fmt.Sprintf(`{"version":1,"turn":"fictional-turn","model":"","refused":false,"modelBlocked":false,"promptError":false,"errorCode":0,"endedAtMs":%d,"quotaExceeded":false,"resetsAtMs":0,%s}`, ended.UnixMilli(), extra)
			if err := os.WriteFile(d.path(antigravityFactsName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if f, ok := d.antigravityFacts("fictional-turn"); ok {
				t.Fatalf("%+v", f)
			}
		})
	}
}
