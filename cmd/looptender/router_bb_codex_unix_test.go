//go:build unix

package main

import (
	"context"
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
	t.Setenv("CODEX_HOME", "")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", t.TempDir())
	t.Setenv("LOOPTENDER_ROUTES_FILE", filepath.Join(t.TempDir(), "routes.yaml"))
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
	on := func() (int, string, string) {
		return runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only")
	}

	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--bb-only"); code != exitUsage || !strings.Contains(errOut, "--bb-only needs --codex-home") {
		t.Fatalf("--bb-only alone: %d %q", code, errOut)
	}
	if code, _, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only", "--allow-unstarted"); code != exitUsage || !strings.Contains(errOut, "cannot be combined with --allow-unstarted") {
		t.Fatalf("--bb-only with --allow-unstarted: %d %q", code, errOut)
	}
	asked := false
	before := routerConfirmInput
	routerConfirmInput = func() (io.Reader, bool) { asked = true; return strings.NewReader("yes\n"), true }
	someone := []byte("model = \"example\"\n")
	if err := os.WriteFile(config, someone, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errOut := on(); code == exitOK || !strings.Contains(errOut, "already holds settings") || asked || strings.Contains(out, "Type yes") {
		t.Fatalf("on over a config.toml with settings: %d asked=%v %q %q", code, asked, out, errOut)
	}
	t.Setenv("CODEX_HOME", work.dir)
	if code, _, errOut := on(); code == exitOK || !strings.Contains(errOut, "CODEX_HOME of this shell") || asked {
		t.Fatalf("on for the shell's CODEX_HOME: %d %q", code, errOut)
	}
	t.Setenv("CODEX_HOME", "")
	routerConfirmInput = before
	if got, _ := os.ReadFile(config); string(got) != string(someone) {
		t.Fatal("a refused prepare changed config.toml")
	}
	if err := os.WriteFile(config, []byte(pointer.CodexStoreLine), 0o600); err != nil {
		t.Fatal(err)
	}
	answerRouterConfirm(t, "yes\n", false)
	if code, _, errOut := on(); code == exitOK || !strings.Contains(errOut, "confirmation at a terminal") {
		t.Fatalf("on without a terminal: %d %q", code, errOut)
	}
	for _, answer := range []string{"no\n", "y\n", "YES\n"} {
		answerRouterConfirm(t, answer, true)
		if code, out, errOut := on(); code != exitOK || !strings.Contains(out, "Cancelled: nothing written.") {
			t.Fatalf("on answered %q: %d %q %q", answer, code, out, errOut)
		}
	}
	if got, _ := os.ReadFile(config); string(got) != pointer.CodexStoreLine {
		t.Fatal("an unconfirmed prepare changed config.toml")
	}
	if ps, err := readPointerState(h.routerDir); err != nil || len(ps.Entries) != 0 {
		t.Fatalf("an unconfirmed prepare recorded a pointer: %+v %v", ps, err)
	}

	answerRouterConfirm(t, "yes\n", true)
	code, onOut, errOut := on()
	if code != exitOK {
		t.Fatalf("on: %d %q %q", code, onOut, errOut)
	}
	frontURL := fmt.Sprintf("https://127.0.0.1:%d/codex", ch.port)
	for _, want := range []string{
		"prepares " + work.dir + " as a Codex folder used only by BB's threads",
		string(pointer.CodexConfigFile(frontURL, "<client secret>")),
		"does not sign in, does not read or copy the folder's login, and does not set anything in BB",
		"guards against mistakes, not against an agent",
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
	headers := codexProfileValue(t, string(written), "http_headers")
	secret := strings.TrimSuffix(strings.TrimSpace(headers[strings.LastIndex(headers, "=")+1:]), "}")
	secret = strings.Trim(strings.TrimSpace(secret), `"`)
	if string(written) != string(pointer.CodexConfigFile(frontURL, secret)) {
		t.Fatalf("config.toml is not the bytes shown:\n%s", written)
	}
	if _, err := os.Lstat(filepath.Join(work.dir, pointer.CodexProfileFile)); !os.IsNotExist(err) {
		t.Fatal("a folder used only by BB got a profile file too")
	}
	if code, _, errOut := on(); code == exitOK || !strings.Contains(errOut, "already points at the router") {
		t.Fatalf("on a second time: %d %q", code, errOut)
	}
	client := trustingClient(t, cert)
	const session = "66666666-2222-4333-8444-555555555555"
	if code, body := sendCodexTurn(t, client, frontURL, secret, work.token, work.account, session); code != http.StatusOK || !strings.Contains(body, "event: message") {
		t.Fatalf("turn at the usage limit: %d %q", code, body)
	}
	if h.up.Served(work.token) != 1 || h.up.Served(side.token) != 1 {
		t.Fatalf("served work=%d side=%d, want 1 and 1", h.up.Served(work.token), h.up.Served(side.token))
	}
	status := func() (routerStatusOut, string) {
		t.Helper()
		_, js, _ := runRouterCLI(t, "status", "--dir", h.routerDir, "--json")
		var st routerStatusOut
		if err := json.Unmarshal([]byte(js), &st); err != nil {
			t.Fatal(err)
		}
		_, text, _ := runRouterCLI(t, "status", "--dir", h.routerDir)
		return st, text
	}
	if st, text := status(); len(st.BBCodexFolders) != 1 || st.BBCodexFolders[0] != work.dir || st.BBCodexFailing || !strings.Contains(text, routerBBCodexStandingText(work.dir)) {
		t.Fatalf("status with the front up: %+v %q", st, text)
	}

	changed := append(append([]byte(nil), written...), []byte("\n[projects.\"/example/work\"]\ntrust_level = \"trusted\"\n")...)
	if err := os.WriteFile(config, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	code, offOut, errOut := runRouterCLI(t, "off", "--dir", h.routerDir)
	if code != exitOK || !strings.Contains(offOut, "router: off, but 1 file(s) still point at the router") || !strings.Contains(offOut, "Remove the line `model_provider = \"looptender\"`") || strings.Contains(offOut, "now use that folder's own login") {
		t.Fatalf("off on a changed folder: %d %q %q", code, offOut, errOut)
	}
	if got, _ := os.ReadFile(config); string(got) != string(changed) {
		t.Fatal("off rewrote a changed config.toml")
	}
	if st, text := status(); len(st.ChangedPointers) != 1 || len(st.BBCodexFolders) != 1 || !strings.Contains(text, "was changed since looptender wrote it and still points at the router") {
		t.Fatalf("status after off on a changed folder: %+v %q", st, text)
	}
	if code, _ := sendCodexTurn(t, client, frontURL, secret, work.token, work.account, "77777777-2222-4333-8444-555555555555"); code != http.StatusOK {
		t.Fatalf("the secret of a folder still pointed was rotated away: %d", code)
	}
	rc.stop()
	if st, text := status(); !st.BBCodexFailing || !strings.Contains(text, routerBBCodexFailingText(work.dir)) {
		t.Fatalf("status with the front down: %+v %q", st, text)
	}
	if folders, err := routerBBCodexPointed(h.routerDir); err != nil || len(folders) != 1 || folders[0] != work.dir {
		t.Fatalf("folders that keep service remove refused: %v %v", folders, err)
	}

	fixed := []byte(pointer.CodexStoreLine + "\n[projects.\"/example/work\"]\ntrust_level = \"trusted\"\n")
	if err := os.WriteFile(config, fixed, 0o600); err != nil {
		t.Fatal(err)
	}
	code, offOut, errOut = runRouterCLI(t, "off", "--dir", h.routerDir)
	if code != exitOK || !strings.HasPrefix(offOut, "router: off\n") || !strings.Contains(offOut, "bb machine env unset CODEX_HOME --project <project-id>") || !strings.Contains(offOut, "bb machine env unset "+pointer.CodexTrustEnv) || !strings.Contains(offOut, "now use that folder's own login directly") {
		t.Fatalf("off after the person removed the pointer: %d %q %q", code, offOut, errOut)
	}
	if ps, err := readPointerState(h.routerDir); err != nil || len(ps.Entries) != 0 {
		t.Fatalf("a removed pointer stayed in state: %+v %v", ps, err)
	}
	if got, _ := os.ReadFile(config); string(got) != string(fixed) {
		t.Fatal("off changed the person's config.toml")
	}
	router.stop()
	logs := router.out.String() + rc.out.String() + onOut + offOut
	for _, v := range []string{work.token, side.token, secret, work.account, side.account} {
		if strings.Contains(logs, v) {
			t.Fatalf("output leaked a sensitive value: %s", logs)
		}
	}
}

func TestRouterOffRestoresAnUnchangedBBCodexFolder(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("LOOPTENDER_REGISTRY_DIR", t.TempDir())
	t.Setenv("LOOPTENDER_ROUTES_FILE", filepath.Join(t.TempDir(), "routes.yaml"))
	ch := newCodexRouterHarness(t)
	h, work := ch.claudeRouterHarness, ch.work
	router := h.startRouter()
	rc := h.start("router", "front", "--dir", h.routerDir, "--port", fmt.Sprint(ch.port), "--tls", "--upstream", h.provider.URL, "--codex-upstream", h.provider.URL+"/backend-api/codex", "--drain", "1s")
	h.waitFor(rc, `front: listening on (https://127\.0\.0\.1:\d+)`)
	ch.writeRecord(true)
	answerRouterConfirm(t, "yes\n", true)
	if code, out, errOut := runRouterCLI(t, "on", "--dir", h.routerDir, "--codex-home", work.dir, "--bb-only"); code != exitOK {
		t.Fatalf("on: %d %q %q", code, out, errOut)
	}
	code, offOut, errOut := runRouterCLI(t, "off", "--dir", h.routerDir)
	if code != exitOK || !strings.HasPrefix(offOut, "router: off\n") || !strings.Contains(offOut, "bb machine env unset CODEX_HOME") {
		t.Fatalf("off: %d %q %q", code, offOut, errOut)
	}
	if _, err := os.Lstat(filepath.Join(work.dir, "config.toml")); !os.IsNotExist(err) {
		t.Fatal("off left a config.toml that was not there before")
	}
	router.stop()
	rc.stop()
}

func TestRouterRefusesASharedCodexFolderForBB(t *testing.T) {
	userHome := t.TempDir()
	def := filepath.Join(userHome, ".codex")
	if err := os.Mkdir(def, 0o700); err != nil {
		t.Fatal(err)
	}
	bb := t.TempDir()
	linked := filepath.Join(t.TempDir(), "codex-bb")
	if err := os.Symlink(def, linked); err != nil {
		t.Fatal(err)
	}
	entries := []accounts.Entry{
		{ID: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa", Mode: "inherited"},
		{ID: "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb", Mode: "explicit_directory", Directory: def},
		{ID: "cccccccccccccccccccccccccccccccc", Mode: "explicit_directory", Directory: bb},
		{ID: "dddddddddddddddddddddddddddddddd", Mode: "explicit_directory", Directory: linked},
	}
	check := func(i int, home string) routerBBFolderCheck {
		return routerBBFolderCheck{Entries: entries, ID: entries[i].ID, CodexHome: home, UserHome: userHome}
	}
	if got := routerBBCodexFolderRefusal(check(0, def)); !strings.Contains(got, "inherited entry") {
		t.Fatalf("inherited: %q", got)
	}
	if got := routerBBCodexFolderRefusal(check(1, def)); !strings.Contains(got, "Codex's default folder") {
		t.Fatalf("default folder: %q", got)
	}
	if got := routerBBCodexFolderRefusal(check(3, linked)); !strings.Contains(got, "Codex's default folder") {
		t.Fatalf("a folder linked to the default folder: %q", got)
	}
	if got := routerBBCodexFolderRefusal(check(2, bb)); got != "" {
		t.Fatalf("a new folder: %q", got)
	}
	shell := check(2, bb)
	shell.ShellHome = bb + "/"
	if got := routerBBCodexFolderRefusal(shell); !strings.Contains(got, "CODEX_HOME of this shell") {
		t.Fatalf("the shell's CODEX_HOME: %q", got)
	}
	routed := check(2, bb)
	routed.RouteUses = []string{"standard route example-codex"}
	if got := routerBBCodexFolderRefusal(routed); !strings.Contains(got, "used by standard route example-codex") {
		t.Fatalf("a route's folder: %q", got)
	}
	profiled := check(2, bb)
	profiled.ProfileHas = true
	if got := routerBBCodexFolderRefusal(profiled); !strings.Contains(got, "already has the looptender profile") {
		t.Fatalf("a folder with the profile: %q", got)
	}
	pointed := check(2, bb)
	pointed.Pointers = map[string]pointerEntry{"x": {Path: filepath.Join(bb, "config.toml")}}
	if got := routerBBCodexFolderRefusal(pointed); !strings.Contains(got, "already points at the router") {
		t.Fatalf("a folder already pointed: %q", got)
	}
	if err := os.Symlink(filepath.Join(def, "config.toml"), filepath.Join(bb, "config.toml")); err != nil {
		t.Fatal(err)
	}
	if got := routerBBCodexFolderRefusal(check(2, bb)); !strings.Contains(got, "plain file") {
		t.Fatalf("a linked config.toml: %q", got)
	}
}

func TestRouterCodexRouteUsesFindsTheStandardList(t *testing.T) {
	home := t.TempDir()
	list := filepath.Join(t.TempDir(), "routes.yaml")
	body := "version: 1\nroutes:\n  - id: example-codex\n    provider: codex\n    model: model-small\n    group: example-group\n    enter: headless\n    account_dir: " + home + "\n"
	if err := os.WriteFile(list, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", list)
	t.Setenv("LOOPTENDER_REGISTRY_DIR", t.TempDir())
	uses := routerCodexRouteUses(home, "")
	if len(uses) != 1 || uses[0] != "standard route example-codex" {
		t.Fatalf("uses = %v", uses)
	}
	if uses := routerCodexRouteUses(t.TempDir(), ""); len(uses) != 0 {
		t.Fatalf("an unused folder: %v", uses)
	}
}

func TestRouterServiceRemoveRefusesWhileABBCodexFolderNeedsTheFront(t *testing.T) {
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "codex-bb")
	ps := pointerStateFile{Entries: map[string]pointerEntry{folder + "/config.toml": {Path: folder + "/config.toml", Record: pointer.Record{Kind: pointer.KindCodexConfig}}}}
	if err := writePrivateJSON(filepath.Join(dir, pointerStateFileName), &ps); err != nil {
		t.Fatal(err)
	}
	var out, errOut strings.Builder
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	if code := routerServiceRemove(e, routerServiceHost{}, routerServiceRecord{Dir: dir}, true, false, false); code != exitFailed || !strings.Contains(errOut.String(), "Run `looptender router off` first") || !strings.Contains(errOut.String(), folder) {
		t.Fatalf("remove: %d %q", code, errOut.String())
	}
}

func TestRouterOffNotesReachStudio(t *testing.T) {
	if got := routerOffNotes("router: off\n"); got != "" {
		t.Fatalf("plain off: %q", got)
	}
	got := routerOffNotes("router: off, but 1 file(s) still point at the router\n/example/config.toml was changed\n")
	if !strings.HasPrefix(got, "It is off, but 1 file(s) still point at the router.") || !strings.Contains(got, "/example/config.toml was changed") {
		t.Fatalf("notes: %q", got)
	}
	ps := &pointerStateFile{Entries: map[string]pointerEntry{
		"a": {Path: "/example/codex-bb/config.toml", Record: pointer.Record{Kind: pointer.KindCodexConfig}},
		"b": {Path: "/example/claude/settings.json"},
	}}
	if got := routerPointedDescription(ps); got != "BB's Codex threads in /example/codex-bb; Claude Code sessions in /example/claude" {
		t.Fatalf("description: %q", got)
	}
}
