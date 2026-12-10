package runner

import (
	"context"
	"errors"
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
			l, w := AntigravityFamilyLimit(tc.buckets, tc.family, now)
			if l.Blocked != tc.blocked || !l.ResetsAt.Equal(tc.reset) || w.Key != tc.key {
				t.Fatalf("got %+v %+v", l, w)
			}
		})
	}
}

func TestAntigravityRunnerReadsUsageOnlyAfterAnUnclassifiedFailure(t *testing.T) {
	reset := time.Now().Add(3 * time.Hour).UTC().Truncate(time.Second)
	spent := []AntigravityUsageBucket{{"gemini-5h", 0, reset}, {"gemini-weekly", 0.6, reset.Add(48 * time.Hour)}, {"3p-5h", 0, reset}, {"3p-weekly", 0, reset}}
	room := []AntigravityUsageBucket{{"gemini-5h", 0.2, reset}, {"gemini-weekly", 0.6, reset}}
	for name, tc := range map[string]struct {
		mode    string
		usage   []AntigravityUsageBucket
		readErr error
		class   decide.ErrorClass
		reads   int
	}{
		"prompt error at a spent window":  {"prompt-error", spent, nil, decide.ErrRateLimit, 1},
		"exit at a spent window":          {"nonzero", spent, nil, decide.ErrRateLimit, 1},
		"prompt error with room":          {"prompt-error", room, nil, decide.ErrUnknown, 1},
		"usage unavailable":               {"prompt-error", nil, errors.New("fictional"), decide.ErrUnknown, 1},
		"refusal at a spent window":       {"refusal", spent, nil, decide.ErrRefused, 0},
		"opus default at a spent window":  {"opus-default", spent, nil, decide.ErrUnknown, 0},
		"garbage before a model is known": {"garbage", spent, nil, decide.ErrUnknown, 0},
		"returned turn":                   {"ok", spent, nil, decide.ErrNone, 0},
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
			obs := w.observe(t)
			if obs.ErrorClass != tc.class || reads != tc.reads {
				t.Fatalf("class %s reads %d: %+v", obs.ErrorClass, reads, obs)
			}
			if tc.class == decide.ErrRateLimit {
				if !obs.ResetsAt.Equal(reset) || obs.LimitWindow.Key != "five_hour" || obs.Evidence.Source != "antigravity_usage" {
					t.Fatalf("limit evidence %+v", obs)
				}
			} else if !obs.ResetsAt.IsZero() {
				t.Fatalf("invented a reset: %+v", obs)
			}
			if tc.mode == "opus-default" {
				for _, e := range w.events(t) {
					if e["event"] == "prompt" {
						t.Fatal("prompted an Opus session")
					}
				}
			}
		})
	}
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
