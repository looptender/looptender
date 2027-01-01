package testsessionpipe

import (
	"bufio"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testexec"
)

const StandInHarness = "codex"

const standInPackage = "github.com/looptender/looptender/internal/testsessionpipe/standin"

type Received struct {
	Thread string   `json:"thread"`
	Prompt string   `json:"prompt"`
	Args   []string `json:"args"`
}

type StandIn struct {
	t       testing.TB
	program string
	rollout string
}

func BuildStandIn(t testing.TB) *StandIn {
	t.Helper()
	dir, err := testexec.NewDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program, err := dir.Build("codex", standInPackage, os.Environ(), "--version")
	if err != nil {
		t.Fatal(err)
	}
	return &StandIn{t: t, program: program}
}

func (s *StandIn) Join(l *Lab) {
	s.t.Helper()
	if l.Harness != StandInHarness {
		s.t.Fatalf("the stand-in agent answers as %s, and this lab's session is a %s one", StandInHarness, l.Harness)
	}
	l.env = append(l.env, "SESSIONPIPE_CODEX="+s.program)
	day := filepath.Join(l.Home, ".codex", "sessions", "2026", "01", "02")
	if err := os.MkdirAll(day, 0o700); err != nil {
		s.t.Fatal(err)
	}
	meta, err := json.Marshal(map[string]any{
		"timestamp": "2026-01-02T10:00:00.000Z",
		"type":      "session_meta",
		"payload":   map[string]any{"id": l.ID, "cwd": l.Work, "cli_version": "0.170.0"},
	})
	if err != nil {
		s.t.Fatal(err)
	}
	s.rollout = filepath.Join(day, "rollout-2026-01-02T10-00-00-"+l.ID+".jsonl")
	if err := os.WriteFile(s.rollout, append(meta, '\n'), 0o600); err != nil {
		s.t.Fatal(err)
	}
	s.LastWritten(time.Now().Add(-time.Hour))
}

func (s *StandIn) LastWritten(at time.Time) {
	s.t.Helper()
	if err := os.Chtimes(s.rollout, at, at); err != nil {
		s.t.Fatal(err)
	}
}

func (s *StandIn) Received() []Received {
	s.t.Helper()
	f, err := os.Open(filepath.Join(filepath.Dir(s.program), "received.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		s.t.Fatal(err)
	}
	defer f.Close()
	var all []Received
	lines := bufio.NewScanner(f)
	lines.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for lines.Scan() {
		var r Received
		if err := json.Unmarshal(lines.Bytes(), &r); err != nil {
			s.t.Fatalf("the stand-in agent's record has a line that is not JSON: %v", err)
		}
		all = append(all, r)
	}
	return all
}
