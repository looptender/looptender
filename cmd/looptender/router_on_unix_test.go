//go:build unix

package main

import (
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/login"
	"github.com/looptender/looptender/internal/router/pointer"
)

func TestPlanRouterOn(t *testing.T) {
	userHome := t.TempDir()
	spareDir := filepath.Join(t.TempDir(), "spare")
	main := accounts.Entry{ID: "a1", Label: "main", Provider: login.ProviderClaude, Mode: "inherited"}
	spare := accounts.Entry{ID: "b2", Label: "spare", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: spareDir}
	codex := accounts.Entry{ID: "c3", Label: "codex", Provider: login.ProviderCodex, Mode: "explicit_directory", Directory: spareDir}
	rec := routerServiceRecord{Port: 28501, TLS: true}
	two := &accounts.File{Entries: []accounts.Entry{main, spare}}
	cases := []struct {
		name    string
		in      routerOnInputs
		refusal string
		want    routerOnPlan
	}{
		{name: "not installed", in: routerOnInputs{Catalog: two, UserHome: userHome}, refusal: "`looptender router service install`"},
		{name: "no fixed port", in: routerOnInputs{Recorded: true, Catalog: two, UserHome: userHome}, refusal: "without a fixed port"},
		{name: "no certificate", in: routerOnInputs{Recorded: true, Record: routerServiceRecord{Port: 28501}, Catalog: two, UserHome: userHome}, refusal: "installed without TLS"},
		{name: "no catalog", in: routerOnInputs{Recorded: true, Record: rec, UserHome: userHome}, refusal: "`looptender accounts list`"},
		{name: "one subscription", in: routerOnInputs{Recorded: true, Record: rec, Catalog: &accounts.File{Entries: []accounts.Entry{main, codex}}, UserHome: userHome}, refusal: "1 connected. Connect another with `looptender accounts connect --provider claude-code --label <name>`"},
		{name: "default directory not connected", in: routerOnInputs{Recorded: true, Record: rec, Catalog: &accounts.File{Entries: []accounts.Entry{spare, {ID: "d4", Label: "other", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: filepath.Join(t.TempDir(), "x")}}}, UserHome: userHome}, refusal: "--selection inherited"},
		{name: "named directory not connected", in: routerOnInputs{Recorded: true, Record: rec, Catalog: two, ClaudeDir: filepath.Join(userHome, "elsewhere"), UserHome: userHome}, refusal: "--selection explicit_directory"},
		{name: "set of one", in: routerOnInputs{Recorded: true, Record: rec, Catalog: two, Set: []string{"a1"}, UserHome: userHome}, refusal: "`looptender router account add --account <label>`"},
		{name: "home out of the set", in: routerOnInputs{Recorded: true, Record: rec, Catalog: &accounts.File{Entries: []accounts.Entry{main, spare, {ID: "e5", Label: "third", Provider: login.ProviderClaude, Mode: "explicit_directory", Directory: filepath.Join(t.TempDir(), "t")}}}, Set: []string{"b2", "e5"}, UserHome: userHome}, refusal: "`looptender router account add --account main`"},
		{name: "default directory", in: routerOnInputs{Recorded: true, Record: rec, Catalog: two, UserHome: userHome},
			want: routerOnPlan{FrontURL: "https://127.0.0.1:28501", Settings: filepath.Join(userHome, ".claude", "settings.json"), ClaudeDir: filepath.Join(userHome, ".claude"), Home: "a1", Order: []string{"main", "spare"}}},
		{name: "named spare directory", in: routerOnInputs{Recorded: true, Record: rec, Catalog: two, ClaudeDir: spareDir, UserHome: userHome},
			want: routerOnPlan{FrontURL: "https://127.0.0.1:28501", Settings: filepath.Join(spareDir, "settings.json"), ClaudeDir: spareDir, Home: "b2", Order: []string{"main", "spare"}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got, refusal := planRouterOn(c.in)
			if c.refusal != "" {
				if !strings.Contains(refusal, c.refusal) {
					t.Fatalf("refusal %q does not contain %q", refusal, c.refusal)
				}
				return
			}
			if refusal != "" || got.FrontURL != c.want.FrontURL || got.Settings != c.want.Settings || got.Home != c.want.Home || strings.Join(got.Order, ",") != strings.Join(c.want.Order, ",") {
				t.Fatalf("plan = %+v, %q; want %+v", got, refusal, c.want)
			}
		})
	}
}

func TestRouterOnOneStep(t *testing.T) {
	home := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, home, spare)
	home, spare = h.subs[0], h.subs[1]

	code, _, stderr := runRouterCLI(t, "on", "--dir", h.routerDir, "--claude-dir", home.dir)
	if code == exitOK || !strings.Contains(stderr, "`looptender router service install`") {
		t.Fatalf("on without a service: %d %q", code, stderr)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	writeTestServiceRecord(t, h.routerDir, h.accountsDir, port)

	code, _, stderr = runRouterCLI(t, "on", "--dir", h.routerDir, "--claude-dir", home.dir)
	if code == exitOK || !strings.Contains(stderr, "does not answer") {
		t.Fatalf("on with nothing answering: %d %q", code, stderr)
	}
	if _, err := os.Stat(filepath.Join(home.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("a refused on wrote a settings file")
	}

	h.startRouter()
	h.startFront(strconv.Itoa(port))
	h.up.Script(home.token, limitStep(time.Now().Add(time.Hour)))

	code, stdout, stderr := runRouterCLI(t, "on", "--dir", h.routerDir, "--claude-dir", home.dir)
	if code != exitOK || !strings.Contains(stdout, "Subscription switching is on") || !strings.Contains(stdout, "Order: main, spare.") || !strings.Contains(stdout, routerPlanTermsLine) || !strings.Contains(stdout, routerSpreadLine) {
		t.Fatalf("on: %d %q %q", code, stdout, stderr)
	}
	if st, _ := readRouterState(h.routerDir); strings.Join(st.Accounts, ",") != home.id+","+spare.id {
		t.Fatalf("one-step on did not record the set it used: %v", st.Accounts)
	}
	env := readPointedSettingsEnv(t, filepath.Join(home.dir, "settings.json"))
	if env[pointer.KeyBaseURL] != "https://127.0.0.1:"+strconv.Itoa(port) || env[pointer.KeyTrust] != filepath.Join(h.routerDir, routerFrontCertName) {
		t.Fatalf("pointed at %q", env[pointer.KeyBaseURL])
	}
	secret := extractClientSecret(t, env[pointer.KeyHeaders])
	if code, _ := sendTurn(t, env[pointer.KeyBaseURL], secret, home.token, home.account, "55555555-2222-4333-8444-555555555555"); code != http.StatusOK {
		t.Fatalf("turn after one-step on: %d", code)
	}
	if h.up.Served(spare.token) != 1 {
		t.Fatalf("spare served %d", h.up.Served(spare.token))
	}
	if code, stdout, _ := runRouterCLI(t, "off", "--dir", h.routerDir); code != exitOK || !strings.Contains(stdout, "router: off") {
		t.Fatalf("off: %d %q", code, stdout)
	}
	if _, err := os.Stat(filepath.Join(home.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("off left a settings file that did not exist before")
	}
}

func TestRouterPicksUpNewlyConnectedSubscription(t *testing.T) {
	home := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	h := newClaudeRouterHarness(t, home)
	home = h.subs[0]
	h.up.Script(home.token, limitStep(time.Now().Add(time.Hour)))
	h.startRouter()
	_, frontURL := h.startFront("0")
	baseURL, secret := h.point(frontURL, filepath.Join(home.dir, "settings.json"))
	if code, _ := sendTurn(t, baseURL, secret, home.token, home.account, "66666666-2222-4333-8444-555555555555"); code != http.StatusTooManyRequests {
		t.Fatalf("one subscription: %d", code)
	}

	spareDir := filepath.Join(t.TempDir(), "spare")
	if err := os.MkdirAll(spareDir, 0o700); err != nil {
		t.Fatal(err)
	}
	const spareAccount = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
	const spareToken = "sk-ant-oat01-fictional-late-spare"
	if err := os.WriteFile(filepath.Join(spareDir, ".claude.json"), []byte(`{"oauthAccount":{"accountUuid":"`+spareAccount+`"}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	h.keychain.set(spareDir, claudeItem(spareToken, time.Now().Add(time.Hour)), nil)
	h.seen.ids = append(h.seen.ids, spareAccount)
	err := accounts.Update(h.accountsDir, func(f *accounts.File) error {
		e := f.Entries[0]
		e.ID, e.Label, e.Directory = "fedcba9876543210fedcba9876543210", "spare", spareDir
		e.Context = accounts.Context(*f, e, nil)
		f.Entries = append(f.Entries, e)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 10; i++ {
		sendTurn(t, baseURL, secret, home.token, home.account, "77777777-2222-4333-8444-555555555555")
		time.Sleep(40 * time.Millisecond)
	}
	if h.up.Served(spareToken) != 0 {
		t.Fatal("a subscription added to the catalog was used without being added to the router's set")
	}
	if code, out, errOut := runRouterCLI(t, "account", "add", "--account", "spare", "--dir", h.routerDir, "--accounts", h.accountsDir); code != exitOK {
		t.Fatalf("account add: %d %q %q", code, out, errOut)
	}
	deadline := time.Now().Add(5 * time.Second)
	for h.up.Served(spareToken) == 0 && time.Now().Before(deadline) {
		sendTurn(t, baseURL, secret, home.token, home.account, "78787878-2222-4333-8444-555555555555")
		time.Sleep(50 * time.Millisecond)
	}
	if h.up.Served(spareToken) == 0 {
		t.Fatal("a subscription added to the router's set while the router ran was never used")
	}
	runRouterCLI(t, "off", "--dir", h.routerDir)
}

func writeTestServiceRecord(t *testing.T, dir, accountsDir string, port int) {
	t.Helper()
	if err := writePrivateJSON(filepath.Join(dir, routerServiceRecordName), routerServiceRecord{SchemaVersion: 1, Backend: "launchd", Dir: dir, AccountsDir: accountsDir, Port: port, TLS: true}); err != nil {
		t.Fatal(err)
	}
}

func TestRouterSetIsTheOptIn(t *testing.T) {
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	third := claudeSub{id: "abcdefabcdefabcdefabcdefabcdefab", label: "third", account: "bbbbbbbb-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-third"}
	h := newClaudeRouterHarness(t, main, spare, third)
	main, spare, third = h.subs[0], h.subs[1], h.subs[2]
	acct := func(args ...string) (int, string, string) {
		return runRouterCLI(t, append(append([]string{"account"}, args...), "--dir", h.routerDir, "--accounts", h.accountsDir)...)
	}
	if code, out, _ := acct("list"); code != exitOK || !strings.Contains(out, "router set: empty") || !strings.Contains(out, "main: out") {
		t.Fatalf("list: %d %q", code, out)
	}
	for _, label := range []string{"main", "spare", "third"} {
		if code, _, errOut := acct("add", "--account", label); code != exitOK {
			t.Fatalf("add %s: %d %q", label, code, errOut)
		}
	}
	if code, out, errOut := acct("remove", "--account", "spare"); code != exitOK || !strings.Contains(out, "spare is out") {
		t.Fatalf("remove: %d %q %q", code, out, errOut)
	}
	if code, out, _ := acct("list"); code != exitOK || !strings.Contains(out, "main: in") || !strings.Contains(out, "spare: out") || !strings.Contains(out, "third: in") {
		t.Fatalf("list after remove: %q", out)
	}

	h.up.Script(main.token, limitStep(time.Now().Add(time.Hour)))
	h.startRouter()
	_, frontURL := h.startFront("0")
	baseURL, secret := h.point(frontURL, filepath.Join(main.dir, "settings.json"))
	if code, _ := sendTurn(t, baseURL, secret, main.token, main.account, "12121212-2222-4333-8444-555555555555"); code != http.StatusOK {
		t.Fatalf("turn: %d", code)
	}
	if h.up.Served(spare.token) != 0 || h.up.Served(third.token) != 1 {
		t.Fatalf("served spare=%d third=%d; a subscription out of the set was used", h.up.Served(spare.token), h.up.Served(third.token))
	}
	if code, _, errOut := acct("remove", "--account", "main"); code == exitOK || !strings.Contains(errOut, "own subscription") {
		t.Fatalf("removing the home of a pointed directory: %d %q", code, errOut)
	}
	if code, out, _ := acct("add", "--account", "spare"); code != exitOK || !strings.Contains(out, routerPlanTermsLine) {
		t.Fatalf("add: %d %q", code, out)
	}
	runRouterCLI(t, "off", "--dir", h.routerDir)
	st, err := readRouterState(h.routerDir)
	if err != nil || len(st.Accounts) != 3 || st.Enabled {
		t.Fatalf("state after off = %+v, %v; the set must survive off", st, err)
	}
}

func TestRouterJoinAfterConnect(t *testing.T) {
	dir := shortRouterTestDir(t, "rjoin-")
	if got := routerJoinIn(dir, "new", login.ProviderCodex); got != "" {
		t.Fatalf("codex: %q", got)
	}
	if got := routerJoinIn(dir, "new", login.ProviderClaude); !strings.Contains(got, "switching is off") {
		t.Fatalf("off: %q", got)
	}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	if got := routerJoinIn(dir, "new", login.ProviderClaude); !strings.Contains(got, "will use it") || !strings.Contains(got, routerPlanTermsLine) {
		t.Fatalf("no set: %q", got)
	}
	if st, _ := readRouterState(dir); strings.Join(st.Accounts, ",") != "new" {
		t.Fatalf("set after connect with none chosen = %v", st.Accounts)
	}
	if err := writePrivateJSON(filepath.Join(dir, routerStateFileName), routerStateFile{Enabled: true, Accounts: []string{"a"}}); err != nil {
		t.Fatal(err)
	}
	if got := routerJoinIn(dir, "new", login.ProviderClaude); !strings.Contains(got, routerPlanTermsLine) {
		t.Fatalf("with a set: %q", got)
	}
	if st, _ := readRouterState(dir); strings.Join(st.Accounts, ",") != "a,new" {
		t.Fatalf("set = %v", st.Accounts)
	}
}
