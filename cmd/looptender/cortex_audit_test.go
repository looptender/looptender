package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/turnaudit"
)

type auditStubJudge struct {
	reply      string
	coverReply string
	cost       float64
	prompts    []string
}

func (s *auditStubJudge) Judge(_ context.Context, system, prompt string, _ float64) (turnaudit.Reply, error) {
	s.prompts = append(s.prompts, prompt)
	if system == turnaudit.CoverageSystemPrompt {
		return turnaudit.Reply{Text: s.coverReply, CostUSD: s.cost}, nil
	}
	return turnaudit.Reply{Text: s.reply, CostUSD: s.cost}, nil
}

func writeAuditTranscript(t *testing.T, dir, cwd string, start time.Time, turns [][2]string) {
	t.Helper()
	var lines []string
	for i, tt := range turns {
		at := start.Add(time.Duration(i) * time.Hour)
		lines = append(lines,
			checkTurnLine(t, map[string]any{"type": "user", "sessionId": "example-session", "cwd": cwd, "timestamp": at.Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": tt[0]}}),
			checkTurnLine(t, map[string]any{"type": "assistant", "sessionId": "example-session", "cwd": cwd, "timestamp": at.Add(time.Minute).Format(time.RFC3339Nano), "message": map[string]any{"content": []any{map[string]any{"type": "text", "text": tt[1]}}}}),
		)
	}
	p := filepath.Join(dir, "example-project", "example-session.jsonl")
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func runAuditAt(now time.Time, args ...string) (int, string, string) {
	var out, errBuf bytes.Buffer
	code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errBuf}, append([]string{"audit", "turns"}, args...), func() time.Time { return now })
	return code, out.String(), errBuf.String()
}

func TestTurnAuditMemoryUnsupported(t *testing.T) {
	was, judge := turnAuditReadsMemory, newTurnAuditJudge
	t.Cleanup(func() { turnAuditReadsMemory, newTurnAuditJudge = was, judge })
	turnAuditReadsMemory = false
	stub := &auditStubJudge{cost: 0.01}
	newTurnAuditJudge = func(string) turnaudit.Judge { return stub }
	f := newCheckTurnFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-20 * time.Hour)
	f.touch(t, start.Add(-48*time.Hour))
	transcripts := t.TempDir()
	writeAuditTranscript(t, transcripts, f.repo, start, [][2]string{{"ugh the example notes are too long again", "Understood, I'll keep them short."}})
	if err := os.WriteFile(filepath.Join(f.memoryDir, "example-notes-length.md"), []byte("---\nname: example-notes-length\ndescription: Example notes stay short\n---\n\nKeep example notes short.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.touch(t, start.Add(-48*time.Hour))
	turns := projectTurns([]string{transcripts}, now.Add(-24*time.Hour), now, f.memoryDir)
	if len(turns) != 1 {
		t.Fatalf("project turns %d", len(turns))
	}
	stub.reply = `[{"id":"` + turnaudit.TurnID(turns[0]) + `","correction":true,"standing":true,"claim":"Keep example notes short.","cue":"too long again"}]`
	stub.coverReply = `[{"id":"1","covered":true,"path":"example-notes-length.md"}]`
	calls := len(stub.prompts)
	code, out, errOut := runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts, "--no-write", "--json")
	var rep turnAuditReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("%d %q %q: %v", code, out, errOut, err)
	}
	if code != exitOK || !strings.Contains(errOut, "not supported on Windows") || !rep.Summary.MemoryCheckFailed || rep.Summary.Covered != 0 || rep.Summary.Unsaved != 1 || len(stub.prompts) != calls+1 {
		t.Fatalf("%d %q %+v, %d calls", code, errOut, rep.Summary, len(stub.prompts)-calls)
	}
}

func TestCortexAuditTurns(t *testing.T) {
	f := newCheckTurnFixture(t)
	now := time.Now().UTC().Truncate(time.Second)
	start := now.Add(-20 * time.Hour)
	f.touch(t, start.Add(-48*time.Hour))
	transcripts := t.TempDir()
	writeAuditTranscript(t, transcripts, f.repo, start, [][2]string{
		{"please add the example endpoint", "Added it; the tests pass."},
		{"why did you skip the example review", "Sorry, rerunning it now."},
		{"ugh the example notes are too long again", "Understood, I'll keep them short."},
		{"thanks", "From now on I'll run the example linter before every push."},
	})
	writeAuditTranscript(t, filepath.Join(transcripts, "other"), t.TempDir(), start, [][2]string{{"why did you do that", "Sorry."}})

	stub := &auditStubJudge{cost: 0.01}
	old := newTurnAuditJudge
	newTurnAuditJudge = func(string) turnaudit.Judge { return stub }
	defer func() { newTurnAuditJudge = old }()

	code, out, errOut := runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts, "--dry-run", "--json")
	if code != exitOK || errOut != "" {
		t.Fatalf("dry run: %d %q", code, errOut)
	}
	var rep turnAuditReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if !rep.DryRun || rep.Summary.TurnsScanned != 4 || rep.Summary.TurnsSelected != 3 || rep.Summary.BytesSelected == 0 || rep.Summary.TurnsSent != 0 || len(stub.prompts) != 0 {
		t.Fatalf("dry run report %+v prompts %d", rep.Summary, len(stub.prompts))
	}
	if _, err := os.Stat(filepath.Join(f.memoryDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatal("a dry run must write nothing")
	}

	code, out, errOut = runAuditAt(now, "--since", "24h", "--until", now.Add(-18*time.Hour-30*time.Minute).Format(time.RFC3339), "--project", f.repo, "--transcripts", transcripts, "--dry-run", "--json")
	if code != exitOK || errOut != "" || !strings.Contains(out, `"turnsScanned":2`) {
		t.Fatalf("until: %d %q %q", code, out, errOut)
	}

	if !turnAuditReadsMemory {
		t.Skip("documented in docs/cortex-audit-turns.md: comparing findings with project memory is not supported on Windows")
	}
	note := filepath.Join(f.memoryDir, "example-notes-length.md")
	if err := os.WriteFile(note, []byte("---\nname: example-notes-length\ndescription: Example notes stay short\n---\n\nKeep example notes to three lines.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	ids := strings.Split(stubTurnIDs(t, f, transcripts, now), ",")
	stub.reply = `[{"id":"` + ids[0] + `","correction":true,"standing":true,"claim":"Run the example review before merging.","cue":"why did you skip"},` +
		`{"id":"` + ids[1] + `","correction":true,"standing":true,"claim":"Keep example notes short.","cue":"too long again"},` +
		`{"id":"` + ids[2] + `","commitment":true,"standing":false,"claim":"Run the example linter.","cue":"From now on"}]`
	stub.coverReply = `[{"id":"1","covered":true,"path":"example-notes-length.md"}]`
	code, out, errOut = runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts, "--no-write")
	if code != exitOK || errOut != "" || !strings.Contains(out, "in memory: example-notes-length.md") || !strings.Contains(out, "one-off") {
		t.Fatalf("no-write: %d %q %q", code, out, errOut)
	}
	if _, err := os.Stat(filepath.Join(f.memoryDir, ".proposals")); !os.IsNotExist(err) {
		t.Fatal("--no-write must write nothing")
	}
	code, out, errOut = runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts)
	if code != exitOK || errOut != "" {
		t.Fatalf("audit: %d %q", code, errOut)
	}
	if !strings.Contains(out, "scanned 4 turns") || !strings.Contains(out, "3 findings (1 commitments, 2 corrections), 1 one-off, 1 already in memory, 1 unsaved: 1 caught by check-turn, misses 0, miss rate 0%") || !strings.Contains(out, "in 2 calls") || !strings.Contains(out, "cost $0.0200 of $0.50") {
		t.Fatalf("summary %q", out)
	}
	if strings.Contains(stub.prompts[0], "please add the example endpoint") {
		t.Fatal("a turn with no cue must not be sent")
	}
	entries, err := os.ReadDir(filepath.Join(f.memoryDir, ".proposals", "turn-audit"))
	if err != nil || len(entries) != 2 {
		t.Fatalf("proposals: %v %d", err, len(entries))
	}
	var notes []string
	if err := filepath.WalkDir(f.memoryDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !strings.Contains(p, ".proposals") {
			notes = append(notes, filepath.Base(p))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(notes, ",") != "example-note.md,example-notes-length.md" {
		t.Fatalf("the audit must not write memory records: %v", notes)
	}

	code, out, _ = runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts, "--json")
	if code != exitOK || !strings.Contains(out, `"proposalsAlreadyPresent":1`) || !strings.Contains(out, `"proposalsWritten":0`) {
		t.Fatalf("rerun: %d %q", code, out)
	}

	for _, args := range [][]string{
		{},
		{"--since", "24h", "--max-cost-usd", "0"},
		{"--since", "24h", "--max-cost-usd", "50"},
		{"--since", "yesterday"},
		{"--since", "24h", "-c", "x.yaml", "--project", "y"},
		{"--since", "24h", "--dry-run", "--no-write"},
		{"--since", "2h", "--until", now.Add(-3 * time.Hour).Format(time.RFC3339)},
		{"--since", "24h", "--until", "tomorrow"},
	} {
		if code, _, _ := runAuditAt(now, args...); code != exitUsage {
			t.Fatalf("%v: want usage exit, got %d", args, code)
		}
	}
}

func stubTurnIDs(t *testing.T, f checkTurnFixture, transcripts string, now time.Time) string {
	t.Helper()
	turns := projectTurns([]string{transcripts}, now.Add(-24*time.Hour), now, f.memoryDir)
	if len(turns) != 4 {
		t.Fatalf("project turns %d", len(turns))
	}
	return turnaudit.TurnID(turns[1]) + "," + turnaudit.TurnID(turns[2]) + "," + turnaudit.TurnID(turns[3])
}
