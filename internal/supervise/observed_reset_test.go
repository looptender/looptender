package supervise

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/sessionpipe"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func limitedObservedWorld(t *testing.T, resetsAt time.Time) (*world, *fakeAdapter, string) {
	t.Helper()
	w := newWorld(t, true, false)
	w.cfg.Loop.Prompt, w.cfg.Loop.Limits.MaxSends = "Fictional wake text.", 50
	w.cfg.Loop.Agent = config.Agent{Adapter: config.SessionpipeAdapter, Provider: config.SessionpipeAdapter, Group: config.SessionpipeAdapter,
		Sessionpipe: &config.Sessionpipe{Session: "claude-code:example", EventsFile: "/example/events.jsonl", LimitsFile: "/example/limits.jsonl", Send: config.SessionpipeSendWakeOnly}}
	dir := filepath.Join(w.dir, "targets", "primary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	window := map[string]any{"id": "five_hour", "usedPercent": 100}
	if !resetsAt.IsZero() {
		window["resetsAt"] = resetsAt
	}
	writeRecord(t, filepath.Join(dir, "sessionpipe-limits.json"), map[string]any{"version": 1, "binding": limitsBinding(), "offset": 0,
		"errorAt": t0.Add(-time.Minute), "errorClass": "rate_limit", "windows": []any{window}})
	return w, w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit, ResetUnknown: true}), dir
}

func limitsBinding() string {
	sum := sha256.Sum256([]byte(`["claude-code","example"]`))
	return hex.EncodeToString(sum[:])
}

func tickAllowingError(t *testing.T, w *world, now time.Time) Result {
	t.Helper()
	res, _ := Tick(context.Background(), w.cfg, w.opts(now))
	return res
}

func writeRecord(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestObservedLimitResetWakesOnce(t *testing.T) {
	reset := t0.Add(time.Hour)
	for _, tc := range []struct {
		name    string
		outcome string
		err     error
		sent    int
		used    int64
	}{
		{"answered", "answered", nil, 1, 1},
		{"unknown outcome", "unknown", os.ErrDeadlineExceeded, 1, 1},
		{"refused, tried again at the interval", "refused", adapter.ErrNotStarted{Reason: "sessionpipe refused the wake (harness)"}, 3, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w, p, dir := limitedObservedWorld(t, reset)
			var now time.Time
			p.sendErr = tc.err
			p.onSend = func() {
				writeRecord(t, filepath.Join(dir, "sessionpipe-ask.json"), map[string]any{"startedAt": now, "outcome": tc.outcome, "limitAt": t0.Add(-time.Minute)})
			}
			for at := time.Duration(0); at < 4*time.Hour; at += 10 * time.Minute {
				now = t0.Add(at)
				res := tickAllowingError(t, w, now)
				if at < time.Hour && len(p.sent) != 0 {
					t.Fatalf("at +%s, before the reset: sent %v", at, p.sent)
				}
				if at == time.Hour && (res.Action != string(decide.Wake) || len(p.sent) != 1 || !strings.Contains(p.sent[0], "Fictional wake text.")) {
					t.Fatalf("at the reset: %s (%q), sent %v", res.Action, res.Reason, p.sent)
				}
				if at > time.Hour && tc.sent == 1 && !strings.Contains(res.Reason, "continue the chat yourself") {
					t.Fatalf("at +%s: %q does not say the person has to continue", at, res.Reason)
				}
			}
			if len(p.sent) != tc.sent {
				t.Fatalf("%d attempts, want %d", len(p.sent), tc.sent)
			}
			if used, err := state.LoadSends(w.dir); err != nil || used != tc.used {
				t.Fatalf("used %d of the allowance (%v), want %d", used, err, tc.used)
			}
		})
	}
}

func TestObservedLimitWithoutAResetIsNotWoken(t *testing.T) {
	w, p, _ := limitedObservedWorld(t, time.Time{})
	for i := range 5 {
		res := runTick(t, w, t0.Add(time.Duration(i)*12*time.Hour))
		if res.Action != string(decide.None) || !strings.Contains(res.Reason, "no reported reset time") || !strings.Contains(res.Reason, "continue the chat yourself") {
			t.Fatalf("check %d: %s (%q)", i, res.Action, res.Reason)
		}
	}
	if len(p.sent) != 0 {
		t.Fatalf("sent %v", p.sent)
	}
}

func TestObservedLimitResetWakeKeepsTheControls(t *testing.T) {
	for name, set := range map[string]func(*control.File){
		"paused": func(f *control.File) { f.Paused = true },
		"held":   func(f *control.File) { f.AwaitingUser = true },
		"stop":   func(f *control.File) { f.Stop = true },
	} {
		w, p, _ := limitedObservedWorld(t, t0.Add(-30*time.Second))
		if _, err := control.Update(w.dir, set); err != nil {
			t.Fatal(err)
		}
		for i := range 3 {
			runTick(t, w, t0.Add(time.Duration(i)*2*time.Hour))
		}
		if len(p.sent) != 0 || p.stopped != 0 {
			t.Errorf("%s: sent %v, stopped %d", name, p.sent, p.stopped)
		}
	}
	w, p, _ := limitedObservedWorld(t, t0.Add(-30*time.Second))
	if runTick(t, w, t0); len(p.sent) != 1 {
		t.Fatalf("control: sent %v", p.sent)
	}
}

func TestObservedLimitResetWakeWaitsForAListeningChat(t *testing.T) {
	w, p, dir := limitedObservedWorld(t, t0.Add(-30*time.Second))
	chat := &listeningAdapter{fakeAdapter: p, why: sessionpipe.NotListeningText(sessionpipe.CodeNotListening)}
	record := filepath.Join(dir, "sessionpipe-ask.json")
	check := func(now time.Time) Result {
		t.Helper()
		o := w.opts(now)
		o.NewAdapter = func(config.Agent, string, string) (adapter.Adapter, error) { return chat, nil }
		p.onSend = func() {
			writeRecord(t, record, map[string]any{"startedAt": now, "outcome": "answered", "limitAt": t0.Add(-time.Minute)})
		}
		res, err := Tick(context.Background(), w.cfg, o)
		if err != nil {
			t.Fatal(err)
		}
		return res
	}
	for i := range 5 {
		now := t0.Add(time.Duration(i) * 5 * time.Minute)
		if res := check(now); res.Action != string(decide.None) || res.Reason != chat.why || len(p.sent) != 0 || chat.looks != i+1 {
			t.Fatalf("check %d: %s %q, sent %v, looks %d", i, res.Action, res.Reason, p.sent, chat.looks)
		}
		writeRecord(t, record, map[string]any{"startedAt": now, "outcome": sessionpipe.WakeNotSent, "code": sessionpipe.CodeNotListening})
	}
	if used, err := state.LoadSends(w.dir); err != nil || used != 0 {
		t.Fatalf("used %d of the allowance (%v), want none", used, err)
	}
	chat.why = ""
	if res := check(t0.Add(25 * time.Minute)); res.Action != string(decide.Wake) || res.Reason != decide.LimitResetWakeReason || len(p.sent) != 1 {
		t.Fatalf("once the chat listens: %s %q, sent %v", res.Action, res.Reason, p.sent)
	}
	for i := range 4 {
		check(t0.Add(time.Duration(i+1) * 2 * time.Hour))
	}
	if len(p.sent) != 1 {
		t.Fatalf("sent %v, want one wake for the limit", p.sent)
	}
}

func TestObservedLimitResetKeepsADamagedWakeRecord(t *testing.T) {
	reset := t0.Add(time.Hour)
	w, p, dir := limitedObservedWorld(t, reset)
	path := filepath.Join(dir, sessionpipe.AskRecordFile)
	p.onSend = func() {
		writeRecord(t, path, map[string]any{"startedAt": reset, "outcome": "answered", "limitAt": t0.Add(-time.Minute)})
	}
	runTick(t, w, reset)
	if len(p.sent) != 1 {
		t.Fatalf("first reset sent %d wakes", len(p.sent))
	}
	if err := os.WriteFile(path, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, elapsed := range []time.Duration{2 * time.Hour, 48 * time.Hour} {
		res := runTick(t, w, reset.Add(elapsed))
		if len(p.sent) != 1 || res.Action != string(decide.None) || !strings.Contains(res.Reason, "previous wake record cannot be read") {
			t.Fatalf("after %s: %d wakes, %s (%q)", elapsed, len(p.sent), res.Action, res.Reason)
		}
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "{" {
		t.Fatalf("damaged record changed: %q, %v", got, err)
	}
}

func TestObservedLimitAcrossReopen(t *testing.T) {
	for _, kind := range []string{"unknown", "future", "used", "due", "heartbeat due", "heartbeat missing"} {
		t.Run(kind, func(t *testing.T) {
			w, p, dir := limitedObservedWorld(t, time.Time{})
			if err := os.Remove(filepath.Join(dir, "sessionpipe-limits.json")); err != nil {
				t.Fatal(err)
			}
			cfg := w.cfg.Loop.Agent.Sessionpipe
			cfg.StaleAfter.Duration = time.Hour
			cfg.EventsFile, cfg.LimitsFile = filepath.Join(w.dir, "events.jsonl"), filepath.Join(w.dir, "limits.jsonl")
			a := sessionpipe.New(*cfg, dir)
			limit := t0.Add(2 * time.Second)
			heartbeat := strings.HasPrefix(kind, "heartbeat")
			kinds := []string{"session.started", "turn.started", "turn.ended", "limits.observed", "session.ended", "session.started"}
			if heartbeat {
				kinds = append(kinds, "session.heartbeat")
			}
			for tier, path := range []string{cfg.EventsFile, cfg.LimitsFile} {
				if tier == 1 && kind == "heartbeat missing" {
					continue
				}
				var lines strings.Builder
				for i, typ := range kinds {
					seq := i + 1
					if typ == "session.heartbeat" {
						seq++
					}
					data := map[string]any{}
					switch typ {
					case "turn.ended":
						data["reason"] = "error"
						if tier == 1 {
							data["error"] = "rate_limit"
						}
					case "limits.observed":
						if tier == 0 {
							continue
						}
						window := map[string]any{"id": "five_hour", "used_percent": 100}
						switch kind {
						case "future":
							window["resets_at"] = t0.Add(2 * time.Hour)
						case "used", "due", "heartbeat due":
							window["resets_at"] = t0.Add(time.Minute)
						}
						data["windows"] = []any{window}
					}
					b, err := json.Marshal(map[string]any{"protocol": 1, "type": typ, "time": t0.Add(time.Duration(i) * time.Second), "session": map[string]any{"id": "example", "seq": seq}, "harness": map[string]string{"name": "claude-code"}, "tier": tier, "data": data})
					if err != nil {
						t.Fatal(err)
					}
					lines.Write(b)
					lines.WriteByte('\n')
				}
				if err := os.WriteFile(path, []byte(lines.String()), 0600); err != nil {
					t.Fatal(err)
				}
			}
			now := t0.Add(10 * time.Minute)
			record := func() {
				writeRecord(t, filepath.Join(dir, "sessionpipe-ask.json"), map[string]any{"startedAt": now, "outcome": "answered", "limitAt": limit})
			}
			p.onSend = record
			if kind == "used" {
				record()
			}
			for i := range 2 {
				now = now.Add(5 * time.Minute)
				a.CheckAt(now)
				obs, err := a.Observe(t.Context())
				if err != nil {
					t.Fatal(err)
				}
				p.obs = obs
				res := runTick(t, w, now)
				if heartbeat {
					if obs.State != decide.Active || obs.Gone || len(p.sent) != 0 || res.Action == string(decide.Wake) {
						t.Fatalf("heartbeat check %d: sent %d, action %s, observation %+v", i, len(p.sent), res.Action, obs)
					}
					continue
				}
				want := 0
				if kind == "due" {
					want = 1
				}
				if len(p.sent) != want || (kind == "due" && i == 0 && res.Reason != decide.LimitResetWakeReason) || obs.ErrorClass != decide.ErrRateLimit || obs.Gone {
					t.Fatalf("check %d, sent %d, action %s, reason %q, observation %+v", i, len(p.sent), res.Action, res.Reason, obs)
				}
			}
		})
	}
}
