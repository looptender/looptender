//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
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

func (f *awayFixture) addReportLoop(t *testing.T, name, reportYAML string) string {
	t.Helper()
	path, _ := f.addLoop(t, name)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(body)
	i := strings.Index(text, "  report:")
	j := strings.Index(text, "  progress:")
	if i < 0 {
		i = j
	}
	if j < 0 || j < i {
		t.Fatalf("loop config has no progress block:\n%s", text)
	}
	write(t, path, text[:i]+reportYAML+text[j:], 0o600)
	return path
}

func awayChannelNamesOf(channels []awayChannel) []string {
	var out []string
	for _, c := range channels {
		out = append(out, c.Name)
	}
	return out
}

func TestAwayChannelsSendOneTelegramAndNoWebhookOrSessionpipe(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	t.Setenv("LOOPTENDER_TELEGRAM_BOT_TOKEN", "123456:example-loop-token")
	t.Setenv("LOOPTENDER_SLACK_WEBHOOK_URL", "https://hooks.example.com/services/example")
	f.useConfig(t, "  report: {format: telegram, events: [await_user]}\n")
	f.addReportLoop(t, "example-webhook", "  report: {events: [await_user]}\n")
	f.addReportLoop(t, "example-pipe", "  report: {format: sessionpipe, scheme: bearer}\n")
	f.addReportLoop(t, "example-slack", "  report: {format: slack, events: [await_user]}\n")
	loops, err := awayLoops("")
	if err != nil || len(loops) != 4 {
		t.Fatalf("loops = %d %v", len(loops), err)
	}
	r := away.Record{ID: "aw-0001", Scope: []string{"loop:example-loop", "loop:example-webhook", "loop:example-pipe", "loop:example-slack"}, Level: away.Quiet, Since: awayT0}
	if got := awayChannelNamesOf(awayChannels(loops, r)); strings.Join(got, ",") != "Telegram,Slack" {
		t.Fatalf("unpaired channels = %v", got)
	}
	pairAwayTelegram(t, f)
	if got := awayChannelNamesOf(awayChannels(loops, r)); strings.Join(got, ",") != "Telegram,Slack" {
		t.Fatalf("paired channels = %v, want the pairing alone in place of the loop's own Telegram", got)
	}
	n := awayNotice{Level: away.Quiet, Until: awayT0.Add(2 * time.Hour), Loops: 4}
	for _, format := range []string{"telegram", "slack", "discord", "ntfy", "pushover"} {
		e := awayChannelEvent(format, n, awayT0)
		if e.Data != nil || e.Text != report.AwayText(n.Data()) || e.Loop != "away mode" || e.Type != "away" {
			t.Errorf("%s gets %+v, want only the away text", format, e)
		}
	}
	if e := awayChannelEvent("bb-push", n, awayT0); e.Data == nil || e.Text != n.Text() {
		t.Errorf("bb-push gets %+v", e)
	}
}

func TestTheReturnNoticeGoesOnlyWhenThePersonEndsIt(t *testing.T) {
	for _, tc := range []struct {
		name  string
		end   func(f *awayFixture)
		ended string
	}{
		{"at its time", func(f *awayFixture) { awayNow = func() time.Time { return awayT0.Add(3 * time.Hour) } }, away.EndTime},
		{"by an agent", func(f *awayFixture) { awayByPerson = func() bool { return false } }, away.EndAgent},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			f.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
			tg := pairAwayTelegram(t, f)
			f.afk(t, "--level", "quiet", "--for", "2h")
			tc.end(f)
			f.cmd("back")
			if r := f.record(t); r.Active() || r.EndedBy != tc.ended {
				t.Fatalf("record = %+v", r)
			}
			awayByPerson = func() bool { return true }
			f.cmd("back")
			if sent := tg.texts(); len(sent) != 1 {
				t.Fatalf("Telegram got %q, want only the start notice", sent)
			}
		})
	}
}

func TestALoopWithNoReportChannelStillReachesTelegram(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "")
	other := f.addReportLoop(t, "example-other", "")
	tg := pairAwayTelegram(t, f)
	f.afk(t, "--level", "routine", "--for", "2h", "--scope", "loop:example-loop")
	refused := report.Event{Type: "await_user", Loop: "example-loop", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}}
	f.notify(t, other, refused)
	f.notify(t, f.cfg, report.Event{Type: "error", Loop: "example-loop", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}})
	if sent := tg.texts(); len(sent) != 1 {
		t.Fatalf("a loop out of scope, or an error event, reached Telegram: %q", sent)
	}
	f.notify(t, f.cfg, refused)
	if sent := tg.texts(); len(sent) != 2 || !strings.Contains(sent[1], "held after a refusal") {
		t.Fatalf("Telegram got %q", sent)
	}
	waiting := report.Event{Type: "await_user", Loop: "example-loop", At: awayT0, Data: map[string]any{"pendingInteraction": true}}
	f.notify(t, f.cfg, waiting)
	f.notify(t, f.cfg, waiting)
	if sent := tg.texts(); len(sent) != 3 || !strings.Contains(sent[2], "every loop in scope is held") {
		t.Fatalf("all held was not sent exactly once: %q", sent)
	}
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	f.notify(t, f.cfg, waiting)
	if sent := tg.texts(); len(sent) != 4 {
		t.Fatalf("a new held state was not sent: %q", sent)
	}
	tg.mu.Lock()
	tg.fail = true
	tg.mu.Unlock()
	awayNow = func() time.Time { return awayT0.Add(time.Minute) }
	f.notify(t, f.cfg, refused)
	if n, at := f.record(t).ForwardsFailed(); n != 1 || !at.Equal(awayT0.Add(time.Minute)) {
		t.Fatalf("failed forwards = %d %v", n, at)
	}
	want := "Telegram did not confirm 1 notice while you were away"
	if code, out, _ := f.cmd("away", "status"); code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("away status = %s", out)
	}
	if code, out, _ := f.cmd("away", "summary"); code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("away summary = %s", out)
	}
}

func TestSlackHearsTheAwayTextWhateverItsEventsFilter(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	var mu sync.Mutex
	var bodies []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Blocks []struct {
				Text struct{ Text string } `json:"text"`
			} `json:"blocks"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		defer mu.Unlock()
		if len(body.Blocks) == 1 {
			bodies = append(bodies, body.Blocks[0].Text.Text)
		}
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)
	t.Setenv("LOOPTENDER_SLACK_WEBHOOK_URL", srv.URL+"/services/T000/B000/example")
	f.useConfig(t, "  report: {format: slack, events: [await_user]}\n")
	asked := 0
	awayPresence = func() presenceChecker { return fakePresence{available: true, ok: true, asked: &asked} }
	f.afk(t, "--level", "quiet", "--for", "2h")
	mu.Lock()
	defer mu.Unlock()
	if len(bodies) != 1 || !strings.Contains(bodies[0], "Event: away\nSummary: Away mode started (Quiet), until ") || !strings.HasSuffix(bodies[0], " · 1 loop") {
		t.Fatalf("Slack got %q", bodies)
	}
	for _, private := range []string{"example-app", "example-loop", f.record(t).ID} {
		if strings.Contains(bodies[0], private) {
			t.Fatalf("Slack got %q: %s", private, bodies[0])
		}
	}
}

func TestAFlappingLoopCannotFloodThePhone(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "")
	tg := pairAwayTelegram(t, f)
	f.afk(t, "--level", "routine", "--for", "2h")
	held := f.record(t).Digest.Held
	complete := report.Event{Type: "complete", Loop: "example-loop", At: awayT0}
	for range away.ForwardsPerMinute + 2 {
		f.notify(t, f.cfg, complete)
	}
	if sent := tg.texts(); len(sent) != 1+away.ForwardsPerMinute {
		t.Fatalf("Telegram got %d messages in a minute: %q", len(sent), sent)
	}
	r := f.record(t)
	if r.ForwardsFolded() != 2 || r.Digest.Held != held+2 {
		t.Fatalf("folded = %d, held %d from %d", r.ForwardsFolded(), r.Digest.Held, held)
	}
	want := "2 notices over the Telegram limit (24 an absence, 3 a minute) were held back and counted with the held notices"
	if code, out, _ := f.cmd("away", "status"); code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("away status = %s", out)
	}
	if code, out, _ := f.cmd("away", "summary"); code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("away summary = %s", out)
	}
	f.notify(t, f.cfg, report.Event{Type: "await_user", Loop: "example-loop", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}})
	sent := tg.texts()
	if len(sent) != 2+away.ForwardsPerMinute || !strings.Contains(sent[len(sent)-1], "held after a refusal") {
		t.Fatalf("a refusal after a minute of completions waited: %q", sent)
	}
	awayNow = func() time.Time { return awayT0.Add(time.Minute) }
	f.notify(t, f.cfg, complete)
	if sent := tg.texts(); len(sent) != 3+away.ForwardsPerMinute {
		t.Fatalf("the next minute was not sent: %d", len(sent))
	}
	if text := awayForwardsFoldedText(1); text != "1 notice over the Telegram limit (24 an absence, 3 a minute) was held back and counted with the held notices" {
		t.Fatalf("one folded notice: %s", text)
	}
}

func TestOnlyAwayModeMakesAwayEvents(t *testing.T) {
	var producers []string
	for _, root := range []string{".", filepath.Join("..", "..", "internal")} {
		err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			for _, line := range strings.Split(string(b), "\n") {
				if strings.Contains(line, `Type: "away"`) || strings.Contains(line, `Type = "away"`) {
					producers = append(producers, filepath.Base(p)+": "+strings.TrimSpace(line))
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(producers) != 1 || !strings.HasPrefix(producers[0], "away_records.go: e := report.Event{Type: \"away\", Loop: \"away mode\", Text: report.AwayText(n.Data())") {
		t.Fatalf("away events are made by %q; the short channels show their text, so only awayChannelEvent may make one", producers)
	}
}

func TestANoticeStillGoesWhenTheAwayRecordCannotBeWritten(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.useConfig(t, "")
	tg := pairAwayTelegram(t, f)
	f.afk(t, "--level", "routine", "--for", "2h")
	held, err := lock.AcquireNamed(f.awayDir, away.LockName)
	if err != nil {
		t.Fatal(err)
	}
	f.notify(t, f.cfg, report.Event{Type: "await_user", Loop: "example-loop", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}})
	held.Release()
	if sent := tg.texts(); len(sent) != 2 || !strings.Contains(sent[1], "held after a refusal") {
		t.Fatalf("Telegram got %q", sent)
	}
	want := "At least 1 Telegram notice was sent although the away record could not be written"
	if code, out, _ := f.cmd("away", "status"); code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("away status = %s", out)
	}
}
