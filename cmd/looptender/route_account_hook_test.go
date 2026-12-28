package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testaccess"
)

const routeHookThread = "thr_example01"

type routeHookFixture struct {
	t         *testing.T
	root      string
	project   string
	home      string
	claudeDir string
	stateDir  string
	cfgPath   string
}

func newRouteHookFixture(t *testing.T) *routeHookFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	f := &routeHookFixture{t: t, root: root, home: filepath.Join(root, "home"), project: filepath.Join(root, "orchard"), claudeDir: filepath.Join(root, "claude-example-studio")}
	for _, d := range []string{f.project, f.claudeDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("LOOPTENDER_SESSION_DIR", "")
	t.Setenv("KEEPGOING_SESSION_DIR", "")
	for _, name := range accounts.LoginSelectors("claude-code", accounts.EnvironmentNames(os.Environ())) {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv("BB_THREAD_ID", routeHookThread)
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CONFIG_DIR", f.claudeDir)
	t.Chdir(f.project)
	return f
}

func (f *routeHookFixture) loop(name, thread, agent string) (cfgPath, stateDir string) {
	f.t.Helper()
	dir := filepath.Join(f.root, "loops", name)
	stateDir = filepath.Join(dir, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		f.t.Fatal(err)
	}
	cfgPath = filepath.Join(dir, "looptender.yaml")
	body := "version: 1\nloop:\n  name: " + name + "\n  state_dir: state\n  prompt: Continue the example task.\n" + agent
	f.write(cfgPath, body)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		f.t.Fatalf("the fixture configuration: %v", err)
	}
	f.recordSession(thread, cfg.Loop.Name, cfgPath, stateDir)
	return cfgPath, stateDir
}

func (f *routeHookFixture) recordSession(thread, name, cfgPath, stateDir string) {
	f.t.Helper()
	dir, _, err := session.Dir(true)
	if err != nil {
		f.t.Fatal(err)
	}
	s := session.Supervisor{Loop: name, Config: cfgPath, StateDir: stateDir, SeenAt: time.Now().UTC()}
	if err := session.Note(dir, session.Identity{Kind: "bb", ID: thread}, s, time.Second); err != nil {
		f.t.Fatal(err)
	}
}

func (f *routeHookFixture) orchard() {
	f.t.Helper()
	f.cfgPath, f.stateDir = f.loop("orchard-export", routeHookThread, routeHookBBAgent("claude-code", routeHookThread))
}

func routeHookBBAgent(provider, thread string) string {
	return "  adapter: bb\n  provider: " + provider + "\n  bb: {thread: " + thread + "}\n"
}

func (f *routeHookFixture) write(path, body string) {
	f.t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f *routeHookFixture) stored(dir string, age time.Duration, source string) {
	f.t.Helper()
	at := time.Now().Add(-age)
	if saved, err := state.NoteRouteAccount(f.stateDir, "claude-code", dir, source, at, at); err != nil || !saved {
		f.t.Fatalf("the stored observation: %v %v", saved, err)
	}
}

func (f *routeHookFixture) hook(args ...string) {
	f.t.Helper()
	if len(args) == 0 {
		args = []string{"note", "--hook", "claude-code"}
	}
	var out, errb bytes.Buffer
	if code := run(context.Background(), append([]string{"route-account"}, args...), &out, &errb); code != exitOK || out.Len() != 0 || errb.Len() != 0 {
		f.t.Fatalf("hook mode must be silent and exit 0: %d %q %q", code, out.String(), errb.String())
	}
}

func (f *routeHookFixture) observation(stateDir string) *state.RouteAccountObservation {
	f.t.Helper()
	rec, err := state.LoadRouteAccount(stateDir)
	if err != nil {
		f.t.Fatal(err)
	}
	o, ok := rec.For("claude-code")
	if !ok {
		return nil
	}
	if want := state.RouteDirectoryDigest(rec.Key, "claude-code", os.Getenv("CLAUDE_CONFIG_DIR")); o.DirectoryDigest != want {
		f.t.Fatalf("the digest is not of this thread's directory: %+v", o)
	}
	return &o
}

func (f *routeHookFixture) noRecordAnywhere() {
	f.t.Helper()
	err := filepath.WalkDir(f.root, func(path string, _ os.DirEntry, err error) error {
		if err == nil && strings.Contains(filepath.Base(path), state.RouteAccountFileName) {
			f.t.Errorf("a record was written: %s", path)
		}
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
}

func TestRouteAccountHookRecordsTheLoopsOwnThread(t *testing.T) {
	for _, c := range []struct {
		name      string
		prepare   func(*routeHookFixture)
		selection string
	}{
		{"a directory in the environment", (*routeHookFixture).orchard, state.RouteAccountExplicit},
		{"no directory in the environment", func(f *routeHookFixture) {
			f.orchard()
			f.t.Setenv("CLAUDE_CONFIG_DIR", "")
		}, state.RouteAccountInherited},
		{"settings that hold only the printed snippet", func(f *routeHookFixture) {
			f.orchard()
			code, out, _ := runCLIForCortexInitTest("cortex", "hook", "print", "claude-code", "--route-account", "--slug", "example-svc")
			if code != exitOK || !strings.Contains(out, "UserPromptSubmit") {
				f.t.Fatalf("snippet: %d %q", code, out)
			}
			f.write(filepath.Join(f.claudeDir, "settings.json"), out)
			f.write(filepath.Join(f.project, ".claude", "settings.local.json"), out)
		}, state.RouteAccountExplicit},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRouteHookFixture(t)
			c.prepare(f)
			before := time.Now().UTC().Add(-time.Second)
			f.hook()
			o := f.observation(f.stateDir)
			if o == nil || o.Selection != c.selection || o.Source != state.RouteAccountFromThread || o.ObservedAt.Before(before) || (o.DirectoryDigest != "") != (c.selection == state.RouteAccountExplicit) {
				t.Fatalf("%+v", o)
			}
			raw, err := os.ReadFile(filepath.Join(f.stateDir, state.RouteAccountFileName))
			if err != nil || strings.Contains(string(raw), "claude-example-studio") || strings.Contains(string(raw), routeHookThread) {
				t.Fatalf("a path or thread in the record: %v %s", err, raw)
			}
		})
	}
}

func TestRouteAccountHookRecordsNothing(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(*routeHookFixture)
		args    []string
	}{
		{"no BB thread", func(f *routeHookFixture) { f.orchard(); f.t.Setenv("BB_THREAD_ID", "") }, nil},
		{"not Claude Code", func(f *routeHookFixture) { f.orchard(); f.t.Setenv("CLAUDECODE", "") }, nil},
		{"no session records at all", func(*routeHookFixture) {}, nil},
		{"a thread no loop recorded", func(f *routeHookFixture) { f.orchard(); f.t.Setenv("BB_THREAD_ID", "thr_example02") }, nil},
		{"two loops recorded the thread", func(f *routeHookFixture) {
			f.orchard()
			f.loop("orchard-import", routeHookThread, routeHookBBAgent("claude-code", routeHookThread))
		}, nil},
		{"the configuration names another thread", func(f *routeHookFixture) {
			f.loop("orchard-export", routeHookThread, routeHookBBAgent("claude-code", "thr_example02"))
		}, nil},
		{"the configuration names another state directory", func(f *routeHookFixture) {
			f.orchard()
			f.write(f.cfgPath, "version: 1\nloop:\n  name: orchard-export\n  state_dir: elsewhere\n  prompt: Continue the example task.\n"+routeHookBBAgent("claude-code", routeHookThread))
			if err := os.MkdirAll(filepath.Join(filepath.Dir(f.cfgPath), "elsewhere"), 0o700); err != nil {
				f.t.Fatal(err)
			}
		}, nil},
		{"the configuration does not load", func(f *routeHookFixture) { f.orchard(); f.write(f.cfgPath, "version: [") }, nil},
		{"a Codex loop", func(f *routeHookFixture) {
			f.loop("orchard-export", routeHookThread, routeHookBBAgent("codex", routeHookThread))
		}, nil},
		{"a headless loop", func(f *routeHookFixture) {
			f.loop("orchard-export", routeHookThread, "  adapter: claude\n  provider: claude-code\n  claude: {workdir: .}\n")
		}, nil},
		{"a login variable", func(f *routeHookFixture) { f.orchard(); f.t.Setenv("ANTHROPIC_API_KEY", "example-value") }, nil},
		{"a login key in the directory's settings", func(f *routeHookFixture) {
			f.orchard()
			f.write(filepath.Join(f.claudeDir, "settings.json"), `{"apiKeyHelper":"example-helper"}`)
		}, nil},
		{"a login key in the project's settings", func(f *routeHookFixture) {
			f.orchard()
			f.write(filepath.Join(f.project, ".claude", "settings.local.json"), `{"env":{"ANTHROPIC_AUTH_TOKEN":"example-value"}}`)
		}, nil},
		{"a relative directory", func(f *routeHookFixture) { f.orchard(); f.t.Setenv("CLAUDE_CONFIG_DIR", "relative") }, nil},
		{"a state directory that is gone", func(f *routeHookFixture) {
			f.orchard()
			if err := os.RemoveAll(f.stateDir); err != nil {
				f.t.Fatal(err)
			}
		}, nil},
		{"a state directory that cannot be written", func(f *routeHookFixture) {
			f.orchard()
			f.t.Cleanup(testaccess.ReadOnlyFolder(f.t, f.stateDir))
		}, nil},
		{"an extra argument", (*routeHookFixture).orchard, []string{"note", "--hook", "claude-code", "extra"}},
		{"an unknown flag", (*routeHookFixture).orchard, []string{"note", "--hook=claude-code", "--unknown-flag"}},
		{"another harness", (*routeHookFixture).orchard, []string{"note", "--hook", "example-harness"}},
		{"a hook with no name", (*routeHookFixture).orchard, []string{"note", "--hook"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRouteHookFixture(t)
			c.prepare(f)
			f.hook(c.args...)
			f.noRecordAnywhere()
		})
	}
	t.Run("a configuration given with -c", func(t *testing.T) {
		f := newRouteHookFixture(t)
		f.orchard()
		f.hook("note", "--hook", "claude-code", "-c", f.cfgPath)
		f.noRecordAnywhere()
	})
}

func TestRouteAccountHookRenewsAtMostEveryTenMinutes(t *testing.T) {
	for _, c := range []struct {
		name    string
		prepare func(*routeHookFixture)
		renewed bool
	}{
		{"the same observation four minutes ago", func(f *routeHookFixture) { f.stored(f.claudeDir, 4*time.Minute, state.RouteAccountFromThread) }, false},
		{"the same observation eleven minutes ago", func(f *routeHookFixture) { f.stored(f.claudeDir, 11*time.Minute, state.RouteAccountFromThread) }, true},
		{"another directory one minute ago", func(f *routeHookFixture) {
			f.stored(filepath.Join(f.root, "claude-example-workshop"), time.Minute, state.RouteAccountFromThread)
		}, true},
		{"the default login one minute ago", func(f *routeHookFixture) {
			at := time.Now().Add(-time.Minute)
			if _, err := state.NoteRouteAccountUnset(f.stateDir, "claude-code", state.RouteAccountFromThread, at, at); err != nil {
				f.t.Fatal(err)
			}
		}, true},
		{"the same directory from a supervisor one minute ago", func(f *routeHookFixture) { f.stored(f.claudeDir, time.Minute, state.RouteAccountFromSupervisor) }, true},
		{"a record that is not understood", func(f *routeHookFixture) {
			f.write(filepath.Join(f.stateDir, state.RouteAccountFileName), `{"schemaVersion":2}`)
		}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newRouteHookFixture(t)
			f.orchard()
			c.prepare(f)
			path := filepath.Join(f.stateDir, state.RouteAccountFileName)
			past := time.Now().Add(-time.Hour).Truncate(time.Second)
			if err := os.Chtimes(path, past, past); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			started := time.Now().UTC().Add(-time.Second)
			f.hook()
			after, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if !c.renewed {
				if !bytes.Equal(before, after) || !info.ModTime().Equal(past) {
					t.Fatalf("the record was rewritten:\n%s\n%s", before, after)
				}
				return
			}
			if o := f.observation(f.stateDir); o == nil || o.ObservedAt.Before(started) || o.Source != state.RouteAccountFromThread {
				t.Fatalf("not renewed: %+v", o)
			}
		})
	}
}

type countingReader struct {
	from io.Reader
	n    int
}

func (r *countingReader) Read(p []byte) (int, error) {
	n, err := r.from.Read(p)
	r.n += n
	return n, err
}

func TestRouteAccountHookNeverReadsThePrompt(t *testing.T) {
	f := newRouteHookFixture(t)
	f.orchard()
	path := filepath.Join(f.root, "payload.json")
	f.write(path, `{"hook_event_name":"UserPromptSubmit","prompt":"A fictional prompt."}`)
	in, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	reader := &countingReader{from: strings.NewReader("A fictional prompt.")}
	oldStdin, oldHook := os.Stdin, checkTurnStdin
	os.Stdin, checkTurnStdin = in, reader
	defer func() { os.Stdin, checkTurnStdin = oldStdin, oldHook }()
	f.hook()
	if f.observation(f.stateDir) == nil {
		t.Fatal("nothing recorded")
	}
	if at, err := in.Seek(0, io.SeekCurrent); err != nil || at != 0 || reader.n != 0 {
		t.Fatalf("the prompt was read: %d and %d bytes, %v", at, reader.n, err)
	}
}

func TestRouteAccountHookObservationIsShown(t *testing.T) {
	f := newRouteHookFixture(t)
	f.orchard()
	f.hook()
	rec, err := state.LoadRouteAccount(f.stateDir)
	id := strings.Repeat("a", 32)
	catalog := &accounts.File{SchemaVersion: 1, Salt: strings.Repeat("cd", 32), Entries: []accounts.Entry{{ID: id, Label: "Example studio", Provider: "claude-code", Mode: "explicit_directory", Directory: f.claudeDir}}}
	got := observeRouteAccount("claude-code", rec, err, catalog, nil, time.Now())
	if got.State != observedDirectoryOf || got.Card != id || got.Label != "Example studio" || !strings.HasSuffix(got.Seen, ", in a BB thread's turn") {
		t.Fatalf("%+v", got)
	}
}

func TestUnknownRouteAccountNamesTheTurnHook(t *testing.T) {
	for _, reason := range []string{"not_observed", "stale"} {
		for _, want := range []string{"`looptender route-account note -c CONFIG`", "`looptender cortex hook print claude-code --route-account`"} {
			if !strings.Contains(observedUnknownText[reason], want) {
				t.Errorf("%s does not name %s: %s", reason, want, observedUnknownText[reason])
			}
		}
	}
}

func TestCortexHookPrintRouteAccount(t *testing.T) {
	root := t.TempDir()
	isolateTestUserDir(t, root)
	t.Chdir(root)
	cfg := filepath.Join(root, "looptender.yaml")
	printed := func(args ...string) (string, string) {
		t.Helper()
		code, out, errOut := runCLIForCortexInitTest(append([]string{"cortex", "hook", "print", "claude-code"}, args...)...)
		if code != exitOK {
			t.Fatalf("%v: %d %s", args, code, errOut)
		}
		return out, errOut
	}
	plain, _ := printed()
	if want := `{
  "hooks": {
    "Stop": [
      {
        "hooks": [
          {
            "command": "looptender cortex check-turn --hook claude-code-stop 2>/dev/null || true",
            "timeout": 10,
            "type": "command"
          }
        ]
      }
    ]
  }
}
`; plain != want {
		t.Fatalf("the default snippet changed:\n%s", plain)
	}
	const entry = `[{"hooks":[{"async":true,"command":"looptender route-account note --hook claude-code </dev/null >/dev/null 2>&1 || true","timeout":5,"type":"command"}]}]`
	for _, args := range [][]string{nil, {"--slug", "example-svc"}, {"-c", cfg}, {"-c", cfg, "--slug", "example-svc"}} {
		without, errWithout := printed(args...)
		with, errWith := printed(append([]string{"--route-account"}, args...)...)
		var a, b struct {
			Hooks map[string]json.RawMessage `json:"hooks"`
		}
		if err := json.Unmarshal([]byte(without), &a); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal([]byte(with), &b); err != nil {
			t.Fatal(err)
		}
		if _, ok := a.Hooks["UserPromptSubmit"]; ok || errWithout != errWith {
			t.Fatalf("%v: the default snippet or its note changed: %s %q %q", args, without, errWithout, errWith)
		}
		var got bytes.Buffer
		if err := json.Compact(&got, b.Hooks["UserPromptSubmit"]); err != nil || got.String() != entry {
			t.Fatalf("%v: %v %s", args, err, got.String())
		}
		delete(b.Hooks, "UserPromptSubmit")
		if len(a.Hooks) != len(b.Hooks) {
			t.Fatalf("%v: other hooks changed: %s", args, with)
		}
		for event, was := range a.Hooks {
			if !bytes.Equal(was, b.Hooks[event]) {
				t.Fatalf("%v: %s changed: %s", args, event, b.Hooks[event])
			}
		}
	}
}
