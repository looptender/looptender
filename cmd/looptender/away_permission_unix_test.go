//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	"github.com/looptender/looptender/internal/telegram"
)

type fakeBBPrompts struct {
	mu       sync.Mutex
	prompts  map[string]string
	pending  map[string]bool
	calls    []string
	failNext bool
}

func bbPrompt(id, command string, decisions ...string) string {
	if len(decisions) == 0 {
		decisions = []string{"allow_once", "allow_for_session", "deny"}
	}
	d, _ := json.Marshal(decisions)
	c, _ := json.Marshal(command)
	return fmt.Sprintf(`{"id":%q,"threadId":"thr_primary","status":"pending","statusReason":null,"payload":{"kind":"approval","subject":{"kind":"command","itemId":"item_1","command":%s,"cwd":null,"actions":[],"sessionGrant":null},"reason":null,"availableDecisions":%s},"resolution":null}`, id, c, d)
}

func (b *fakeBBPrompts) run(_ context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	if len(args) < 4 || args[0] != "thread" || args[1] != "interactions" {
		return nil, errors.New("unexpected bb call")
	}
	switch args[2] {
	case "list":
		var rows []string
		for id := range b.pending {
			status := "resolved"
			if b.pending[id] {
				status = "pending"
			}
			rows = append(rows, fmt.Sprintf(`{"id":%q,"threadId":"thr_primary","status":%q}`, id, status))
		}
		return []byte("[" + strings.Join(rows, ",") + "]"), nil
	case "show":
		p, ok := b.prompts[args[3]]
		if !ok {
			return nil, errors.New("no such interaction")
		}
		if !b.pending[args[3]] {
			p = strings.Replace(p, `"status":"pending"`, `"status":"resolved"`, 1)
		}
		return []byte(p), nil
	case "approve", "deny":
		b.calls = append(b.calls, args[2]+" "+args[3]+" "+args[4])
		if b.failNext {
			b.failNext = false
			return nil, context.DeadlineExceeded
		}
		b.pending[args[3]] = false
		return []byte(`{}`), nil
	}
	return nil, errors.New("unexpected bb call")
}

func (b *fakeBBPrompts) answered() []string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return append([]string(nil), b.calls...)
}

type sentTelegram struct {
	Text     string
	Keyboard [][]string
	Data     [][]string
}

type telegramCapture struct {
	mu   sync.Mutex
	sent []sentTelegram
}

func (c *telegramCapture) all() []sentTelegram {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]sentTelegram(nil), c.sent...)
}

func capturePermissionTelegram(t *testing.T, f *awayFixture) *telegramCapture {
	t.Helper()
	pairAwayTelegram(t, f)
	c := &telegramCapture{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch path.Base(r.URL.Path) {
		case "sendMessage":
			var body struct {
				Text        string                         `json:"text"`
				ReplyMarkup *telegram.InlineKeyboardMarkup `json:"reply_markup"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			s := sentTelegram{Text: body.Text}
			if body.ReplyMarkup != nil {
				for _, row := range body.ReplyMarkup.InlineKeyboard {
					var labels, data []string
					for _, b := range row {
						labels, data = append(labels, b.Text), append(data, b.CallbackData)
					}
					s.Keyboard, s.Data = append(s.Keyboard, labels), append(s.Data, data)
				}
			}
			c.mu.Lock()
			c.sent = append(c.sent, s)
			c.mu.Unlock()
			_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":2,"date":1795000001}}`))
		case "answerCallbackQuery":
			_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
		default:
			http.Error(w, "unknown method", http.StatusNotFound)
		}
	}))
	t.Cleanup(srv.Close)
	t.Setenv(telegram.APIURLEnv, srv.URL)
	return c
}

func (f *awayFixture) permissionSetup(t *testing.T, prompts map[string]string) (*fakeBBPrompts, *telegramCapture, *config.Config) {
	t.Helper()
	tg := capturePermissionTelegram(t, f)
	bb := &fakeBBPrompts{prompts: prompts, pending: map[string]bool{}}
	for id := range prompts {
		bb.pending[id] = true
	}
	old := awayBBRun
	awayBBRun = bb.run
	t.Cleanup(func() { awayBBRun = old })
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	return bb, tg, cfg
}

func (f *awayFixture) tap(data string) (string, string) {
	return telegramPermissionAnswer(context.Background(), filepath.Join(f.dir, "registry"), data)
}

func quietEnv() env {
	return env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}
}

func TestAPermissionPromptReachesThePhoneOnceWithAllowOnlyWhenShown(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{
		"int_shown":   bbPrompt("int_shown", "git status --short"),
		"int_secret":  bbPrompt("int_secret", "gh auth login --with-token ghp_EXAMPLE0example0EXAMPLE0"),
		"int_session": bbPrompt("int_session", "npm test", "allow_for_session", "deny"),
	})
	awayPermissionTick(quietEnv(), cfg)
	if len(tg.all()) != 0 {
		t.Fatalf("sent while not away: %+v", tg.all())
	}
	f.afk(t, "--level", "routine", "--for", "2h")
	before := len(tg.all())
	awayPermissionTick(quietEnv(), cfg)
	awayPermissionTick(quietEnv(), cfg)
	var prompts []sentTelegram
	for _, s := range tg.all()[before:] {
		if strings.Contains(s.Text, "a lane asks permission") {
			prompts = append(prompts, s)
		}
	}
	if len(prompts) != 3 {
		t.Fatalf("prompt notices = %+v", prompts)
	}
	byText := map[string]sentTelegram{}
	for _, p := range prompts {
		switch {
		case strings.Contains(p.Text, "git status --short"):
			byText["shown"] = p
		case strings.Contains(p.Text, "npm test"):
			byText["session"] = p
		default:
			byText["secret"] = p
		}
		if strings.Contains(p.Text, "example-loop") || strings.Contains(p.Text, "thr_primary") || strings.Contains(p.Text, "ghp_") {
			t.Fatalf("a notice carries a name or a secret: %q", p.Text)
		}
		for _, row := range p.Data {
			for _, d := range row {
				if len(d) > telegram.MaxCallbackDataBytes || !strings.HasPrefix(d, awayPermissionPrefix) {
					t.Fatalf("callback data = %q", d)
				}
			}
		}
	}
	if got := fmt.Sprint(byText["shown"].Keyboard); got != "[[Allow this turn] [Deny Leave waiting]]" || !strings.HasPrefix(byText["shown"].Text, "Away mode (routine): a lane asks permission\nKind: shell command · git status --short\nAllow may cover the rest of this lane's turn in BB.") {
		t.Fatalf("shown = %q %s", byText["shown"].Text, got)
	}
	if got := fmt.Sprint(byText["secret"].Keyboard); got != "[[Deny Leave waiting]]" || !strings.Contains(byText["secret"].Text, "Kind: shell command, not shown: it may carry a credential") {
		t.Fatalf("secret = %q %s", byText["secret"].Text, got)
	}
	if got := fmt.Sprint(byText["session"].Keyboard); got != "[[Deny Leave waiting]]" {
		t.Fatalf("a prompt without allow_once = %s", got)
	}
	if len(bb.answered()) != 0 {
		t.Fatalf("answered without a tap: %v", bb.answered())
	}
}

func (f *awayFixture) askedPrompt(t *testing.T, cfg *config.Config, tg *telegramCapture, command string) (allow, deny, wait string) {
	t.Helper()
	awayPermissionTick(quietEnv(), cfg)
	for _, s := range tg.all() {
		if !strings.Contains(s.Text, "a lane asks permission") || (command != "" && !strings.Contains(s.Text, command)) {
			continue
		}
		for _, row := range s.Data {
			for _, d := range row {
				switch {
				case strings.HasSuffix(d, ":a"):
					allow = d
				case strings.HasSuffix(d, ":d"):
					deny = d
				case strings.HasSuffix(d, ":w"):
					wait = d
				}
			}
		}
	}
	if deny == "" {
		t.Fatalf("no prompt notice: %+v", tg.all())
	}
	return allow, deny, wait
}

func TestAllowFromThePhoneAnswersThatOnePromptOnce(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
	f.afk(t, "--level", "routine", "--for", "2h")
	allow, _, wait := f.askedPrompt(t, cfg, tg, "")
	if toast, text := f.tap(wait); toast != "Left waiting." || text != "" || len(bb.answered()) != 0 {
		t.Fatalf("leave waiting = %q %q %v", toast, text, bb.answered())
	}
	if toast, text := f.tap(allow); toast != "Allowed." || text != "Allowed for this turn." {
		t.Fatalf("allow = %q %q", toast, text)
	}
	if got := bb.answered(); len(got) != 1 || got[0] != "approve int_one thr_primary" {
		t.Fatalf("bb calls = %v", got)
	}
	r := f.record(t)
	all, err := away.Permissions(f.awayDir, r.ID)
	if err != nil || len(all) != 3 || all[2].Event != away.PermissionDone || all[2].Answer != away.AnswerAllowTurn || all[2].By != away.ByPersonPhone {
		t.Fatalf("records = %+v %v", all, err)
	}
	if toast, _ := f.tap(allow); toast != "Already answered." || len(bb.answered()) != 1 {
		t.Fatalf("a second tap = %q %v", toast, bb.answered())
	}
}

func TestThePhoneAnswersNothingThatChangedEndedOrWasNotOffered(t *testing.T) {
	t.Run("not offered", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_hidden": bbPrompt("int_hidden", "deploy --token=abc123")})
		f.afk(t, "--level", "routine", "--for", "2h")
		_, deny, _ := f.askedPrompt(t, cfg, tg, "")
		forged := strings.TrimSuffix(deny, ":d") + ":a"
		if toast, _ := f.tap(forged); toast != "Not offered." || len(bb.answered()) != 0 {
			t.Fatalf("allow on a hidden prompt = %q %v", toast, bb.answered())
		}
		if toast, _ := f.tap(deny); toast != "Denied." {
			t.Fatalf("deny = %q", toast)
		}
		if got := bb.answered(); len(got) != 1 || got[0] != "deny int_hidden thr_primary" {
			t.Fatalf("bb calls = %v", got)
		}
	})
	t.Run("changed", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, _, _ := f.askedPrompt(t, cfg, tg, "")
		bb.mu.Lock()
		bb.prompts["int_one"] = bbPrompt("int_one", "git push --force")
		bb.mu.Unlock()
		if toast, text := f.tap(allow); toast != "Not answered." || !strings.Contains(text, "no longer waiting, or it changed") || len(bb.answered()) != 0 {
			t.Fatalf("a changed prompt = %q %q %v", toast, text, bb.answered())
		}
	})
	t.Run("no longer pending", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, _, _ := f.askedPrompt(t, cfg, tg, "")
		bb.mu.Lock()
		bb.pending["int_one"] = false
		bb.mu.Unlock()
		if toast, _ := f.tap(allow); toast != "Not answered." || len(bb.answered()) != 0 {
			t.Fatalf("a resolved prompt = %q %v", toast, bb.answered())
		}
	})
	t.Run("away mode ended", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, _, _ := f.askedPrompt(t, cfg, tg, "")
		awayNow = func() time.Time { return awayT0.Add(3 * time.Hour) }
		if toast, text := f.tap(allow); toast != "Not answered." || !strings.Contains(text, "Away mode has ended") || len(bb.answered()) != 0 {
			t.Fatalf("after the end = %q %q %v", toast, text, bb.answered())
		}
	})
	t.Run("agent session", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, deny, _ := f.askedPrompt(t, cfg, tg, "")
		awayByPerson = func() bool { return false }
		for _, d := range []string{allow, deny} {
			if toast, _ := f.tap(d); toast != "Refused." {
				t.Fatalf("from an agent's session = %q", toast)
			}
		}
		if len(bb.answered()) != 0 {
			t.Fatalf("bb calls = %v", bb.answered())
		}
	})
}

func TestAnUnknownOutcomeIsShownAndNeverRetried(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
	f.afk(t, "--level", "routine", "--for", "2h")
	allow, deny, _ := f.askedPrompt(t, cfg, tg, "")
	bb.mu.Lock()
	bb.failNext = true
	bb.mu.Unlock()
	if toast, text := f.tap(allow); toast != "Outcome unknown." || !strings.Contains(text, "will not be sent again") {
		t.Fatalf("unknown = %q %q", toast, text)
	}
	for _, d := range []string{allow, deny} {
		if toast, _ := f.tap(d); toast != "Already answered." {
			t.Fatalf("a tap after an unknown outcome = %q", toast)
		}
	}
	if got := bb.answered(); len(got) != 1 {
		t.Fatalf("bb calls = %v", got)
	}
	ref := strings.TrimSuffix(strings.TrimPrefix(allow, awayPermissionPrefix), ":a")
	if _, state, err := away.FindPermission(f.awayDir, f.record(t).ID, ref); err != nil || state != away.PermissionUnknown {
		t.Fatalf("state = %q %v", state, err)
	}
}

func TestThePollerPassesPermissionTapsOnlyFromThePairedUser(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
	f.afk(t, "--level", "routine", "--for", "2h")
	allow, _, _ := f.askedPrompt(t, cfg, tg, "")
	dir := filepath.Join(f.dir, "telegram-pairing")
	rec, _, err := telegram.LoadPairing(dir)
	if err != nil {
		t.Fatal(err)
	}
	client, err := telegram.NewClient(telegram.ClientConfig{Token: "123456:example-token", BaseURL: strings.TrimSpace(os.Getenv(telegram.APIURLEnv))})
	if err != nil {
		t.Fatal(err)
	}
	pc := telegramPollConfig{Dir: dir, RegistryDir: filepath.Join(f.dir, "registry"), Client: client, StaleAfter: time.Minute, Now: func() time.Time { return awayT0.Add(time.Hour) }}
	tap := func(id, from int64) telegram.Update {
		return telegram.Update{UpdateID: id, CallbackQuery: &telegram.CallbackQuery{ID: fmt.Sprint(id), From: telegram.User{ID: from}, Message: &telegram.Message{MessageID: 2, Date: awayT0.Unix(), Chat: telegram.Chat{ID: 42}}, Data: allow}}
	}
	handleTelegramUpdate(quietEnv(), pc, rec, rec, tap(1, 7))
	if len(bb.answered()) != 0 {
		t.Fatalf("a stranger's tap answered: %v", bb.answered())
	}
	handleTelegramUpdate(quietEnv(), pc, rec, rec, tap(2, 42))
	if got := bb.answered(); len(got) != 1 || got[0] != "approve int_one thr_primary" {
		t.Fatalf("the paired user's tap an hour later = %v", got)
	}
}
