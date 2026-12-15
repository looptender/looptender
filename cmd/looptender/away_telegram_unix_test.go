//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/telegram"
)

type awayTelegramStandIn struct {
	mu   sync.Mutex
	sent []string
	fail bool
}

func (s *awayTelegramStandIn) texts() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.sent...)
}

func pairAwayTelegram(t *testing.T, f *awayFixture) *awayTelegramStandIn {
	t.Helper()
	dir := filepath.Join(f.dir, "telegram-pairing")
	now := awayT0
	if err := telegram.SaveToken(dir, "123456:example-token"); err != nil {
		t.Fatal(err)
	}
	if err := telegram.SavePairing(dir, telegram.PairingRecord{SchemaVersion: telegram.PairingSchemaVersion, Mode: telegram.ModeAlerts, BotID: 1, BotUsername: "example_looptender_bot", AllowedUserID: 42, AllowedChatID: 42, PairedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	stand := &awayTelegramStandIn{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if path.Base(r.URL.Path) != "sendMessage" {
			http.Error(w, "unknown method", http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		stand.mu.Lock()
		defer stand.mu.Unlock()
		if stand.fail {
			http.Error(w, `{"ok":false,"error_code":500,"description":"example"}`, http.StatusInternalServerError)
			return
		}
		text, _ := body["text"].(string)
		stand.sent = append(stand.sent, text)
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":2,"date":1795000001}}`))
	}))
	t.Cleanup(srv.Close)
	t.Setenv(telegram.APIURLEnv, srv.URL)
	old := awayTelegramDir
	awayTelegramDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { awayTelegramDir = old })
	return stand
}

func TestAwayModeTellsTelegramWithNoBBPush(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
	tg := pairAwayTelegram(t, f)
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: false, asked: &asked} }
	code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h")
	if code != exitOK || asked != 0 {
		t.Fatalf("afk with only a Telegram pairing: %d asked=%d %s %s", code, asked, out, errs)
	}
	if !strings.Contains(out, "notice: Telegram accepted by the channel; receipt unverified") || !strings.Contains(out, "channels: Telegram (outgoing only: no poller is running") {
		t.Fatalf("output = %s", out)
	}
	r, _ := away.Load(f.awayDir)
	if r == nil || r.Notice != away.NoticeAccepted || r.By.Check != away.CheckSession {
		t.Fatalf("record = %+v", r)
	}
	sent := tg.texts()
	if len(sent) != 1 || !strings.Contains(sent[0], "Away mode started (Quiet), until ") || !strings.HasSuffix(strings.Split(sent[0], "\n")[1], " · 1 loop") {
		t.Fatalf("Telegram got %q", sent)
	}
	for _, private := range []string{"example-app", "example-loop", r.ID, f.repo} {
		if strings.Contains(sent[0], private) {
			t.Fatalf("the start notice carried %q: %s", private, sent[0])
		}
	}
	if pushes := f.pushes(); len(pushes) != 0 {
		t.Fatalf("BB push was used with no BB push channel: %v", pushes)
	}
	code, out, _ = f.cmd("away", "status")
	if code != exitOK || !strings.Contains(out, "channels: Telegram (outgoing only: no poller is running, so buttons and replies get no answer)") {
		t.Fatalf("away status = %d %s", code, out)
	}
	code, out, errs = f.cmd("back")
	if code != exitOK {
		t.Fatalf("back = %d %s %s", code, out, errs)
	}
	sent = tg.texts()
	if len(sent) != 2 || !strings.Contains(sent[1], "Away mode ended (Quiet): ") || strings.Contains(sent[1], "example-app") {
		t.Fatalf("return push = %q", sent)
	}
}

func TestATelegramPairingThatRefusesLeavesNobodyTold(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
	tg := pairAwayTelegram(t, f)
	tg.fail = true
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: false, asked: &asked} }
	code, out, errs := f.cmd("afk", "--level", "quiet", "--for", "2h")
	if code != exitFailed || asked != 1 || !strings.Contains(out, "notice: Telegram not accepted") {
		t.Fatalf("a refused Telegram notice: %d asked=%d %s %s", code, asked, out, errs)
	}
	if r, _ := away.Load(f.awayDir); r == nil || r.Active() || r.EndedBy != away.EndUnseen {
		t.Fatalf("record = %+v", r)
	}
}

func TestAnImmediateNoticeReachesTelegramWithoutNames(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
	tg := pairAwayTelegram(t, f)
	if code, out, errs := f.cmd("afk", "--level", "routine", "--for", "2h"); code != exitOK {
		t.Fatalf("afk = %d %s %s", code, out, errs)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	rep := reporter(env{ctx: context.Background(), stdout: &strings.Builder{}, stderr: &strings.Builder{}}, cfg)
	if err := rep.Report(context.Background(), report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: "a person question", At: awayT0, Data: map[string]any{"note": "example question"}}); err != nil {
		t.Fatal(err)
	}
	if sent := tg.texts(); len(sent) != 1 {
		t.Fatalf("a question that can wait was pushed to Telegram: %q", sent)
	}
	if err := rep.Report(context.Background(), report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: "refused: example refusal text", At: awayT0.Add(time.Minute), Data: map[string]any{"hold": away.HoldRefused, "note": "example refusal text"}}); err != nil {
		t.Fatal(err)
	}
	sent := tg.texts()
	if len(sent) != 2 || !strings.Contains(sent[1], "Away mode (Routine): a loop is held after a refusal or an account restriction") {
		t.Fatalf("Telegram got %q", sent)
	}
	for _, private := range []string{"example refusal text", "example-loop", "example-app"} {
		if strings.Contains(sent[1], private) {
			t.Fatalf("the immediate notice carried %q: %s", private, sent[1])
		}
	}
}

func TestTelegramAlertsWaitForTheDigestLikeBBPush(t *testing.T) {
	for format, hold := range map[string]bool{"bb-push": true, "telegram": true, "slack": false, "discord": false, "ntfy": false, "pushover": false, "": false} {
		cfg := &config.Config{Loop: config.Loop{Report: &config.Report{Format: format}}}
		b, ok := awayBatched(report.Nop{}, cfg).(awayBatching)
		if !ok || b.hold != hold {
			t.Errorf("%q: holds notices for the digest %t, want %t", format, b.hold, hold)
		}
	}
	if _, ok := awayBatched(report.Nop{}, &config.Config{}).(awayBatching); !ok {
		t.Error("a loop with no report channel is not watched for notices Telegram must get at once")
	}
}
