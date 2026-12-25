package config

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/billing"
	"github.com/looptender/looptender/internal/testpath"
)

const plantedKey = "example-anthropic-key-value-0000"

func loopYAML(adapter, block, extra string) string {
	return `
version: 1
loop:
  name: example-app-release-prep
  state_dir: state
  adapter: ` + adapter + `
` + extra + block + `
  prompt: Continue the loop.
`
}

func TestAgentBilling(t *testing.T) {
	claude := func(env string) string {
		return "  claude:\n    workdir: /private/example/app\n" + env
	}
	accountDir := "    env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}\n"
	for _, tc := range []struct {
		name    string
		src     string
		refused string
		want    billing.Basis
	}{
		{"default is subscription", loopYAML("claude", claude(""), ""), "", billing.Subscription},
		{"explicit subscription", loopYAML("claude", claude(""), "  billing: subscription\n"), "", billing.Subscription},
		{"metered first route waits for the allowance", loopYAML("claude", claude(accountDir), "  billing: metered\n"), "metered_not_allowed", ""},
		{"local with its own account directory", loopYAML("claude", claude(accountDir), "  billing: local\n"), "", billing.Local},
		{"metered on the default login", loopYAML("claude", claude(""), "  billing: metered\n"), "needs the route's own account directory", ""},
		{"unknown basis", loopYAML("claude", claude(""), "  billing: api\n"), "billing must be subscription, metered or local", ""},
		{"metered on codex", loopYAML("codex", "  codex:\n    workdir: /private/example/app\n", "  billing: metered\n"), "applies only to a headless Claude Code route", ""},
		{"local on a conversation", loopYAML("bb", "  bb:\n    thread: thr_example123\n", "  billing: local\n"), "applies only to a headless Claude Code route", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, err := Parse([]byte(tc.src))
			if tc.refused != "" {
				if err == nil || !strings.Contains(err.Error(), tc.refused) {
					t.Fatalf("err %v, want %q", err, tc.refused)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got := cfg.Loop.BillingBasis(); got != tc.want {
				t.Fatalf("basis %s, want %s", got, tc.want)
			}
		})
	}
}

func TestKeyShapedEnvRefused(t *testing.T) {
	for _, tc := range []struct {
		name  string
		src   string
		names []string
	}{
		{"claude api key", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_API_KEY: "+plantedKey+"}\n", ""), []string{"ANTHROPIC_API_KEY"}},
		{"claude auth token", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_AUTH_TOKEN: "+plantedKey+"}\n", ""), []string{"ANTHROPIC_AUTH_TOKEN"}},
		{"codex keys", loopYAML("codex", "  codex:\n    workdir: /private/example/app\n    env: {CODEX_API_KEY: "+plantedKey+", OPENAI_API_KEY: "+plantedKey+"}\n", ""), []string{"CODEX_API_KEY", "OPENAI_API_KEY"}},
		{"any name ending in _API_KEY", loopYAML("process", "  process:\n    status_command: [/private/example/status]\n    resume_command: [/private/example/resume]\n    env: {EXAMPLE_GATEWAY_API_KEY: "+plantedKey+"}\n", ""), []string{"EXAMPLE_GATEWAY_API_KEY"}},
		{"grok key", loopYAML("cursor", "  cursor:\n    workdir: /private/example/app\n    env: {XAI_API_KEY: "+plantedKey+"}\n", ""), []string{"XAI_API_KEY"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.src))
			if err == nil {
				t.Fatal("a key-shaped variable in env was accepted")
			}
			for _, n := range tc.names {
				if !strings.Contains(err.Error(), n+" holds a key") {
					t.Fatalf("error does not name %s: %v", n, err)
				}
			}
			if strings.Contains(err.Error(), plantedKey) {
				t.Fatal("the error printed the value")
			}
		})
	}
	ok := loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {ANTHROPIC_BASE_URL: \"https://gateway.example.com\", CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}\n", "")
	if _, err := Parse([]byte(ok)); err != nil {
		t.Fatalf("a base URL and an account directory are not keys: %v", err)
	}
}

func TestKeyShapedEnvRefusedInFallbacks(t *testing.T) {
	src := `version: 1
candidates:
  - id: example-gateway
    provider: claude-code
    adapter: claude
    claude:
      workdir: /private/example/app
      env: {OPENROUTER_API_KEY: ` + plantedKey + `}
`
	_, err := ParseFallbacks([]byte(src))
	if err == nil || !strings.Contains(err.Error(), "OPENROUTER_API_KEY holds a key") || strings.Contains(err.Error(), plantedKey) {
		t.Fatalf("err %v", err)
	}
}

func TestRouteBilling(t *testing.T) {
	route := func(extra string) string {
		return `version: 1
routes:
  - id: example-gateway
    provider: claude-code
    model: example-model
    group: example-gateway
    enter: headless
` + extra
	}
	for _, tc := range []struct {
		name    string
		src     string
		refused string
	}{
		{"subscription by default", route(""), ""},
		{"metered with an account directory", route(testpath.InText("    billing: metered\n    account_dir: /private/example/accounts/example-gateway\n", "/private")), ""},
		{"local with an account directory", route(testpath.InText("    billing: local\n    account_dir: /private/example/accounts/example-local\n", "/private")), ""},
		{"metered without an account directory", route("    billing: metered\n"), "needs account_dir"},
		{"unknown basis", route("    billing: prepaid\n"), "billing must be subscription, metered or local"},
		{"metered codex", strings.Replace(route("    billing: metered\n    account_dir: /private/example/codex-home\n"), "provider: claude-code", "provider: codex", 1), "headless claude-code route"},
		{"metered conversation", strings.Replace(route("    billing: metered\n"), "enter: headless", "enter: same_conversation", 1), "headless claude-code route"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseRoutes([]byte(tc.src))
			if tc.refused == "" && err != nil {
				t.Fatal(err)
			}
			if tc.refused != "" && (err == nil || !strings.Contains(err.Error(), tc.refused)) {
				t.Fatalf("err %v, want %q", err, tc.refused)
			}
		})
	}
}

func TestResolvedRouteCarriesBilling(t *testing.T) {
	r, err := ParseRoutes([]byte(testpath.InText(`version: 1
routes:
  - id: never-seen-gateway
    provider: claude-code
    model: example-model
    group: never-seen-gateway
    enter: headless
    billing: metered
    account_dir: /private/example/accounts/never-seen-gateway
  - id: example-local
    provider: claude-code
    model: example-open-model
    group: example-local
    enter: headless
    billing: local
    account_dir: /private/example/accounts/example-local
`, "/private")))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    model: example-model\n", "  group: example-subscription\n")))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(cfg.Loop)
	if len(skipped) != 1 || skipped[0].ID != "never-seen-gateway" || skipped[0].Reason != MeteredNotAllowed {
		t.Fatalf("skipped %+v", skipped)
	}
	if fb == nil || len(fb.Candidates) != 1 {
		t.Fatal("the local route was not resolved")
	}
	c := fb.Candidates[0]
	if c.BillingBasis() != billing.Local || c.Claude.Env["CLAUDE_CONFIG_DIR"] != testpath.Abs("/private/example/accounts/example-local") {
		t.Fatalf("candidate %+v", c.Agent)
	}
	back, ok := RouteOf(cfg.Loop, c)
	if !ok || back.Billing != "local" {
		t.Fatalf("route %+v", back)
	}
}

func TestMeteredFallbackCandidateWaitsForAnAllowance(t *testing.T) {
	src := func(basis string) string {
		return `version: 1
candidates:
  - id: example-gateway
    provider: claude-code
    adapter: claude
    billing: ` + basis + `
    claude:
      workdir: /private/example/app
      env: {CLAUDE_CONFIG_DIR: /private/example/accounts/example-gateway}
`
	}
	fb, err := ParseFallbacks([]byte(src("metered")))
	if err != nil {
		t.Fatal(err)
	}
	cfg := &Config{FallbackSet: fb, RouteList: RouteStatus{Source: "own"}}
	cfg.leaveOutBillingMismatches()
	if len(cfg.FallbackSet.Candidates) != 0 || len(cfg.RouteList.Skipped) != 1 || cfg.RouteList.Skipped[0].Reason != MeteredNotAllowed {
		t.Fatalf("%+v", cfg.RouteList)
	}
	cfg = &Config{FallbackSet: fb, RouteList: RouteStatus{Source: "own"}}
	cfg.Loop.Metered = &Metered{DailyCeilingUSD: 10, Allow: []MeteredAllow{{Route: "example-gateway", DailyCeilingUSD: 5}}}
	cfg.leaveOutBillingMismatches()
	if len(cfg.FallbackSet.Candidates) != 1 || len(cfg.RouteList.Skipped) != 0 {
		t.Fatalf("allowed: %+v", cfg.RouteList)
	}
	if _, err := ParseFallbacks([]byte(src("local"))); err != nil {
		t.Fatal(err)
	}
}

func TestKeyShapedNamesInEveryEnv(t *testing.T) {
	for _, tc := range []struct {
		name string
		src  string
		path string
	}{
		{"loop probe env", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n", "  probe:\n    env: {ANTHROPIC_API_KEY: "+plantedKey+"}\n"), "loop.probe.env"},
		{"custom agent env", loopYAML("custom", "  custom:\n    name: example-agent\n    workdir: /private/example/app\n    env: {EXAMPLE_API_KEY: "+plantedKey+"}\n", ""), "loop.custom.env"},
		{"name with a trailing space", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {\"ANTHROPIC_API_KEY \": "+plantedKey+"}\n", ""), "loop.claude.env"},
		{"subscription token", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {CLAUDE_CODE_OAUTH_TOKEN: "+plantedKey+"}\n", ""), "loop.claude.env"},
		{"cloud secret", loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    env: {AWS_SECRET_ACCESS_KEY: "+plantedKey+", AWS_SESSION_TOKEN: "+plantedKey+"}\n", ""), "loop.claude.env"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse([]byte(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.path+":") || !strings.Contains(err.Error(), "holds a key") || strings.Contains(err.Error(), plantedKey) {
				t.Fatalf("err %v", err)
			}
		})
	}
	fallbackProbe := `version: 1
candidates:
  - id: example-gateway
    provider: claude-code
    adapter: claude
    claude:
      workdir: /private/example/app
    probe:
      env: {ANTHROPIC_API_KEY: ` + plantedKey + `}
`
	_, err := ParseFallbacks([]byte(fallbackProbe))
	if err == nil || !strings.Contains(err.Error(), "candidates[0].probe.env: ANTHROPIC_API_KEY holds a key") || strings.Contains(err.Error(), plantedKey) {
		t.Fatalf("probe env: %v", err)
	}
}

func TestEnvMapsFindsEveryEnvField(t *testing.T) {
	for _, root := range []any{Config{}, Fallbacks{}, Routes{}} {
		want := countEnvFields(reflect.TypeOf(root), map[reflect.Type]bool{})
		v := reflect.New(reflect.TypeOf(root)).Elem()
		populate(v, map[reflect.Type]bool{})
		got := len(EnvMaps(v.Interface(), ""))
		if got != want || (want == 0 && reflect.TypeOf(root) != reflect.TypeOf(Routes{})) {
			t.Fatalf("%T: EnvMaps found %d env maps, the types hold %d", root, got, want)
		}
	}
}

func countEnvFields(t reflect.Type, seen map[reflect.Type]bool) int {
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || seen[t] {
		return 0
	}
	seen[t] = true
	defer delete(seen, t)
	n := 0
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() || strings.Split(f.Tag.Get("yaml"), ",")[0] == "-" {
			continue
		}
		if f.Type == reflect.TypeOf(map[string]string(nil)) {
			if strings.Split(f.Tag.Get("yaml"), ",")[0] == "env" {
				n++
			}
			continue
		}
		n += countEnvFields(f.Type, seen)
	}
	return n
}

func populate(v reflect.Value, seen map[reflect.Type]bool) {
	switch v.Kind() {
	case reflect.Pointer:
		if seen[v.Type().Elem()] {
			return
		}
		v.Set(reflect.New(v.Type().Elem()))
		populate(v.Elem(), seen)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		populate(v.Index(0), seen)
	case reflect.Struct:
		seen[v.Type()] = true
		defer delete(seen, v.Type())
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				populate(v.Field(i), seen)
			}
		}
	case reflect.Map:
		if v.Type() == reflect.TypeOf(map[string]string(nil)) {
			v.Set(reflect.ValueOf(map[string]string{"EXAMPLE": "x"}))
		}
	}
}

func accountDirWith(t *testing.T, settings string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "accounts", "example")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if settings != "" {
		if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(settings), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestResolveLeavesOutARouteWhoseAccountDirectoryDisagrees(t *testing.T) {
	keyed := accountDirWith(t, `{"apiKeyHelper":"/private/example/print-key","env":{"ANTHROPIC_BASE_URL":"https://never-seen-gateway.example.net"}}`)
	local := accountDirWith(t, `{"env":{"ANTHROPIC_BASE_URL":"http://localhost:11434","ANTHROPIC_AUTH_TOKEN":"example-local"}}`)
	plain := accountDirWith(t, "")
	unreadable := accountDirWith(t, `{`)
	missing := filepath.Join(t.TempDir(), "absent")
	route := func(id, basis, dir string) string {
		return "  - {id: " + id + ", provider: claude-code, model: example-model, group: " + id + ", enter: headless, billing: " + basis + ", account_dir: " + dir + "}\n"
	}
	r, err := ParseRoutes([]byte("version: 1\nroutes:\n" +
		route("keyed-undeclared", "subscription", keyed) +
		route("local-undeclared", "subscription", local) +
		route("local-declared", "local", local) +
		route("plain", "subscription", plain) +
		route("unreadable", "subscription", unreadable) +
		route("missing", "local", missing)))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse([]byte(loopYAML("claude", "  claude:\n    workdir: /private/example/app\n    model: other-model\n", "  group: example-subscription\n")))
	if err != nil {
		t.Fatal(err)
	}
	fb, skipped := r.Resolve(cfg.Loop)
	left := map[string]string{}
	for _, s := range skipped {
		left[s.ID] = s.Reason
	}
	for _, id := range []string{"keyed-undeclared", "local-undeclared"} {
		if !strings.HasPrefix(left[id], BillingMismatch+": declared billing subscription") {
			t.Errorf("%s: %q", id, left[id])
		}
	}
	var kept []string
	for _, c := range fb.Candidates {
		kept = append(kept, c.ID)
	}
	if strings.Join(kept, ",") != "local-declared,plain,unreadable,missing" {
		t.Fatalf("kept %v, left %v", kept, left)
	}
}

func TestLoadLeavesOutAFallbackWhoseAccountDirectoryDisagrees(t *testing.T) {
	keyed := accountDirWith(t, `{"env":{"ANTHROPIC_AUTH_TOKEN":"`+plantedKey+`","ANTHROPIC_BASE_URL":"https://gateway.example.com"}}`)
	plain := accountDirWith(t, "")
	dir := t.TempDir()
	fallbacks := `version: 1
candidates:
  - id: keyed
    provider: claude-code
    adapter: claude
    claude: {workdir: /private/example/app, env: {CLAUDE_CONFIG_DIR: ` + keyed + `}}
  - id: plain
    provider: claude-code
    group: plain
    adapter: claude
    claude: {workdir: /private/example/app, env: {CLAUDE_CONFIG_DIR: ` + plain + `}}
`
	if err := os.WriteFile(filepath.Join(dir, "fallbacks.yaml"), []byte(fallbacks), 0o600); err != nil {
		t.Fatal(err)
	}
	src := loopYAML("claude", "  claude:\n    workdir: /private/example/app\n", "  fallbacks: fallbacks.yaml\n  group: example-subscription\n")
	if err := os.WriteFile(filepath.Join(dir, "looptender.yaml"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(filepath.Join(dir, "looptender.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.FallbackSet.Candidates) != 1 || cfg.FallbackSet.Candidates[0].ID != "plain" {
		t.Fatalf("candidates %+v", cfg.FallbackSet.Candidates)
	}
	if len(cfg.RouteList.Skipped) != 1 || cfg.RouteList.Skipped[0].ID != "keyed" || !strings.Contains(cfg.RouteList.Skipped[0].Reason, "account directory is metered") || strings.Contains(cfg.RouteList.Skipped[0].Reason, plantedKey) {
		t.Fatalf("skipped %+v", cfg.RouteList.Skipped)
	}
	captured, err := LoadCaptured(filepath.Join(dir, "looptender.yaml"), CaptureOptions{})
	if err != nil || !captured.Complete {
		t.Fatal(err)
	}
	if c := captured.Config; len(c.FallbackSet.Candidates) != 1 || c.FallbackSet.Candidates[0].ID != "plain" || len(c.RouteList.Skipped) != 1 || c.RouteList.Skipped[0].ID != "keyed" {
		t.Fatalf("captured load kept a mismatched fallback: %+v %+v", c.FallbackSet.Candidates, c.RouteList.Skipped)
	}
}

func TestDerivedRouteBilling(t *testing.T) {
	local := accountDirWith(t, `{"env":{"ANTHROPIC_BASE_URL":"http://127.0.0.1:1234"}}`)
	keyed := accountDirWith(t, `{"apiKeyHelper":"/private/example/print-key"}`)
	for dir, want := range map[string]string{local: "local", keyed: "metered", accountDirWith(t, ""): "", filepath.Join(t.TempDir(), "absent"): ""} {
		if got := DerivedRouteBilling(Route{Provider: "claude-code", Enter: EnterHeadless, AccountDir: dir}); got != want {
			t.Errorf("%s: %q, want %q", dir, got, want)
		}
	}
}

func TestSpendIsNeverAFailoverClass(t *testing.T) {
	_, err := Parse([]byte(valid + "  errors:\n    failover_on: [rate_limit, spend]\n"))
	if err == nil || !strings.Contains(err.Error(), "out of money holds the loop for a person and never causes a handoff") {
		t.Fatalf("failover_on spend: %v", err)
	}
}
