package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/control"
	"gopkg.in/yaml.v3"
)

func TestDoctorClaudeLoginResults(t *testing.T) {
	for _, tc := range []struct {
		name, raw, want string
		err             error
	}{
		{"logged in", `{"loggedIn":true,"email":"` + doctorPrivate + `"}`, "ok", nil},
		{"logged out", `{"loggedIn":false}`, "warning", nil},
		{"missing signal", `{}`, "unavailable", nil},
		{"null signal", `{"loggedIn":null}`, "unavailable", nil},
		{"wrong type", `{"loggedIn":"true"}`, "unavailable", nil},
		{"prose", doctorPrivate, "unavailable", nil},
		{"failed success", `{"loggedIn":true}`, "unavailable", errors.New(doctorPrivate)},
		{"timeout false", `{"loggedIn":false}`, "unavailable", context.DeadlineExceeded},
		{"failed false", `{"loggedIn":false}`, "unavailable", errors.New(doctorPrivate)},
		{"trailing output", `{"loggedIn":true}` + doctorPrivate, "unavailable", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := doctorReport{}
			doctorClaudeLogin(&r, "login", []byte(tc.raw), tc.err)
			c := doctorCheckByID(t, r, "login")
			b, _ := json.Marshal(r)
			if c.Status != tc.want || strings.Contains(string(b), doctorPrivate) {
				t.Fatalf("unexpected report: %s", b)
			}
		})
	}
}

func TestDoctorHeadlessLoginUsesTargetContextAndHonorsOffline(t *testing.T) {
	for _, provider := range []string{"claude", "codex"} {
		for _, mode := range []string{"normal", "offline", "extra_args", "missing_cli"} {
			t.Run(provider+"/"+mode, func(t *testing.T) {
				f := newDoctorFixture(t)
				delete(f.loop, "bb")
				f.loop["adapter"], f.loop["provider"] = provider, provider
				key := "CODEX_HOME"
				wantArgs := []string{"login", "status"}
				if provider == "claude" {
					key, wantArgs = "CLAUDE_CONFIG_DIR", []string{"auth", "status", "--json"}
				}
				account := filepath.Join(f.root, doctorPrivate)
				if err := os.Mkdir(account, 0o700); err != nil {
					t.Fatal(err)
				}
				agent := map[string]any{"cli": f.executable, "workdir": f.root, "env": map[string]string{key: account}}
				if mode == "extra_args" {
					agent["extra_args"] = []string{"--example-override"}
				}
				if mode == "missing_cli" {
					agent["cli"] = filepath.Join(f.root, "missing")
				}
				f.loop[provider] = agent
				f.save(t)
				if err := control.Save(f.state, control.File{Enabled: true, Completed: true, Note: doctorPrivate}); err != nil {
					t.Fatal(err)
				}
				before, _ := os.ReadFile(filepath.Join(f.state, control.FileName))
				var calls [][]string
				flags := []string{}
				if mode == "offline" {
					flags = append(flags, "--offline")
				}
				code, r, _ := f.run(t, func(ctx context.Context, cli string, args []string, env map[string]string, cwd string) ([]byte, error) {
					if cli != f.executable || env[key] != account || cwd != f.root {
						t.Fatal("target context was not preserved")
					}
					if _, ok := ctx.Deadline(); !ok {
						t.Fatal("missing command deadline")
					}
					calls = append(calls, args)
					if reflect.DeepEqual(args, []string{"--version"}) {
						return []byte("1.2.3"), nil
					}
					if !reflect.DeepEqual(args, wantArgs) {
						t.Fatalf("unexpected command %v", args)
					}
					return []byte(`{"loggedIn":true,"email":"` + doctorPrivate + `"}`), nil
				}, flags...)
				wantStatus, wantCode, wantCalls := "unavailable", 0, 0
				switch mode {
				case "normal":
					wantStatus, wantCalls = "ok", 2
				case "extra_args":
					wantCalls = 1
				case "missing_cli":
					wantCode = 1
				}
				if code != wantCode || len(calls) != wantCalls || doctorCheckByID(t, r, "agent.primary.login").Status != wantStatus {
					t.Fatalf("code=%d calls=%v report=%+v", code, calls, r)
				}
				after, _ := os.ReadFile(filepath.Join(f.state, control.FileName))
				if string(before) != string(after) {
					t.Fatal("diagnostics changed completion hold")
				}
			})
		}
	}
}

func TestDoctorCodexLoginFailureIsNotLoggedOut(t *testing.T) {
	for _, err := range []error{errors.New(doctorPrivate), context.DeadlineExceeded, context.Canceled} {
		r := doctorReport{}
		doctorCodexLogin(&r, "login", err)
		if c := doctorCheckByID(t, r, "login"); c.Status != "unavailable" || strings.Contains(c.Message, doctorPrivate) {
			t.Fatalf("%+v", c)
		}
	}
}

func TestDoctorLoginKeepsFallbackAccountsSeparate(t *testing.T) {
	f := newDoctorFixture(t)
	var candidates []map[string]any
	for _, id := range []string{"account-a", "account-b", "disabled-account"} {
		dir := filepath.Join(f.root, id)
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		candidates = append(candidates, map[string]any{
			"id": id, "adapter": "codex", "disabled": id == "disabled-account",
			"codex": map[string]any{"cli": f.executable, "workdir": dir, "env": map[string]string{"CODEX_HOME": dir}},
		})
	}
	b, err := yaml.Marshal(map[string]any{"version": 1, "candidates": candidates})
	if err != nil {
		t.Fatal(err)
	}
	fallbackPath := filepath.Join(f.root, "fallbacks.yaml")
	if err := os.WriteFile(fallbackPath, b, 0o600); err != nil {
		t.Fatal(err)
	}
	f.loop["fallbacks"] = fallbackPath
	f.save(t)
	var accounts []string
	code, r, _ := f.run(t, func(ctx context.Context, cli string, args []string, env map[string]string, cwd string) ([]byte, error) {
		if !reflect.DeepEqual(args, []string{"login", "status"}) {
			return successfulDoctorRun(ctx, cli, args, env, cwd)
		}
		if cwd != env["CODEX_HOME"] {
			t.Fatal("account/project mismatch")
		}
		accounts = append(accounts, filepath.Base(cwd))
		if filepath.Base(cwd) == "account-b" {
			return []byte(doctorPrivate), errors.New(doctorPrivate)
		}
		return []byte(doctorPrivate), nil
	})
	if code != 0 || !reflect.DeepEqual(accounts, []string{"account-a", "account-b"}) ||
		doctorCheckByID(t, r, "agent.account-a.login").Status != "ok" ||
		doctorCheckByID(t, r, "agent.account-b.login").Status != "unavailable" {
		t.Fatalf("accounts=%v report=%+v", accounts, r)
	}
}

func TestDoctorClaudeLoginSourceAndExpiry(t *testing.T) {
	fixedNow := time.Date(2030, 1, 10, 12, 0, 0, 0, time.UTC)
	prevNow := doctorLoginNow
	doctorLoginNow = func() time.Time { return fixedNow }
	t.Cleanup(func() { doctorLoginNow = prevNow })

	for _, tc := range []struct {
		name           string
		raw            string
		wantStatus     string
		wantContains   []string
		wantNotContain []string
		wantFix        bool
	}{
		{
			name:         "source and provider without expiry",
			raw:          `{"loggedIn":true,"authMethod":"claudeai","apiProvider":"firstParty","email":"` + doctorPrivate + `","orgName":"` + doctorPrivate + `","orgId":"` + doctorPrivate + `","subscriptionType":"` + doctorPrivate + `"}`,
			wantStatus:   "ok",
			wantContains: []string{"credential source: claudeai", "provider: firstParty", "expiry not reported by CLI"},
			wantFix:      false,
		},
		{
			name:         "valid expiry beyond 24h",
			raw:          `{"loggedIn":true,"authMethod":"oauth","apiProvider":"bedrock","expiresAt":"2030-01-12T12:00:00Z"}`,
			wantStatus:   "ok",
			wantContains: []string{"credential source: oauth", "provider: bedrock", "credential expires: 2030-01-12T12:00:00Z"},
			wantFix:      false,
		},
		{
			name:         "expiring within 24h via tokenExpiresAt with offset",
			raw:          `{"loggedIn":true,"authMethod":"console","tokenExpiresAt":"2030-01-10T20:00:00+02:00"}`,
			wantStatus:   "warning",
			wantContains: []string{"expires soon", "2030-01-10T18:00:00Z", "credential source: console"},
			wantFix:      true,
		},
		{
			name:         "expiring at exact 24h boundary",
			raw:          `{"loggedIn":true,"expiresAt":"2030-01-11T12:00:00Z"}`,
			wantStatus:   "warning",
			wantContains: []string{"expires soon", "2030-01-11T12:00:00Z"},
			wantFix:      true,
		},
		{
			name:         "expired timestamp",
			raw:          `{"loggedIn":true,"authMethod":"api_key","apiProvider":"vertex","expiresAt":"2030-01-10T11:59:59Z"}`,
			wantStatus:   "warning",
			wantContains: []string{"expiry has passed", "2030-01-10T11:59:59Z", "credential source: api_key", "provider: vertex"},
			wantFix:      true,
		},
		{
			name:         "expired at exact now",
			raw:          `{"loggedIn":true,"expiresAt":"2030-01-10T12:00:00Z"}`,
			wantStatus:   "warning",
			wantContains: []string{"expiry has passed", "2030-01-10T12:00:00Z"},
			wantFix:      true,
		},
		{
			name:           "drops unrecognized or unsafe source and provider",
			raw:            `{"loggedIn":true,"authMethod":"person@example.com","apiProvider":"/home/example/secret","expiresAt":"not-a-timestamp"}`,
			wantStatus:     "ok",
			wantContains:   []string{"expiry not reported by CLI"},
			wantNotContain: []string{"person@example.com", "/home/example/secret", "not-a-timestamp", "credential source:", "provider:"},
			wantFix:        false,
		},
		{
			name:           "drops private values in source provider and expiry",
			raw:            `{"loggedIn":true,"authMethod":"` + doctorPrivate + `","apiProvider":"` + doctorPrivate + `","expiresAt":"` + doctorPrivate + `"}`,
			wantStatus:     "ok",
			wantContains:   []string{"expiry not reported by CLI"},
			wantNotContain: []string{doctorPrivate, "credential source:", "provider:"},
			wantFix:        false,
		},
		{
			name:         "ignores non-string optional metadata fields",
			raw:          `{"loggedIn":true,"authMethod":123,"apiProvider":{"host":"example.com"},"expiresAt":1894276800,"tokenExpiresAt":null}`,
			wantStatus:   "ok",
			wantContains: []string{"expiry not reported by CLI"},
			wantFix:      false,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := doctorReport{}
			doctorClaudeLogin(&r, "login", []byte(tc.raw), nil)
			c := doctorCheckByID(t, r, "login")
			b, _ := json.Marshal(r)
			if c.Status != tc.wantStatus {
				t.Fatalf("status=%q want %q report=%s", c.Status, tc.wantStatus, b)
			}
			if strings.Contains(string(b), doctorPrivate) {
				t.Fatalf("private value leaked: %s", b)
			}
			for _, sub := range tc.wantContains {
				if !strings.Contains(c.Message, sub) {
					t.Fatalf("message %q missing %q", c.Message, sub)
				}
			}
			for _, sub := range tc.wantNotContain {
				if strings.Contains(c.Message, sub) {
					t.Fatalf("message %q unexpectedly contains %q", c.Message, sub)
				}
			}
			if tc.wantFix {
				if !strings.Contains(c.Fix, "docs/headless-signin.md") {
					t.Fatalf("expected fix pointing to docs/headless-signin.md, got %q", c.Fix)
				}
			} else if c.Fix != "" {
				t.Fatalf("expected empty fix, got %q", c.Fix)
			}
		})
	}
}

func TestDoctorCodexLoginPresenceAndGuideLink(t *testing.T) {
	r := doctorReport{}
	doctorCodexLogin(&r, "login", nil)
	c := doctorCheckByID(t, r, "login")
	if c.Status != "ok" || !strings.Contains(c.Message, "credential source and expiry are not reported by codex login status") || !strings.Contains(c.Message, "Credential validity, model access, and quota were not tested.") || c.Fix != "" {
		t.Fatalf("unexpected ok report: %+v", c)
	}

	rFail := doctorReport{}
	doctorCodexLogin(&rFail, "login", errors.New(doctorPrivate))
	cFail := doctorCheckByID(t, rFail, "login")
	if cFail.Status != "unavailable" || strings.Contains(cFail.Message+cFail.Fix, doctorPrivate) || !strings.Contains(cFail.Fix, "docs/headless-signin.md") {
		t.Fatalf("unexpected unavailable report: %+v", cFail)
	}
}

func TestDoctorClaudeLoginBillingBasisCrossCheck(t *testing.T) {
	for _, method := range []string{"api_key", "console", "bedrock", "vertex", "foundry"} {
		t.Run("subscription_warns_on_"+method, func(t *testing.T) {
			r := doctorReport{}
			doctorClaudeLoginWithBasis(&r, "login", []byte(`{"loggedIn":true,"authMethod":"`+method+`"}`), nil, billing.Subscription)
			c := doctorCheckByID(t, r, "login")
			if c.Status != "warning" {
				t.Fatalf("status=%q want warning: %+v", c.Status, c)
			}
			for _, sub := range []string{"subscription", "credential source: " + method} {
				if !strings.Contains(c.Message, sub) {
					t.Fatalf("message %q missing %q", c.Message, sub)
				}
			}
			for _, sub := range []string{"docs/headless-signin.md", "docs/api-routes.md"} {
				if !strings.Contains(c.Fix, sub) {
					t.Fatalf("fix %q missing %q", c.Fix, sub)
				}
			}
		})
	}

	t.Run("subscription_warns_on_authMethod_none", func(t *testing.T) {
		r := doctorReport{}
		doctorClaudeLoginWithBasis(&r, "login", []byte(`{"loggedIn":true,"authMethod":"none"}`), nil, billing.Subscription)
		c := doctorCheckByID(t, r, "login")
		if c.Status != "warning" || !strings.Contains(c.Message, "credential source: none") || !strings.Contains(c.Message, "--bare") {
			t.Fatalf("unexpected report: %+v", c)
		}
		if !strings.Contains(c.Fix, "docs/headless-signin.md") || !strings.Contains(c.Fix, "docs/api-routes.md") {
			t.Fatalf("unexpected fix: %q", c.Fix)
		}
	})

	t.Run("subscription_logged_out_mentions_bare", func(t *testing.T) {
		r := doctorReport{}
		doctorClaudeLoginWithBasis(&r, "login", []byte(`{"loggedIn":false}`), nil, billing.Subscription)
		c := doctorCheckByID(t, r, "login")
		if c.Status != "warning" || !strings.Contains(c.Message, "--bare") || !strings.Contains(c.Message, "signed-in subscription") {
			t.Fatalf("unexpected report: %+v", c)
		}
	})

	t.Run("metered_allows_api_key", func(t *testing.T) {
		r := doctorReport{}
		doctorClaudeLoginWithBasis(&r, "login", []byte(`{"loggedIn":true,"authMethod":"api_key"}`), nil, billing.Metered)
		c := doctorCheckByID(t, r, "login")
		if c.Status != "ok" || !strings.Contains(c.Message, "credential source: api_key") || c.Fix != "" {
			t.Fatalf("unexpected report: %+v", c)
		}
	})
}
