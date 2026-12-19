package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/config"
)

func TestSecondAccountDetectionUnit(t *testing.T) {
	cases := []struct {
		name      string
		refs      []subscriptionAccountRef
		wantCount int
		wantProv  string
	}{
		{
			name: "single subscription",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
			},
			wantCount: 0,
		},
		{
			name: "cross-provider subscriptions",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
				{RouteID: "codex-b", Provider: "codex", AccountDir: "/private/example/codex-b", Billing: billing.Subscription},
			},
			wantCount: 0,
		},
		{
			name: "same provider same account dir different models",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
				{RouteID: "sonnet", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
			},
			wantCount: 0,
		},
		{
			name: "same provider same catalog account",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", Account: "acc_example_1", Billing: billing.Subscription},
				{RouteID: "sonnet", Provider: "claude-code", Account: "acc_example_1", Billing: billing.Subscription},
			},
			wantCount: 0,
		},
		{
			name: "same provider no account dir or catalog id",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", Billing: billing.Subscription},
				{RouteID: "bb-model", Provider: "claude-code", Billing: billing.Subscription},
			},
			wantCount: 0,
		},
		{
			name: "same provider second route metered",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
				{RouteID: "api-b", Provider: "claude-code", AccountDir: "/private/example/claude-api", Billing: billing.Metered},
			},
			wantCount: 0,
		},
		{
			name: "same provider second route local",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
				{RouteID: "local-b", Provider: "claude-code", AccountDir: "/private/example/claude-local", Billing: billing.Local},
			},
			wantCount: 0,
		},
		{
			name: "same provider two distinct account dirs",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
				{RouteID: "claude-b", Provider: "claude-code", AccountDir: "/private/example/claude-b", Billing: billing.Subscription},
			},
			wantCount: 1,
			wantProv:  "claude-code",
		},
		{
			name: "same provider default login and explicit account dir",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "codex", Billing: billing.Subscription},
				{RouteID: "codex-b", Provider: "codex", AccountDir: "/private/example/codex-b", Billing: billing.Subscription},
			},
			wantCount: 1,
			wantProv:  "codex",
		},
		{
			name: "same provider two distinct catalog accounts",
			refs: []subscriptionAccountRef{
				{RouteID: "primary", Provider: "claude-code", Account: "acc_example_1", Billing: billing.Subscription},
				{RouteID: "claude-b", Provider: "claude-code", Account: "acc_example_2", Billing: billing.Subscription},
			},
			wantCount: 1,
			wantProv:  "claude-code",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := findSecondSubscriptionAccounts(tc.refs)
			if len(got) != tc.wantCount {
				t.Fatalf("got %d findings (%+v), want %d", len(got), got, tc.wantCount)
			}
			if tc.wantProv != "" && got[0].Provider != tc.wantProv {
				t.Fatalf("got provider %q, want %q", got[0].Provider, tc.wantProv)
			}
		})
	}
}

func TestSecondAccountAddingThirdRouteOnExistingAccountNotBlocked(t *testing.T) {
	existing := []subscriptionAccountRef{
		{RouteID: "primary", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription},
		{RouteID: "claude-b", Provider: "claude-code", AccountDir: "/private/example/claude-b", Billing: billing.Subscription},
	}
	sameAsPrimary := subscriptionAccountRef{RouteID: "claude-a-sonnet", Provider: "claude-code", AccountDir: "/private/example/claude-a", Billing: billing.Subscription}
	if _, ok := addingSecondSubscriptionAccount(existing, sameAsPrimary); ok {
		t.Fatal("adding another model on an existing account should not trigger second-account confirmation")
	}
	thirdAccount := subscriptionAccountRef{RouteID: "claude-c", Provider: "claude-code", AccountDir: "/private/example/claude-c", Billing: billing.Subscription}
	if _, ok := addingSecondSubscriptionAccount(existing, thirdAccount); !ok {
		t.Fatal("adding a third distinct subscription account should trigger confirmation")
	}
}

func TestInitSecondAccountNonInteractiveAndInteractive(t *testing.T) {
	f := newSetupFixture(t)
	dirA := filepath.Join(f.root, "accounts", "claude-a")
	dirB := filepath.Join(f.root, "accounts", "claude-b")
	for _, d := range []string{dirA, dirB} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	baseArgs := []string{
		"--non-interactive",
		"--name", "example-loop",
		"--project", f.project,
		"--directory", f.destination,
		"--task", "Complete the fictional example task.",
		"--agent", "claude",
		"--account-dir", dirA,
		"--group", "claude-a",
		"--fallback", "claude:claude-b=" + dirB,
	}

	code, _, errOut := f.run(t, baseArgs, "")
	if code != exitUsage {
		t.Fatalf("expected exitUsage without --confirm-second-account, got %d: %s", code, errOut)
	}
	if !strings.Contains(errOut, "--confirm-second-account") || !strings.Contains(errOut, "claude-code") {
		t.Fatalf("expected clear refusal naming flag and provider, got: %s", errOut)
	}
	if _, err := os.Stat(filepath.Join(f.destination, config.FileName)); !os.IsNotExist(err) {
		t.Fatalf("config should not be written when refused: %v", err)
	}

	code, _, errOut = f.run(t, append(append([]string{}, baseArgs...), "--confirm-second-account"), "")
	if code != exitOK {
		t.Fatalf("expected exitOK with --confirm-second-account, got %d: %s", code, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.destination, config.FileName)); err != nil {
		t.Fatalf("expected config to be written: %v", err)
	}

	fCross := newSetupFixture(t)
	codexDir := filepath.Join(fCross.root, "accounts", "codex-a")
	if err := os.MkdirAll(codexDir, 0o700); err != nil {
		t.Fatal(err)
	}
	crossArgs := []string{
		"--non-interactive",
		"--name", "example-cross",
		"--project", fCross.project,
		"--directory", fCross.destination,
		"--task", "Complete the fictional example task.",
		"--agent", "claude",
		"--account-dir", dirA,
		"--group", "claude-a",
		"--fallback", "codex:codex-a=" + codexDir,
	}
	code, _, errOut = fCross.run(t, crossArgs, "")
	if code != exitOK {
		t.Fatalf("cross-provider fallback should not require confirmation, got %d: %s", code, errOut)
	}

	fCancel := newSetupFixture(t)
	interactiveArgs := []string{
		"--name", "example-interactive",
		"--project", fCancel.project,
		"--directory", fCancel.destination,
		"--task", "Complete the fictional example task.",
		"--with-goal=false",
		"--agent", "claude",
		"--account-dir", dirA,
		"--group", "claude-a",
		"--model", "example-model",
		"--no-model-policy=false",
		"--fallback", "claude:claude-b=" + dirB,
		"--wake-every", "1h",
		"--stall-after", "30m",
		"--backoff", "10m",
		"--interval", "5m",
		"--max-nudges", "3",
		"--max-reprompts", "3",
		"--probe-daily-cap", "2",
	}
	code, out, errOut := fCancel.run(t, interactiveArgs, "no\n")
	if code != exitOK {
		t.Fatalf("interactive decline should exit cleanly, got %d: out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, secondAccountPromptLabel) || !strings.Contains(out, "Cancelled: nothing written.") {
		t.Fatalf("expected confirmation prompt and cancellation, got:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(fCancel.destination, config.FileName)); !os.IsNotExist(err) {
		t.Fatalf("declined interactive init must not write config")
	}

	fAccept := newSetupFixture(t)
	interactiveArgsAccept := append([]string{}, interactiveArgs...)
	for i, arg := range interactiveArgsAccept {
		if arg == fCancel.project {
			interactiveArgsAccept[i] = fAccept.project
		}
		if arg == fCancel.destination {
			interactiveArgsAccept[i] = fAccept.destination
		}
	}
	code, out, errOut = fAccept.run(t, interactiveArgsAccept, "yes\n")
	if code != exitOK {
		t.Fatalf("interactive accept should succeed, got %d: out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, secondAccountPromptLabel) {
		t.Fatalf("expected confirmation prompt in output:\n%s", out)
	}
	if _, err := os.Stat(filepath.Join(fAccept.destination, config.FileName)); err != nil {
		t.Fatalf("accepted interactive init should write config: %v", err)
	}
}

func TestFallbacksAddSecondAccountConfirmation(t *testing.T) {
	f := newAddFixture(t, "--agent", "claude", "--group", "claude-primary")

	before := f.files(t)
	code, _, errOut := f.add(t, "", "--non-interactive", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "claude-b")
	if code != exitUsage {
		t.Fatalf("expected exitUsage without --confirm-second-account, got %d: %s", code, errOut)
	}
	if !strings.Contains(errOut, "--confirm-second-account") || !strings.Contains(errOut, "claude-code") {
		t.Fatalf("expected clear refusal naming flag and provider, got: %s", errOut)
	}
	if f.files(t) != before {
		t.Fatal("refused fallbacks add must not modify files")
	}

	code, out, errOut := f.add(t, "", "--non-interactive", "--dry-run", "--json", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "claude-b")
	if code != exitOK {
		t.Fatalf("dry-run preview should succeed, got %d: %s", code, errOut)
	}
	var report fallbackAddReport
	if err := json.Unmarshal([]byte(out), &report); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if !strings.Contains(strings.Join(report.Warnings, "\n"), "provider's terms") {
		t.Fatalf("dry-run warnings should mention provider terms, got: %v", report.Warnings)
	}

	code, out, errOut = f.add(t, "no\n", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "claude-b", "--model", "example-model", "--probe-model", "example-small", "--enable-handoff=false")
	if code != exitOK {
		t.Fatalf("interactive decline should exit cleanly, got %d: %s", code, errOut)
	}
	if !strings.Contains(out, secondAccountPromptLabel) || !strings.Contains(out, "Cancelled: nothing written.") {
		t.Fatalf("expected confirmation prompt and cancellation:\n%s", out)
	}
	if f.files(t) != before {
		t.Fatal("declined interactive fallbacks add must not modify files")
	}

	code, out, errOut = f.add(t, "yes\nyes\n", "--agent", "claude", "--account-dir", f.account("claude-b"), "--group", "claude-b", "--model", "example-model", "--probe-model", "example-small", "--enable-handoff=false")
	if code != exitOK {
		t.Fatalf("interactive accept should succeed, got %d: out=%s err=%s", code, out, errOut)
	}
	if !strings.Contains(out, secondAccountPromptLabel) {
		t.Fatalf("expected confirmation prompt:\n%s", out)
	}
	cfg, err := config.Load(f.cfg)
	if err != nil || cfg.FallbackSet == nil || len(cfg.FallbackSet.Candidates) != 1 {
		t.Fatalf("expected fallback to be written: %v %+v", err, cfg)
	}

	fNonInt := newAddFixture(t, "--agent", "claude", "--group", "claude-primary")
	code, _, errOut = fNonInt.add(t, "", "--non-interactive", "--confirm-second-account", "--agent", "claude", "--account-dir", fNonInt.account("claude-b"), "--group", "claude-b")
	if code != exitOK {
		t.Fatalf("non-interactive with --confirm-second-account should succeed, got %d: %s", code, errOut)
	}

	fCross := newAddFixture(t, "--agent", "claude", "--group", "claude-primary")
	code, _, errOut = fCross.add(t, "", "--non-interactive", "--agent", "codex", "--account-dir", fCross.account("codex-b"), "--group", "codex-b")
	if code != exitOK {
		t.Fatalf("cross-provider fallbacks add should not require confirmation, got %d: %s", code, errOut)
	}
}

func TestRoutesAddSecondAccountConfirmation(t *testing.T) {
	tmp := t.TempDir()
	routesFile := filepath.Join(tmp, "routes.yaml")
	regDir := filepath.Join(tmp, "registry")
	if err := os.MkdirAll(regDir, 0o700); err != nil {
		t.Fatal(err)
	}
	dirA := filepath.Join(tmp, "claude-a")
	dirB := filepath.Join(tmp, "claude-b")
	dirMetered := filepath.Join(tmp, "claude-metered")
	dirCodex := filepath.Join(tmp, "codex-a")
	for _, d := range []string{dirA, dirB, dirMetered, dirCodex} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dirMetered, "settings.json"), []byte(`{"apiKeyHelper":"/usr/local/bin/example-helper"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", routesFile)
	t.Setenv("BB_THREAD_ID", "")

	runRoutes := func(input string, args ...string) (int, string, string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := routesEdit(env{context.Background(), &out, &errb}, args[0], append(args[1:], "--directory", regDir), strings.NewReader(input))
		return code, out.String(), errb.String()
	}

	code, out, errOut := runRoutes("", "add", "--id", "claude-a", "--provider", "claude-code", "--model", "example-large", "--group", "claude-a", "--enter", "headless", "--account-dir", dirA, "--yes")
	if code != exitOK {
		t.Fatalf("first route add failed (%d): out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runRoutes("", "add", "--id", "claude-b", "--provider", "claude-code", "--model", "example-large", "--group", "claude-b", "--enter", "headless", "--account-dir", dirB, "--yes", "--json")
	if code != exitUsage {
		t.Fatalf("expected refusal without --confirm-second-account, got %d: out=%s err=%s", code, out, errOut)
	}
	var refused routeChangeOut
	if err := json.Unmarshal([]byte(out), &refused); err != nil {
		t.Fatalf("invalid json: %v\n%s", err, out)
	}
	if refused.Outcome != "refused" || refused.Refusal == nil || refused.Refusal.Code != "second_account_confirmation_required" {
		t.Fatalf("unexpected refusal: %+v", refused)
	}

	code, previewOut, errOut := runRoutes("", "add", "--id", "claude-b", "--provider", "claude-code", "--model", "example-large", "--group", "claude-b", "--enter", "headless", "--account-dir", dirB, "--dry-run", "--json")
	if code != exitOK {
		t.Fatalf("dry-run preview failed (%d): %s %s", code, previewOut, errOut)
	}
	var preview routeChangeOut
	if err := json.Unmarshal([]byte(previewOut), &preview); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	code, expectOut, _ := runRoutes("", "add", "--id", "claude-b", "--provider", "claude-code", "--model", "example-large", "--group", "claude-b", "--enter", "headless", "--account-dir", dirB, "--yes", "--expect", preview.Expect, "--json")
	if code != exitUsage {
		t.Fatalf("expected refusal with --yes --expect without --confirm-second-account, got %d: %s", code, expectOut)
	}
	var expectRefused routeChangeOut
	if err := json.Unmarshal([]byte(expectOut), &expectRefused); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if expectRefused.Refusal == nil || expectRefused.Refusal.Code != "second_account_confirmation_required" {
		t.Fatalf("expected second_account_confirmation_required with --expect, got: %+v", expectRefused)
	}

	code, out, errOut = runRoutes("no\n", "add", "--id", "claude-b", "--provider", "claude-code", "--model", "example-large", "--group", "claude-b", "--enter", "headless", "--account-dir", dirB)
	if code != exitOK || !strings.Contains(out, secondAccountPromptLabel) || !strings.Contains(out, "Cancelled: nothing written.") {
		t.Fatalf("interactive decline failed (%d): out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runRoutes("", "add", "--id", "claude-metered", "--provider", "claude-code", "--model", "example-large", "--group", "claude-metered", "--enter", "headless", "--account-dir", dirMetered, "--billing", "metered", "--yes")
	if code != exitOK {
		t.Fatalf("metered second route should not require confirmation (%d): out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runRoutes("", "add", "--id", "codex-a", "--provider", "codex", "--model", "example-codex", "--group", "codex-a", "--enter", "headless", "--account-dir", dirCodex, "--yes")
	if code != exitOK {
		t.Fatalf("cross-provider route should not require confirmation (%d): out=%s err=%s", code, out, errOut)
	}

	code, out, errOut = runRoutes("yes\nyes\n", "add", "--id", "claude-b", "--provider", "claude-code", "--model", "example-large", "--group", "claude-b", "--enter", "headless", "--account-dir", dirB)
	if code != exitOK || !strings.Contains(out, secondAccountPromptLabel) {
		t.Fatalf("interactive accept failed (%d): out=%s err=%s", code, out, errOut)
	}

	dirC := filepath.Join(tmp, "claude-c")
	if err := os.MkdirAll(dirC, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut = runRoutes("", "add", "--id", "claude-c", "--provider", "claude-code", "--model", "example-large", "--group", "claude-c", "--enter", "headless", "--account-dir", dirC, "--yes", "--confirm-second-account", "--json")
	if code != exitOK {
		t.Fatalf("non-interactive with --confirm-second-account failed (%d): out=%s err=%s", code, out, errOut)
	}
	var added routeChangeOut
	if err := json.Unmarshal([]byte(out), &added); err != nil {
		t.Fatalf("invalid json: %v", err)
	}
	if added.Outcome != "changed" {
		t.Fatalf("expected changed outcome, got %+v", added)
	}

	code, _, errOut = runRoutes("", "move", "claude-b", "--to", "1", "--confirm-second-account", "--yes")
	if code != exitUsage || !strings.Contains(errOut, "--confirm-second-account applies only to routes add") {
		t.Fatalf("non-add op must reject --confirm-second-account, got %d: %s", code, errOut)
	}
}

func TestDoctorSecondAccountAdvisoryNote(t *testing.T) {
	runDoctorJSON := func(t *testing.T, cfgPath string) (int, doctorReport) {
		t.Helper()
		var out, errb bytes.Buffer
		code := doctor(env{context.Background(), &out, &errb}, []string{"-c", cfgPath, "--offline", "--json"}, nil)
		var rep doctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("doctor json error: %v\nout=%s\nerr=%s", err, out.String(), errb.String())
		}
		return code, rep
	}
	findCheck := func(rep doctorReport, id string) (doctorCheck, bool) {
		for _, c := range rep.Checks {
			if c.ID == id {
				return c, true
			}
		}
		return doctorCheck{}, false
	}

	emptyRoutes := filepath.Join(t.TempDir(), "no-routes.yaml")
	t.Setenv("LOOPTENDER_ROUTES_FILE", emptyRoutes)

	newValidAddFixture := func(t *testing.T, initArgs ...string) addFixture {
		t.Helper()
		f := newAddFixture(t, initArgs...)
		binDir := filepath.Join(f.root, "not-executable")
		if err := os.MkdirAll(binDir, 0o700); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{"claude", "codex"} {
			if err := os.WriteFile(filepath.Join(binDir, name), []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
				t.Fatal(err)
			}
		}
		return f
	}

	fTwo := newValidAddFixture(t, "--agent", "claude", "--group", "claude-primary")
	if code, _, errOut := fTwo.add(t, "", "--non-interactive", "--confirm-second-account", "--agent", "claude", "--account-dir", fTwo.account("claude-b"), "--group", "claude-b"); code != exitOK {
		t.Fatalf("fallbacks add: %d %s", code, errOut)
	}
	code, rep := runDoctorJSON(t, fTwo.cfg)
	if code != exitOK {
		t.Fatalf("advisory note must not fail valid config, got exit %d; checks=%+v", code, rep.Checks)
	}
	chk, ok := findCheck(rep, "routes.second_account")
	if !ok {
		t.Fatalf("expected routes.second_account warning in doctor checks: %+v", rep.Checks)
	}
	if chk.Status != "warning" || !strings.Contains(chk.Message, "claude-code") || !strings.Contains(chk.Message, "provider's terms") {
		t.Fatalf("unexpected routes.second_account check: %+v", chk)
	}

	fCross := newValidAddFixture(t, "--agent", "claude", "--group", "claude-primary")
	if code, _, errOut := fCross.add(t, "", "--non-interactive", "--agent", "codex", "--account-dir", fCross.account("codex-b"), "--group", "codex-b"); code != exitOK {
		t.Fatalf("fallbacks add cross: %d %s", code, errOut)
	}
	code, repCross := runDoctorJSON(t, fCross.cfg)
	if code != exitOK {
		t.Fatalf("cross-provider doctor failed (%d): %+v", code, repCross.Checks)
	}
	if chk, ok := findCheck(repCross, "routes.second_account"); ok {
		t.Fatalf("cross-provider loop must not emit routes.second_account: %+v", chk)
	}

	stdDir := t.TempDir()
	dirA := filepath.Join(stdDir, "claude-a")
	dirB := filepath.Join(stdDir, "claude-b")
	dirMetered := filepath.Join(stdDir, "claude-metered")
	for _, d := range []string{dirA, dirB, dirMetered} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dirMetered, "settings.json"), []byte(`{"apiKeyHelper":"/usr/local/bin/example-helper"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	meteredRoutes := filepath.Join(stdDir, "routes-metered.yaml")
	meteredYAML := "version: 1\nroutes:\n  - {id: claude-a, provider: claude-code, model: example-large, group: claude-a, enter: headless, account_dir: " + dirA + "}\n  - {id: claude-api, provider: claude-code, model: example-large, group: claude-api, billing: metered, enter: headless, account_dir: " + dirMetered + "}\n"
	if err := os.WriteFile(meteredRoutes, []byte(meteredYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", meteredRoutes)
	_, repMetered := runDoctorJSON(t, fCross.cfg)
	if chk, ok := findCheck(repMetered, "routes.second_account"); ok {
		t.Fatalf("subscription + metered standard route list must not emit routes.second_account: %+v", chk)
	}

	stdRoutes := filepath.Join(stdDir, "routes.yaml")
	stdYAML := "version: 1\nroutes:\n  - {id: claude-a, provider: claude-code, model: example-large, group: claude-a, enter: headless, account_dir: " + dirA + "}\n  - {id: claude-b, provider: claude-code, model: example-large, group: claude-b, enter: headless, account_dir: " + dirB + "}\n"
	if err := os.WriteFile(stdRoutes, []byte(stdYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LOOPTENDER_ROUTES_FILE", stdRoutes)
	code, repStd := runDoctorJSON(t, fCross.cfg)
	if code != exitOK {
		t.Fatalf("standard route list advisory note must not fail doctor, got %d; checks=%+v", code, repStd.Checks)
	}
	chkStd, ok := findCheck(repStd, "routes.second_account")
	if !ok || chkStd.Status != "warning" || !strings.Contains(chkStd.Message, "standard route list") {
		t.Fatalf("expected standard route list warning, got ok=%v chk=%+v", ok, chkStd)
	}
}
