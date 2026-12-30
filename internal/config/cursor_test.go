package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/testpath"
)

const cursorConfig = `version: 1
loop:
  name: cursor-example
  state_dir: ./state
  adapter: cursor
  cursor:
    workdir: ./project
    model: example-model
  prompt: Continue the fictional task.
`

func TestCursorPrimaryConfiguration(t *testing.T) {
	root := t.TempDir()
	p := filepath.Join(root, "keepgoing.yaml")
	if err := os.WriteFile(p, []byte(cursorConfig), 0600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	a := cfg.Loop.Agent
	if a.Cursor == nil || a.Cursor.CLI != "agent" || a.Provider != "cursor" || a.Group != "cursor" || a.Model() != "example-model" || a.Cursor.Workdir != filepath.Join(root, "project") {
		t.Fatalf("%+v", a)
	}
	if !strings.Contains(a.Describe(), "example-model") {
		t.Fatal("model absent from target description")
	}
	for _, raw := range []string{
		strings.Replace(cursorConfig, "    workdir: ./project\n", "", 1),
		cursorConfig + "  codex: {workdir: ./project}\n",
		cursorConfig + "  fallbacks: ./fallbacks.yaml\n",
		cursorConfig + "  switch_back: {enabled: true}\n",
		strings.Replace(cursorConfig, "    model: example-model", "    extra_args: [--force]", 1),
	} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatal("invalid Cursor configuration accepted")
		}
	}
}

func TestCursorFallbacksNeedTheACPTransport(t *testing.T) {
	raw := `version: 1
candidates:
  - id: cursor-example
    adapter: cursor
    cursor: {workdir: ./project}
    probe: {kind: command, command: [fictional-probe]}
`
	for _, src := range []string{raw, raw + "    disabled: true\n"} {
		if _, err := ParseFallbacks([]byte(src)); err == nil || !strings.Contains(err.Error(), "needs cursor.transport: acp") {
			t.Fatalf("unexpected result: %v", err)
		}
	}
	acp := `version: 1
candidates:
  - id: grok-example
    adapter: cursor
    provider: cursor
    cursor: {transport: acp, workdir: ./project, model: example-model, env: {GROK_HOME: /home/example/grok-b}}
`
	acp = testpath.InText(acp, "/home")
	fb, err := ParseFallbacks([]byte(acp))
	if err != nil {
		t.Fatal(err)
	}
	c := fb.Candidates[0]
	if c.Probe.Kind != "grok" || c.ProbeCLI() != "grok" || c.ProbeEnv()["GROK_HOME"] != testpath.Abs("/home/example/grok-b") || c.ProbeWorkdir() == "" {
		t.Fatalf("%+v", c)
	}
	if _, err := ParseFallbacks([]byte(strings.Replace(acp, "    provider: cursor\n", "    provider: cursor\n    probe: {kind: antigravity}\n", 1))); err == nil {
		t.Fatal("an Antigravity probe accepted for a Grok Build candidate")
	}
	if _, err := ParseFallbacks([]byte(strings.Replace(raw, "probe: {kind: command, command: [fictional-probe]}", "probe: {kind: grok}", 1))); err == nil {
		t.Fatal("a grok probe accepted for a print-mode candidate")
	}
}

func TestCursorLoopsTakeFallbacksOnlyThroughACP(t *testing.T) {
	acp := strings.Replace(cursorConfig, "  cursor:\n", "  cursor:\n    transport: acp\n", 1)
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{cursorConfig + "  switch_back: {enabled: true}\n", false},
		{acp + "  fallbacks: ./fallbacks.yaml\n", true},
	} {
		cfg, err := Parse([]byte(tc.raw))
		if (err == nil) != tc.ok {
			t.Fatalf("%q: %v", tc.raw, err)
		}
		if tc.ok && cfg.Loop.Probe.Kind != "grok" {
			t.Fatalf("probe kind %q", cfg.Loop.Probe.Kind)
		}
	}
}

func TestCursorSchemaAllowsCandidates(t *testing.T) {
	fb := load(t, "../../schema/fallbacks.schema.json")
	props := node(fb.props()["candidates"].(map[string]any)["items"].(map[string]any)).props()
	if _, ok := props["cursor"].(map[string]any); !ok {
		t.Fatal("fallback schema must describe Grok Build settings")
	}
	found := false
	for _, v := range props["adapter"].(map[string]any)["enum"].([]any) {
		found = found || v == "cursor"
	}
	if !found {
		t.Fatal("fallback schema does not offer cursor")
	}
}

func TestCursorFreshStartVersionsAreValidated(t *testing.T) {
	many := strings.Repeat("\"2030.01.02-abcdef0\", ", 17)
	for _, tc := range []struct {
		name, list string
		ok         bool
	}{
		{"absent", "", true},
		{"one", "    fresh_start_versions: [\"2030.01.02-abcdef0\"]\n", true},
		{"two", "    fresh_start_versions: [\"2030.01.02-abcdef0\", \"2031.12.31-0123456789abcdef\"]\n", true},
		{"grok", "    fresh_start_versions: [\"grok 1.2.3 (0123456789ab)\", \"2030.01.02-abcdef0\"]\n", true},
		{"grok_whole_line", "    fresh_start_versions: [\"grok 1.2.3 (0123456789ab) [stable]\"]\n", false},
		{"grok_without_build", "    fresh_start_versions: [\"grok 1.2.3\"]\n", false},
		{"grok_without_name", "    fresh_start_versions: [\"1.2.3\"]\n", false},
		{"prose", "    fresh_start_versions: [\"latest\"]\n", false},
		{"prefix_only", "    fresh_start_versions: [\"2030.01.02\"]\n", false},
		{"trailing_text", "    fresh_start_versions: [\"2030.01.02-abcdef0 beta\"]\n", false},
		{"empty_entry", "    fresh_start_versions: [\"\"]\n", false},
		{"too_many", "    fresh_start_versions: [" + strings.TrimSuffix(many, ", ") + "]\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "keepgoing.yaml")
			raw := strings.Replace(cursorConfig, "    model: example-model\n", "    model: example-model\n"+tc.list, 1)
			if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(p)
			if (err == nil) != tc.ok {
				t.Fatalf("load: %v", err)
			}
			if err != nil && !strings.Contains(err.Error(), "fresh_start_versions") {
				t.Fatalf("error does not name the field: %v", err)
			}
			if tc.name == "two" && len(cfg.Loop.Agent.Cursor.FreshStartVersions) != 2 {
				t.Fatalf("%+v", cfg.Loop.Agent.Cursor)
			}
		})
	}
}

func TestCursorTransportIsPrintOrACP(t *testing.T) {
	for _, tc := range []struct {
		name, extra string
		ok          bool
		cli         string
	}{
		{"default", "", true, "agent"},
		{"print", "    transport: print\n", true, "agent"},
		{"acp", "    transport: acp\n", true, "grok"},
		{"acp with its own cli", "    transport: acp\n    cli: /opt/example/grok\n", true, "/opt/example/grok"},
		{"unknown", "    transport: websocket\n", false, ""},
		{"acp with print-only versions", "    transport: acp\n    fresh_start_versions: [\"2030.01.02-abcdef0\"]\n", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := filepath.Join(t.TempDir(), "keepgoing.yaml")
			raw := strings.Replace(cursorConfig, "    model: example-model\n", "    model: example-model\n"+tc.extra, 1)
			if err := os.WriteFile(p, []byte(raw), 0600); err != nil {
				t.Fatal(err)
			}
			cfg, err := Load(p)
			if (err == nil) != tc.ok {
				t.Fatalf("load: %v", err)
			}
			if err != nil {
				if !strings.Contains(err.Error(), "cursor.") {
					t.Fatalf("error does not name the field: %v", err)
				}
				return
			}
			if got := filepath.Base(cfg.Loop.Agent.Cursor.CLI); got != filepath.Base(tc.cli) {
				t.Fatalf("cli %q", cfg.Loop.Agent.Cursor.CLI)
			}
		})
	}
}

func TestCursorAuthenticateIsAnACPOptIn(t *testing.T) {
	acp := strings.Replace(cursorConfig, "  cursor:\n", "  cursor:\n    transport: acp\n", 1)
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{acp, true},
		{strings.Replace(acp, "    transport: acp\n", "    transport: acp\n    authenticate: true\n", 1), true},
		{strings.Replace(cursorConfig, "  cursor:\n", "  cursor:\n    authenticate: true\n", 1), false},
	} {
		cfg, err := Parse([]byte(tc.raw))
		if (err == nil) != tc.ok {
			t.Fatalf("%q: %v", tc.raw, err)
		}
		if err == nil && cfg.Loop.Cursor.Authenticate != strings.Contains(tc.raw, "authenticate: true") {
			t.Fatalf("authenticate %v", cfg.Loop.Cursor.Authenticate)
		}
	}
}

func TestCursorGrokHomeIsAbsolute(t *testing.T) {
	acp := strings.Replace(cursorConfig, "  cursor:\n", "  cursor:\n    transport: acp\n", 1)
	for _, tc := range []struct {
		home string
		ok   bool
	}{
		{testpath.Abs("/home/example/grok-b"), true},
		{"~/example/grok-b", true},
		{"example/grok-b", false},
		{"./grok-b", false},
		{"", false},
	} {
		raw := strings.Replace(acp, "    model: example-model\n", "    model: example-model\n    env: {GROK_HOME: '"+tc.home+"'}\n", 1)
		if _, err := Parse([]byte(raw)); (err == nil) != tc.ok {
			t.Errorf("%q: %v", tc.home, err)
		}
	}
	root := t.TempDir()
	home, err := os.UserHomeDir()
	if err != nil {
		t.Skip("no home directory")
	}
	p := filepath.Join(root, "keepgoing.yaml")
	raw := strings.Replace(acp, "    model: example-model\n", "    model: example-model\n    env: {GROK_HOME: \"~/example/grok-b\"}\n", 1)
	if err := os.WriteFile(p, []byte(raw), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := cfg.Loop.Cursor.Env["GROK_HOME"]; got != filepath.Join(home, "example", "grok-b") {
		t.Fatalf("GROK_HOME %q", got)
	}
}

func TestCursorTurnVersionKeepsTheGrokBuild(t *testing.T) {
	for _, tc := range []struct {
		name   string
		answer []byte
		want   string
	}{
		{"grok_1_0_116_with_channel", []byte{0x67, 0x72, 0x6f, 0x6b, 0x20, 0x31, 0x2e, 0x30, 0x2e, 0x31, 0x31, 0x36, 0x20, 0x28, 0x64, 0x34, 0x35, 0x62, 0x63, 0x30, 0x64, 0x38, 0x31, 0x34, 0x31, 0x37, 0x29, 0x20, 0x5b, 0x73, 0x74, 0x61, 0x62, 0x6c, 0x65, 0x5d, 0x0a}, "grok 1.0.116 (d45bc0d81417)"},
		{"grok_1_0_116_without_channel", []byte{0x67, 0x72, 0x6f, 0x6b, 0x20, 0x31, 0x2e, 0x30, 0x2e, 0x31, 0x31, 0x36, 0x20, 0x28, 0x64, 0x34, 0x35, 0x62, 0x63, 0x30, 0x64, 0x38, 0x31, 0x34, 0x31, 0x37, 0x29, 0x0a}, "grok 1.0.116 (d45bc0d81417)"},
		{"agent_cli", []byte("2026.09.18-9a7762b\n"), "2026.09.18-9a7762b"},
		{"grok_without_build", []byte("grok 1.0.116\n"), ""},
		{"grok_build_not_hex", []byte("grok 1.0.116 (nightly build)\n"), ""},
		{"grok_two_lines", []byte("grok 1.0.116 (d45bc0d81417)\ngrok 1.0.117 (0123456789ab)\n"), ""},
		{"prose", []byte("latest\n"), ""},
		{"empty", nil, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CursorTurnVersion(strings.TrimSpace(string(tc.answer)))
			if got != tc.want || (got != "" && !ValidCursorTurnVersion(got)) {
				t.Fatalf("version %q", got)
			}
		})
	}
}
