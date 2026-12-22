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
	argv     []string
	failNext bool
	delay    time.Duration
	broken   map[string]bool
}

func bbPrompt(id, command string, decisions ...string) string {
	if len(decisions) == 0 {
		decisions = []string{"allow_once", "allow_for_session", "deny"}
	}
	d, _ := json.Marshal(decisions)
	c, _ := json.Marshal(command)
	return fmt.Sprintf(`{"id":%q,"threadId":"thr_primary","status":"pending","statusReason":null,"payload":{"kind":"approval","subject":{"kind":"command","itemId":"item_1","command":%s,"cwd":null,"actions":[],"sessionGrant":null},"reason":null,"availableDecisions":%s},"resolution":null}`, id, c, d)
}

func (b *fakeBBPrompts) run(ctx context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
	if b.delay > 0 {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(b.delay):
		}
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	b.argv = append(b.argv, strings.Join(args, " "))
	if len(args) > 3 && (b.broken[args[2]] || b.broken[args[3]]) {
		return nil, errors.New("bb failed")
	}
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
		return []byte(strings.Replace(p, `"threadId":"thr_primary"`, fmt.Sprintf("%q:%q", "threadId", args[4]), 1)), nil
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
	mu    sync.Mutex
	sent  []sentTelegram
	delay time.Duration
	fault func(http.ResponseWriter)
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
			delay := c.delay
			c.mu.Unlock()
			if delay > 0 {
				select {
				case <-time.After(delay):
				case <-r.Context().Done():
					return
				}
			}
			c.mu.Lock()
			c.sent = append(c.sent, s)
			fault := c.fault
			c.mu.Unlock()
			if fault != nil {
				fault(w)
				return
			}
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
		if strings.Contains(s.Text, "an agent asks permission") {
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
	if got := fmt.Sprint(byText["shown"].Keyboard); got != "[[Allow this turn] [Deny Leave waiting]]" || !strings.HasPrefix(byText["shown"].Text, "Away mode (routine): an agent asks permission\nKind: shell command · git status --short\nAllow may cover the rest of this agent's turn in BB.") {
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
		if !strings.Contains(s.Text, "an agent asks permission") || (command != "" && !strings.Contains(s.Text, command)) {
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

func TestTheBBCallsAreExactlyTheOnesBBDocuments(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
	f.afk(t, "--level", "routine", "--for", "2h")
	allow, _, _ := f.askedPrompt(t, cfg, tg, "")
	f.tap(allow)
	want := []string{
		"thread interactions list thr_primary --json",
		"thread interactions show int_one thr_primary --json",
		"thread interactions show int_one thr_primary --json",
		"thread interactions approve int_one thr_primary --json",
	}
	bb.mu.Lock()
	got := append([]string(nil), bb.argv...)
	bb.mu.Unlock()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("bb argv =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	f2 := newAwayFixture(t, awayT0)
	bb2, tg2, cfg2 := f2.permissionSetup(t, map[string]string{"int_two": bbPrompt("int_two", "deploy --token=abc123")})
	f2.afk(t, "--level", "routine", "--for", "2h")
	_, deny, _ := f2.askedPrompt(t, cfg2, tg2, "")
	f2.tap(deny)
	bb2.mu.Lock()
	last := bb2.argv[len(bb2.argv)-1]
	bb2.mu.Unlock()
	if last != "thread interactions deny int_two thr_primary --json" {
		t.Fatalf("deny argv = %q", last)
	}
}

func TestATapIsRefusedWhenTheLoopMovedThreadOrLeftTheScope(t *testing.T) {
	t.Run("moved thread", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, _, _ := f.askedPrompt(t, cfg, tg, "")
		body, err := os.ReadFile(f.cfg)
		if err != nil {
			t.Fatal(err)
		}
		write(t, f.cfg, strings.ReplaceAll(string(body), "thr_primary", "thr_moved"), 0o600)
		if _, err := config.Load(f.cfg); err != nil {
			t.Fatal(err)
		}
		if toast, text := f.tap(allow); toast != "Not answered." || !strings.Contains(text, "no longer runs on the thread that asked") || len(bb.answered()) != 0 {
			t.Fatalf("after a move = %q %q %v", toast, text, bb.answered())
		}
	})
	t.Run("left the scope", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		allow, _, _ := f.askedPrompt(t, cfg, tg, "")
		f.addLoop(t, "example-other")
		f.afk(t, "--level", "routine", "--for", "2h", "--scope", "loop:example-other")
		if toast, text := f.tap(allow); toast != "Not answered." || !strings.Contains(text, "no longer one this absence covers") || len(bb.answered()) != 0 {
			t.Fatalf("after a narrower scope = %q %q %v", toast, text, bb.answered())
		}
	})
	t.Run("a same-named loop in another project", func(t *testing.T) {
		f := newAwayFixture(t, awayT0)
		bb, _, _ := f.permissionSetup(t, map[string]string{"int_other": bbPrompt("int_other", "git status --short")})
		f.afk(t, "--level", "routine", "--for", "2h")
		other := filepath.Join(f.dir, "example-web")
		if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
			t.Fatal(err)
		}
		path, _ := f.addLoop(t, "example-loop")
		body, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		write(t, path, strings.ReplaceAll(strings.Replace(string(body), f.repo, other, 1), "thr_primary", "thr_other"), 0o600)
		if _, err := config.Load(path); err != nil {
			t.Fatalf("the second loop: %v", err)
		}
		r := f.record(t)
		ask, _, err := away.AskPermission(f.awayDir, away.PermissionEntry{Absence: r.ID, Loop: "example-loop", Thread: "thr_other", Harness: away.HarnessBB, Prompt: "int_other", Kind: "command", Class: 3, Shown: true, Allow: true, Details: "sha256:0"}, []byte("x"), awayT0)
		if err != nil {
			t.Fatal(err)
		}
		if toast, text := f.tap(awayPermissionPrefix + ask.Ref + ":a"); toast != "Not answered." || !strings.Contains(text, "no longer one this absence covers") || len(bb.answered()) != 0 {
			t.Fatalf("a loop in another project = %q %q %v", toast, text, bb.answered())
		}
	})
}

func TestDenyIsOfferedAndSentOnlyWhenThePromptOffersIt(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	bb, tg, cfg := f.permissionSetup(t, map[string]string{"int_one": bbPrompt("int_one", "git status --short", "allow_once")})
	f.afk(t, "--level", "routine", "--for", "2h")
	awayPermissionTick(quietEnv(), cfg)
	var keyboard string
	var data string
	for _, s := range tg.all() {
		if strings.Contains(s.Text, "an agent asks permission") {
			keyboard, data = fmt.Sprint(s.Keyboard), s.Data[0][0]
		}
	}
	if keyboard != "[[Allow this turn] [Leave waiting]]" {
		t.Fatalf("keyboard = %s", keyboard)
	}
	forged := strings.TrimSuffix(data, ":a") + ":d"
	if toast, text := f.tap(forged); toast != "Not offered." || text != "Deny is not offered for this prompt. Answer it in BB." || len(bb.answered()) != 0 {
		t.Fatalf("deny = %q %q %v", toast, text, bb.answered())
	}
}

func TestOneCheckSpendsABoundedTimeAndLeavesTheRestForTheNext(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	prompts := map[string]string{}
	for i := range 7 {
		id := fmt.Sprintf("int_%d", i)
		prompts[id] = bbPrompt(id, "git status --short")
	}
	bb, tg, cfg := f.permissionSetup(t, prompts)
	f.afk(t, "--level", "routine", "--for", "2h")
	count := func() int {
		n := 0
		for _, s := range tg.all() {
			if strings.Contains(s.Text, "an agent asks permission") {
				n++
			}
		}
		return n
	}
	shows := func() int {
		bb.mu.Lock()
		defer bb.mu.Unlock()
		n := 0
		for _, a := range bb.argv {
			if strings.Contains(a, " show ") {
				n++
			}
		}
		return n
	}
	awayPermissionTick(quietEnv(), cfg)
	if count() != awayBBShowsPerCheck || shows() != awayBBShowsPerCheck {
		t.Fatalf("first check = %d notices, %d shows", count(), shows())
	}
	awayPermissionTick(quietEnv(), cfg)
	if count() != 7 || shows() != 7 {
		t.Fatalf("second check = %d notices, %d shows", count(), shows())
	}
	awayPermissionTick(quietEnv(), cfg)
	if shows() != 7 {
		t.Fatalf("an asked prompt was read again: %d shows", shows())
	}
	oldBudget, oldReserve := awayPermissionBudget, awayPermissionSendReserve
	awayPermissionBudget, awayPermissionSendReserve = 250*time.Millisecond, 50*time.Millisecond
	t.Cleanup(func() { awayPermissionBudget, awayPermissionSendReserve = oldBudget, oldReserve })
	for i := 7; i < 11; i++ {
		id := fmt.Sprintf("int_%d", i)
		bb.mu.Lock()
		bb.prompts[id], bb.pending[id] = bbPrompt(id, "git status --short"), true
		bb.mu.Unlock()
	}
	bb.mu.Lock()
	bb.delay = 100 * time.Millisecond
	bb.mu.Unlock()
	awayPermissionTick(quietEnv(), cfg)
	if shows() >= 11 || count() >= 11 {
		t.Fatalf("a slow check ran past its time limit: %d shows, %d notices", shows(), count())
	}
	awayPermissionBudget, awayPermissionSendReserve = oldBudget, oldReserve
	bb.mu.Lock()
	bb.delay = 0
	bb.mu.Unlock()
	awayPermissionTick(quietEnv(), cfg)
	if count() != 11 {
		t.Fatalf("the rest were not asked on the next check: %d", count())
	}
}

func TestAPromptIsRecordedOnlyWhileItsSendCanFinishInTheCheck(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	prompts := map[string]string{}
	for i := range 5 {
		id := fmt.Sprintf("int_%d", i)
		prompts[id] = bbPrompt(id, "git status --short")
	}
	_, tg, cfg := f.permissionSetup(t, prompts)
	f.afk(t, "--level", "routine", "--for", "2h")
	oldBudget, oldReserve := awayPermissionBudget, awayPermissionSendReserve
	awayPermissionBudget, awayPermissionSendReserve = 10500*time.Millisecond, 10*time.Second
	t.Cleanup(func() { awayPermissionBudget, awayPermissionSendReserve = oldBudget, oldReserve })
	tg.mu.Lock()
	tg.delay = 600 * time.Millisecond
	tg.mu.Unlock()
	r := f.record(t)
	asked := func() []string {
		all, err := away.Permissions(f.awayDir, r.ID)
		if err != nil {
			t.Fatal(err)
		}
		var refs []string
		for _, p := range all {
			if p.Event == away.PermissionAsked {
				refs = append(refs, p.Ref)
			}
		}
		return refs
	}
	awayPermissionTick(quietEnv(), cfg)
	if n := len(asked()); n > 1 {
		t.Fatalf("%d prompts were recorded in one check, but only the first had the send reserve left", n)
	}
	awayPermissionBudget, awayPermissionSendReserve = oldBudget, oldReserve
	tg.mu.Lock()
	tg.delay = 0
	tg.mu.Unlock()
	awayPermissionTick(quietEnv(), cfg)
	refs := asked()
	if len(refs) != 5 {
		t.Fatalf("%d of 5 prompts were recorded", len(refs))
	}
	for _, ref := range refs {
		reached := false
		for _, s := range tg.all() {
			for _, row := range s.Data {
				for _, d := range row {
					reached = reached || strings.HasPrefix(d, awayPermissionPrefix+ref+":")
				}
			}
		}
		if !reached {
			t.Fatalf("prompt %s was recorded but its notice never reached the phone: the send was cut off by the check's deadline", ref)
		}
	}
}
