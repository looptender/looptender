package telegram

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const noticeToken = "123456:example-token"

type noticeStandIn struct {
	dir string
	url string
	mu  sync.Mutex
	out map[string][2]any
}

func (s *noticeStandIn) answer(method string, status int, body string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.out[method] = [2]any{status, body}
}

func newNoticeStandIn(t *testing.T) *noticeStandIn {
	t.Helper()
	t.Setenv(TokenEnv, "")
	s := &noticeStandIn{dir: t.TempDir(), out: map[string][2]any{}}
	now := time.Now().UTC()
	if err := SaveToken(s.dir, noticeToken); err != nil {
		t.Fatal(err)
	}
	if err := SavePairing(s.dir, PairingRecord{SchemaVersion: 1, Mode: ModeAlerts, BotID: 1, BotUsername: "example_bot", AllowedUserID: 42, AllowedChatID: 42, PairedAt: now, UpdatedAt: now}); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		defer s.mu.Unlock()
		method := filepath.Base(r.URL.Path)
		if a, ok := s.out[method]; ok {
			w.WriteHeader(a[0].(int))
			_, _ = w.Write([]byte(a[1].(string)))
			return
		}
		if method == "getUpdates" {
			_, _ = w.Write([]byte(`{"ok":true,"result":[]}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true,"result":{"message_id":2,"date":1}}`))
	}))
	t.Cleanup(srv.Close)
	s.url = srv.URL
	return s
}

func (s *noticeStandIn) client(t *testing.T, token string) *Client {
	t.Helper()
	c, err := NewNoticeClient(s.dir, 42, ClientConfig{Token: token, BaseURL: s.url})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func (s *noticeStandIn) send(c *Client, chat, topic int64) {
	_, _ = c.SendMessage(context.Background(), SendMessageRequest{ChatID: chat, MessageThreadID: topic, Text: "example"})
}

func (s *noticeStandIn) want(t *testing.T, state string, environment bool) {
	t.Helper()
	if got := InspectNotices(s.dir); got.State != state || got.Environment != environment {
		t.Fatalf("state = %+v, want %s (environment %t)", got, state, environment)
	}
}

func TestOnlyBotAPICodesMarkThePairingAsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		status      int
		body        string
		chat, topic int64
		want        string
	}{
		"revoked token":         {401, `{"ok":false,"error_code":401}`, 42, 0, NoticesTokenRefused},
		"unknown token":         {404, `{"ok":false,"error_code":404}`, 42, 0, NoticesTokenRefused},
		"blocked bot":           {403, `{"ok":false,"error_code":403}`, 42, 0, NoticesChatRefused},
		"chat not found":        {400, `{"ok":false,"error_code":400}`, 42, 0, NoticesChatRefused},
		"deleted topic":         {400, `{"ok":false,"error_code":400}`, 42, 7, NoticesReady},
		"another chat":          {403, `{"ok":false,"error_code":403}`, 43, 0, NoticesReady},
		"too many requests":     {429, `{"ok":false,"error_code":429}`, 42, 0, NoticesReady},
		"server error":          {500, `{"ok":false,"error_code":500}`, 42, 0, NoticesUnreachable},
		"refusal by a proxy":    {401, `example`, 42, 0, NoticesUnreachable},
		"refusal without codes": {403, `{"ok":false}`, 42, 0, NoticesUnreachable},
		"unreadable answer":     {200, `{`, 42, 0, NoticesUnreachable},
	} {
		t.Run(name, func(t *testing.T) {
			s := newNoticeStandIn(t)
			s.answer("sendMessage", tc.status, tc.body)
			s.send(s.client(t, noticeToken), tc.chat, tc.topic)
			s.want(t, tc.want, false)
			if b, err := os.ReadFile(filepath.Join(s.dir, NoticeFaultsFile)); err == nil && strings.Contains(string(b), "example") {
				t.Fatalf("the record carries more than codes: %s", b)
			}
		})
	}
}

func TestAnOutageDoesNotHideARefusalAndPollingDoesNotClearABlockedChat(t *testing.T) {
	s := newNoticeStandIn(t)
	c := s.client(t, noticeToken)
	s.answer("sendMessage", 401, `{"ok":false,"error_code":401}`)
	s.send(c, 42, 0)
	s.answer("sendMessage", 502, "example")
	s.send(c, 42, 0)
	s.want(t, NoticesTokenRefused, false)
	s.answer("sendMessage", 403, `{"ok":false,"error_code":403}`)
	s.send(c, 42, 0)
	s.want(t, NoticesChatRefused, false)
	if _, err := c.GetUpdates(context.Background(), GetUpdatesRequest{}); err != nil {
		t.Fatal(err)
	}
	s.want(t, NoticesChatRefused, false)
	s.mu.Lock()
	delete(s.out, "sendMessage")
	s.mu.Unlock()
	s.send(c, 42, 0)
	s.want(t, NoticesReady, false)
	if _, err := os.Stat(filepath.Join(s.dir, NoticeFaultsFile)); !os.IsNotExist(err) {
		t.Fatalf("a working channel keeps a record: %v", err)
	}
}

func TestAPollerWithARefusedTokenIsRecorded(t *testing.T) {
	s := newNoticeStandIn(t)
	s.answer("getUpdates", 401, `{"ok":false,"error_code":401}`)
	_, _ = s.client(t, noticeToken).GetUpdates(context.Background(), GetUpdatesRequest{})
	s.want(t, NoticesTokenRefused, false)
}

func TestAReplacedTokenIsNotBlamedForTheOldOne(t *testing.T) {
	s := newNoticeStandIn(t)
	s.answer("sendMessage", 401, `{"ok":false,"error_code":401}`)
	old := s.client(t, noticeToken)
	s.send(old, 42, 0)
	s.want(t, NoticesTokenRefused, false)
	time.Sleep(20 * time.Millisecond)
	if err := SaveToken(s.dir, "123456:example-new-token"); err != nil {
		t.Fatal(err)
	}
	s.want(t, NoticesReady, false)
	s.send(old, 42, 0)
	s.want(t, NoticesReady, false)
	s.send(s.client(t, "123456:example-new-token"), 42, 0)
	s.want(t, NoticesTokenRefused, false)
}

func TestATokenFromTheEnvironmentIsKeptApartFromTheSavedOne(t *testing.T) {
	s := newNoticeStandIn(t)
	s.answer("sendMessage", 401, `{"ok":false,"error_code":401}`)
	s.send(s.client(t, "654321:example-other"), 42, 0)
	s.want(t, NoticesTokenRefused, true)
	s.mu.Lock()
	delete(s.out, "sendMessage")
	s.mu.Unlock()
	s.send(s.client(t, noticeToken), 42, 0)
	s.want(t, NoticesTokenRefused, true)
	if err := ClearEnvironmentNoticeFaults(s.dir); err != nil {
		t.Fatal(err)
	}
	s.want(t, NoticesReady, false)
}

func TestAnAnswerToTheSavedTokenEndsAnEnvironmentTokensOutage(t *testing.T) {
	s := newNoticeStandIn(t)
	other := "654321:example-other"
	s.answer("sendMessage", 500, `{"ok":false,"error_code":500}`)
	s.send(s.client(t, other), 42, 0)
	s.want(t, NoticesUnreachable, true)
	s.send(s.client(t, noticeToken), 42, 0)
	s.want(t, NoticesUnreachable, false)
	s.mu.Lock()
	delete(s.out, "sendMessage")
	s.mu.Unlock()
	s.send(s.client(t, noticeToken), 42, 0)
	s.want(t, NoticesReady, false)
}

func TestAnAnswerToAnEnvironmentTokenKeepsTheSavedTokensOutage(t *testing.T) {
	s := newNoticeStandIn(t)
	s.answer("sendMessage", 500, `{"ok":false,"error_code":500}`)
	s.send(s.client(t, noticeToken), 42, 0)
	s.mu.Lock()
	delete(s.out, "sendMessage")
	s.mu.Unlock()
	s.send(s.client(t, "654321:example-other"), 42, 0)
	s.want(t, NoticesUnreachable, false)
}

func TestACancelledSendAndAnUnpairedDeviceRecordNothing(t *testing.T) {
	s := newNoticeStandIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, _ = s.client(t, noticeToken).SendMessage(ctx, SendMessageRequest{ChatID: 42, Text: "example"})
	s.want(t, NoticesReady, false)
	missing := filepath.Join(t.TempDir(), "absent")
	c, err := NewNoticeClient(missing, 42, ClientConfig{Token: noticeToken, BaseURL: s.url})
	if err != nil {
		t.Fatal(err)
	}
	s.answer("sendMessage", 401, `{"ok":false,"error_code":401}`)
	s.send(c, 42, 0)
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("a send created the Telegram folder: %v", err)
	}
	if got := InspectNotices(missing); got.State != NoticesNotSetUp || got.Problem() {
		t.Fatalf("an unpaired device = %+v", got)
	}
}

func TestAnUnreadableFaultRecordIsShownAndReplacedByTheNextAnswer(t *testing.T) {
	s := newNoticeStandIn(t)
	path := filepath.Join(s.dir, NoticeFaultsFile)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	s.want(t, NoticesUnknown, false)
	s.send(s.client(t, noticeToken), 42, 0)
	s.want(t, NoticesReady, false)
}

func TestSendersAtTheSameTimeLoseNoRefusal(t *testing.T) {
	s := newNoticeStandIn(t)
	s.answer("sendMessage", 401, `{"ok":false,"error_code":401}`)
	var wg sync.WaitGroup
	for i := range 6 {
		token := noticeToken
		if i%2 == 1 {
			token = "654321:example-other"
		}
		c := s.client(t, token)
		wg.Add(1)
		go func() {
			defer wg.Done()
			s.send(c, 42, 0)
		}()
	}
	wg.Wait()
	f, err := loadNoticeFaults(s.dir)
	if err != nil || f.Saved.Token == nil || f.Environment.Token == nil {
		t.Fatalf("faults = %+v %v", f, err)
	}
}
