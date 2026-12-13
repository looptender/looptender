package main

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const plantedAPIKey = "example-anthropic-key-value-0000"

func billingFixture(t *testing.T, billing, settings string, env map[string]any) *doctorFixture {
	t.Helper()
	f := newDoctorFixture(t)
	account := filepath.Join(f.root, "accounts", "example-gateway")
	if err := os.MkdirAll(account, 0o700); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if err := os.WriteFile(filepath.Join(account, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	claudeEnv := map[string]any{"CLAUDE_CONFIG_DIR": account}
	for k, v := range env {
		claudeEnv[k] = v
	}
	delete(f.loop, "bb")
	f.loop["adapter"], f.loop["provider"] = "claude", "claude-code"
	f.loop["claude"] = map[string]any{"cli": f.executable, "workdir": f.root, "env": claudeEnv}
	if billing != "" {
		f.loop["billing"] = billing
	}
	f.save(t)
	return f
}

func runValidate(t *testing.T, f *doctorFixture) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := run(context.Background(), []string{"validate", "-c", f.config}, &out, &errb)
	return code, out.String(), errb.String()
}

func TestValidateComparesBillingWithTheAccountDirectory(t *testing.T) {
	helper := `{"apiKeyHelper":"/private/example/print-key example-gateway","env":{"ANTHROPIC_BASE_URL":"https://gateway.example.com/api","ANTHROPIC_API_KEY":""}}`
	for _, tc := range []struct {
		name     string
		billing  string
		settings string
		env      map[string]any
		ok       bool
		text     string
	}{
		{"subscription login, no settings", "", "", nil, true, ""},
		{"subscription login, plain settings", "subscription", `{"model":"example-model"}`, nil, true, ""},
		{"documented gateway", "metered", helper, nil, true, "billing (primary): metered via gateway.example.com"},
		{"never-seen gateway added by configuration alone", "metered", `{"apiKeyHelper":"/private/example/print-key never-seen","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic"}}`, nil, true, "metered via never-seen-gateway.example.net"},
		{"provider's own API through a helper", "metered", `{"apiKeyHelper":"/private/example/print-key example-anthropic-key"}`, nil, true, "billing (primary): metered, matching"},
		{"local model server", "local", `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:11434","ANTHROPIC_AUTH_TOKEN":"example-local"}}`, nil, true, "local via localhost"},
		{"route env names the gateway", "metered", `{"apiKeyHelper":"/private/example/print-key example-gateway"}`, map[string]any{"ANTHROPIC_BASE_URL": "https://gateway.example.com"}, true, "metered via gateway.example.com"},
		{"key in settings but declared subscription", "", `{"env":{"ANTHROPIC_AUTH_TOKEN":"` + plantedAPIKey + `","ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`, nil, false, "declared billing subscription, but the account directory is metered"},
		{"declared metered on a plain login", "metered", `{}`, nil, false, "declared billing metered, but the account directory is subscription"},
		{"declared local but the endpoint is remote", "local", helper, nil, false, "declared billing local, but the account directory is metered"},
		{"unreadable settings declared metered", "metered", `{`, nil, false, "could not be read"},
		{"unreadable settings on a subscription route", "", `{`, nil, true, "warning: route primary: billing"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := billingFixture(t, tc.billing, tc.settings, tc.env)
			code, out, errOut := runValidate(t, f)
			if (code == 0) != tc.ok {
				t.Fatalf("code %d\n%s\n%s", code, out, errOut)
			}
			if !strings.Contains(out+errOut, tc.text) {
				t.Fatalf("output lacks %q:\n%s\n%s", tc.text, out, errOut)
			}
			if strings.Contains(out+errOut, plantedAPIKey) {
				t.Fatal("validate printed the key")
			}
		})
	}
}

func TestPlantedKeyNeverLeavesTheAccountDirectory(t *testing.T) {
	t.Setenv("ANTHROPIC_API_KEY", plantedAPIKey)
	t.Setenv("ANTHROPIC_AUTH_TOKEN", plantedAPIKey)
	settings := `{"apiKeyHelper":"/bin/echo ` + plantedAPIKey + `","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic","ANTHROPIC_AUTH_TOKEN":"` + plantedAPIKey + `"}}`
	f := billingFixture(t, "metered", settings, nil)
	var outputs strings.Builder
	code, out, errOut := runValidate(t, f)
	if code != 0 {
		t.Fatalf("validate %d\n%s\n%s", code, out, errOut)
	}
	outputs.WriteString(out + errOut)
	_, r, doctorOut := f.run(t, successfulDoctorRun, "--offline")
	outputs.WriteString(doctorOut)
	if len(r.Checks) == 0 {
		t.Fatal("doctor reported nothing")
	}
	for _, args := range [][]string{{"status", "-c", f.config, "--json"}, {"status", "-c", f.config}, {"routes", "-c", f.config, "--json"}} {
		var o, e bytes.Buffer
		run(context.Background(), args, &o, &e)
		outputs.WriteString(o.String() + e.String())
	}
	if strings.Contains(outputs.String(), plantedAPIKey) {
		t.Fatal("an output contains the planted key")
	}
	if !strings.Contains(outputs.String(), "metered via never-seen-gateway.example.net") {
		t.Fatalf("validate did not report the route's basis:\n%s", outputs.String())
	}
	account := filepath.Join(f.root, "accounts")
	filepath.WalkDir(f.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || strings.HasPrefix(p, account) {
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(plantedAPIKey)) {
			t.Errorf("%s contains the planted key", p)
		}
		return nil
	})
}
