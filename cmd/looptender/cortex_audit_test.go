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
	reply   string
	cost    float64
	prompts []string
}

func (s *auditStubJudge) Judge(_ context.Context, _, prompt string, _ float64) (turnaudit.Reply, error) {
	s.prompts = append(s.prompts, prompt)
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

	ids := strings.Split(stubTurnIDs(t, f, transcripts, now), ",")
	stub.reply = `[{"id":"` + ids[0] + `","correction":true,"claim":"Run the example review before merging.","cue":"why did you skip"},{"id":"` + ids[1] + `","correction":true,"claim":"Keep example notes short.","cue":"too long again"}]`
	code, out, errOut = runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts)
	if code != exitOK || errOut != "" {
		t.Fatalf("audit: %d %q", code, errOut)
	}
	if !strings.Contains(out, "scanned 4 turns") || !strings.Contains(out, "2 findings (0 commitments, 2 corrections), 1 caught by check-turn, misses 1") || !strings.Contains(out, "cost $0.0100 of $0.50") {
		t.Fatalf("summary %q", out)
	}
	if strings.Contains(stub.prompts[0], "please add the example endpoint") {
		t.Fatal("a turn with no cue must not be sent")
	}
	entries, err := os.ReadDir(filepath.Join(f.memoryDir, ".proposals", "turn-audit"))
	if err != nil || len(entries) != 3 {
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
	if strings.Join(notes, ",") != "example-note.md" {
		t.Fatalf("the audit must not write memory records: %v", notes)
	}

	code, out, _ = runAuditAt(now, "--since", "24h", "--project", f.repo, "--transcripts", transcripts, "--json")
	if code != exitOK || !strings.Contains(out, `"proposalsAlreadyPresent":2`) || !strings.Contains(out, `"proposalsWritten":0`) {
		t.Fatalf("rerun: %d %q", code, out)
	}

	for _, args := range [][]string{
		{},
		{"--since", "24h", "--max-cost-usd", "0"},
		{"--since", "24h", "--max-cost-usd", "50"},
		{"--since", "yesterday"},
		{"--since", "24h", "-c", "x.yaml", "--project", "y"},
	} {
		if code, _, _ := runAuditAt(now, args...); code != exitUsage {
			t.Fatalf("%v: want usage exit, got %d", args, code)
		}
	}
}

func stubTurnIDs(t *testing.T, f checkTurnFixture, transcripts string, now time.Time) string {
	t.Helper()
	turns := projectTurns([]string{transcripts}, now.Add(-24*time.Hour), f.memoryDir)
	if len(turns) != 4 {
		t.Fatalf("project turns %d", len(turns))
	}
	return turnaudit.TurnID(turns[1]) + "," + turnaudit.TurnID(turns[2])
}
