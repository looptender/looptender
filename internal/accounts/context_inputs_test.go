package accounts

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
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
		"cursor":           {Label: "Example callisto", Provider: "cursor", Mode: "externally_managed"},
	}
	all := []string{"claude inherited", "claude explicit", "codex inherited", "codex explicit", "antigravity", "cursor"}
	claude := []string{"claude inherited", "claude explicit"}
	codex := []string{"codex inherited", "codex explicit"}
	cursor := []string{"cursor"}
	none := []string{}
	for _, tc := range []struct {
		class, name string
		binds       []string // entries whose binding changes with the value
	}{
		// Configuration locations: every provider reads its login from them.
		{"location", "HOME", all},
		{"location", "XDG_CONFIG_HOME", all},
		{"location", "APPDATA", all},
		{"location", "USERPROFILE", all},
		{"location", "LOCALAPPDATA", all},
		{"location", "XDG_STATE_HOME", all},
		// Claude Code's keychain service name derives from these.
		{"config directory", "CLAUDE_SECURESTORAGE_CONFIG_DIR", claude},
		{"config directory", "ANTHROPIC_CONFIG_DIR", claude},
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
		{"credential", "CURSOR_API_KEY", cursor},
		{"credential", "CURSOR_AUTH_TOKEN", cursor},
		{"config directory", "CURSOR_CONFIG_DIR", cursor},
		// Cloud credentials can select a backend for any provider.
		{"cloud", "AWS_PROFILE", all},
		{"cloud", "GOOGLE_APPLICATION_CREDENTIALS", all},
		{"cloud", "AZURE_OPENAI_API_KEY", all},
		// Vertex and Antigravity credential locations, projects and endpoints.
		{"cloud", "CLOUDSDK_CONFIG", all},
		{"cloud", "CLOUDSDK_CORE_PROJECT", all},
		{"cloud", "GCLOUD_PROJECT", all},
		{"cloud", "CLOUD_ML_REGION", all},
		{"cloud", "GCE_METADATA_HOST", all},
		{"cloud", "GCE_METADATA_IP", all},
		{"cloud", "CLOUD_CODE_URL", all},
		// An unknown variable in a tool's namespace fails closed.
		{"unknown tool variable", "CLAUDE_CODE_EXAMPLE_FUTURE", claude},
		{"unknown tool variable", "CODEX_EXAMPLE_FUTURE", codex},
		{"unknown tool variable", "CLAUDE_CODE_SESSION_ID_EXTRA", claude},
		// Exact names only: an unlisted session-like name stays bound.
		{"unknown tool variable", "CODEX_SESSION_ID", codex},
		{"unknown tool variable", "CLAUDE_CODE_EXAMPLE_PID", claude},
		{"unknown tool variable", "CLAUDE_CODE_EXAMPLE_TMPDIR", claude},
		// Session identity, per invocation and per-session model options.
		{"session", "CLAUDE_CODE_SESSION_ID", none},
		{"session", "CLAUDE_PID", none},
		{"session", "CLAUDE_CODE_MESSAGING_TOKEN", none},
		{"session", "CLAUDE_CODE_ENTRYPOINT", none},
		{"session", "CLAUDE_CODE_CHILD_SESSION", none},
		{"session", "CLAUDE_CODE_SESSION_ATTENDED", none},
		{"session", "CLAUDE_CODE_REMOTE_SESSION_ID", none},
		{"session", "CLAUDE_CODE_BRIDGE_SESSION_ID", none},
		{"session", "CLAUDE_CODE_DISABLE_NESTED_SESSION_ID", none},
		{"session", "CLAUDE_AGENT_SDK_VERSION", none},
		{"session", "CLAUDE_CODE_EXECPATH", none},
		{"session", "CLAUDE_CODE_TMPDIR", none},
		{"session", "CLAUDE_TMPDIR", none},
		{"session", "CLAUDE_EFFORT", none},
		{"session", "CLAUDE_CODE_DISABLE_1M_CONTEXT", none},
		{"session", "CODEX_TOOL_CALL_ID", none},
		{"session", "CODEX_THREAD_ID", none},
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
		// Read by none of the tools.
		{"other", "PATH", none},
		{"other", "LOGNAME", none},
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
// package: the inputs below are those v0.3.0 bound for these variables, given
// in sorted order. On Windows v0.3.0 folded each name to lower case before
// encoding it, so a Windows binding carries lower-case names.
func pinnedDefinition3(f File, e Entry, windows bool, inputs [][2]string) string {
	key, _ := hex.DecodeString(f.Salt)
	h := hmac.New(sha256.New, key)
	h.Write([]byte("looptender accounts context 3\n"))
	enc := json.NewEncoder(h)
	enc.Encode([]string{e.Provider, e.Mode, e.CLI, e.Directory, e.Workdir})
	for _, kv := range inputs {
		name := kv[0]
		if windows {
			name = strings.ToLower(name)
		}
		enc.Encode([]string{name, kv[1]})
	}
	sum := h.Sum(nil)[:24]
	tag := hmac.New(sha256.New, key)
	tag.Write([]byte("looptender accounts context 2 tag\n"))
	tag.Write(sum)
	return hex.EncodeToString(append(sum, tag.Sum(nil)[:8]...))
}

// A v0.3.0 binding is replaced only where its own rule still matches; elsewhere
// it needs a person's review, as before. Both name rules, whatever the host.
func TestBoundUpgradesAVerifiedDefinition3Binding(t *testing.T) {
	_, e, _ := quotaFixture(t)
	f := File{Salt: strings.Repeat("cd", 16)}
	added := []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-one"}
	inputs := [][2]string{{"CODEX_THREAD_ID", "example-one"}, {"HOME", "/example"}, {"HTTPS_PROXY", "http://127.0.0.1:4100"}, {"OPENAI_API_KEY", "fictional-private-value"}}
	for _, windows := range []bool{false, true} {
		e := e
		e.Context = pinnedDefinition3(f, e, windows, inputs)
		if !protectedDefinition(f, e.Context) {
			t.Fatal("definition-3 fixture not protected")
		}
		if got, ok := boundForOS(f, e, added, windows); !ok || got != contextForOS(f, e, added, windows) || got == e.Context {
			t.Fatalf("windows=%t: verified definition-3 binding was not upgraded to the current digest", windows)
		}
		// The other platform's name rule is a different binding.
		other := e
		other.Context = pinnedDefinition3(f, e, !windows, inputs)
		if _, ok := boundForOS(f, other, added, windows); ok {
			t.Errorf("windows=%t: a binding under the other name rule was accepted", windows)
		}
		for name, env := range map[string][]string{
			"another session's proxy": {"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4200", "CODEX_THREAD_ID=example-one"},
			"another thread":          {"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-two"},
			"another key":             {"HOME=/example", "OPENAI_API_KEY=fictional-other", "HTTPS_PROXY=http://127.0.0.1:4100", "CODEX_THREAD_ID=example-one"},
		} {
			if _, ok := boundForOS(f, e, env, windows); ok {
				t.Errorf("windows=%t %s: unverifiable definition-3 binding accepted without review", windows, name)
			}
		}
		// Once the current digest is recorded, the session and transport
		// differences no longer matter; the key still does.
		e.Context, _ = boundForOS(f, e, added, windows)
		if _, ok := boundForOS(f, e, []string{"HOME=/example", "OPENAI_API_KEY=fictional-private-value", "CODEX_THREAD_ID=example-two"}, windows); !ok {
			t.Errorf("windows=%t: current binding refused another session", windows)
		}
		if _, ok := boundForOS(f, e, []string{"HOME=/example", "OPENAI_API_KEY=fictional-other"}, windows); ok {
			t.Errorf("windows=%t: current binding accepted another key", windows)
		}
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
	// QuotaViews applies this host's name rule.
	old := pinnedDefinition3(f, e, runtime.GOOS == "windows", [][2]string{{"CODEX_THREAD_ID", "example-one"}, {"HOME", "/example"}, {"OPENAI_API_KEY", "fictional-private-value"}})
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

// Letter case: Windows folds names, Unix does not.
func TestContextInputsMixedCase(t *testing.T) {
	f := File{Salt: strings.Repeat("cd", 16)}
	e := Entry{Provider: "claude-code", Mode: "inherited", CLI: "/example/bin/claude", Workdir: "/example/projects"}
	for _, tc := range []struct {
		name               string
		windows, unixBinds bool
	}{
		// The supervisor-session list is matched in any case on both.
		{"Claude_Code_Session_Id", false, false},
		// A session name on Windows; on Unix an unlisted name in CLAUDE_.
		{"CLAUDE_effort", false, true},
		{"CODEX_thread_id", false, false}, // not a Claude Code input at all
		{"anthropic_api_key", true, false},
		{"Claude_Config_Dir", true, false},
		{"Cloudsdk_Config", true, false},
		{"Cloud_Ml_Region", true, false},
		{"Claude_Effort", false, false},
	} {
		for _, windows := range []bool{false, true} {
			a := contextForOS(f, e, []string{"HOME=/example/home", tc.name + "=example-a"}, windows)
			b := contextForOS(f, e, []string{"HOME=/example/home", tc.name + "=example-b"}, windows)
			want := tc.unixBinds
			if windows {
				want = tc.windows
			}
			if (a != b) != want {
				t.Errorf("%s windows=%t: binds=%t, want %t", tc.name, windows, a != b, want)
			}
		}
	}
}

// Claude Code reads its macOS keychain item under the effective user name,
// so a different one reads a different login.
func TestContextBindsTheEffectiveUser(t *testing.T) {
	saved := osUserName
	t.Cleanup(func() { osUserName = saved })
	osUserName = func() (string, error) { return "example-amos", nil }
	f := File{Salt: strings.Repeat("cd", 16)}
	for _, provider := range []string{"claude-code", "codex", "antigravity"} {
		e := Entry{Provider: provider, Mode: "inherited", CLI: "/example/bin/tool", Workdir: "/example/projects"}
		for _, windows := range []bool{false, true} {
			ctx := func(env ...string) string {
				return contextForOS(f, e, append([]string{"HOME=/example/home"}, env...), windows)
			}
			if ctx("USER=example-amos") == ctx("USER=example-naomi") {
				t.Errorf("%s windows=%t: another USER kept the binding", provider, windows)
			}
			// A panel that passes USER and a menu app without it read the same item.
			if ctx() != ctx("USER=example-amos") || ctx("USER=") != ctx() {
				t.Errorf("%s windows=%t: unset USER differs from the operating system's name", provider, windows)
			}
			// Claude Code maps any name outside its pattern to one fixed account.
			if ctx("USER=example amos") != ctx("USER=example/naomi") || ctx("USER=example amos") == ctx() {
				t.Errorf("%s windows=%t: invalid USER not folded to the fixed account", provider, windows)
			}
		}
	}
	osUserName = func() (string, error) { return "", os.ErrNotExist }
	e := Entry{Provider: "claude-code", Mode: "inherited", CLI: "/example/bin/claude", Workdir: "/example/projects"}
	if contextForOS(f, e, nil, false) != contextForOS(f, e, []string{"USER=example amos"}, false) {
		t.Error("no user name available is not the fixed account")
	}
}
