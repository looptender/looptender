package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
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
		{"first-party marker the router did not record", "", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:47100","_CLAUDE_CODE_ASSUME_FIRST_PARTY_BASE_URL":"1"}}`, nil, false, "declared billing subscription, but the account directory is local"},
		{"documented gateway declared metered waits for an allowance", "metered", helper, nil, false, "metered_not_allowed"},
		{"never-seen gateway found by configuration alone", "", `{"apiKeyHelper":"/private/example/print-key never-seen","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic"}}`, nil, false, "billing via never-seen-gateway.example.net: declared billing subscription, but the account directory is metered"},
		{"provider's own API through a helper", "", `{"apiKeyHelper":"/private/example/print-key example-anthropic-key"}`, nil, false, "the account directory is metered: it sets apiKeyHelper with no base URL"},
		{"local model server", "local", `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:11434","ANTHROPIC_AUTH_TOKEN":"example-local"}}`, nil, true, "local via localhost, matching"},
		{"route env names the gateway", "", `{"apiKeyHelper":"/private/example/print-key example-gateway"}`, map[string]any{"ANTHROPIC_BASE_URL": "https://gateway.example.com"}, false, "billing via gateway.example.com"},
		{"route env and settings disagree on the base URL", "local", `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:11434"}}`, map[string]any{"ANTHROPIC_BASE_URL": "http://127.0.0.1:8000"}, false, "set it in one place"},
		{"key in settings but declared subscription", "", `{"env":{"ANTHROPIC_AUTH_TOKEN":"` + plantedAPIKey + `","ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`, nil, false, "declared billing subscription, but the account directory is metered"},
		{"declared metered on a plain login waits for an allowance", "metered", `{}`, nil, false, "metered_not_allowed"},
		{"declared local but the endpoint is remote", "local", helper, nil, false, "declared billing local, but the account directory is metered"},
		{"declared local on a plain login", "local", `{}`, nil, false, "declared billing local, but the account directory is subscription"},
		{"unreadable settings declared local", "local", `{`, nil, false, "could not be read"},
		{"unreadable settings on a subscription route", "", `{`, nil, true, "warning: route primary: billing"},
		{"credential-like name in env is named, not refused", "", "", map[string]any{"EXAMPLE_SERVICE_TOKEN": "example"}, true, "warning: loop.claude.env.EXAMPLE_SERVICE_TOKEN looks like a credential"},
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
	for _, tc := range []struct {
		name, billing, settings, want string
		ok                            bool
	}{
		{"gateway left undeclared", "", `{"apiKeyHelper":"/bin/echo ` + plantedAPIKey + `","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic","ANTHROPIC_AUTH_TOKEN":"` + plantedAPIKey + `"}}`, "billing via never-seen-gateway.example.net", false},
		{"local server with a token", "local", `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:11434","ANTHROPIC_AUTH_TOKEN":"` + plantedAPIKey + `"}}`, "local via 127.0.0.1, matching", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plantedKeyStaysPut(t, tc.billing, tc.settings, tc.want, tc.ok)
		})
	}
}

func plantedKeyStaysPut(t *testing.T, billing, settings, want string, ok bool) {
	f := billingFixture(t, billing, settings, nil)
	var outputs strings.Builder
	code, out, errOut := runValidate(t, f)
	if (code == 0) != ok {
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
	if !strings.Contains(outputs.String(), want) {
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

func TestAFirstRouteThatDisagreesIsShownInStatusAndStudio(t *testing.T) {
	f := billingFixture(t, "", `{"apiKeyHelper":"/bin/echo `+plantedAPIKey+`","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net/anthropic"}}`, nil)
	var o, e bytes.Buffer
	run(context.Background(), []string{"status", "-c", f.config}, &o, &e)
	text := o.String() + e.String()
	if !strings.Contains(text, "first route billing: billing_mismatch: declared billing subscription, but the account directory is metered") || !strings.Contains(text, "it is not probed and work does not switch back to it") {
		t.Fatalf("status:\n%s", text)
	}
	o.Reset()
	e.Reset()
	run(context.Background(), []string{"status", "-c", f.config, "--json"}, &o, &e)
	var st statusOut
	if err := json.Unmarshal(o.Bytes(), &st); err != nil || st.FirstRouteBilling == nil || st.FirstRouteBilling.Probed || !strings.HasPrefix(st.FirstRouteBilling.Reason, "billing_mismatch: ") {
		t.Fatalf("status --json: %v %+v\n%s", err, st.FirstRouteBilling, o.String())
	}
	l, _ := projectDockLoop(dockInput{Status: &st}, dockNow, time.Hour, true)
	b, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	plain, _ := projectDockLoop(dockInput{Status: &st}, dockNow, time.Hour, false)
	p, err := json.Marshal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(p), `"firstRouteBilling":{"reason":"billing_mismatch","probed":false}`) || strings.Contains(string(p), "never-seen-gateway") {
		t.Fatalf("Studio loop view without identifiers: %s", p)
	}
	if !strings.Contains(string(b), `"firstRouteBilling":{"reason":"billing_mismatch: declared billing subscription`) {
		t.Fatalf("Studio loop view: %s", b)
	}
	if strings.Contains(text+o.String()+string(b), plantedAPIKey) {
		t.Fatal("an output contains the planted key")
	}
}
