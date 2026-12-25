package supervise

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func TestCheckRecordsTheObservedAccountDirectory(t *testing.T) {
	w := newWorld(t, true, false)
	clearLoginOverrides(t)
	dir := t.TempDir()
	started := t0.Add(-time.Hour)
	routeAccountCapturedAt = func() time.Time { return started }
	t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
	w.primary(decide.Observation{State: decide.Idle})
	for name, env := range map[string][3]string{
		"not a BB thread":                {"", "1", dir},
		"a BB thread of another agent":   {"thr_primary", "", dir},
		"a directory that is not a path": {"thr_primary", "1", "relative"},
		"another BB Claude thread":       {"thr_example_other", "1", dir},
	} {
		t.Setenv("BB_THREAD_ID", env[0])
		t.Setenv("CLAUDECODE", env[1])
		t.Setenv("CLAUDE_CONFIG_DIR", env[2])
		runTick(t, w, t0)
		if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
			t.Fatalf("%s: recorded %+v %v", name, rec, err)
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_primary")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	runTick(t, w, t0.Add(time.Minute))
	rec, err := state.LoadRouteAccount(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", dir) || o.Source != state.RouteAccountFromSupervisor || !o.ObservedAt.Equal(started) {
		t.Fatalf("%+v", o)
	}
	if len(rec.Observations) != 1 {
		t.Fatalf("something was inferred for another provider: %+v", rec.Observations)
	}
	for _, later := range []time.Duration{10 * time.Minute, 3 * time.Hour, 25 * time.Hour, 49 * time.Hour} {
		runTick(t, w, t0.Add(later))
		rec, _ = state.LoadRouteAccount(w.dir)
		if o, _ := rec.For("claude-code"); !o.ObservedAt.Equal(started) {
			t.Fatalf("after %s the observation claims %s", later, o.ObservedAt)
		}
	}
	other := t.TempDir()
	if _, err := state.NoteRouteAccount(w.dir, "claude-code", other, state.RouteAccountFromThread, t0.Add(50*time.Hour), t0.Add(50*time.Hour)); err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0.Add(51*time.Hour))
	rec, _ = state.LoadRouteAccount(w.dir)
	if o, _ := rec.For("claude-code"); o.Source != state.RouteAccountFromThread || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", other) {
		t.Fatalf("%+v", o)
	}
}

func TestCheckRecordsTheDefaultLoginWhenNoDirectoryIsNamed(t *testing.T) {
	w := newWorld(t, true, false)
	clearLoginOverrides(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	routeAccountCapturedAt = func() time.Time { return t0.Add(-time.Hour) }
	t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
	t.Setenv("BB_THREAD_ID", "thr_primary")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	w.primary(decide.Observation{State: decide.Idle})
	runTick(t, w, t0)
	rec, err := state.LoadRouteAccount(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.Selection != state.RouteAccountInherited || o.DirectoryDigest != "" {
		t.Fatalf("%+v", o)
	}
}

func TestCheckRecordsADirectorySetToTheDefaultAsExplicit(t *testing.T) {
	w := newWorld(t, true, false)
	clearLoginOverrides(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	routeAccountCapturedAt = func() time.Time { return t0.Add(-time.Hour) }
	t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
	t.Setenv("BB_THREAD_ID", "thr_primary")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	w.primary(decide.Observation{State: decide.Idle})
	runTick(t, w, t0)
	rec, err := state.LoadRouteAccount(w.dir)
	if err != nil || rec == nil {
		t.Fatalf("%+v %v", rec, err)
	}
	o, ok := rec.For("claude-code")
	if !ok || o.Selection != state.RouteAccountExplicit || o.DirectoryDigest != state.RouteDirectoryDigest(rec.Key, "claude-code", filepath.Join(home, ".claude")) {
		t.Fatalf("%+v", o)
	}
}

func TestCheckInfersNothingForAnotherProvider(t *testing.T) {
	w := newWorld(t, true, false)
	t.Setenv("BB_THREAD_ID", "thr_primary")
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	t.Setenv("CODEX_HOME", "")
	tk := &tick{now: t0, loop: w.cfg.Loop}
	agent := w.cfg.Loop.Agent
	agent.Provider = "codex"
	tk.noteRouteAccount(agent)
	t.Setenv("CODEX_HOME", t.TempDir())
	tk.noteRouteAccount(agent)
	if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
		t.Fatalf("recorded for a Codex route from a Claude thread: %+v %v", rec, err)
	}
}

func TestCheckRecordsNothingWhenAnotherVariableChoosesTheLogin(t *testing.T) {
	for _, name := range exampleLoginSelectors {
		for _, dir := range []string{"", "named"} {
			t.Run(name+"/"+dir, func(t *testing.T) {
				w := newWorld(t, true, false)
				t.Setenv("HOME", t.TempDir())
				clearLoginOverrides(t)
				routeAccountCapturedAt = func() time.Time { return t0.Add(-time.Hour) }
				t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
				t.Setenv("BB_THREAD_ID", w.cfg.Loop.Agent.BB.Thread)
				t.Setenv("CLAUDECODE", "1")
				if dir != "" {
					dir = t.TempDir()
				}
				t.Setenv("CLAUDE_CONFIG_DIR", dir)
				w.primary(decide.Observation{State: decide.Idle})
				t.Setenv(name, "example-value")
				runTick(t, w, t0)
				if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
					t.Fatalf("recorded %+v %v", rec, err)
				}
			})
		}
	}
}

func clearLoginOverrides(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	for _, p := range []string{"claude-code", "codex"} {
		for _, name := range accounts.LoginSelectors(p, accounts.EnvironmentNames(os.Environ())) {
			t.Setenv(name, "")
		}
	}
}

var exampleLoginSelectors = []string{
	"CLAUDE_SECURESTORAGE_CONFIG_DIR", "CLAUDE_CODE_OAUTH_TOKEN", "ANTHROPIC_API_KEY", "ANTHROPIC_AUTH_TOKEN",
	"ANTHROPIC_PROFILE", "CLAUDE_CODE_OAUTH_REFRESH_TOKEN", "CLAUDE_CODE_OAUTH_TOKEN_FILE_DESCRIPTOR",
	"CLAUDE_CODE_API_KEY_FILE_DESCRIPTOR", "CLAUDE_CODE_USE_BEDROCK", "CLAUDE_CODE_USE_VERTEX",
	"CLAUDE_CODE_USE_FOUNDRY", "ANTHROPIC_FOUNDRY_API_KEY", "ANTHROPIC_BASE_URL", "ANTHROPIC_EXAMPLE_NEW",
}

func TestCheckRecordsNothingWhenClaudeSettingsChooseTheLogin(t *testing.T) {
	for name, body := range map[string]string{
		"apiKeyHelper":          `{"apiKeyHelper":"/example/helper"}`,
		"an env login variable": `{"env":{"ANTHROPIC_PROFILE":"example"}}`,
		"an env directory":      `{"env":{"CLAUDE_CONFIG_DIR":"/example/dir"}}`,
		"not json":              `{`,
	} {
		for _, where := range []string{"user", "project"} {
			t.Run(name+"/"+where, func(t *testing.T) {
				w := newWorld(t, true, false)
				home := t.TempDir()
				t.Setenv("HOME", home)
				t.Setenv("USERPROFILE", home)
				clearLoginOverrides(t)
				routeAccountCapturedAt = func() time.Time { return t0.Add(-time.Hour) }
				t.Cleanup(func() { routeAccountCapturedAt = func() time.Time { return processStart } })
				t.Setenv("BB_THREAD_ID", w.cfg.Loop.Agent.BB.Thread)
				t.Setenv("CLAUDECODE", "1")
				t.Setenv("CLAUDE_CONFIG_DIR", "")
				dir := filepath.Join(home, ".claude")
				if where == "project" {
					project := t.TempDir()
					t.Chdir(project)
					dir = filepath.Join(project, ".claude")
				}
				if err := os.MkdirAll(dir, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "settings.json"), []byte(body), 0o600); err != nil {
					t.Fatal(err)
				}
				w.primary(decide.Observation{State: decide.Idle})
				runTick(t, w, t0)
				if rec, err := state.LoadRouteAccount(w.dir); rec != nil || err != nil {
					t.Fatalf("recorded %+v %v", rec, err)
				}
			})
		}
	}
}
