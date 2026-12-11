//go:build unix

package main

import (
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/router/route"
	"github.com/looptender/looptender/internal/router/standin"
)

type codexSub struct {
	id, label, dir, account, token string
}

func codexAccessToken(t *testing.T, dir string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dir, "auth.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Tokens struct {
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Tokens.AccessToken
}

func codexUsageLimitStep(reset time.Time) standin.Step {
	return standin.Step{Status: http.StatusTooManyRequests, Header: map[string]string{
		"x-codex-primary-used-percent":   "100",
		"x-codex-primary-window-minutes": "300",
		"x-codex-primary-reset-at":       fmt.Sprint(reset.Unix()),
	}, Body: fmt.Sprintf(`{"error":{"type":"usage_limit_reached","message":"made up","resets_at":%d}}`, reset.Unix())}
}

func sendCodexTurn(t *testing.T, client *http.Client, baseURL, secret, token, account, session string) (int, string) {
	t.Helper()
	body := `{"model":"model-small","input":[],"prompt_cache_key":"` + session + `","stream":true}`
	req, err := http.NewRequest(http.MethodPost, baseURL+"/responses", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Chatgpt-Account-Id", account)
	req.Header.Set("Session-Id", session)
	req.Header.Set("Thread-Id", session)
	req.Header.Set(pointer.SecretHeader, secret)
	resp, err := client.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	b, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp.StatusCode, string(b)
}

func trustingClient(t *testing.T, certFile string) *http.Client {
	t.Helper()
	pem, err := os.ReadFile(certFile)
	if err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(pem) {
		t.Fatal("the front's certificate cannot be read")
	}
	return &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 10 * time.Second}
}

func codexProfileValue(t *testing.T, text, key string) string {
	t.Helper()
	for _, line := range strings.Split(text, "\n") {
		if k, v, ok := strings.Cut(line, " = "); ok && k == key {
			return v
		}
	}
	t.Fatalf("no %s in\n%s", key, text)
	return ""
}

type codexRouterHarness struct {
	*claudeRouterHarness
	main        claudeSub
	work, side  codexSub
	port        int
	writeRecord func(tls bool)
}

func newCodexRouterHarness(t *testing.T) codexRouterHarness {
	t.Helper()
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	h := newClaudeRouterHarness(t, main)
	main = h.subs[0]
	work := codexSub{id: "1111111111111111aaaaaaaaaaaaaaaa", label: "work", account: "22222222-3333-4444-8555-666666666666"}
	side := codexSub{id: "2222222222222222bbbbbbbbbbbbbbbb", label: "side", account: "33333333-4444-4555-8666-777777777777"}
	for _, s := range []*codexSub{&work, &side} {
		s.dir = makeSyntheticCodexHome(t, s.account)
		s.token = codexAccessToken(t, s.dir)
	}
	err := accounts.Update(h.accountsDir, func(f *accounts.File) error {
		for _, s := range []codexSub{work, side} {
			e := accounts.Entry{ID: s.id, Label: s.label, Provider: login.ProviderCodex, Mode: "explicit_directory", Directory: s.dir, CLI: "/usr/local/bin/codex", Workdir: s.dir, Revision: "fedcba9876543210fedcba9876543210", UpdatedAt: time.Now().UTC()}
			e.Context = accounts.Context(*f, e, nil)
			f.Entries = append(f.Entries, e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateDir(h.routerDir); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"add", "--account", "main"}, {"add", "--account", "work"}, {"add", "--account", "side"}} {
		if code, out, errOut := runRouterCLI(t, append(append([]string{"account"}, args...), "--dir", h.routerDir, "--accounts", h.accountsDir)...); code != exitOK {
			t.Fatalf("router account %v: %d %q %q", args, code, out, errOut)
		}
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	writeRecord := func(tls bool) {
		if err := writePrivateJSON(filepath.Join(h.routerDir, routerServiceRecordName), routerServiceRecord{SchemaVersion: 1, Backend: "launchd", Dir: h.routerDir, AccountsDir: h.accountsDir, Port: port, TLS: tls}); err != nil {
			t.Fatal(err)
		}
	}
	return codexRouterHarness{claudeRouterHarness: h, main: main, work: work, side: side, port: port, writeRecord: writeRecord}
}

func TestRouterRoutesCodexFileLogins(t *testing.T) {
	ch := newCodexRouterHarness(t)
	h, main, work, side, port, writeRecord := ch.claudeRouterHarness, ch.main, ch.work, ch.side, ch.port, ch.writeRecord
	configBytes := []byte("model = \"example\"\n")
	if err := os.WriteFile(filepath.Join(work.dir, "config.toml"), configBytes, 0o600); err != nil {
		t.Fatal(err)
	}

	reset := time.Now().Add(time.Hour)
	h.up.Script(work.token, codexUsageLimitStep(reset))
	h.up.Script(side.token, standin.Step{Events: 2}, standin.Step{Events: 2}, standin.Step{Status: 401, Body: `{"error":{"type":"made_up_refusal"}}`})

	router := h.startRouter()
	rc := h.start("router", "front", "--dir", h.routerDir, "--port", fmt.Sprint(port), "--tls", "--upstream", h.provider.URL, "--codex-upstream", h.provider.URL+"/backend-api/codex", "--drain", "1s")
	h.waitFor(rc, `front: listening on (https://127\.0\.0\.1:\d+)`)

	writeRecord(false)
	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir); code == exitOK || !strings.Contains(errOut, "loopback certificate") {
		t.Fatalf("on without the certificate: %d %q", code, errOut)
	}
	writeRecord(true)
	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", t.TempDir()); code == exitOK || !strings.Contains(errOut, "not a Codex subscription in the router's set") {
		t.Fatalf("on for a home that is no subscription: %d %q", code, errOut)
	}
	if _, err := os.Lstat(filepath.Join(work.dir, pointer.CodexProfileFile)); !os.IsNotExist(err) {
		t.Fatal("a refused on left a profile behind")
	}
	code, onOut, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir)
	if code != exitOK || !strings.Contains(onOut, "codex -p looptender") || !strings.Contains(onOut, pointer.CodexTrustEnv) || !strings.Contains(onOut, "BB's Codex threads are switched only in a folder of their own") || !strings.Contains(onOut, "does not fall back to its own login") {
		t.Fatalf("on: %d %q %q", code, onOut, errOut)
	}
	profile, err := os.ReadFile(filepath.Join(work.dir, pointer.CodexProfileFile))
	if err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(work.dir, "config.toml")); string(got) != string(configBytes) {
		t.Fatal("on changed the person's config.toml")
	}
	baseURL := strings.Trim(codexProfileValue(t, string(profile), "base_url"), `"`)
	if baseURL != fmt.Sprintf("https://127.0.0.1:%d/codex", port) {
		t.Fatalf("base_url %q", baseURL)
	}
	headers := codexProfileValue(t, string(profile), "http_headers")
	secret := strings.TrimSuffix(strings.TrimSpace(headers[strings.LastIndex(headers, "=")+1:]), "}")
	secret = strings.Trim(strings.TrimSpace(secret), `"`)
	client := trustingClient(t, filepath.Join(h.routerDir, routerFrontCertName))

	const session = "44444444-2222-4333-8444-555555555555"
	if code, body := sendCodexTurn(t, client, baseURL, secret, work.token, work.account, session); code != http.StatusOK || !strings.Contains(body, "event: message") {
		t.Fatalf("turn at the usage limit: %d %q", code, body)
	}
	if code, _ := sendCodexTurn(t, client, baseURL, secret, work.token, work.account, session); code != http.StatusOK {
		t.Fatalf("next turn: %d", code)
	}
	if h.up.Served(work.token) != 1 || h.up.Served(side.token) != 2 || h.up.Served(main.token) != 0 {
		t.Fatalf("served work=%d side=%d main=%d, want 1, 2 and 0", h.up.Served(work.token), h.up.Served(side.token), h.up.Served(main.token))
	}
	for _, r := range h.up.Records() {
		if r.Path != "/backend-api/codex/responses" {
			t.Fatalf("a Codex request went to %s", r.Path)
		}
	}

	code, stdout, stderr := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
	if code != exitOK {
		t.Fatalf("status: %d %s", code, stderr)
	}
	var st routerStatusOut
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatal(err)
	}
	logins := map[string]string{}
	for _, s := range st.Subscriptions {
		logins[s.Label] = s.Login
	}
	if st.Routed < 1 || logins["side"] != login.StateReadable || logins["main"] != "not_read" {
		t.Fatalf("status = %+v", st)
	}
	sideStatus := func(want func(routerSubscriptionOut) bool) routerSubscriptionOut {
		t.Helper()
		var last routerSubscriptionOut
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
			_, out, _ := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
			var st routerStatusOut
			if json.Unmarshal([]byte(out), &st) != nil {
				continue
			}
			for _, s := range st.Subscriptions {
				if s.Label == "side" {
					last = s
				}
			}
			if want(last) {
				return last
			}
		}
		t.Fatalf("side's status never became as expected: %+v", last)
		return last
	}
	served := sideStatus(func(s routerSubscriptionOut) bool { return s.Served == 2 })
	if served.Off != "" || served.Refused != nil || !strings.Contains(served.Text, "can take requests; served 2 routed requests") {
		t.Fatalf("side after serving: %+v", served)
	}
	if code, _ := sendCodexTurn(t, client, baseURL, secret, work.token, work.account, "55555555-2222-4333-8444-555555555555"); code != http.StatusTooManyRequests {
		t.Fatalf("turn on a refused borrow: %d", code)
	}
	refused := sideStatus(func(s routerSubscriptionOut) bool { return s.Refused != nil })
	if refused.Off != route.OffAuth || refused.Refused.Status != http.StatusUnauthorized || refused.Refused.ErrorType != "made_up_refusal" || refused.Served != 2 {
		t.Fatalf("side after a refused borrow: %+v", refused)
	}
	if strings.Contains(refused.Text, "can take requests") || !strings.Contains(refused.Text, "refused its login") || !strings.Contains(refused.Text, "refused with 401 made_up_refusal") {
		t.Fatalf("status text: %q", refused.Text)
	}
	_, text, _ := runRouterCLI(t, "status", "--dir", h.routerDir)
	if !strings.Contains(text, "side: login readable; not offered") {
		t.Fatalf("status: %q", text)
	}
	if code, out, _ := runRouterCLI(t, "retry", "--dir", h.routerDir, "--account", "side"); code != exitOK || !strings.Contains(out, "1 held") {
		t.Fatalf("retry: %d %q", code, out)
	}
	if cleared := sideStatus(func(s routerSubscriptionOut) bool { return s.Off == "" }); cleared.Refused == nil {
		t.Fatalf("retry dropped the record of the refusal: %+v", cleared)
	}

	if code, offOut, errOut := runRouterCLI(t, "off", "--dir", h.routerDir); code != exitOK || !strings.Contains(offOut, "no longer find its profile") {
		t.Fatalf("off: %d %q %q", code, offOut, errOut)
	}
	if _, err := os.Lstat(filepath.Join(work.dir, pointer.CodexProfileFile)); !os.IsNotExist(err) {
		t.Fatal("off left the profile behind")
	}
	if got, _ := os.ReadFile(filepath.Join(work.dir, "config.toml")); string(got) != string(configBytes) {
		t.Fatal("off changed the person's config.toml")
	}
	router.stop()
	rc.stop()
	logs := router.out.String() + rc.out.String() + stdout + onOut
	for _, v := range []string{work.token, side.token, secret, work.account, side.account} {
		if strings.Contains(logs, v) {
			t.Fatalf("output leaked a sensitive value: %s", logs)
		}
	}
}

func TestRouterLoginTextNamesCodex(t *testing.T) {
	got := routerLoginText(login.StateExpired, "/tmp/codex-home", login.ProviderCodex)
	if !strings.Contains(got, "CODEX_HOME=/tmp/codex-home codex") || strings.Contains(got, "claude") || strings.Contains(got, "Claude") {
		t.Fatalf("%q", got)
	}
	if got := routerLoginText(login.StateUnsupported, "", login.ProviderCodex); !strings.Contains(got, "cli_auth_credentials_store") {
		t.Fatalf("%q", got)
	}
	if got := routerPointerProvider(pointerEntry{Path: "/tmp/codex-home/looptender.config.toml"}); got != login.ProviderCodex {
		t.Fatal(got)
	}
	if got := routerPointerProvider(pointerEntry{Path: "/tmp/claude-home/settings.json"}); got != login.ProviderClaude {
		t.Fatal(got)
	}
	if got := routerPointerProvider(pointerEntry{Path: "/tmp/codex-bb/config.toml", Record: pointer.Record{Kind: pointer.KindCodexConfig}}); got != login.ProviderCodex {
		t.Fatal(got)
	}
	if got := routerLoginText(login.StateExpired, "", login.ProviderClaude); !strings.Contains(got, "Claude Code refreshes it") {
		t.Fatalf("%q", got)
	}
}
