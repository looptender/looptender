//go:build unix

package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/channel"
	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/login"
)

func restrictionCatalog(t *testing.T) accounts.File {
	base := t.TempDir()
	return accounts.File{Salt: "00112233445566778899aabbccddeeff", Entries: []accounts.Entry{
		{ID: "acct-main", Label: "main", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: filepath.Join(base, "main")},
		{ID: "acct-spare", Label: "spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: filepath.Join(base, "spare")},
	}}
}

func restrictionOf(t *testing.T, h *routerHandler, id string) channel.SubscriptionStatus {
	t.Helper()
	for _, s := range h.Status().Subscriptions {
		if s.ID == id {
			return s
		}
	}
	t.Fatalf("no status for %s", id)
	return channel.SubscriptionStatus{}
}

func serveRouterHandler(t *testing.T, dir string, h *routerHandler) {
	t.Helper()
	srv, err := channel.Listen(dir)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		_ = srv.Serve(h)
	}()
	t.Cleanup(func() {
		srv.Close()
		<-done
	})
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := channel.NewClient(dir).Status(context.Background()); err == nil {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("the router did not answer")
}

func TestRouterRestrictionOutlivesARestartUntilAPersonLiftsIt(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	dir := shortRouterTestDir(t, "rr-")
	cat := restrictionCatalog(t)
	set := []string{"acct-main", "acct-spare"}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true, Accounts: set}); err != nil {
		t.Fatal(err)
	}

	first := buildRouterHandler(dir, &cat, set, t.TempDir())
	first.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 403})
	first.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 429, Limit: true})
	first.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 500})
	if st, _ := readRouterState(dir); len(st.Restricted) != 0 {
		t.Fatalf("an untyped 403, a limit or a server error was recorded as a restriction: %+v", st.Restricted)
	}
	first.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 403, ErrorType: "permission_error"})
	st, err := readRouterState(dir)
	seen, ok := st.Restricted["acct-spare"]
	if err != nil || !ok || seen.IsZero() || len(st.Restricted) != 1 || !st.Enabled || len(st.Accounts) != 2 {
		t.Fatalf("the restriction was not kept in router.json: %+v %v", st, err)
	}

	restarted := buildRouterHandler(dir, &cat, set, t.TempDir())
	if s := restrictionOf(t, restarted, "acct-spare"); s.Off != "restricted" || !s.Restricted.Equal(seen) {
		t.Fatalf("after a restart the subscription shows %+v", s)
	}
	if s := restrictionOf(t, restarted, "acct-main"); s.Off != "" || !s.Restricted.IsZero() {
		t.Fatalf("after a restart the other subscription shows %+v", s)
	}
	out := routerSubscriptionsOut(restarted.Status().Subscriptions)
	if len(out) != 2 || out[1].Restricted == nil || !out[1].Restricted.Equal(seen) || !strings.Contains(out[1].Text, "restricted by the provider, seen") || !strings.Contains(out[1].Text, "--lift-restriction") {
		t.Fatalf("router status shows %+v", out)
	}

	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true, Accounts: set}); err != nil {
		t.Fatal(err)
	}
	restarted.keepRestrictions()
	if st, _ := readRouterState(dir); !st.Restricted["acct-spare"].Equal(seen) {
		t.Fatalf("a write that dropped the restriction was not repaired: %+v", st)
	}

	serveRouterHandler(t, dir, restarted)
	for _, v := range []string{"BB_THREAD_ID", control.SupervisedLoopVar} {
		t.Setenv(v, "thr_example")
		code, _, stderr := runRouterCLI(t, "retry", "--dir", dir, "--account", "spare", "--lift-restriction")
		t.Setenv(v, "")
		if code == exitOK || !strings.Contains(stderr, "refused inside a supervised session") {
			t.Fatalf("an agent lifting the restriction with %s: %d %q", v, code, stderr)
		}
		if s := restrictionOf(t, restarted, "acct-spare"); s.Off != "restricted" {
			t.Fatalf("an agent's refused lift changed it: %+v", s)
		}
	}
	if code, _, _ := runRouterCLI(t, "retry", "--dir", dir, "--lift-restriction"); code != exitUsage {
		t.Fatalf("a lift without an account: %d", code)
	}
	if code, _, stderr := runRouterCLI(t, "retry", "--dir", dir, "--account", "spare"); code != exitOK {
		t.Fatalf("a login retry: %d %q", code, stderr)
	}
	if s := restrictionOf(t, restarted, "acct-spare"); s.Off != "restricted" {
		t.Fatalf("a login retry lifted the restriction: %+v", s)
	}
	if st, _ := readRouterState(dir); len(st.Restricted) != 1 {
		t.Fatalf("a login retry changed router.json: %+v", st)
	}

	code, stdout, stderr := runRouterCLI(t, "retry", "--dir", dir, "--account", "spare", "--lift-restriction")
	if code != exitOK || !strings.Contains(stdout, "restriction on spare is lifted") {
		t.Fatalf("a person's lift: %d %q %q", code, stdout, stderr)
	}
	if s := restrictionOf(t, restarted, "acct-spare"); s.Off != "" || !s.Restricted.IsZero() {
		t.Fatalf("after the lift: %+v", s)
	}
	st, _ = readRouterState(dir)
	if st.Restricted != nil || !st.Enabled || len(st.Accounts) != 2 {
		t.Fatalf("after the lift router.json is %+v", st)
	}
	if s := restrictionOf(t, buildRouterHandler(dir, &cat, set, t.TempDir()), "acct-spare"); s.Off != "" {
		t.Fatalf("a lifted restriction came back after a restart: %+v", s)
	}
	if code, stdout, _ := runRouterCLI(t, "retry", "--dir", dir, "--account", "spare", "--lift-restriction"); code != exitOK || !strings.Contains(stdout, "no restriction recorded") {
		t.Fatalf("a second lift: %d %q", code, stdout)
	}
}

func TestStudioAccountsShowARouterRestriction(t *testing.T) {
	seen := time.Date(2030, 1, 7, 9, 30, 0, 0, time.UTC)
	cat := restrictionCatalog(t)
	status := routerStatusOut{Subscriptions: routerSubscriptionsOut([]channel.SubscriptionStatus{
		{ID: "acct-main", Label: "main", Login: login.StateReadable},
		{ID: "acct-spare", Label: "spare", Login: login.StateReadable, Off: "restricted", Restricted: seen},
	})}
	v := studioRouterViewOf(cat, status)
	if v == nil {
		t.Fatal("no router view")
	}
	h := cat.Handle("acct-spare")
	if at, ok := v.restricted[h]; !ok || !at.Equal(seen) || len(v.restricted) != 1 {
		t.Fatalf("router view restrictions: %+v", v.restricted)
	}
	out := studioAccounts{Items: []studioAccount{{ID: cat.Handle("acct-main"), Provider: "claude-code"}, {ID: h, Provider: "claude-code"}}}
	studioPlaceAccounts(&out, nil, studioLoopsRead{}, &studioSwitching{On: true, router: v}, seen.Add(time.Hour))
	if out.Items[0].RestrictedAt != nil || out.Items[1].RestrictedAt == nil || !out.Items[1].RestrictedAt.Equal(seen) {
		t.Fatalf("Studio accounts: %+v", out.Items)
	}
}

func TestRouterRestrictionThatCannotBeSavedIsShownAndSavedLater(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	dir := shortRouterTestDir(t, "ru-")
	cat := restrictionCatalog(t)
	set := []string{"acct-main", "acct-spare"}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true, Accounts: set}); err != nil {
		t.Fatal(err)
	}
	h := buildRouterHandler(dir, &cat, set, t.TempDir())
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	h.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 403, ErrorType: "permission_error"})
	if st, _ := readRouterState(dir); len(st.Restricted) != 0 {
		t.Fatalf("a read-only folder took the save: %+v", st)
	}
	for range 2 {
		s := restrictionOf(t, h, "acct-spare")
		if s.Off != "restricted" || s.Restricted.IsZero() || !s.RestrictionUnsaved {
			t.Fatalf("an unsaved restriction shows %+v", s)
		}
	}
	if s := restrictionOf(t, h, "acct-main"); s.RestrictionUnsaved {
		t.Fatalf("an unrestricted subscription shows unsaved: %+v", s)
	}
	out := routerSubscriptionsOut(h.Status().Subscriptions)
	if !out[1].Unsaved || !strings.Contains(out[1].Text, "not saved: ends at restart") {
		t.Fatalf("router status shows %+v", out[1])
	}
	studio := routerStatusOut{Subscriptions: out}
	v := studioRouterViewOf(cat, studio)
	items := studioAccounts{Items: []studioAccount{{ID: cat.Handle("acct-main"), Provider: "claude-code"}, {ID: cat.Handle("acct-spare"), Provider: "claude-code"}}}
	studioPlaceAccounts(&items, nil, studioLoopsRead{}, &studioSwitching{On: true, router: v}, time.Now())
	if items.Items[1].RestrictedAt == nil || !items.Items[1].RestrictionUnsaved || items.Items[0].RestrictionUnsaved {
		t.Fatalf("Studio accounts: %+v", items.Items)
	}

	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	s := restrictionOf(t, h, "acct-spare")
	if s.RestrictionUnsaved || s.Off != "restricted" {
		t.Fatalf("after the folder is writable again: %+v", s)
	}
	st, _ := readRouterState(dir)
	if at, ok := st.Restricted["acct-spare"]; !ok || !at.Equal(s.Restricted) {
		t.Fatalf("the retried save wrote %+v", st)
	}
	if s := restrictionOf(t, buildRouterHandler(dir, &cat, set, t.TempDir()), "acct-spare"); s.Off != "restricted" {
		t.Fatalf("after a restart the late-saved restriction shows %+v", s)
	}
}

func TestTheDefaultLoginsRefusalHoldOutlivesARouterRestartUntilAPersonLiftsIt(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	dir := shortRouterTestDir(t, "rd-")
	home := t.TempDir()
	cat := restrictionCatalog(t)
	cat.Entries[0].DefaultLogin = true
	cat.Entries[1].Label = core.DefaultLoginKey
	keychain := &fakeKeychain{items: map[string][]byte{}, errs: map[string]error{}}
	for i, e := range cat.Entries {
		if err := os.MkdirAll(e.Directory, 0o700); err != nil {
			t.Fatal(err)
		}
		acct := []byte(`{"oauthAccount":{"accountUuid":"` + []string{"11111111-2222-4333-8444-555555555555", "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"}[i] + `"}}`)
		if err := os.WriteFile(filepath.Join(e.Directory, ".claude.json"), acct, 0o600); err != nil {
			t.Fatal(err)
		}
		keychain.set(e.Directory, claudeItem("sk-ant-oat01-fictional-"+e.ID, time.Now().Add(2*time.Hour)), nil)
	}
	prev := routerLoginStore
	routerLoginStore = login.Config{OS: "darwin", Keychain: keychain.read}
	t.Cleanup(func() { routerLoginStore = prev })
	set := []string{"acct-main", "acct-spare"}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true, Accounts: set}); err != nil {
		t.Fatal(err)
	}
	ps := pointerStateFile{Entries: map[string]pointerEntry{"default": {ClientID: "client-default", Path: filepath.Join(home, ".claude", "settings.json")}}}
	if err := writePrivateJSON(filepath.Join(dir, pointerStateFileName), &ps); err != nil {
		t.Fatal(err)
	}
	ownLimitRetry := func(h *routerHandler) front.Decision {
		t.Helper()
		h.Report(front.Outcome{Client: "client-default", Conversation: "c1", Status: 429, Limit: true, RetryAfter: "600"})
		d, err := h.Decide(context.Background(), front.Ask{Client: "client-default", Conversation: "c1", Retry: true, ExcludeOwn: true})
		if err != nil {
			t.Fatal(err)
		}
		return d
	}

	if d := ownLimitRetry(buildRouterHandler(dir, &cat, set, home)); d.Own || d.Subscription != "acct-spare" {
		t.Fatalf("control without a hold: the own-limit retry did not move to the spare: %+v", d)
	}

	first := buildRouterHandler(dir, &cat, set, home)
	if !first.statedFor("client-default") {
		t.Fatal("the default-folder session is not taken as the stated default login")
	}
	first.Report(front.Outcome{Client: "client-default", Conversation: "c1", Status: 403, ErrorType: "account_restricted"})
	st, err := readRouterState(dir)
	seen, ok := st.Restricted[core.DefaultLoginKey]
	if err != nil || !ok || seen.IsZero() || len(st.Restricted) != 1 {
		t.Fatalf("the default login's hold was not kept in router.json apart from the marked account: %+v %v", st.Restricted, err)
	}

	restarted := buildRouterHandler(dir, &cat, set, home)
	main := restrictionOf(t, restarted, "acct-main")
	if main.Off != "" || !main.Restricted.IsZero() || main.DefaultLogin == nil || main.DefaultLogin.Held == nil || main.DefaultLogin.HeldUnsaved {
		t.Fatalf("after a restart the marked account shows %+v", main)
	}
	if d := ownLimitRetry(restarted); !d.Own {
		t.Fatalf("after a restart the held default login's own-limit retry moved: %+v", d)
	}
	out := routerSubscriptionsOut(restarted.Status().Subscriptions)
	if !strings.Contains(out[0].Text, "refused the default login") || !strings.Contains(out[0].Text, "--default-login --lift-restriction") {
		t.Fatalf("router status shows %+v", out[0].Text)
	}

	unmarked := cat
	unmarked.Entries = append([]accounts.Entry(nil), cat.Entries...)
	unmarked.Entries[0].DefaultLogin = false
	cleared := buildRouterHandler(dir, &unmarked, set, home)
	cs := cleared.Status()
	if cs.DefaultLoginHeld == nil || !cs.DefaultLoginHeld.At.Equal(seen) || restrictionOf(t, cleared, "acct-main").DefaultLogin != nil {
		t.Fatalf("with the mark cleared the leftover hold is not shown on its own: %+v", cs.DefaultLoginHeld)
	}
	if !strings.Contains(routerUnmarkedHoldText(*cs.DefaultLoginHeld, cs.DefaultLoginHeldUnsaved), "No account is marked now") {
		t.Fatal("the leftover hold's text does not say no account is marked")
	}

	restarted.Report(front.Outcome{Client: "client-main", Subscription: "acct-spare", Status: 403, ErrorType: "permission_error"})
	serveRouterHandler(t, dir, restarted)
	t.Setenv("BB_THREAD_ID", "thr_example")
	if code, _, _ := runRouterCLI(t, "retry", "--dir", dir, "--default-login", "--lift-restriction"); code == exitOK {
		t.Fatal("an agent lifted the default login's hold")
	}
	t.Setenv("BB_THREAD_ID", "")
	for _, args := range [][]string{{"--default-login"}, {"--default-login", "--account", "spare", "--lift-restriction"}} {
		if code, _, _ := runRouterCLI(t, append([]string{"retry", "--dir", dir}, args...)...); code != exitUsage {
			t.Fatalf("router retry %v: %d", args, code)
		}
	}
	code, stdout, stderr := runRouterCLI(t, "retry", "--dir", dir, "--account", core.DefaultLoginKey, "--lift-restriction")
	if code != exitOK || !strings.Contains(stdout, "restriction on default-login is lifted") {
		t.Fatalf("lifting the subscription labelled default-login: %d %q %q", code, stdout, stderr)
	}
	if st, _ := readRouterState(dir); len(st.Restricted) != 1 || st.Restricted[core.DefaultLoginKey].IsZero() {
		t.Fatalf("lifting the subscription labelled default-login touched the default login's hold: %+v", st.Restricted)
	}
	code, stdout, stderr = runRouterCLI(t, "retry", "--dir", dir, "--default-login", "--lift-restriction")
	if code != exitOK || !strings.Contains(stdout, "restriction on the default login is lifted") {
		t.Fatalf("a person's lift: %d %q %q", code, stdout, stderr)
	}
	if st, _ := readRouterState(dir); st.Restricted != nil {
		t.Fatalf("after the lift router.json is %+v", st)
	}
	if s := restrictionOf(t, buildRouterHandler(dir, &cat, set, home), "acct-main"); s.DefaultLogin != nil && s.DefaultLogin.Held != nil {
		t.Fatalf("a lifted hold came back after a restart: %+v", s.DefaultLogin)
	}
}

func TestStudioAccountsShowTheDefaultLoginsRefusalHold(t *testing.T) {
	seen := time.Date(2030, 1, 7, 9, 30, 0, 0, time.UTC)
	cat := restrictionCatalog(t)
	status := routerStatusOut{Subscriptions: routerSubscriptionsOut([]channel.SubscriptionStatus{
		{ID: "acct-main", Label: "main", Login: login.StateReadable, DefaultLogin: &channel.DefaultLoginStatus{Stated: true, Held: &channel.Refusal{Status: 403, ErrorType: "account_restricted", At: seen}, HeldUnsaved: true}},
		{ID: "acct-spare", Label: "spare", Login: login.StateReadable},
	})}
	v := studioRouterViewOf(cat, status)
	if v == nil {
		t.Fatal("no router view")
	}
	main := cat.Handle("acct-main")
	out := studioAccounts{Items: []studioAccount{{ID: main, Provider: "claude-code", DefaultLogin: true}, {ID: cat.Handle("acct-spare"), Provider: "claude-code"}}}
	studioPlaceAccounts(&out, nil, studioLoopsRead{}, &studioSwitching{On: true, router: v}, seen.Add(time.Hour))
	if out.Items[0].DefaultLoginHeldAt == nil || !out.Items[0].DefaultLoginHeldAt.Equal(seen) || !out.Items[0].DefaultLoginUnsaved || out.Items[0].RestrictedAt != nil || out.Items[1].DefaultLoginHeldAt != nil {
		t.Fatalf("Studio accounts: %+v", out.Items)
	}
}
