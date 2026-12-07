package turnaudit

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/turncheck"
)

var day = time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)

func turn(hour int, person, assistant string, writes ...string) turncheck.RecordedTurn {
	start := day.Add(time.Duration(hour) * time.Hour)
	return turncheck.RecordedTurn{SessionID: "example-session", Cwd: "/example/repo", Start: start, End: start.Add(time.Minute), Person: person, Assistant: assistant, Writes: writes}
}

func TestSelect(t *testing.T) {
	mem := "/example/memory"
	turns := []turncheck.RecordedTurn{
		turn(-1, "why did you do that", "Done."),
		turn(1, "please add the example endpoint", "Added it and the tests pass."),
		turn(2, "why did you skip the example review", "Sorry, rerunning it now."),
		turn(3, "ok", "From now on I'll run the example linter first."),
		turn(4, "you forgot the example changelog", "Fixed.", "/example/memory/lesson.md"),
		turn(5, "stop asking me to run the example server", "Understood."),
		turn(6, "stop asking me to run the example server", "Understood."),
		turn(7, "nice work", "I'll keep an eye on the example job tonight."),
	}
	turns[6].Start = turns[5].Start
	times := MemoryTimes{day.Add(5*time.Hour + 30*time.Second)}
	sel := Select(turns, day, []string{mem}, times)
	if sel.Scanned != 6 {
		t.Fatalf("scanned %d, want 6 (one before since, one duplicate)", sel.Scanned)
	}
	if sel.Unchanged != 4 {
		t.Fatalf("unchanged %d, want 4 (one tool write, one modified file)", sel.Unchanged)
	}
	var got []string
	for _, c := range sel.Candidates {
		got = append(got, c.Start.Format("15"))
	}
	if strings.Join(got, ",") != "02,03,07" {
		t.Fatalf("candidates %v", got)
	}
	c := sel.Candidates[0]
	if !c.CorrectionPossible || len(c.CaughtCorrections) != 1 || c.Assistant != "" {
		t.Fatalf("correction candidate %+v", c)
	}
	if c := sel.Candidates[1]; !c.CommitmentPossible || len(c.CaughtCommitments) != 1 {
		t.Fatalf("commitment candidate %+v", c)
	}
	if c := sel.Candidates[2]; !c.CommitmentPossible || len(c.CaughtCommitments) != 0 {
		t.Fatalf("future-tense candidate %+v", c)
	}
}

func TestMemoryTimesAndProposalsSkipped(t *testing.T) {
	dir := t.TempDir()
	note := filepath.Join(dir, "note.md")
	own := filepath.Join(ProposalsRoot(dir), "x.md")
	for _, p := range []string{note, own} {
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("example"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	at := day.Add(3 * time.Hour)
	for _, p := range []string{dir, filepath.Join(dir, ".proposals"), ProposalsRoot(dir), note} {
		if err := os.Chtimes(p, day, day); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(own, at, at); err != nil {
		t.Fatal(err)
	}
	times := ScanMemoryTimes([]string{dir})
	if times.ChangedWithin(at.Add(-time.Minute), at.Add(time.Minute)) {
		t.Fatal("the audit's own proposals must not count as a memory change")
	}
	if err := os.Chtimes(note, at, at); err != nil {
		t.Fatal(err)
	}
	times = ScanMemoryTimes([]string{dir})
	if !times.ChangedWithin(at.Add(-time.Minute), at) || times.ChangedWithin(at.Add(time.Minute), at.Add(time.Hour)) {
		t.Fatal("window check")
	}
}

type stubJudge struct {
	costs   []float64
	replies []string
	errs    []error
	calls   int
	prompts []string
	budgets []float64
}

func (s *stubJudge) Judge(_ context.Context, system, prompt string, budget float64) (Reply, error) {
	i := s.calls
	s.calls++
	s.prompts = append(s.prompts, prompt)
	s.budgets = append(s.budgets, budget)
	r := Reply{Text: "[]", CostUSD: 0.01}
	if i < len(s.replies) {
		r.Text = s.replies[i]
	}
	if i < len(s.costs) {
		r.CostUSD = s.costs[i]
	}
	var err error
	if i < len(s.errs) {
		err = s.errs[i]
	}
	return r, err
}

func candidates(n int) []Candidate {
	out := make([]Candidate, n)
	for i := range out {
		out[i] = Candidate{ID: string(rune('a'+i%26)) + strings.Repeat("x", i/26), Start: day.Add(time.Duration(i) * time.Minute), Person: "why did you skip the example step", CorrectionPossible: true}
	}
	return out
}

func TestRunFindingsAndMisses(t *testing.T) {
	cs := []Candidate{
		{ID: "a1", SessionID: "s", Start: day, Person: "why did you skip the example review", CaughtCorrections: []string{"why did you"}},
		{ID: "b2", SessionID: "s", Start: day.Add(time.Hour), Person: "ugh, the example notes are too long again", Assistant: "I'll keep them short in every reply."},
		{ID: "c3", SessionID: "s", Start: day.Add(2 * time.Hour), Person: "ok", Assistant: "I'll rerun it."},
	}
	j := &stubJudge{replies: []string{"Here you go:\n```json\n[{\"id\":\"a1\",\"correction\":true,\"claim\":\"Run the example review before merging.\",\"cue\":\"why did you skip\"},{\"id\":\"b2\",\"commitment\":true,\"correction\":true,\"claim\":\"Keep example notes short.\",\"cue\":\"too long again\"},{\"id\":\"zz\",\"correction\":true}]\n```"}}
	out := Run(context.Background(), j, cs, 0.5)
	if out.TurnsSent != 3 || out.Calls != 1 || len(out.Findings) != 3 {
		t.Fatalf("outcome %+v", out)
	}
	s := Summarize(day, day, Selection{Scanned: 10, Unchanged: 5, Candidates: cs}, out, 0.5)
	if s.Findings != 3 || s.Commitments != 1 || s.Corrections != 2 || s.CaughtByCheck != 1 || s.Misses != 2 {
		t.Fatalf("summary %+v", s)
	}
	if !strings.Contains(s.Line(), "misses 2") || !strings.Contains(s.Line(), "scanned 10 turns") {
		t.Fatalf("line %q", s.Line())
	}
	if !strings.Contains(j.prompts[0], `<turn id="b2">`) || !strings.Contains(j.prompts[0], "<agent>") {
		t.Fatalf("prompt %q", j.prompts[0])
	}
}

func TestRunEnforcesCostCap(t *testing.T) {
	cs := candidates(40)
	j := &stubJudge{costs: []float64{0.05, 0.05, 0.05, 0.05}}
	out := Run(context.Background(), j, cs, 0.5)
	if out.StoppedAtCap || j.calls != 4 || out.TurnsSent != 40 {
		t.Fatalf("under the cap: calls %d %+v", j.calls, out)
	}
	if j.budgets[0] != 0.5 || j.budgets[1] < 0.449 || j.budgets[1] > 0.451 {
		t.Fatalf("budgets %v", j.budgets)
	}

	j = &stubJudge{costs: []float64{0.2, 0.2, 0.2, 0.2}}
	out = Run(context.Background(), j, cs, 0.5)
	if !out.StoppedAtCap || j.calls != 1 || out.TurnsSent != firstBatchTurns || out.CostUSD > 0.5 {
		t.Fatalf("estimated next batch over the cap must stop: calls %d %+v", j.calls, out)
	}

	j = &stubJudge{costs: []float64{0.6}}
	out = Run(context.Background(), j, cs, 0.5)
	if j.calls != 1 || !out.StoppedAtCap {
		t.Fatalf("overspent first call must stop: calls %d %+v", j.calls, out)
	}
}

func TestRunStopsOnFreeFailure(t *testing.T) {
	j := &stubJudge{costs: []float64{0, 0}, errs: []error{errors.New("claude is not on PATH")}}
	out := Run(context.Background(), j, candidates(30), 0.5)
	if j.calls != 1 || out.FailedCalls != 1 || out.TurnsSent != 0 {
		t.Fatalf("free failure: calls %d %+v", j.calls, out)
	}
	j = &stubJudge{replies: []string{"not json", "[]"}}
	out = Run(context.Background(), j, candidates(10), 0.5)
	if out.FailedCalls != 1 || j.calls != 2 || len(out.Findings) != 0 {
		t.Fatalf("bad reply: %+v", out)
	}
}

func TestWriteProposalsIdempotent(t *testing.T) {
	dir := t.TempDir()
	fs := []Finding{{TurnID: "abc123", SessionID: "example-session", Start: "2030-01-02T03:04:05Z", Kind: KindCorrection, Claim: "Run the example review before merging.", Cue: "why did you skip"}}
	w, e, err := WriteProposals(dir, fs)
	if err != nil || w != 1 || e != 0 {
		t.Fatalf("first write %d %d %v", w, e, err)
	}
	b, err := os.ReadFile(fs[0].Proposal)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"type: proposal", "kind: correction", "caughtByCheckTurn: false", "Run the example review before merging.", "does not cover this wording"} {
		if !strings.Contains(string(b), want) {
			t.Fatalf("proposal lacks %q:\n%s", want, b)
		}
	}
	if !strings.HasPrefix(fs[0].Proposal, filepath.Join(dir, ".proposals", "turn-audit")) {
		t.Fatalf("proposal path %s", fs[0].Proposal)
	}
	w, e, err = WriteProposals(dir, fs)
	if err != nil || w != 0 || e != 1 {
		t.Fatalf("second write %d %d %v", w, e, err)
	}
	if err := AppendRunLog(dir, Summary{Misses: 1}); err != nil {
		t.Fatal(err)
	}
	b, err = os.ReadFile(filepath.Join(ProposalsRoot(dir), "runs.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var s Summary
	if err := json.Unmarshal(b, &s); err != nil || s.Misses != 1 {
		t.Fatalf("run log %q %v", b, err)
	}
}
