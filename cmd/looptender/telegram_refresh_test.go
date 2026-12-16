package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/control"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

type refreshFixture struct {
	batch                                string
	beforeEdit                           func()
	transportError                       bool
	badResult                            bool
	cfg                                  telegramPollConfig
	rec                                  telegram.PairingRecord
	file                                 registry.File
	clock                                time.Time
	reads, edits, sends, acks, pairReads int
	editError                            int
	ackError                             bool
	texts                                []string
	editTexts                            []string
	afterRead                            func()
	sent                                 []telegram.SendMessageRequest
	editMarkups                          []*telegram.InlineKeyboardMarkup
	cleared                              []int64
	clearError                           bool
}

func newRefreshFixture(t *testing.T, n int) *refreshFixture {
	t.Helper()
	f := &refreshFixture{clock: time.Unix(1795000000, 0).UTC()}
	f.rec = telegram.PairingRecord{SchemaVersion: 1, BotID: 100001, BotUsername: "example_bot", AllowedUserID: 7001, AllowedChatID: 7001, Mode: telegram.ModeAlerts, PairedAt: f.clock.Add(-time.Hour), UpdatedAt: f.clock}
	f.file = registry.File{SchemaVersion: 1}
	for i := 0; i < n; i++ {
		f.file.Entries = append(f.file.Entries, registry.Entry{ID: fmt.Sprintf("loop_%032x", i+1), Loop: fmt.Sprintf("example-%03d", i), ConfigPath: fmt.Sprintf("/fictional/config-%d", i), StateDir: fmt.Sprintf("/fictional/state-%d", i)})
	}
	r := newTelegramRefreshRuntime()
	r.Binding = func(registry.Entry) bool { return true }
	r.Clock = func() time.Time { return f.clock }
	r.Pairing = func(string) (telegram.PairingRecord, bool, error) { f.pairReads++; return f.rec, true, nil }
	r.Registry = func(string) (registry.File, error) { return f.file, nil }
	r.Read = func(ctx context.Context, cfg telegramPollConfig, e registry.Entry, now time.Time) telegram.LoopStatusItem {
		f.reads++
		if f.afterRead != nil {
			f.afterRead()
		}
		return telegram.LoopStatusItem{RegistrationID: e.ID, Loop: e.Loop, Outcome: "available", CanPause: true, CanStop: true, ExpectPrefix: "0123456789abcdef"}
	}
	f.cfg = telegramPollConfig{Now: func() time.Time { return f.clock }, StaleAfter: 10 * time.Minute, Refresh: r}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch {
		case strings.HasSuffix(req.URL.Path, "/getUpdates"):
			fmt.Fprintf(w, `{"ok":true,"result":%s}`, f.batch)
		case strings.HasSuffix(req.URL.Path, "/editMessageText"):
			f.edits++
			if f.beforeEdit != nil {
				f.beforeEdit()
			}
			if f.badResult {
				fmt.Fprint(w, `{"ok":true,"result":true}`)
				return
			}
			var body telegram.EditMessageTextRequest
			_ = json.NewDecoder(req.Body).Decode(&body)
			f.editTexts = append(f.editTexts, body.Text)
			f.editMarkups = append(f.editMarkups, body.ReplyMarkup)
			if f.editError != 0 {
				w.WriteHeader(f.editError)
				fmt.Fprintf(w, `{"ok":false,"error_code":%d,"parameters":{"retry_after":%d}}`, f.editError, math.MaxInt)
				return
			}
			m := f.message(body.MessageID, 1795000000, false)
			m["reply_markup"] = body.ReplyMarkup
			_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": m})
		case strings.HasSuffix(req.URL.Path, "/answerCallbackQuery"):
			f.acks++
			var body telegram.AnswerCallbackQueryRequest
			_ = json.NewDecoder(req.Body).Decode(&body)
			f.texts = append(f.texts, body.Text)
			if f.ackError {
				w.WriteHeader(500)
				fmt.Fprint(w, `{"ok":false,"error_code":500}`)
				return
			}
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		case strings.HasSuffix(req.URL.Path, "/sendMessage"):
			f.sends++
			var body telegram.SendMessageRequest
			_ = json.NewDecoder(req.Body).Decode(&body)
			if body.MessageThreadID > 0 {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"ok":false,"error_code":400}`)
				return
			}
			f.sent = append(f.sent, body)
			fmt.Fprintf(w, `{"ok":true,"result":{"message_id":%d,"date":1795000000}}`, 54+f.sends)
		case strings.HasSuffix(req.URL.Path, "/editMessageReplyMarkup"):
			var body struct {
				ChatID      int64                         `json:"chat_id"`
				MessageID   int64                         `json:"message_id"`
				ReplyMarkup telegram.InlineKeyboardMarkup `json:"reply_markup"`
			}
			_ = json.NewDecoder(req.Body).Decode(&body)
			if body.ChatID != f.rec.AllowedChatID || len(body.ReplyMarkup.InlineKeyboard) != 0 {
				t.Errorf("clear = %+v", body)
			}
			f.cleared = append(f.cleared, body.MessageID)
			if f.clearError {
				w.WriteHeader(400)
				fmt.Fprint(w, `{"ok":false,"error_code":400}`)
				return
			}
			fmt.Fprint(w, `{"ok":true,"result":true}`)
		default:
			t.Errorf("unexpected API method: %s", req.URL.Path)
			w.WriteHeader(500)
		}
	}))
	t.Cleanup(srv.Close)
	c, err := telegram.NewClient(telegram.ClientConfig{Token: "123456789:EXAMPLE_REFRESH_TOKEN", BaseURL: srv.URL})
	if err != nil {
		t.Fatal(err)
	}
	f.cfg.Client = c
	return f
}
func (f *refreshFixture) message(id, date int64, human bool) map[string]any {
	author := f.rec.BotID
	if human {
		author = f.rec.AllowedUserID
	}
	return map[string]any{"message_id": id, "date": date, "from": map[string]any{"id": author, "is_bot": !human}, "chat": map[string]any{"id": f.rec.AllowedChatID, "type": "private"}, "reply_markup": map[string]any{"inline_keyboard": [][]map[string]any{{{"text": "Refresh", "callback_data": telegram.RefreshData(f.rec, "")}}}}}
}
func decodeRefreshUpdate(t *testing.T, v any) telegram.Update {
	t.Helper()
	b, _ := json.Marshal(v)
	var u telegram.Update
	if err := json.Unmarshal(b, &u); err != nil {
		t.Fatal(err)
	}
	return u
}
func (f *refreshFixture) update(t *testing.T, id string, mutate func(map[string]any)) telegram.Update {
	m := f.message(44, 1795000000, false)
	cb := map[string]any{"id": id, "from": map[string]any{"id": 7001, "is_bot": false}, "message": m, "data": telegram.RefreshData(f.rec, "")}
	if mutate != nil {
		mutate(cb)
	}
	return decodeRefreshUpdate(t, map[string]any{"update_id": 11, "callback_query": cb})
}
func (f *refreshFixture) handle(u telegram.Update) {
	handleTelegramUpdate(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, f.rec, f.rec, u)
}

func TestTelegramRefreshSameCardAndAdmission(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(map[string]any)
		ok     bool
	}{
		{name: "matching", ok: true},
		{name: "nonstatus alert", mutate: func(c map[string]any) { delete(c["message"].(map[string]any), "reply_markup") }},
		{name: "wrong button scope", mutate: func(c map[string]any) { c["data"] = "sf1:000000000000:a" }},
		{name: "wrong user", mutate: func(c map[string]any) { c["from"] = map[string]any{"id": 7002, "is_bot": false} }},
		{name: "wrong bot", mutate: func(c map[string]any) {
			c["message"].(map[string]any)["from"] = map[string]any{"id": 100002, "is_bot": true}
		}},
		{name: "future date", mutate: func(c map[string]any) { c["message"].(map[string]any)["date"] = 1795000001 }},
		{name: "business", mutate: func(c map[string]any) { c["message"].(map[string]any)["business_connection_id"] = "fictional" }},
		{name: "inline", mutate: func(c map[string]any) { c["inline_message_id"] = "fictional" }},
		{name: "oversize callback id", mutate: func(c map[string]any) { c["id"] = strings.Repeat("x", 257) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			f.handle(f.update(t, "example-tap", tc.mutate))
			if tc.ok {
				if f.edits != 1 || f.reads != 1 || f.acks != 1 || f.texts[0] != "Status updated" {
					t.Fatalf("%+v", f)
				}
			} else if f.edits != 0 || f.reads != 0 {
				t.Fatalf("unauthorized work: edits=%d reads=%d", f.edits, f.reads)
			}
			if f.sends != 0 {
				t.Fatal("replacement message")
			}
		})
	}
}

func TestTelegramRefreshCoverageAndDeadline(t *testing.T) {
	t.Run("entry cap", func(t *testing.T) {
		f := newRefreshFixture(t, 128)
		f.handle(f.update(t, "example-tap", nil))
		if f.reads != 16 || f.edits != 1 || !strings.Contains(f.editTexts[0], "112 not examined (work limit)") {
			t.Fatalf("reads=%d edits=%d text=%v", f.reads, f.edits, f.editTexts)
		}
	})
	t.Run("early partial revalidated", func(t *testing.T) {
		f := newRefreshFixture(t, 8)
		f.afterRead = func() { f.clock = f.clock.Add(410 * time.Millisecond) }
		f.handle(f.update(t, "example-tap", nil))
		if f.reads != 1 || f.pairReads != 1 || f.edits != 1 || !strings.Contains(f.editTexts[0], "7 not examined (time budget)") {
			t.Fatalf("reads=%d revalidate=%d edits=%d", f.reads, f.pairReads, f.edits)
		}
	})
	t.Run("hard collection expiry", func(t *testing.T) {
		f := newRefreshFixture(t, 8)
		f.afterRead = func() { f.clock = f.clock.Add(500 * time.Millisecond) }
		f.handle(f.update(t, "example-tap", nil))
		if f.reads != 1 || f.edits != 0 {
			t.Fatalf("expired work: %d %d", f.reads, f.edits)
		}
	})
	t.Run("expiry during revalidation", func(t *testing.T) {
		f := newRefreshFixture(t, 1)
		f.cfg.Refresh.Pairing = func(string) (telegram.PairingRecord, bool, error) {
			f.clock = f.clock.Add(500 * time.Millisecond)
			return f.rec, true, nil
		}
		f.handle(f.update(t, "example-tap", nil))
		if f.edits != 0 {
			t.Fatal("unvalidated edit")
		}
	})
	t.Run("registry unavailable", func(t *testing.T) {
		f := newRefreshFixture(t, 0)
		f.cfg.Refresh.Registry = func(string) (registry.File, error) { return registry.File{}, errors.New("fictional unavailable") }
		f.handle(f.update(t, "example-tap", nil))
		if f.edits != 1 || f.reads != 0 || !strings.Contains(f.editTexts[0], "total and not-examined coverage unknown") {
			t.Fatal(f.editTexts)
		}
	})
	t.Run("aggregate cancelled", func(t *testing.T) {
		f := newRefreshFixture(t, 1)
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		handleTelegramUpdate(env{ctx: ctx, stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, f.rec, f.rec, f.update(t, "example-tap", nil))
		if f.reads+f.edits+f.acks != 0 {
			t.Fatal("work after cancellation")
		}
	})
}

func TestTelegramRefreshRevalidationAndScope(t *testing.T) {
	for _, what := range []string{"pairing", "registry", "topic"} {
		t.Run(what, func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			rec := f.rec
			var u telegram.Update
			if what == "topic" {
				f.rec.TopicsEnabled = true
				f.rec.LoopTopics = map[string]int64{f.file.Entries[0].Loop: 9}
				rec = f.rec
			}
			u = f.update(t, "example-tap", func(c map[string]any) {
				if what == "topic" {
					m := c["message"].(map[string]any)
					m["message_thread_id"] = 9
					m["is_topic_message"] = true
					data := telegram.RefreshData(f.rec, f.file.Entries[0].ID)
					c["data"] = data
					m["reply_markup"] = &telegram.InlineKeyboardMarkup{InlineKeyboard: [][]telegram.InlineKeyboardButton{telegram.RefreshKeyboard(data)}}
				}
			})
			f.afterRead = func() {
				switch what {
				case "pairing":
					f.rec.PairedAt = f.rec.PairedAt.Add(time.Second)
				case "registry":
					f.file.Entries[0].StateDir = "/fictional/changed"
				case "topic":
					f.rec.LoopTopics = map[string]int64{"other-example": 9}
				}
			}
			handleTelegramUpdate(env{ctx: context.Background(), stdout: &bytes.Buffer{}, stderr: &bytes.Buffer{}}, f.cfg, rec, rec, u)
			if f.reads != 1 || f.edits != 0 {
				t.Fatalf("changed %s: %d %d", what, f.reads, f.edits)
			}
		})
	}
	f := newRefreshFixture(t, 2)
	f.rec.TopicsEnabled = true
	f.rec.LoopTopics = map[string]int64{f.file.Entries[0].Loop: 9, f.file.Entries[1].Loop: 9}
	if _, ok := selectTelegramStatus(f.rec, f.file, nil, 9, ""); ok {
		t.Fatal("ambiguous topic")
	}
	if _, ok := selectTelegramStatus(f.rec, f.file, nil, 10, ""); ok {
		t.Fatal("unknown topic widened")
	}
}

func TestTelegramRefreshPacingAndNoRetries(t *testing.T) {
	for _, code := range []int{0, 400, 429, 500} {
		t.Run(fmt.Sprint(code), func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			f.editError = code
			f.ackError = true
			u := f.update(t, "example-tap", nil)
			f.handle(u)
			f.handle(u)
			if f.edits != 1 || f.sends != 0 {
				t.Fatalf("retry: %d %d", f.edits, f.sends)
			}
			if code == 429 && f.cfg.Refresh.next.Sub(f.clock) != 60*time.Second {
				t.Fatal("overflowed retry_after")
			}
			f.clock = f.clock.Add(61 * time.Second)
			f.handle(f.update(t, "example-next-tap", nil))
			if f.edits != 2 {
				t.Fatal("new explicit attempt refused")
			}
		})
	}
	r := newTelegramRefreshRuntime()
	now := time.Unix(100, 0)
	if r.admit(strings.Repeat("x", 257), now) {
		t.Fatal("oversize cache key")
	}
	for i := 0; i < 300; i++ {
		if !r.admit(fmt.Sprint(i), now.Add(time.Duration(i)*2*time.Second)) {
			t.Fatal(i)
		}
	}
	if len(r.seen) != 256 {
		t.Fatal(len(r.seen))
	}
	if !r.admit("299", now.Add(30*time.Minute)) {
		t.Fatal("TTL did not expire")
	}
}

func TestTelegramRefreshExpiredControlsAndBoundedText(t *testing.T) {
	f := newRefreshFixture(t, 16)
	items := make([]telegram.LoopStatusItem, 16)
	for i, e := range f.file.Entries {
		items[i] = telegram.LoopStatusItem{RegistrationID: e.ID, Loop: strings.Repeat("界", 250), Outcome: "available", CanPause: true, CanStop: true, CanResume: true, ExpectPrefix: "0123456789abcdef", LastOutcome: strings.Repeat("example", 500)}
	}
	selection, _ := selectTelegramStatus(f.rec, f.file, nil, 0, "")
	card := formatTelegramStatusCard("example-device", selection, items, "none", f.rec, f.clock, true, nil)
	if utf8.RuneCountInString(card.Text) > telegram.MaxMessageRunes || !strings.Contains(card.Text, "Updated:") || !strings.Contains(card.Text, "Coverage:") || !strings.Contains(card.Text, "Controls expired") {
		t.Fatal(card.Text)
	}
	if len(card.Markup.InlineKeyboard) != 1 || card.Markup.InlineKeyboard[0][0].Text != "Refresh" {
		t.Fatal("expired controls renewed")
	}
	f.clock = f.clock.Add(time.Hour)
	u := f.update(t, "example-old", func(c map[string]any) { c["message"].(map[string]any)["edit_date"] = f.clock.Unix() })
	f.handle(u)
	if f.edits != 1 || !strings.Contains(f.editTexts[0], "Controls expired") {
		t.Fatal("original age not retained")
	}
}

func TestTelegramRefreshInitialScopeNeverFallsBack(t *testing.T) {
	f := newRefreshFixture(t, 1)
	f.rec.TopicsEnabled = true
	f.rec.LoopTopics = map[string]int64{f.file.Entries[0].Loop: 9}
	for _, topic := range []int64{9, 10} {
		m := f.message(42, 1795000000, true)
		m["text"] = "/status"
		m["message_thread_id"] = topic
		m["is_topic_message"] = true
		f.handle(decodeRefreshUpdate(t, map[string]any{"update_id": 11, "message": m}))
	}
	if f.sends != 1 || f.reads != 1 {
		t.Fatalf("fallback or widened scope: sends=%d reads=%d", f.sends, f.reads)
	}
}

func TestTelegramRefreshOfflineReader(t *testing.T) {
	dir, entry := clientFixture(t)
	called := false
	cfg := telegramPollConfig{RegistryDir: dir, DaemonQuery: func(ctx context.Context, state, version string, offline bool) daemonStatus {
		called = true
		if !offline {
			t.Fatal("live daemon challenge")
		}
		return inspectDaemon(ctx, state, version, offline)
	}}
	item := readTelegramStatusItem(context.Background(), cfg, entry, time.Now())
	if !called || item.RegistrationID != entry.ID {
		t.Fatal("reader not executed")
	}
}

func TestTelegramRefreshSelectionUnchanged(t *testing.T) {
	f := newRefreshFixture(t, 2)
	a, _ := selectTelegramStatus(f.rec, f.file, nil, 0, "")
	b, _ := selectTelegramStatus(f.rec, f.file, nil, 0, "")
	if !reflect.DeepEqual(a, b) {
		t.Fatal("idempotent unchanged binding refused")
	}
}

func TestTelegramRefreshBatchIsolationAndOffset(t *testing.T) {
	for _, scenario := range []string{"valid", "malformed", "sender_alias"} {
		bad := scenario != "valid"
		t.Run(scenario, func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			f.cfg.Once = true
			f.cfg.Dir = t.TempDir()
			if err := telegram.SavePairing(f.cfg.Dir, f.rec); err != nil {
				t.Fatal(err)
			}
			m := f.message(44, 1795000000, false)
			cb := map[string]any{"id": "example-tap", "from": map[string]any{"id": 7001, "is_bot": false}, "message": m, "data": telegram.RefreshData(f.rec, "")}
			if scenario == "sender_alias" {
				cb["from"] = map[string]any{"id": 7002, "ID": 7001, "is_bot": false}
			}
			if scenario == "malformed" {
				m["message_id"] = "malformed"
			}
			first := map[string]any{"update_id": 11, "callback_query": cb}
			batch := []any{first}
			var entry registry.Entry
			if bad {
				f.cfg.RegistryDir, entry = clientFixture(t)
				if err := control.Save(entry.StateDir, control.File{Enabled: true}); err != nil {
					t.Fatal(err)
				}
				data, _ := telegram.EncodeControlCallback(telegram.ControlCallback{Action: telegram.ActionStop, RegistrationID: entry.ID})
				batch = append(batch, map[string]any{"update_id": 12, "callback_query": map[string]any{"id": "example-stop", "from": map[string]any{"id": 7001, "is_bot": false}, "message": map[string]any{"message_id": 45, "date": f.clock.Unix(), "chat": map[string]any{"id": 7001, "type": "private"}}, "data": data}})
			}
			b, _ := json.Marshal(batch)
			f.batch = string(b)
			f.beforeEdit = func() {
				rec, ok, err := telegram.LoadPairing(f.cfg.Dir)
				if err != nil || !ok || rec.LastUpdateOffset != 11 {
					t.Error("edit before persisted offset")
				}
			}
			var out, errb bytes.Buffer
			e := env{ctx: context.Background(), stdout: &out, stderr: &errb}
			if runTelegramPoller(e, f.cfg) != exitOK {
				t.Fatal(errb.String())
			}
			rec, _, _ := telegram.LoadPairing(f.cfg.Dir)
			if bad {
				ctl, err := control.Load(entry.StateDir)
				if err != nil || !ctl.Stop || rec.LastUpdateOffset != 12 || f.edits != 0 {
					t.Fatalf("following control lost: %+v offset=%d edits=%d", ctl, rec.LastUpdateOffset, f.edits)
				}
			} else if f.edits != 1 || rec.LastUpdateOffset != 11 {
				t.Fatalf("edits=%d offset=%d", f.edits, rec.LastUpdateOffset)
			}
			f.cfg.Refresh = newTelegramRefreshRuntime()
			before := f.edits
			if runTelegramPoller(e, f.cfg) != exitOK || f.edits != before {
				t.Fatal("replay after restart")
			}
		})
	}
}

type refreshTransport func(*http.Request) (*http.Response, error)

func (fn refreshTransport) RoundTrip(r *http.Request) (*http.Response, error) { return fn(r) }
func TestTelegramRefreshNetworkBudgetsAndUnknown(t *testing.T) {
	f := newRefreshFixture(t, 1)
	calls := []string{}
	c, err := telegram.NewClient(telegram.ClientConfig{Token: "123456789:EXAMPLE_REFRESH_TOKEN", BaseURL: "http://127.0.0.1", Timeout: time.Minute, HTTPClient: &http.Client{Transport: refreshTransport(func(r *http.Request) (*http.Response, error) {
		method := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
		calls = append(calls, method)
		deadline, ok := r.Context().Deadline()
		if !ok {
			t.Fatal("no child deadline")
		}
		max := 500 * time.Millisecond
		if method == "editMessageText" {
			max = 2 * time.Second
		}
		if left := time.Until(deadline); left > max || left <= 0 {
			t.Errorf("%s budget %v", method, left)
		}
		if method == "editMessageText" {
			return nil, context.DeadlineExceeded
		}
		var ack telegram.AnswerCallbackQueryRequest
		_ = json.NewDecoder(r.Body).Decode(&ack)
		if !strings.Contains(ack.Text, "unconfirmed") {
			t.Error(ack.Text)
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"ok":true,"result":true}`))}, nil
	})}})
	if err != nil {
		t.Fatal(err)
	}
	f.cfg.Client = c
	f.handle(f.update(t, "example-tap", nil))
	if !reflect.DeepEqual(calls, []string{"editMessageText", "answerCallbackQuery"}) {
		t.Fatal(calls)
	}
}

func TestTelegramRefreshMalformedSuccessIsNotConfirmed(t *testing.T) {
	f := newRefreshFixture(t, 1)
	f.badResult = true
	f.handle(f.update(t, "example-tap", nil))
	if f.edits != 1 || f.sends != 0 || f.acks != 1 || !strings.Contains(f.texts[0], "unconfirmed") {
		t.Fatalf("edits=%d sends=%d texts=%v", f.edits, f.sends, f.texts)
	}
}

func TestTelegramRefreshNoTimerAndPartialCoverage(t *testing.T) {
	f := newRefreshFixture(t, 3)
	f.clock = f.clock.Add(time.Hour)
	if f.edits+f.reads != 0 {
		t.Fatal("automatic refresh")
	}
	f.cfg.Refresh.Read = func(ctx context.Context, cfg telegramPollConfig, e registry.Entry, now time.Time) telegram.LoopStatusItem {
		f.reads++
		return telegram.LoopStatusItem{RegistrationID: e.ID, Loop: e.Loop, Outcome: []string{"available", "partial", "unavailable"}[f.reads-1]}
	}
	f.handle(f.update(t, "example-tap", nil))
	if f.edits != 1 || !strings.Contains(f.editTexts[0], "1 available, 1 partial, 1 unavailable") {
		t.Fatal(f.editTexts)
	}
}

func TestTelegramRefreshConfigBindingChange(t *testing.T) {
	for _, mutation := range []string{"none", "rename", "state_dir", "missing"} {
		t.Run(mutation, func(t *testing.T) {
			dir, entry := clientFixture(t)
			now := time.Now().UTC()
			rec := telegram.PairingRecord{SchemaVersion: 1, BotID: 100001, BotUsername: "example_bot", AllowedUserID: 7001, AllowedChatID: 7001, Mode: telegram.ModeAlerts, PairedAt: now.Add(-time.Hour), UpdatedAt: now}
			r := newTelegramRefreshRuntime()
			r.Pairing = func(string) (telegram.PairingRecord, bool, error) { return rec, true, nil }
			cfg := telegramPollConfig{RegistryDir: dir, Now: func() time.Time { return now }, StaleAfter: 10 * time.Minute, DaemonQuery: inspectDaemon, Refresh: r}
			reads := 0
			r.Read = func(ctx context.Context, c telegramPollConfig, e registry.Entry, at time.Time) telegram.LoopStatusItem {
				reads++
				item := readTelegramStatusItem(ctx, c, e, at)
				if item.Outcome != "available" {
					t.Fatalf("precondition item outcome %q", item.Outcome)
				}
				original, err := os.ReadFile(e.ConfigPath)
				if err != nil {
					t.Fatal(err)
				}
				changed := string(original)
				switch mutation {
				case "rename":
					changed = strings.Replace(changed, "name: example-loop", "name: changed-loop", 1)
				case "state_dir":
					changed = strings.Replace(changed, "state_dir: state", "state_dir: different-state", 1)
				}
				if err := os.WriteFile(e.ConfigPath, []byte(changed), 0600); err != nil {
					t.Fatal(err)
				}
				if mutation == "missing" {
					if err := os.Remove(e.ConfigPath); err != nil {
						t.Fatal(err)
					}
				}
				return item
			}
			scope := ""
			_, ok := collectTelegramStatus(context.Background(), cfg, r, rec, telegram.StatusMessage{MessageID: 44, ChatID: 7001, AuthorID: 100001, AuthorBot: true, Date: now.Unix()}, &scope)
			if reads != 1 {
				t.Fatalf("expected actual reader; got %d", reads)
			}
			_, stillValid := clientConfig(entry)
			if mutation == "none" {
				if !ok || !stillValid {
					t.Fatal("unchanged binding refused")
				}
				return
			}
			if stillValid {
				t.Fatal("mutation did not invalidate real config binding")
			}
			if ok {
				t.Fatal("refresh publication admitted after real config binding became invalid")
			}
		})
	}
}

func TestTelegramRefreshBindingValidationBudget(t *testing.T) {
	for _, scenario := range []string{"unchanged", "unavailable", "cancel", "deadline", "invalid"} {
		t.Run(scenario, func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			calls := 0
			f.cfg.Refresh.Binding = func(registry.Entry) bool {
				calls++
				if scenario == "cancel" {
					cancel()
				}
				if scenario == "deadline" {
					f.clock = f.clock.Add(telegramCollectBudget)
				}
				return scenario != "invalid"
			}
			if scenario == "unavailable" {
				f.cfg.Refresh.Read = func(context.Context, telegramPollConfig, registry.Entry, time.Time) telegram.LoopStatusItem {
					return telegram.LoopStatusItem{Outcome: "unavailable"}
				}
			}
			_, ok := collectTelegramStatus(ctx, f.cfg, f.cfg.Refresh, f.rec, telegram.StatusMessage{Date: f.clock.Unix()}, nil)
			want := scenario == "unchanged" || scenario == "unavailable"
			if ok != want {
				t.Fatalf("publication=%v want=%v", ok, want)
			}
			if scenario == "unavailable" && calls != 0 {
				t.Fatal("unavailable row required new evidence")
			}
			if scenario != "unavailable" && calls != 1 {
				t.Fatalf("binding checks=%d", calls)
			}
		})
	}
}

func TestTelegramRefreshCallbackAliases(t *testing.T) {
	for _, field := range []string{"id", "data", "from", "sender_id", "sender_bot", "callback_query"} {
		t.Run(field, func(t *testing.T) {
			f := newRefreshFixture(t, 1)
			m, _ := json.Marshal(f.message(44, 1795000000, false))
			data, _ := json.Marshal(telegram.RefreshData(f.rec, ""))
			sender := `{"id":7001,"is_bot":false}`
			extra := ""
			switch field {
			case "id":
				extra = `,"ID":"alias"`
			case "data":
				extra = `,"DATA":` + string(data)
			case "from":
				extra = `,"FROM":` + sender
			case "sender_id":
				sender = `{"id":7002,"is_bot":false,"ID":7001}`
			case "sender_bot":
				sender = `{"id":7001,"is_bot":true,"IS_BOT":false}`
			}
			cb := `{"id":"example-tap","from":` + sender + `,"data":` + string(data) + `,"message":` + string(m) + extra + `}`
			raw := `{"update_id":11,"callback_query":` + cb
			if field == "callback_query" {
				raw += `,"CALLBACK_QUERY":` + cb
			}
			raw += `}`
			var u telegram.Update
			if err := json.Unmarshal([]byte(raw), &u); err != nil {
				t.Fatal(err)
			}
			f.handle(u)
			if u.CallbackStatus != nil || f.reads != 0 || f.edits != 0 {
				t.Fatalf("alias admitted: reads=%d edits=%d", f.reads, f.edits)
			}
		})
	}
}
