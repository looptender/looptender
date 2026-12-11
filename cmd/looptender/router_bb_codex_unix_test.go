//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/router/standin"
)

func answerRouterConfirm(t *testing.T, answer string, terminal bool) {
	t.Helper()
	before := routerConfirmInput
	routerConfirmInput = func() (io.Reader, bool) { return strings.NewReader(answer), terminal }
	t.Cleanup(func() { routerConfirmInput = before })
}

func TestRouterPreparesACodexFolderUsedOnlyByBB(t *testing.T) {
	ch := newCodexRouterHarness(t)
	h, work, side := ch.claudeRouterHarness, ch.work, ch.side
	reset := time.Now().Add(time.Hour)
	h.up.Script(work.token, codexUsageLimitStep(reset))
	h.up.Script(side.token, standin.Step{Events: 2})
	router := h.startRouter()
	rc := h.start("router", "front", "--dir", h.routerDir, "--port", fmt.Sprint(ch.port), "--tls", "--upstream", h.provider.URL, "--codex-upstream", h.provider.URL+"/backend-api/codex", "--drain", "1s")
	h.waitFor(rc, `front: listening on (https://127\.0\.0\.1:\d+)`)
	ch.writeRecord(true)
	config := filepath.Join(work.dir, "config.toml")
	cert := filepath.Join(h.routerDir, routerFrontCertName)

	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--bb-only"); code != exitUsage || !strings.Contains(errOut, "--bb-only needs --codex-home") {
		t.Fatalf("--bb-only alone: %d %q", code, errOut)
	}
	someone := []byte("model = \"example\"\n")
	if err := os.WriteFile(config, someone, 0o600); err != nil {
		t.Fatal(err)
	}
	answerRouterConfirm(t, "yes\n", true)
	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only"); code == exitOK || !strings.Contains(errOut, "already holds settings") {
		t.Fatalf("on over a config.toml with settings: %d %q", code, errOut)
	}
	if got, _ := os.ReadFile(config); string(got) != string(someone) {
		t.Fatal("a refused prepare changed config.toml")
	}
	if err := os.WriteFile(config, []byte(pointer.CodexStoreLine), 0o600); err != nil {
		t.Fatal(err)
	}
	answerRouterConfirm(t, "yes\n", false)
	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only"); code == exitOK || !strings.Contains(errOut, "confirmation at a terminal") {
		t.Fatalf("on without a terminal: %d %q", code, errOut)
	}
	answerRouterConfirm(t, "no\n", true)
	if code, out, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only"); code != exitOK || !strings.Contains(out, "Cancelled: nothing written.") {
		t.Fatalf("on answered no: %d %q %q", code, out, errOut)
	}
	if got, _ := os.ReadFile(config); string(got) != pointer.CodexStoreLine {
		t.Fatal("an unconfirmed prepare changed config.toml")
	}
	if ps, err := readPointerState(h.routerDir); err != nil || len(ps.Entries) != 0 {
		t.Fatalf("an unconfirmed prepare recorded a pointer: %+v %v", ps, err)
	}

	answerRouterConfirm(t, "yes\n", true)
	code, onOut, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only")
	if code != exitOK {
		t.Fatalf("on: %d %q %q", code, onOut, errOut)
	}
	for _, want := range []string{
		"prepares " + work.dir + " as a Codex folder used only by BB's threads",
		"does not sign in, does not read or copy the folder's login, and does not set anything in BB",
		"bb machine env set CODEX_HOME --project <project-id>",
		"bb machine env set " + pointer.CodexTrustEnv + " --project <project-id>",
		shellQuote(cert),
		"their turns fail and do not fall back to that folder's own login",
		"Subscription switching is on for BB's Codex threads that run in " + work.dir,
	} {
		if !strings.Contains(onOut, want) {
			t.Fatalf("on output lacks %q:\n%s", want, onOut)
		}
	}
	written, err := os.ReadFile(config)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(written), pointer.CodexStoreLine) {
		t.Fatalf("config.toml:\n%s", written)
	}
	if _, err := os.Lstat(filepath.Join(work.dir, pointer.CodexProfileFile)); !os.IsNotExist(err) {
		t.Fatal("a folder used only by BB got a profile file too")
	}
	baseURL := strings.Trim(codexProfileValue(t, string(written), "base_url"), `"`)
	headers := codexProfileValue(t, string(written), "http_headers")
	secret := strings.TrimSuffix(strings.TrimSpace(headers[strings.LastIndex(headers, "=")+1:]), "}")
	secret = strings.Trim(strings.TrimSpace(secret), `"`)
	client := trustingClient(t, cert)
	const session = "66666666-2222-4333-8444-555555555555"
	if code, body := sendCodexTurn(t, client, baseURL, secret, work.token, work.account, session); code != http.StatusOK || !strings.Contains(body, "event: message") {
		t.Fatalf("turn at the usage limit: %d %q", code, body)
	}
	if h.up.Served(work.token) != 1 || h.up.Served(side.token) != 1 {
		t.Fatalf("served work=%d side=%d, want 1 and 1", h.up.Served(work.token), h.up.Served(side.token))
	}

	_, statusJSON, _ := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
	var st routerStatusOut
	if err := json.Unmarshal([]byte(statusJSON), &st); err != nil {
		t.Fatal(err)
	}
	if len(st.BBCodexFolders) != 1 || st.BBCodexFolders[0] != work.dir {
		t.Fatalf("status folders %v", st.BBCodexFolders)
	}
	if _, text, _ := runRouterCLI(t, "status", "--dir", h.routerDir); !strings.Contains(text, routerBBCodexDownText(work.dir)) {
		t.Fatalf("status: %q", text)
	}

	code, offOut, errOut := runRouterCLI(t, "off", "--dir", h.routerDir)
	if code != exitOK || !strings.Contains(offOut, "bb machine env unset CODEX_HOME --project <project-id>") || !strings.Contains(offOut, "bb machine env unset "+pointer.CodexTrustEnv) || !strings.Contains(offOut, "now use that folder's own login directly") {
		t.Fatalf("off: %d %q %q", code, offOut, errOut)
	}
	if got, _ := os.ReadFile(config); string(got) != pointer.CodexStoreLine {
		t.Fatalf("config.toml after off = %q", got)
	}
	router.stop()
	rc.stop()
	logs := router.out.String() + rc.out.String() + onOut + offOut
	for _, v := range []string{work.token, side.token, secret, work.account, side.account} {
		if strings.Contains(logs, v) {
			t.Fatalf("output leaked a sensitive value: %s", logs)
		}
	}
}

func TestRouterRefusesASharedCodexFolderForBB(t *testing.T) {
	userHome := t.TempDir()
	def := filepath.Join(userHome, ".codex")
	if err := os.Mkdir(def, 0o700); err != nil {
		t.Fatal(err)
	}
	bb := t.TempDir()
	entries := []accounts.Entry{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Mode: "inherited"},
		{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Mode: "explicit_directory", Directory: def},
		{ID: "cccccccccccccccccccccccccccccccc", Mode: "explicit_directory", Directory: bb},
	}
	if got := routerBBCodexFolderRefusal(entries, entries[0].ID, def, userHome); !strings.Contains(got, "inherited entry") {
		t.Fatalf("inherited: %q", got)
	}
	if got := routerBBCodexFolderRefusal(entries, entries[1].ID, def, userHome); !strings.Contains(got, "Codex's default folder") {
		t.Fatalf("default folder: %q", got)
	}
	if got := routerBBCodexFolderRefusal(entries, entries[2].ID, bb, userHome); got != "" {
		t.Fatalf("a new folder: %q", got)
	}
	if err := os.Symlink(filepath.Join(def, "config.toml"), filepath.Join(bb, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if got := routerBBCodexFolderRefusal(entries, entries[2].ID, bb, userHome); !strings.Contains(got, "plain file") {
		t.Fatalf("a linked config.toml: %q", got)
	}
}
