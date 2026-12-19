package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDoctorMeteredProviderCapAdvisory(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}

	writeFile := func(t *testing.T, path, body string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	makeAccountDir := func(t *testing.T, root, name, settingsJSON string) string {
		t.Helper()
		dir := filepath.Join(root, "accounts", name)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if settingsJSON != "" {
			writeFile(t, filepath.Join(dir, "settings.json"), settingsJSON)
		}
		return dir
	}

	runDoctor := func(t *testing.T, cfgPath string) (int, doctorReport, string) {
		t.Helper()
		var out, errb bytes.Buffer
		code := doctor(env{context.Background(), &out, &errb}, []string{"-c", cfgPath, "--offline", "--json"}, nil)
		raw := out.String()
		if strings.Contains(raw+errb.String(), plantedAPIKey) {
			t.Fatalf("doctor output leaked planted API key")
		}
		var rep doctorReport
		if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
			t.Fatalf("doctor json error: %v\nout=%s\nerr=%s", err, raw, errb.String())
		}
		return code, rep, raw
	}

	findAll := func(rep doctorReport, id string) []doctorCheck {
		var found []doctorCheck
		for _, c := range rep.Checks {
			if c.ID == id {
				found = append(found, c)
			}
		}
		return found
	}

	meteredSettings := `{"apiKeyHelper":"/bin/echo ` + plantedAPIKey + `","env":{"ANTHROPIC_BASE_URL":"https://gateway.example.com/api"}}`
	localSettings := `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:11434"}}`

	t.Run("primary metered route emits warning and exits 0", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("LOOPTENDER_ROUTES_FILE", filepath.Join(root, "no-routes.yaml"))
		acct := makeAccountDir(t, root, "example-primary-api", meteredSettings)
		cfgPath := filepath.Join(root, "looptender.yaml")
		writeFile(t, cfgPath, `version: 1
loop:
  name: example-primary-metered
  state_dir: state
  adapter: claude
  prompt: keep going
  billing: metered
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+acct+`}
  metered:
    daily_ceiling_usd: 10
    allow:
      - {route: primary, daily_ceiling_usd: 5}
`)
		code, rep, raw := runDoctor(t, cfgPath)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d; checks=%+v", code, rep.Checks)
		}
		matches := findAll(rep, doctorMeteredProviderCapID)
		if len(matches) != 1 {
			t.Fatalf("expected 1 %s check, got %d: %+v", doctorMeteredProviderCapID, len(matches), matches)
		}
		chk := matches[0]
		if chk.Status != "warning" {
			t.Fatalf("expected status warning, got %q", chk.Status)
		}
		for _, want := range []string{"1 metered route is configured (primary)", "cannot stop a provider bill", "mid-turn"} {
			if !strings.Contains(chk.Message, want) {
				t.Errorf("message missing %q: %s", want, chk.Message)
			}
		}
		if !strings.Contains(chk.Fix, "hard spend cap") || !strings.Contains(chk.Fix, "docs/api-routes.md") {
			t.Errorf("unexpected fix text: %s", chk.Fix)
		}
		for _, secret := range []string{plantedAPIKey, acct, "CLAUDE_CONFIG_DIR", "ANTHROPIC_BASE_URL"} {
			if strings.Contains(chk.Message+chk.Fix, secret) {
				t.Errorf("check leaked sensitive value %q: %+v", secret, chk)
			}
		}
		if !strings.Contains(raw, `"id": "routes.metered_provider_cap"`) {
			t.Errorf("json output missing structured check: %s", raw)
		}
	})

	t.Run("fallback metered candidate emits warning and exits 0", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("LOOPTENDER_ROUTES_FILE", filepath.Join(root, "no-routes.yaml"))
		subAcct := makeAccountDir(t, root, "example-sub", "")
		apiAcct := makeAccountDir(t, root, "example-gateway", meteredSettings)
		fbPath := filepath.Join(root, "fallbacks.yaml")
		writeFile(t, fbPath, `version: 1
candidates:
  - id: example-gateway
    adapter: claude
    group: example-gateway
    billing: metered
    claude:
      cli: `+exe+`
      workdir: `+root+`
      env: {CLAUDE_CONFIG_DIR: `+apiAcct+`}
`)
		cfgPath := filepath.Join(root, "looptender.yaml")
		writeFile(t, cfgPath, `version: 1
loop:
  name: example-fallback-metered
  state_dir: state
  adapter: claude
  group: example-sub
  prompt: keep going
  fallbacks: `+fbPath+`
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+subAcct+`}
  metered:
    daily_ceiling_usd: 10
    allow:
      - {route: example-gateway, daily_ceiling_usd: 5}
`)
		code, rep, _ := runDoctor(t, cfgPath)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d; checks=%+v", code, rep.Checks)
		}
		matches := findAll(rep, doctorMeteredProviderCapID)
		if len(matches) != 1 {
			t.Fatalf("expected 1 %s check, got %d: %+v", doctorMeteredProviderCapID, len(matches), matches)
		}
		if matches[0].Status != "warning" || !strings.Contains(matches[0].Message, "1 metered route is configured (example-gateway)") {
			t.Fatalf("unexpected check: %+v", matches[0])
		}
	})

	t.Run("primary and fallback metered emit one combined warning", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("LOOPTENDER_ROUTES_FILE", filepath.Join(root, "no-routes.yaml"))
		primaryAcct := makeAccountDir(t, root, "example-primary-api", meteredSettings)
		fbAcct := makeAccountDir(t, root, "example-gateway", meteredSettings)
		fbPath := filepath.Join(root, "fallbacks.yaml")
		writeFile(t, fbPath, `version: 1
candidates:
  - id: example-gateway
    adapter: claude
    group: example-gateway
    billing: metered
    claude:
      cli: `+exe+`
      workdir: `+root+`
      env: {CLAUDE_CONFIG_DIR: `+fbAcct+`}
`)
		cfgPath := filepath.Join(root, "looptender.yaml")
		writeFile(t, cfgPath, `version: 1
loop:
  name: example-both-metered
  state_dir: state
  adapter: claude
  group: example-primary
  prompt: keep going
  billing: metered
  fallbacks: `+fbPath+`
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+primaryAcct+`}
  metered:
    daily_ceiling_usd: 20
    allow:
      - {route: primary, daily_ceiling_usd: 10}
      - {route: example-gateway, daily_ceiling_usd: 10}
`)
		code, rep, _ := runDoctor(t, cfgPath)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d; checks=%+v", code, rep.Checks)
		}
		matches := findAll(rep, doctorMeteredProviderCapID)
		if len(matches) != 1 {
			t.Fatalf("expected 1 combined %s check, got %d: %+v", doctorMeteredProviderCapID, len(matches), matches)
		}
		if matches[0].Status != "warning" || !strings.Contains(matches[0].Message, "2 metered routes are configured (primary, example-gateway)") {
			t.Fatalf("unexpected check: %+v", matches[0])
		}
	})

	t.Run("standard route metered entry emits warning and exits 0", func(t *testing.T) {
		root := t.TempDir()
		subAcct := makeAccountDir(t, root, "example-sub", "")
		apiAcct := makeAccountDir(t, root, "example-std-api", meteredSettings)
		routesPath := filepath.Join(root, "routes.yaml")
		writeFile(t, routesPath, `version: 1
routes:
  - id: example-std-api
    provider: claude-code
    model: example-large
    group: example-std-api
    enter: headless
    billing: metered
    account_dir: `+apiAcct+`
`)
		t.Setenv("LOOPTENDER_ROUTES_FILE", routesPath)
		cfgPath := filepath.Join(root, "looptender.yaml")
		writeFile(t, cfgPath, `version: 1
loop:
  name: example-standard-metered
  state_dir: state
  adapter: claude
  group: example-sub
  prompt: keep going
  routes: standard
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+subAcct+`}
  metered:
    daily_ceiling_usd: 10
    allow:
      - {route: example-std-api, daily_ceiling_usd: 5}
`)
		code, rep, _ := runDoctor(t, cfgPath)
		if code != exitOK {
			t.Fatalf("expected exit 0, got %d; checks=%+v", code, rep.Checks)
		}
		matches := findAll(rep, doctorMeteredProviderCapID)
		if len(matches) != 1 {
			t.Fatalf("expected 1 %s check, got %d: %+v", doctorMeteredProviderCapID, len(matches), matches)
		}
		if matches[0].Status != "warning" || !strings.Contains(matches[0].Message, "1 metered route is configured (example-std-api)") {
			t.Fatalf("unexpected check: %+v", matches[0])
		}
	})

	t.Run("subscription-only and local-only routes emit no warning", func(t *testing.T) {
		root := t.TempDir()
		subAcct := makeAccountDir(t, root, "example-sub", "")
		localAcct := makeAccountDir(t, root, "example-local", localSettings)
		routesPath := filepath.Join(root, "routes.yaml")
		writeFile(t, routesPath, `version: 1
routes:
  - id: example-local
    provider: claude-code
    model: example-local-model
    group: example-local
    enter: headless
    billing: local
    account_dir: `+localAcct+`
`)
		t.Setenv("LOOPTENDER_ROUTES_FILE", routesPath)

		subCfg := filepath.Join(root, "sub.yaml")
		writeFile(t, subCfg, `version: 1
loop:
  name: example-sub-only
  state_dir: state-sub
  adapter: claude
  group: example-sub
  prompt: keep going
  routes: standard
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+subAcct+`}
`)
		code, rep, _ := runDoctor(t, subCfg)
		if code != exitOK {
			t.Fatalf("expected exit 0 for subscription+local config, got %d; checks=%+v", code, rep.Checks)
		}
		if matches := findAll(rep, doctorMeteredProviderCapID); len(matches) != 0 {
			t.Fatalf("expected no %s check for subscription+local routes, got %+v", doctorMeteredProviderCapID, matches)
		}

		localCfg := filepath.Join(root, "local.yaml")
		writeFile(t, localCfg, `version: 1
loop:
  name: example-local-only
  state_dir: state-local
  adapter: claude
  group: example-local
  prompt: keep going
  billing: local
  claude:
    cli: `+exe+`
    workdir: `+root+`
    env: {CLAUDE_CONFIG_DIR: `+localAcct+`}
`)
		code, rep, _ = runDoctor(t, localCfg)
		if code != exitOK {
			t.Fatalf("expected exit 0 for local-only config, got %d; checks=%+v", code, rep.Checks)
		}
		if matches := findAll(rep, doctorMeteredProviderCapID); len(matches) != 0 {
			t.Fatalf("expected no %s check for local-only route, got %+v", doctorMeteredProviderCapID, matches)
		}
	})
}
