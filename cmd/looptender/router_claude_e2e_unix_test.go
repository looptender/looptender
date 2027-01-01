//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/router/standin"
)

type claudeSub struct {
	id, label, dir, account, token string
}

type claudeRouterHarness struct {
	t           *testing.T
	routerDir   string
	accountsDir string
	subs        []claudeSub
	up          *standin.Upstream
	provider    *httptest.Server
	seen        *accountSeen
	keychain    *fakeKeychain
}

var turnTrust string

type accountSeen struct {
	mu       sync.Mutex
	accounts []string
	ids      []string
}

func (a *accountSeen) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		found := ""
		for _, id := range a.ids {
			if bytes.Contains(body, []byte(id)) {
				found = id
			}
		}
		a.mu.Lock()
		a.accounts = append(a.accounts, found)
		a.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

func (a *accountSeen) list() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.accounts...)
}

type fakeKeychain struct {
	mu    sync.Mutex
	items map[string][]byte
	errs  map[string]error
	reads int
}

func (k *fakeKeychain) read(_ context.Context, service string) ([]byte, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.reads++
	if err := k.errs[service]; err != nil {
		return nil, err
	}
	if b, ok := k.items[service]; ok {
		return b, nil
	}
	return nil, login.ErrNotFound
}

func (k *fakeKeychain) set(dir string, item []byte, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	svc := login.ClaudeKeychainService(dir)
	if err != nil {
		k.errs[svc] = err
		delete(k.items, svc)
		return
	}
	delete(k.errs, svc)
	k.items[svc] = item
}

func claudeItem(token string, expires time.Time) []byte {
	return []byte(fmt.Sprintf(`{"claudeAiOauth":{"accessToken":%q,"refreshToken":"fictional-refresh","expiresAt":%d}}`, token, expires.UnixMilli()))
}

func newClaudeRouterHarness(t *testing.T, subs ...claudeSub) *claudeRouterHarness {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	h := &claudeRouterHarness{t: t, routerDir: shortRouterTestDir(t, "rclaude-"), up: &standin.Upstream{}, seen: &accountSeen{}}
	h.keychain = &fakeKeychain{items: map[string][]byte{}, errs: map[string]error{}}
	turnTrust = filepath.Join(h.routerDir, routerFrontCertName)
	t.Cleanup(func() { turnTrust = "" })
	base := t.TempDir()
	h.accountsDir = filepath.Join(base, "accounts")
	workDir := filepath.Join(base, "work")
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := range subs {
		s := &subs[i]
		s.dir = filepath.Join(base, s.label)
		if err := os.MkdirAll(s.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		acct := fmt.Sprintf(`{"oauthAccount":{"accountUuid":%q,"emailAddress":"%s@example.com"}}`, s.account, s.label)
		if err := os.WriteFile(filepath.Join(s.dir, ".claude.json"), []byte(acct), 0o600); err != nil {
			t.Fatal(err)
		}
		h.keychain.set(s.dir, claudeItem(s.token, time.Now().Add(2*time.Hour)), nil)
		h.seen.ids = append(h.seen.ids, s.account)
	}
	h.subs = subs
	err := accounts.Update(h.accountsDir, func(f *accounts.File) error {
		for _, s := range subs {
			e := accounts.Entry{
				ID:        s.id,
				Label:     s.label,
				Provider:  login.ProviderClaude,
				Mode:      "explicit_directory",
				Directory: s.dir,
				CLI:       "/usr/local/bin/claude",
				Workdir:   workDir,
				Revision:  "fedcba9876543210fedcba9876543210",
				UpdatedAt: time.Now().UTC(),
			}
			e.Context = accounts.Context(*f, e, nil)
			f.Entries = append(f.Entries, e)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("accounts.Update: %v", err)
	}
	prev := routerLoginStore
	routerLoginStore = login.Config{OS: "darwin", Keychain: h.keychain.read}
	t.Cleanup(func() { routerLoginStore = prev })
	h.provider = httptest.NewServer(h.seen.wrap(h.up))
	t.Cleanup(h.provider.Close)
	return h
}

type runningCommand struct {
	out    *lockedBuffer
	cancel context.CancelFunc
	done   chan int
}

func (h *claudeRouterHarness) start(args ...string) *runningCommand {
	rc := &runningCommand{out: &lockedBuffer{}, done: make(chan int, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	rc.cancel = cancel
	go func() { rc.done <- run(ctx, args, rc.out, rc.out) }()
	h.t.Cleanup(func() { rc.stop() })
	return rc
}

func (rc *runningCommand) stop() int {
	rc.cancel()
	select {
	case c := <-rc.done:
		rc.done <- c
		return c
	case <-time.After(10 * time.Second):
		return -1
	}
}

func (h *claudeRouterHarness) waitFor(rc *runningCommand, re string) string {
	h.t.Helper()
	rx := regexp.MustCompile(re)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if m := rx.FindStringSubmatch(rc.out.String()); m != nil {
			return m[len(m)-1]
		}
		time.Sleep(15 * time.Millisecond)
	}
	h.t.Fatalf("timed out waiting for %q in %q", re, rc.out.String())
	return ""
}

func (h *claudeRouterHarness) startRouter() *runningCommand {
	rc := h.start("router", "run", "--dir", h.routerDir, "--accounts", h.accountsDir)
	h.waitFor(rc, `router: answering in`)
	return rc
}

func (h *claudeRouterHarness) startFront(port string) (*runningCommand, string) {
	return h.startFrontAs(port, "--tls")
}

func (h *claudeRouterHarness) startFrontAs(port string, extra ...string) (*runningCommand, string) {
	rc := h.start(append([]string{"router", "front", "--dir", h.routerDir, "--port", port, "--upstream", h.provider.URL, "--drain", "1s"}, extra...)...)
	return rc, h.waitFor(rc, `front: listening on (https?://127\.0\.0\.1:\d+)`)
}

func (h *claudeRouterHarness) point(frontURL, settingsPath string) (baseURL, secret string) {
	h.t.Helper()
	code, stdout, stderr := runRouterCLI(h.t, "on", "--dir", h.routerDir, "--accounts", h.accountsDir, "--front-url", frontURL, "--settings", settingsPath)
	if code != exitOK {
		h.t.Fatalf("router on: %d %s %s", code, stdout, stderr)
	}
	env := readPointedSettingsEnv(h.t, settingsPath)
	return env[pointer.KeyBaseURL], extractClientSecret(h.t, env[pointer.KeyHeaders])
}

func claudeBody(account, session string) string {
	uid, _ := json.Marshal(map[string]string{"device_id": "abab", "account_uuid": account, "session_id": session})
	b, _ := json.Marshal(map[string]any{"model": "claude-sonnet-4-6", "messages": []any{}, "metadata": map[string]string{"user_id": string(uid)}})
	return string(b)
}

func sendTurn(t *testing.T, baseURL, secret, token, account, session string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, baseURL+"/v1/messages", strings.NewReader(claudeBody(account, session)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("x-claude-code-session-id", session)
	if secret != "" {
		req.Header.Set(pointer.SecretHeader, secret)
	}
	resp, err := trustingClient(t, turnTrust).Do(req)
	if err != nil {
		return 0, err.Error()
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b)
}

func limitStep(reset time.Time) standin.Step {
	return standin.Step{Status: http.StatusTooManyRequests, Header: map[string]string{
		"Retry-After":                                "3600",
		"anthropic-ratelimit-unified-status":         "rejected",
		"anthropic-ratelimit-unified-5h-status":      "rejected",
		"anthropic-ratelimit-unified-5h-utilization": "1.0",
		"anthropic-ratelimit-unified-5h-reset":       fmt.Sprint(reset.Unix()),
	}, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`}
}

func TestRouterRoutesClaudeKeychainLogins(t *testing.T) {
	home := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, home, spare)
	home, spare = h.subs[0], h.subs[1]

	h.up.Script(home.token, limitStep(time.Now().Add(time.Hour)))
	h.up.Script(spare.token, standin.Step{Events: 2})

	router := h.startRouter()
	front, frontURL := h.startFront("0")
	settings := filepath.Join(home.dir, "settings.json")
	baseURL, secret := h.point(frontURL, settings)

	const session = "33333333-2222-4333-8444-555555555555"
	if code, body := sendTurn(t, baseURL, secret, home.token, home.account, session); code != http.StatusOK || !strings.Contains(body, "event: message") {
		t.Fatalf("first turn: %d %q", code, body)
	}
	if code, _ := sendTurn(t, baseURL, secret, home.token, home.account, session); code != http.StatusOK {
		t.Fatalf("next turn: %d", code)
	}
	if h.up.Served(home.token) != 1 || h.up.Served(spare.token) != 2 {
		t.Fatalf("served main=%d spare=%d, want 1 and 2", h.up.Served(home.token), h.up.Served(spare.token))
	}
	if got := h.seen.list(); len(got) != 3 || got[0] != home.account || got[1] != spare.account || got[2] != spare.account {
		t.Fatalf("accounts named upstream = %v", got)
	}

	code, stdout, stderr := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
	if code != exitOK {
		t.Fatalf("status: %d %s", code, stderr)
	}
	var st routerStatusOut
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatal(err)
	}
	if st.Routed < 1 || len(st.Subscriptions) != 2 || st.Subscriptions[0].Login != "not_read" || st.Subscriptions[1].Login != login.StateReadable {
		t.Fatalf("status = %+v", st)
	}

	if code, stdout, stderr := runRouterCLI(t, "off", "--dir", h.routerDir); code != exitOK {
		t.Fatalf("router off: %d %s %s", code, stdout, stderr)
	}
	router.stop()
	front.stop()
	logs := router.out.String() + front.out.String() + stdout
	for _, v := range []string{home.token, spare.token, secret, home.account, spare.account, "example.com"} {
		if strings.Contains(logs, v) {
			t.Fatalf("output leaked a sensitive value: %s", logs)
		}
	}
}

func TestRouterClaudeLoginProblemsPassThrough(t *testing.T) {
	cases := []struct {
		name  string
		err   error
		item  func(token string) []byte
		state string
		text  string
	}{
		{name: "missing item", err: login.ErrNotFound, state: login.StateMissing, text: "no login found"},
		{name: "locked keychain", err: login.ErrLocked, state: login.StateLocked, text: "keychain is locked"},
		{name: "unanswered prompt", err: login.ErrPrompt, state: login.StatePrompt, text: "asked for permission"},
		{name: "refused access", err: login.ErrDenied, state: login.StateDenied, text: "refused"},
		{name: "expired login", item: func(tok string) []byte { return claudeItem(tok, time.Now().Add(-time.Minute)) }, state: login.StateExpired, text: "expired"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
			spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
			h := newClaudeRouterHarness(t, home, spare)
			home, spare = h.subs[0], h.subs[1]
			if c.item != nil {
				h.keychain.set(spare.dir, c.item(spare.token), nil)
			} else {
				h.keychain.set(spare.dir, nil, c.err)
			}
			h.up.Script(home.token, limitStep(time.Now().Add(time.Hour)))

			h.startRouter()
			_, frontURL := h.startFront("0")
			baseURL, secret := h.point(frontURL, filepath.Join(home.dir, "settings.json"))

			code, _ := sendTurn(t, baseURL, secret, home.token, home.account, "44444444-2222-4333-8444-555555555555")
			if code != http.StatusTooManyRequests {
				t.Fatalf("status %d, want the provider's own 429 passed through", code)
			}
			if h.up.Served(spare.token) != 0 {
				t.Fatal("a subscription whose login could not be used was sent a request")
			}
			if got := h.seen.list(); len(got) == 0 || got[len(got)-1] != home.account {
				t.Fatalf("accounts named upstream = %v", got)
			}
			code2, stdout, _ := runRouterCLI(t, "status", "--dir", h.routerDir)
			if code2 != exitOK || !strings.Contains(stdout, "spare: ") || !strings.Contains(stdout, c.text) || !strings.Contains(stdout, "own login") {
				t.Fatalf("status text %q does not explain %s", stdout, c.state)
			}
			_, js, _ := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
			var st routerStatusOut
			if json.Unmarshal([]byte(js), &st) != nil || len(st.Subscriptions) != 2 || st.Subscriptions[1].Login != c.state {
				t.Fatalf("status json %s", js)
			}
			runRouterCLI(t, "off", "--dir", h.routerDir)
		})
	}
}

func TestRouterHomeSubscription(t *testing.T) {
	home := t.TempDir()
	spareDir := filepath.Join(t.TempDir(), "spare")
	entries := []accounts.Entry{
		{ID: "b-default", Provider: login.ProviderClaude, Mode: "inherited"},
		{ID: "c-spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: spareDir},
		{ID: "a-codex", Provider: login.ProviderCodex, Mode: "explicit_directory", Directory: spareDir},
	}
	cases := []struct {
		dir, home, want, provider string
		ok                        bool
	}{
		{dir: filepath.Join(home, ".claude"), home: home, want: "b-default", ok: true},
		{dir: spareDir, home: home, want: "c-spare", ok: true},
		{dir: spareDir + "/", home: home, want: "c-spare", ok: true},
		{dir: filepath.Join(home, ".claude"), home: "", ok: false},
		{dir: filepath.Join(home, "elsewhere"), home: home, ok: false},
		{dir: spareDir, home: home, provider: login.ProviderCodex, want: "a-codex", ok: true},
		{dir: filepath.Join(home, ".codex"), home: home, provider: login.ProviderCodex, ok: false},
	}
	for _, c := range cases {
		if c.provider == "" {
			c.provider = login.ProviderClaude
		}
		got, ok := routerHomeSubscription(entries, c.dir, c.home, c.provider)
		if got != c.want || ok != c.ok {
			t.Errorf("routerHomeSubscription(%q, home %q) = %q, %v; want %q, %v", c.dir, c.home, got, ok, c.want, c.ok)
		}
	}
}

func TestRouterDoesNotRereadAFailedKeychainItem(t *testing.T) {
	cases := []struct {
		name   string
		err    error
		person bool
	}{
		{name: "refused", err: login.ErrDenied, person: true},
		{name: "prompt", err: login.ErrPrompt, person: true},
		{name: "locked", err: login.ErrLocked},
		{name: "missing", err: login.ErrNotFound},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			home := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
			spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
			h := newClaudeRouterHarness(t, home, spare)
			home, spare = h.subs[0], h.subs[1]
			h.keychain.set(spare.dir, nil, c.err)
			h.up.Script(home.token, limitStep(time.Now().Add(time.Hour)))
			h.startRouter()
			_, frontURL := h.startFront("0")
			baseURL, secret := h.point(frontURL, filepath.Join(home.dir, "settings.json"))

			for i := 0; i < 4; i++ {
				session := fmt.Sprintf("8888888%d-2222-4333-8444-555555555555", i)
				if code, _ := sendTurn(t, baseURL, secret, home.token, home.account, session); code != http.StatusTooManyRequests {
					t.Fatalf("turn %d: %d", i, code)
				}
			}
			h.keychain.mu.Lock()
			reads := h.keychain.reads
			h.keychain.mu.Unlock()
			if reads != 1 {
				t.Fatalf("the keychain was read %d times over four turns, want 1", reads)
			}
			_, stdout, _ := runRouterCLI(t, "status", "--dir", h.routerDir)
			if !strings.Contains(stdout, "`looptender router retry --account spare`") {
				t.Fatalf("status does not say how to clear the hold: %q", stdout)
			}
			if c.person && !strings.Contains(stdout, "Not read again until you run") {
				t.Fatalf("status does not say a person must act: %q", stdout)
			}

			h.keychain.set(spare.dir, claudeItem(spare.token, time.Now().Add(time.Hour)), nil)
			t.Setenv("BB_THREAD_ID", "thr_example_agent")
			if code, _, stderr := runRouterCLI(t, "retry", "--dir", h.routerDir, "--account", "spare"); code == exitOK || !strings.Contains(stderr, "refused inside a supervised session") {
				t.Fatalf("retry from a BB thread: %d %q", code, stderr)
			}
			t.Setenv("BB_THREAD_ID", "")
			if code, stdout, stderr := runRouterCLI(t, "retry", "--dir", h.routerDir, "--account", "spare"); code != exitOK || !strings.Contains(stdout, "1 held") {
				t.Fatalf("retry: %d %q %q", code, stdout, stderr)
			}
			if code, _ := sendTurn(t, baseURL, secret, home.token, home.account, "99999999-2222-4333-8444-555555555555"); code != http.StatusOK {
				t.Fatalf("turn after retry: %d", code)
			}
			if h.up.Served(spare.token) != 1 {
				t.Fatalf("spare served %d after retry", h.up.Served(spare.token))
			}
			runRouterCLI(t, "off", "--dir", h.routerDir)
		})
	}
}

func TestRouterHomeSubscriptionWithTheDefaultLoginMark(t *testing.T) {
	home := t.TempDir()
	mainDir := filepath.Join(t.TempDir(), "main")
	spareDir := filepath.Join(t.TempDir(), "spare")
	defaultDir := filepath.Join(home, ".claude")
	marked := []accounts.Entry{
		{ID: "b-main", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: mainDir, DefaultLogin: true},
		{ID: "a-spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: spareDir},
	}
	unmarked := []accounts.Entry{
		{ID: "b-main", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: mainDir},
		{ID: "a-spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: spareDir},
	}
	explicitDefault := append([]accounts.Entry{{ID: "c-explicit-default", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: defaultDir}}, marked...)
	cases := []struct {
		name     string
		entries  []accounts.Entry
		dir      string
		home     string
		provider string
		want     string
		ok       bool
	}{
		{name: "default folder goes to the marked account", entries: marked, dir: defaultDir, home: home, want: "b-main", ok: true},
		{name: "marked account's own folder stays its own", entries: marked, dir: mainDir, home: home, want: "b-main", ok: true},
		{name: "other account's folder is unchanged", entries: marked, dir: spareDir, home: home, want: "a-spare", ok: true},
		{name: "no mark leaves the default folder without a home", entries: unmarked, dir: defaultDir, home: home, ok: false},
		{name: "no mark keeps explicit folders", entries: unmarked, dir: mainDir, home: home, want: "b-main", ok: true},
		{name: "mark does not apply to another folder", entries: marked, dir: filepath.Join(home, "elsewhere"), home: home, ok: false},
		{name: "mark needs a known home", entries: marked, dir: defaultDir, home: "", ok: false},
		{name: "mark is for Claude Code only", entries: marked, dir: filepath.Join(home, ".codex"), home: home, provider: login.ProviderCodex, ok: false},
		{name: "a folder match wins over the mark", entries: explicitDefault, dir: defaultDir, home: home, want: "c-explicit-default", ok: true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if c.provider == "" {
				c.provider = login.ProviderClaude
			}
			got, ok := routerHomeSubscription(c.entries, c.dir, c.home, c.provider)
			if got != c.want || ok != c.ok {
				t.Errorf("routerHomeSubscription = %q, %v; want %q, %v", got, ok, c.want, c.ok)
			}
		})
	}
}

func TestPlanRouterOnWithTheDefaultLoginMark(t *testing.T) {
	home := t.TempDir()
	mainDir := filepath.Join(t.TempDir(), "main")
	spareDir := filepath.Join(t.TempDir(), "spare")
	catalog := func(mark bool) *accounts.File {
		return &accounts.File{Entries: []accounts.Entry{
			{ID: "0123456789abcdef0123456789abcdef", Label: "main", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: mainDir, DefaultLogin: mark},
			{ID: "fedcba9876543210fedcba9876543210", Label: "spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: spareDir},
		}}
	}
	rec := routerServiceRecord{Port: 4242, TLS: true}
	cases := []struct {
		name     string
		mark     bool
		set      []string
		need     string
		home     string
		order    []string
		refusing bool
	}{
		{name: "no mark asks to name the default login", mark: false, need: routerNeedDefaultLogin, refusing: true},
		{name: "mark makes the plan whole, two subscriptions", mark: true, home: "0123456789abcdef0123456789abcdef", order: []string{"main", "spare"}},
		{name: "mark outside the set asks for the set step", mark: true, set: []string{"fedcba9876543210fedcba9876543210"}, need: routerNeedRouterSet, refusing: true},
		{name: "mark inside the set plans", mark: true, set: []string{"0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"}, home: "0123456789abcdef0123456789abcdef", order: []string{"main", "spare"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			plan, refusal, need := planRouterOnNeed(routerOnInputs{Record: rec, Recorded: true, Catalog: catalog(c.mark), Set: c.set, UserHome: home})
			if need.kind != c.need || (refusal != "") != c.refusing {
				t.Fatalf("need %q refusal %q; want need %q refusing %v", need.kind, refusal, c.need, c.refusing)
			}
			if c.refusing {
				return
			}
			if plan.Home != c.home || strings.Join(plan.Order, ",") != strings.Join(c.order, ",") || len(plan.IDs) != 2 {
				t.Fatalf("plan = %+v", plan)
			}
		})
	}
}

func TestRouterTreatsTheMarkedAccountAsTheDefaultLoginsSubscription(t *testing.T) {
	cases := []struct {
		name        string
		spareLimit  bool
		wantStatus  int
		wantMain    int
		wantSpare   int
		wantNamedUp []int
	}{
		{name: "a limit moves the session to the other subscription", wantStatus: http.StatusOK, wantMain: 1, wantSpare: 1, wantNamedUp: []int{0, 1}},
		{name: "with both at their limit the session keeps its own reply", spareLimit: true, wantStatus: http.StatusTooManyRequests, wantMain: 1, wantSpare: 1, wantNamedUp: []int{0, 1}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
			spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
			h := newClaudeRouterHarness(t, main, spare)
			main, spare = h.subs[0], h.subs[1]
			userHome := t.TempDir()
			defaultDir := filepath.Join(userHome, ".claude")
			if err := os.MkdirAll(defaultDir, 0o700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", userHome)
			if err := accounts.Update(h.accountsDir, func(f *accounts.File) error {
				accounts.Find(f, main.id).DefaultLogin = true
				return nil
			}); err != nil {
				t.Fatal(err)
			}

			h.up.Script(main.token, limitStep(time.Now().Add(time.Hour)))
			if c.spareLimit {
				h.up.Script(spare.token, limitStep(time.Now().Add(time.Hour)))
			} else {
				h.up.Script(spare.token, standin.Step{Events: 1})
			}
			h.startRouter()
			_, frontURL := h.startFront("0")
			baseURL, secret := h.point(frontURL, filepath.Join(defaultDir, "settings.json"))

			code, _ := sendTurn(t, baseURL, secret, main.token, main.account, "55555555-2222-4333-8444-555555555555")
			if code != c.wantStatus {
				t.Fatalf("status %d, want %d", code, c.wantStatus)
			}
			if h.up.Served(main.token) != c.wantMain || h.up.Served(spare.token) != c.wantSpare {
				t.Fatalf("served main=%d spare=%d, want %d and %d", h.up.Served(main.token), h.up.Served(spare.token), c.wantMain, c.wantSpare)
			}
			ids := []string{main.account, spare.account}
			got := h.seen.list()
			if len(got) != len(c.wantNamedUp) {
				t.Fatalf("accounts named upstream = %v", got)
			}
			for i, w := range c.wantNamedUp {
				if got[i] != ids[w] {
					t.Fatalf("accounts named upstream = %v", got)
				}
			}

			var st routerStatusOut
			var js string
			for deadline := time.Now().Add(5 * time.Second); ; {
				_, js, _ = runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
				st = routerStatusOut{}
				if json.Unmarshal([]byte(js), &st) == nil && len(st.Subscriptions) == 2 && st.Subscriptions[0].DefaultLogin != nil && !st.Subscriptions[0].DefaultLogin.LimitedUntil.IsZero() || time.Now().After(deadline) {
					break
				}
				time.Sleep(20 * time.Millisecond)
			}
			if len(st.Subscriptions) != 2 || st.Subscriptions[0].ID != main.id || st.Subscriptions[1].ID != spare.id {
				t.Fatalf("status lists %s", js)
			}
			marked := st.Subscriptions[0]
			if marked.Off != "" || marked.DefaultLogin == nil || !marked.DefaultLogin.Stated || marked.DefaultLogin.LimitedUntil.IsZero() || !strings.Contains(marked.Text, "as stated by a person, not checked") {
				t.Fatalf("the marked account after the default login's limit: %+v", marked)
			}
			runRouterCLI(t, "off", "--dir", h.routerDir)
		})
	}
}
