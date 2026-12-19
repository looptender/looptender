package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestStartRefusesAHeadlessLoopsFirstSessionOutsideAPersonsTerminal(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := newSetupFixture(t)
			args := append(f.args(), "--agent", agent)
			if code, _, errOut := f.run(t, args, ""); code != exitOK {
				t.Fatalf("init: %d %s", code, errOut)
			}
			path := filepath.Join(f.destination, config.FileName)
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))

			old := startFirstSessionByPerson
			t.Cleanup(func() { startFirstSessionByPerson = old })
			startFirstSessionByPerson = func() bool { return false }

			var out, errs bytes.Buffer
			code := startCommand(env{context.Background(), &out, &errs}, []string{"--background", "--json", "-c", path}, nil)
			if code != exitFailed || !strings.Contains(errs.String(), "only a person may do") {
				t.Fatalf("want refusal, got %d %s", code, errs.String())
			}
			var j startJSON
			if json.Unmarshal(out.Bytes(), &j) != nil || j.Reason != "first_session_needs_person" {
				t.Fatalf("json: %s", out.String())
			}
			after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
			if !bytes.Equal(before, after) {
				t.Fatal("a refused start changed the control record")
			}

			if err := runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", state.Primary)).SaveSession("00000000-0000-4000-8000-000000000001"); err != nil {
				t.Fatal(err)
			}
			if p := startFirstSessionProblem(cfg, path); p != "" {
				t.Fatalf("a loop with a session is refused: %s", p)
			}
		})
	}
}

func TestStartFirstSessionCheckLeavesOtherLoopsAlone(t *testing.T) {
	old := startFirstSessionByPerson
	t.Cleanup(func() { startFirstSessionByPerson = old })
	startFirstSessionByPerson = func() bool { return false }
	dir := t.TempDir()
	for _, adapter := range []string{"bb", "process", config.SessionpipeAdapter, config.CustomAdapter} {
		cfg := &config.Config{}
		cfg.Loop.Name = "example-loop"
		cfg.Loop.StateDir = dir
		cfg.Loop.Agent.Adapter = adapter
		if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
			t.Errorf("%s: %s", adapter, p)
		}
	}
	cfg := &config.Config{}
	cfg.Loop.Name = "example-loop"
	cfg.Loop.StateDir = dir
	cfg.Loop.Agent.Adapter = "cursor"
	if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p == "" {
		t.Error("cursor: want the first-session refusal")
	}
	startFirstSessionByPerson = func() bool { return true }
	if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
		t.Errorf("a person is refused: %s", p)
	}
}

var productionStartFirstSessionByPerson func() bool

type startSessionCase struct {
	name, adapter, transport string
	files                    map[string][]byte
	link                     bool
	refused                  bool
}

func TestStartFirstSessionReadsEachAdaptersOwnRecord(t *testing.T) {
	old := startFirstSessionByPerson
	t.Cleanup(func() { startFirstSessionByPerson = old })
	startFirstSessionByPerson = func() bool { return false }
	acpRecord := []byte(`{"version":1,"sessionId":"sess-example-1"}`)
	cases := []startSessionCase{
		{name: "antigravity without a record", adapter: "antigravity", refused: true},
		{name: "antigravity with its ACP record", adapter: "antigravity", files: map[string][]byte{"acp-session.json": acpRecord}},
		{name: "antigravity with an unreadable record", adapter: "antigravity", files: map[string][]byte{"acp-session.json": []byte("{")}, refused: true},
		{name: "acp without a record", adapter: "acp", refused: true},
		{name: "acp with its ACP record", adapter: "acp", files: map[string][]byte{"acp-session.json": acpRecord}},
		{name: "acp with an unreadable record", adapter: "acp", files: map[string][]byte{"acp-session.json": []byte("{")}, refused: true},
		{name: "grok acp with its ACP record", adapter: "cursor", transport: config.CursorTransportACP, files: map[string][]byte{"acp-session.json": acpRecord}},
		{name: "grok acp with only stale print metadata", adapter: "cursor", transport: config.CursorTransportACP, files: map[string][]byte{"session": []byte("00000000-0000-4000-8000-000000000001\n")}, refused: true},
		{name: "grok print with its session", adapter: "cursor", files: map[string][]byte{"session": []byte("00000000-0000-4000-8000-000000000001\n")}},
		{name: "claude with control bytes in the session", adapter: "claude", files: map[string][]byte{"session": []byte("abc\x00def\n")}, refused: true},
		{name: "claude with a linked session", adapter: "claude", link: true, refused: true},
		{name: "grok print with a session that is not an ID", adapter: "cursor", files: map[string][]byte{"session": []byte("not an id\n")}, refused: true},
		{name: "claude with a linked primary folder", adapter: "claude", transport: "linked-primary", refused: true},
		{name: "claude with a linked state folder", adapter: "claude", transport: "linked-state", refused: true},
	}
	cases = append(cases,
		startSessionCase{name: "custom definition that resumes, without a session", adapter: config.CustomAdapter, transport: "resume", refused: true},
		startSessionCase{name: "custom definition that resumes, with its session", adapter: config.CustomAdapter, transport: "resume", files: map[string][]byte{"session": []byte("sess-example-1\n")}},
		startSessionCase{name: "custom definition that cannot resume", adapter: config.CustomAdapter},
	)
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			primary := filepath.Join(dir, "targets", state.Primary)
			if c.transport == "linked-primary" {
				real := filepath.Join(dir, "elsewhere")
				if err := os.MkdirAll(real, 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(real, "session"), []byte("00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(primary), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(real, primary); err != nil {
					t.Skip("symbolic links unavailable:", err)
				}
			} else if err := os.MkdirAll(primary, 0o700); err != nil {
				t.Fatal(err)
			}
			for name, b := range c.files {
				if err := os.WriteFile(filepath.Join(primary, name), b, 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if c.link {
				outside := filepath.Join(dir, "outside")
				if err := os.WriteFile(outside, []byte("00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(primary, "session")); err != nil {
					t.Skip("symbolic links unavailable:", err)
				}
			}
			stateDir := dir
			if c.transport == "linked-state" {
				if err := os.MkdirAll(filepath.Join(dir, "targets", state.Primary), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(dir, "targets", state.Primary, "session"), []byte("00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
					t.Fatal(err)
				}
				stateDir = filepath.Join(t.TempDir(), "state")
				if err := os.Symlink(dir, stateDir); err != nil {
					t.Skip("symbolic links unavailable:", err)
				}
			}
			cfg := &config.Config{}
			cfg.Loop.Name = "example-loop"
			cfg.Loop.StateDir = stateDir
			cfg.Loop.Agent.Adapter = c.adapter
			if c.adapter == "cursor" {
				cfg.Loop.Agent.Cursor = &config.Cursor{Transport: c.transport}
			}
			if c.adapter == config.CustomAdapter {
				cfg.Loop.Agent.Custom = &config.Custom{}
				cfg.Loop.Agent.Custom.Definition.Capabilities.ExactResume = c.transport == "resume"
			}
			p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName))
			if (p != "") != c.refused {
				t.Fatalf("refused %v, want %v: %s", p != "", c.refused, p)
			}
			if p != "" && !strings.Contains(p, "cooperative") {
				t.Fatalf("the refusal does not say the check is cooperative: %s", p)
			}
		})
	}
}

func TestStartFirstSessionAcceptsTheLongestSavedCustomID(t *testing.T) {
	old := startFirstSessionByPerson
	t.Cleanup(func() { startFirstSessionByPerson = old })
	startFirstSessionByPerson = func() bool { return false }
	for _, n := range []int{127, 128} {
		dir := t.TempDir()
		if err := runner.Dir(filepath.Join(dir, "targets", state.Primary)).SaveSession("s" + strings.Repeat("x", n-1)); err != nil {
			t.Fatal(err)
		}
		cfg := &config.Config{}
		cfg.Loop.Name = "example-loop"
		cfg.Loop.StateDir = dir
		cfg.Loop.Agent.Adapter = config.CustomAdapter
		cfg.Loop.Agent.Custom = &config.Custom{}
		cfg.Loop.Agent.Custom.Definition.Capabilities.ExactResume = true
		if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
			t.Fatalf("a saved %d-character ID is refused: %s", n, p)
		}
	}
	dir := t.TempDir()
	if err := runner.Dir(filepath.Join(dir, "targets", state.Primary)).SaveSession("s" + strings.Repeat("x", 128)); err != nil {
		t.Fatal(err)
	}
	cfg := &config.Config{}
	cfg.Loop.Name = "example-loop"
	cfg.Loop.StateDir = dir
	cfg.Loop.Agent.Adapter = config.CustomAdapter
	cfg.Loop.Agent.Custom = &config.Custom{}
	cfg.Loop.Agent.Custom.Definition.Capabilities.ExactResume = true
	if p := startFirstSessionProblem(cfg, filepath.Join(dir, config.FileName)); p == "" {
		t.Fatal("a 129-character ID, over the definition's rule, is accepted")
	}
}

func TestStartFirstSessionGuardIsThePersonCheck(t *testing.T) {
	if reflect.ValueOf(productionStartFirstSessionByPerson).Pointer() != reflect.ValueOf(startFirstSessionPersonCheck).Pointer() {
		t.Fatal("start's first-session guard is not startFirstSessionPersonCheck")
	}
}

func TestStartFirstSessionPersonCheckReadsTheMarkers(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example")
	if startFirstSessionPersonCheck() {
		t.Fatal("a session with a BB thread marker passes as a person")
	}
	if startReadsProcessAncestry("windows") || !startReadsProcessAncestry("linux") || !startReadsProcessAncestry("darwin") {
		t.Fatal("process ancestry is read only on darwin and linux")
	}
}
