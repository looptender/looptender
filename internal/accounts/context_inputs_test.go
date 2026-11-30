package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// An agent thread, a terminal, the panel and the menu app run checks with
// different environments. Only what can select a login is bound.
func TestContextInputsByVariableClass(t *testing.T) {
	f := File{Salt: strings.Repeat("cd", 16)}
	entries := map[string]Entry{
		"claude inherited": {Label: "Example tycho", Provider: "claude-code", Mode: "inherited", CLI: "/example/bin/claude", Workdir: "/example/projects"},
		"claude explicit":  {Label: "Example ceres", Provider: "claude-code", Mode: "explicit_directory", CLI: "/example/bin/claude", Directory: "/example/claude-ceres", Workdir: "/example/projects"},
		"codex inherited":  {Label: "Example eros", Provider: "codex", Mode: "inherited", CLI: "/example/bin/codex", Workdir: "/example/projects"},
		"codex explicit":   {Label: "Example pallas", Provider: "codex", Mode: "explicit_directory", CLI: "/example/bin/codex", Directory: "/example/codex-pallas", Workdir: "/example/projects"},
		"antigravity":      {Label: "Example ganymede", Provider: "antigravity", Mode: "inherited", CLI: "/example/bin/agy", Workdir: "/example/projects"},
	}
	all := []string{"claude inherited", "claude explicit", "codex inherited", "codex explicit", "antigravity"}
	claude := []string{"claude inherited", "claude explicit"}
	codex := []string{"codex inherited", "codex explicit"}
	none := []string{}
	for _, tc := range []struct {
		class, name string
		binds       []string // entries whose binding changes with the value
	}{
		// Configuration locations: every provider reads its login from them.
		{"location", "HOME", all},
		{"location", "XDG_CONFIG_HOME", all},
		{"location", "APPDATA", all},
		// The provider's configuration directory, unless the entry selects one.
		{"config directory", "CLAUDE_CONFIG_DIR", []string{"claude inherited"}},
		{"config directory", "CODEX_HOME", []string{"codex inherited"}},
		// The provider's own credential and backend families.
		{"credential", "ANTHROPIC_API_KEY", claude},
		{"credential", "ANTHROPIC_BASE_URL", claude},
		{"credential", "CLAUDE_CODE_OAUTH_TOKEN", claude},
		{"credential", "CLAUDE_CODE_USE_BEDROCK", claude},
		{"credential", "OPENAI_API_KEY", codex},
		{"credential", "CODEX_API_KEY", codex},
		{"credential", "GEMINI_API_KEY", []string{"antigravity"}},
		{"credential", "AGY_EXAMPLE", []string{"antigravity"}},
		// Cloud credentials can select a backend for any provider.
		{"cloud", "AWS_PROFILE", all},
		{"cloud", "GOOGLE_APPLICATION_CREDENTIALS", all},
		{"cloud", "AZURE_OPENAI_API_KEY", all},
		// An unknown variable in a tool's namespace fails closed.
		{"unknown tool variable", "CLAUDE_CODE_EXAMPLE_FUTURE", claude},
		{"unknown tool variable", "CODEX_EXAMPLE_FUTURE", codex},
		{"unknown tool variable", "CLAUDE_CODE_SESSION_ID_EXTRA", claude},
		// Session identity, per invocation and per-session model options.
		{"session", "CLAUDE_CODE_SESSION_ID", none},
		{"session", "CLAUDE_PID", none},
		{"session", "CLAUDE_CODE_MESSAGING_TOKEN", none},
		{"session", "CLAUDE_CODE_ENTRYPOINT", none},
		{"session", "CLAUDE_CODE_CHILD_SESSION", none},
		{"session", "CLAUDE_CODE_SESSION_ATTENDED", none},
		{"session", "CLAUDE_AGENT_SDK_VERSION", none},
		{"session", "CLAUDE_CODE_EXECPATH", none},
		{"session", "CLAUDE_CODE_TMPDIR", none},
		{"session", "CLAUDE_TMPDIR", none},
		{"session", "CLAUDE_EFFORT", none},
		{"session", "CLAUDE_CODE_DISABLE_1M_CONTEXT", none},
		{"session", "CODEX_TOOL_CALL_ID", none},
		{"session", "CODEX_THREAD_ID", none},
		{"session", "CODEX_SESSION_ID", none},
		{"session", "CODEX_SANDBOX", none},
		{"session", "CODEX_SANDBOX_NETWORK_DISABLED", none},
		{"session", "BB_THREAD_ID", none},
		// Transport: carries requests, does not choose the credentials sent.
		{"transport", "HTTPS_PROXY", none},
		{"transport", "https_proxy", none},
		{"transport", "ALL_PROXY", none},
		{"transport", "NO_PROXY", none},
		{"transport", "SSL_CERT_FILE", none},
		{"transport", "NODE_EXTRA_CA_CERTS", none},
		// Another tool's variables do not select this tool's login.
		{"other tool", "PATH", none},
	} {
		for _, windows := range []bool{false, true} {
			for _, label := range all {
				e := entries[label]
				base := []string{"HOME=/example/home", "PATH=/example/bin"}
				if tc.name == "HOME" || tc.name == "PATH" {
					base = nil
				}
				a := contextForOS(f, e, append(slices.Clone(base), tc.name+"=example-a"), windows)
				b := contextForOS(f, e, append(slices.Clone(base), tc.name+"=example-b"), windows)
				absent := contextForOS(f, e, base, windows)
				want := slices.Contains(tc.binds, label)
				if (a != b) != want || (a != absent) != want {
					t.Errorf("%s %s for %s windows=%t: binds=%t, want %t", tc.class, tc.name, label, windows, a != b, want)
				}
			}
		}
	}
}

// The binding still changes with each selected path.
func TestContextBindsSelectedPaths(t *testing.T) {
	f := File{Salt: strings.Repeat("cd", 16)}
	e := Entry{Provider: "claude-code", Mode: "explicit_directory", CLI: "/example/bin/claude", Directory: "/example/claude-ceres", Workdir: "/example/projects"}
	env := []string{"HOME=/example/home"}
	base := Context(f, e, env)
	for name, change := range map[string]func(*Entry){
		"executable":        func(x *Entry) { x.CLI = "/example/other/claude" },
		"working directory": func(x *Entry) { x.Workdir = "/example/other" },
		"account directory": func(x *Entry) { x.Directory = "/example/claude-vesta" },
		"mode":              func(x *Entry) { x.Mode = "inherited"; x.Directory = "" },
	} {
		x := e
		change(&x)
		if Context(f, x, env) == base {
			t.Errorf("%s change kept the binding", name)
		}
	}
}

// pinnedDefinition3 is a definition-3 digest computed independently of the
// package: the inputs below are those v0.3.0 bound for these variables.
func pinnedDefinition3(f File, e Entry, inputs [][2]string) string {
	key, _ := hex.DecodeString(f.Salt)
	h := hmac.New(sha256.New, key)
	h.Write([]byte("looptender accounts context 3\n"))
	enc := json.NewEncoder(h)
	enc.Encode([]string{e.Provider, e.Mode, e.CLI, e.Directory, e.Workdir})
	for _, kv := range inputs {
		enc.Encode([]string{kv[0], kv[1]})
	}
	sum := h.Sum(nil)[:24]
	tag := hmac.New(sha256.New, key)
	tag.Write([]byte("looptender accounts context 2 tag\n"))
	tag.Write(sum)
	return hex.EncodeToString(append(sum, tag.Sum(nil)[:8]...))
}

// A v0.3.0 binding is replaced only where its own rule still matches; elsewhere
// it needs a person's review, as before.
func TestBoundUpgradesAVerifiedDefinition3Binding(t *testing.T) {
	dir, e, _ := quotaFixture(t)
	added := []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-one"}
	f, _ := Load(dir)
	// Sorted keys, as definition 3 encoded them.
	old := pinnedDefinition3(f, e, [][2]string{{"CODEX_THREAD_ID", "example-one"}, {"HOME", "/example"}, {"HTTPS_PROXY", "http://127.0.0.1:4100"}, {"OPENAI_API_KEY", "fictional-private-value"}})
	if !protectedDefinition(f, old) {
		t.Fatal("definition-3 fixture not protected")
	}
	if err := Update(dir, func(f *File) error { f.Entries[0].Context = old; return nil }); err != nil {
		t.Fatal(err)
	}
	f, _ = Load(dir)
	e = f.Entries[0]
	if got, ok := boundForOS(f, e, added, false); !ok || got != contextForOS(f, e, added, false) || got == old {
		t.Fatal("verified definition-3 binding was not upgraded to the current digest")
	}
	for name, env := range map[string][]string{
		"another session's proxy": {"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4200", "CODEX_THREAD_ID=example-one"},
		"another thread":          {"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-two"},
		"another key":             {"HOME=/example", "OPENAI_API_KEY=fictional-other", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-one"},
	} {
		if _, ok := Bound(f, e, env); ok {
			t.Errorf("%s: unverifiable definition-3 binding accepted without review", name)
		}
	}
	// Once the current digest is recorded, the session and transport
	// differences no longer matter; the key still does.
	current, _ := Bound(f, e, added)
	e.Context = current
	if _, ok := Bound(f, e, []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "CODEX_THREAD_ID=example-two"}); !ok {
		t.Error("current binding refused another session")
	}
	if _, ok := Bound(f, e, []string{"HOME=/example", "OPENAI_API_KEY=fictional-other"}); ok {
		t.Error("current binding accepted another key")
	}
}

// Quota saved under a verified definition-3 binding stays readable until the
// next check records the current digest.
func TestQuotaViewKeepsEvidenceOfAVerifiedDefinition3Binding(t *testing.T) {
	dir, e, _ := quotaFixture(t)
	env := []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "CODEX_THREAD_ID=example-one"}
	at := time.Now().UTC()
	if err := quotaPublish(t, dir, e, env, QuotaAttempt{At: at, Windows: []QuotaWindow{{Name: "primary", UsedPercent: 41}}}); err != nil {
		t.Fatal(err)
	}
	f, _ := Load(dir)
	old := pinnedDefinition3(f, e, [][2]string{{"CODEX_THREAD_ID", "example-one"}, {"HOME", "/example"}, {"OPENAI_API_KEY", "fictional-private-value"}})
	if err := Update(dir, func(f *File) error { f.Entries[0].Context = old; return nil }); err != nil {
		t.Fatal(err)
	}
	q, _ := LoadQuota(dir)
	q.Entries[0].Context = old
	raw, _ := json.Marshal(q)
	if err := os.WriteFile(filepath.Join(dir, QuotaName), raw, 0600); err != nil {
		t.Fatal(err)
	}
	f, _ = Load(dir)
	e = f.Entries[0]
	if v := QuotaViews(dir, f, env, at)[e.ID]; v.State != "reported" || len(v.Windows) != 1 || v.Windows[0].UsedPercent != 41 {
		t.Fatal("evidence under the verified binding withheld", v)
	}
	other := []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "CODEX_THREAD_ID=example-two"}
	if v := QuotaViews(dir, f, other, at)[e.ID]; v.State == "reported" || v.Reason != "selection_review_required" {
		t.Fatal("evidence reused where the old binding cannot be verified", v)
	}
}
