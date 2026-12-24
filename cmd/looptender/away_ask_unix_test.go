//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexjournal"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/reply"
)

const exampleQuestion = "Should the fictional banner be teal?\nThe default is grey."

func (f *awayFixture) ask(t *testing.T, text string) (int, string, string) {
	t.Helper()
	path := filepath.Join(f.dir, "question.txt")
	write(t, path, text, 0o600)
	return f.cmd("away", "ask", "--question-file", path, "-c", f.cfg)
}

func fileTree(t *testing.T, root string, skip ...string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		for _, s := range skip {
			if p == s {
				if d.IsDir() {
					return filepath.SkipDir
				}
				return nil
			}
		}
		if d.Type().IsRegular() {
			data, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			b.WriteString(p + "\x00" + string(data) + "\x00")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func TestAwayAskQueuesWithoutHoldingWakingOrPushing(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	for _, kind := range []string{"", control.QuestionRefused, control.QuestionRestricted} {
		if _, err := control.Update(f.stateDir, func(c *control.File) {
			c.AwaitingUser, c.Question = kind != "", nil
			if kind != "" {
				c.Question = &control.Question{Kind: kind}
			}
		}); err != nil {
			t.Fatal(err)
		}
		question := filepath.Join(f.dir, "question.txt")
		before, pushes := fileTree(t, f.dir, f.awayDir, question), len(f.pushes())
		code, out, errs := f.ask(t, exampleQuestion+" "+kind)
		if code != exitOK || !strings.Contains(out, "Nothing is held, woken or pushed") || strings.Contains(out, "teal") {
			t.Fatalf("ask = %d %s %s", code, out, errs)
		}
		if after := fileTree(t, f.dir, f.awayDir, question); after != before {
			t.Fatalf("hold %q: asking changed a file outside the away folder", kind)
		}
		if len(f.pushes()) != pushes {
			t.Fatal("asking pushed something")
		}
	}
	code, out, _ := f.ask(t, exampleQuestion+" ")
	if q, _ := away.Questions(f.awayDir, f.record(t).ID); code != exitOK || !strings.HasPrefix(out, "already queued") || len(q) != 3 {
		t.Fatalf("the same question twice = %d %s, %d queued", code, out, len(q))
	}
}

func TestAwayAskRefusals(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	if code, _, errs := f.ask(t, exampleQuestion); code != exitFailed || !strings.Contains(errs, "no away state covers this loop") {
		t.Fatalf("nobody away = %d %s", code, errs)
	}
	f.afk(t)
	plain, link, fifo, folder := filepath.Join(f.dir, "plain.txt"), filepath.Join(f.dir, "link.txt"), filepath.Join(f.dir, "fifo.txt"), filepath.Join(f.dir, "folder.txt")
	write(t, plain, exampleQuestion, 0o600)
	if err := os.Symlink(plain, link); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{link, fifo, folder, filepath.Join(f.dir, "absent.txt")} {
		if code, _, errs := f.cmd("away", "ask", "--question-file", p, "-c", f.cfg); code != exitFailed || !strings.Contains(errs, "must be a plain file") {
			t.Fatalf("%s = %d %s", filepath.Base(p), code, errs)
		}
	}
	for text, want := range map[string]string{
		strings.Repeat("a", away.MaxQuestionBytes+1): "1 to 8192 bytes",
		strings.Repeat("a", away.MaxQuestionBytes*3): "1 to 8192 bytes",
		" \n":                  "1 to 8192 bytes",
		"clear \x1b[2J screen": "control character",
		"turn \u202e around":   "invisible formatting character",
	} {
		if code, _, errs := f.ask(t, text); code != exitFailed || !strings.Contains(errs, want) {
			t.Fatalf("%.20q = %d %s", text, code, errs)
		}
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", filepath.Join(f.dir, "another-loop"))
	if code, _, errs := f.ask(t, exampleQuestion); code != exitFailed || !strings.Contains(errs, "only the loop's own session") {
		t.Fatalf("another loop's session = %d %s", code, errs)
	}
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", f.stateDir)
	if q, _ := away.Questions(f.awayDir, f.record(t).ID); len(q) != 0 {
		t.Fatalf("a refused question was queued: %+v", q)
	}
	if code, _, errs := f.ask(t, exampleQuestion); code != exitOK {
		t.Fatalf("the loop's own session = %d %s", code, errs)
	}
	f.cmd("back")
	if code, _, errs := f.ask(t, "Another fictional question?"); code != exitFailed || !strings.Contains(errs, "no away state covers") {
		t.Fatalf("after back = %d %s", code, errs)
	}
}

func TestQueuedQuestionsShowTheirTextToThePersonOnly(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t)
	if code, _, errs := f.ask(t, exampleQuestion); code != exitOK {
		t.Fatal(errs)
	}
	s := f.summary(t)
	if s.AllClear || s.Counts.NeedsYou != 1 || len(s.Questions) != 1 || s.Questions[0].Text != exampleQuestion {
		t.Fatalf("summary = %+v", s)
	}
	awayByPerson = func() bool { return false }
	_, out, _ := f.cmd("away", "summary")
	if !strings.HasPrefix(out, "device: example-device\n") {
		t.Fatalf("the summary does not name the device:\n%s", out)
	}
	_, doc, _ := f.cmd("away", "summary", "--json")
	if strings.Contains(out+doc, "teal") || !strings.Contains(out, "shown to the person only") || !strings.Contains(out, "example-loop asks") {
		t.Fatalf("an agent's summary = %s %s", out, doc)
	}
	awayByPerson = func() bool { return true }
	f.digestAt(t, 2*time.Hour)
	for _, p := range f.pushes() {
		if strings.Contains(p, "teal") || strings.Contains(p, "example-loop") {
			t.Fatalf("a push carried the question: %s", p)
		}
	}
	if d := f.digests(); len(d) != 1 || !strings.Contains(d[0], "1 need you") {
		t.Fatalf("digest = %q", d)
	}
	_, out, _ = f.cmd("back")
	for _, want := range []string{"1 need you", "Needs you\n  example-loop asks (", "    | Should the fictional banner be teal?\n    | The default is grey.\n", "answer it: looptender reply --loop 'example-loop'"} {
		if !strings.Contains(out, want) {
			t.Fatalf("back lacks %q:\n%s", want, out)
		}
	}
	queued, _ := away.Questions(f.awayDir, f.record(t).ID)
	write(t, away.QuestionPath(f.awayDir, queued[0]), "Swapped fictional text", 0o600)
	if _, out, _ := f.cmd("away", "summary"); strings.Contains(out, "Swapped") || !strings.Contains(out, "(text unreadable)") {
		t.Fatalf("a changed text file is shown:\n%s", out)
	}
}

func TestStudioServesQuestionTextToThePersonWithIdentifiersOnly(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t)
	if code, _, errs := s.ask(t, exampleQuestion); code != exitOK {
		t.Fatal(errs)
	}
	mem := s.cortexMemory(t, "example-app", s.repo)
	id := s.record(t).ID
	by := cortexjournal.By{Kind: cortexjournal.ByLoop, Loop: "example-loop"}
	journal, _, err := cortexjournal.Append(nil,
		cortexjournal.Entry{Op: cortexjournal.OpDecision, File: "decisions/during.md", After: "a", Time: awayT0.Add(time.Hour), By: by, Away: id},
		cortexjournal.Entry{Op: cortexjournal.OpDecision, File: "decisions/late.md", After: "b", Time: awayT0.Add(3 * time.Hour), By: by, Away: id})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(mem, cortexjournal.Path), string(journal), 0o600)
	awayNow = func() time.Time { return awayT0.Add(2 * time.Hour) }
	s.cmd("back")
	awayNow = func() time.Time { return awayT0.Add(4 * time.Hour) }
	if full := s.summary(t); len(full.Questions) != 1 || len(full.Decisions) != 2 || full.Counts.Delegated != 1 || full.Counts.AfterReturn != 1 {
		t.Fatalf("local summary = %+v", full)
	}
	served := func(identifiers bool) (away.Summary, string) {
		doc, raw := s.doc(t, identifiers)
		if doc.Summary == nil || len(doc.Summary.Questions) != 1 || doc.Summary.AllClear || doc.Summary.Counts.NeedsYou != 1 || doc.Summary.Counts.Questions != 1 {
			t.Fatalf("a waiting question is missing or reads as clear: %s", raw)
		}
		if q := doc.Summary.Questions[0]; (q.Text == "") == (q.Withheld == "") {
			t.Fatalf("text and withheld must never both be set or both be missing: %+v", q)
		}
		return *doc.Summary, string(raw)
	}
	sum, _ := served(true)
	if q := sum.Questions[0]; q.Text != exampleQuestion {
		t.Fatalf("the person was not shown the text: %+v", q)
	}
	if d := sum.Decisions; len(d) != 2 || sum.Counts.Decided != 1 || sum.Counts.Delegated != 1 || sum.Counts.AfterReturn != 1 || !d[0].AfterReturn || d[0].Away != id || d[1].AfterReturn || d[1].Away != id {
		t.Fatalf("decisions = %+v %+v", d, sum.Counts)
	}
	if sum, raw := served(false); sum.Questions[0].Withheld != awayTextHidden || strings.Contains(raw, "teal") || strings.Contains(raw, "decisions/") {
		t.Fatalf("without identifiers: %s", raw)
	}
	write(t, away.QuestionPath(s.awayDir, away.Question{ID: id, Question: sum.Questions[0].Question}), "a changed teal text", 0o600)
	if sum, raw := served(true); sum.Questions[0].Withheld != awayTextUnread || strings.Contains(raw, "teal") {
		t.Fatalf("a changed text was served: %s", raw)
	}
	write(t, away.QuestionPath(s.awayDir, away.Question{ID: id, Question: sum.Questions[0].Question}), exampleQuestion, 0o600)
	s.w.h.changes.controlsOnly = true
	for _, identifiers := range []bool{true, false} {
		if sum, raw := served(identifiers); sum.Questions[0].Withheld != awayTextPersons || strings.Contains(raw, "teal") {
			t.Fatalf("a controls-only panel was shown the text: %s", raw)
		}
	}
}

func (f *awayFixture) answer(text string) (int, string, string) {
	old := replyStdin
	replyStdin = strings.NewReader(text)
	defer func() { replyStdin = old }()
	return f.cmd("reply", "--loop", "example-loop")
}

func TestReplyAnswersAQueuedQuestionThroughTheUnchangedPath(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	asPerson(t)
	withReplyChain(t, false)
	f.afk(t)
	if code, _, errs := f.ask(t, exampleQuestion); code != exitOK {
		t.Fatal(errs)
	}
	f.cmd("back")
	if _, err := control.Update(f.stateDir, func(c *control.File) { c.Enabled = true }); err != nil {
		t.Fatal(err)
	}
	before, _ := os.ReadFile(filepath.Join(f.stateDir, "control.json"))
	code, out, errs := f.answer("Teal, as you asked.")
	if code != exitOK || !strings.Contains(out, "It goes on the next check") {
		t.Fatalf("reply to a loop that is not held = %d %s %s", code, out, errs)
	}
	if got := storedReplies(t, f.stateDir); len(got) != 1 || got[0].Status != reply.Pending || got[0].Text != "Teal, as you asked." {
		t.Fatalf("stored = %+v", got)
	}
	if after, _ := os.ReadFile(filepath.Join(f.stateDir, "control.json")); !bytes.Equal(before, after) {
		t.Fatal("replying changed the control record")
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	if code, _, errs := f.answer("Forged."); code != exitFailed || !strings.Contains(errs, "a reply is a person's") {
		t.Fatalf("an agent's reply = %d %s", code, errs)
	}
}

func (f *awayFixture) decide(t *testing.T, at time.Duration, args ...string) (int, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errb}, append([]string{"decision", "add", "--one-off"}, args...), func() time.Time { return awayT0.Add(at) })
	return code, errb.String()
}

func TestDecisionUnderAnAwayID(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t, "--for", "3h")
	id := f.record(t).ID
	mem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-app", f.repo))
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(f.dir, "example-other")
	if err := os.MkdirAll(filepath.Join(other, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	otherMem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-other", other))
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name string
		args []string
		want string
	}{
		{"unknown id", []string{"--memory", mem, "--loop", "example-loop", "--away", "aw-0000", "--text", "x"}, "away_unknown"},
		{"malformed id", []string{"--memory", mem, "--loop", "example-loop", "--away", "today", "--text", "x"}, "away_unknown"},
		{"empty id", []string{"--memory", mem, "--loop", "example-loop", "--away", "", "--text", "x"}, "away_unknown"},
		{"another project's memory", []string{"--memory", otherMem, "--loop", "example-loop", "--away", id, "--text", "x"}, "away_out_of_scope"},
		{"a loop out of scope", []string{"--memory", mem, "--loop", "example-stranger", "--away", id, "--text", "x"}, "away_out_of_scope"},
	} {
		if code, errs := f.decide(t, time.Hour, c.args...); code == exitOK || !strings.Contains(errs, c.want) {
			t.Errorf("%s = %d %s", c.name, code, errs)
		}
	}
	for _, m := range []string{mem, otherMem} {
		if _, err := os.Lstat(filepath.Join(m, cortexjournal.Path)); !os.IsNotExist(err) {
			t.Fatalf("a refused decision was written: %v", err)
		}
	}
	for _, d := range []struct {
		at   time.Duration
		args []string
	}{
		{time.Hour, []string{"--away", id, "--text", "Ship the fictional banner."}},
		{2 * time.Hour, []string{"--text", "Rerun the fictional check."}},
		{4 * time.Hour, []string{"--away", id, "--text", "Decided a little late."}},
	} {
		if code, errs := f.decide(t, d.at, append([]string{"--memory", mem, "--loop", "example-loop"}, d.args...)...); code != exitOK {
			t.Fatalf("%v = %d %s", d.args, code, errs)
		}
	}
	awayNow = func() time.Time { return awayT0.Add(5 * time.Hour) }
	f.cmd("back")
	s := f.summary(t)
	if s.Counts.Decided != 2 || s.Counts.Delegated != 1 || s.Counts.AfterReturn != 1 || len(s.Decisions) != 3 || !s.Decisions[0].AfterReturn || s.Decisions[1].Away != "" || s.Decisions[2].Away != id {
		t.Fatalf("decisions = %+v counts %+v", s.Decisions, s.Counts)
	}
	if _, out, _ := f.cmd("away", "summary"); !strings.Contains(out, "under "+id+", after return)") || !strings.Contains(out, "2 decided") {
		t.Fatalf("summary:\n%s", out)
	}
}

func TestStudioNeverServesQuestionTextToAnAgentsSession(t *testing.T) {
	s := newStudioAwayWorld(t, true, false, studioFakePresence{})
	s.afk(t)
	if code, _, errs := s.ask(t, exampleQuestion); code != exitOK {
		t.Fatal(errs)
	}
	for _, identifiers := range []bool{true, false} {
		doc, raw := s.doc(t, identifiers)
		if doc.Summary == nil || len(doc.Summary.Questions) != 1 || doc.Summary.Questions[0].Withheld != awayTextPersons || strings.Contains(string(raw), "teal") {
			t.Fatalf("identifiers %v: %s", identifiers, raw)
		}
	}
}

func TestADecisionUnderAnUncheckableAbsenceIsNotCalledOutOfScope(t *testing.T) {
	for name, pathOf := range map[string]func(f *awayFixture) string{
		"the loop registry": func(*awayFixture) string {
			dir, err := registryDirectory("")
			if err != nil {
				t.Fatal(err)
			}
			return filepath.Join(dir, registry.FileName)
		},
		"the loop's configuration": func(f *awayFixture) string { return f.cfg },
		"the away records":         func(f *awayFixture) string { return filepath.Join(f.awayDir, away.HistoryName) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newAwayFixture(t, awayT0)
			f.afk(t, "--for", "3h")
			id := f.record(t).ID
			mem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-app", f.repo))
			if err != nil {
				t.Fatal(err)
			}
			path := pathOf(f)
			if err := os.RemoveAll(path); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(path, 0o700); err != nil {
				t.Fatal(err)
			}
			if code, errs := f.decide(t, time.Hour, "--memory", mem, "--loop", "example-loop", "--away", id, "--text", "x"); code == exitOK || !strings.Contains(errs, "away_unchecked") || strings.Contains(errs, "away_out_of_scope") {
				t.Fatalf("decide = %d %s", code, errs)
			}
		})
	}
}

func TestTheSummaryPrintsNoControlCharacters(t *testing.T) {
	out := awaySummaryText(away.Summary{Level: away.Quiet, Ongoing: true, Decisions: []away.DecisionRow{{Loop: "example-loop", File: "a\x1b[2J\nb\u009bc.md", By: "agent\r"}}})
	if strings.ContainsAny(out, "\x1b\r\u009b") || strings.Contains(out, "\nb") {
		t.Fatalf("summary = %q", out)
	}
}

func (f *awayFixture) decideOut(t *testing.T, at time.Duration, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errb}, append([]string{"decision", "add", "--one-off"}, args...), func() time.Time { return awayT0.Add(at) })
	return code, out.String(), errb.String()
}

func TestADecisionUnderAnEndedAbsenceSaysThePersonIsBack(t *testing.T) {
	stamp := func(d time.Duration) string { return awayT0.Add(d).Local().Format("2006-01-02 15:04") }
	f := newAwayFixture(t, awayT0)
	f.afk(t, "--for", "3h")
	id := f.record(t).ID
	mem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-app", f.repo))
	if err != nil {
		t.Fatal(err)
	}
	base := []string{"--memory", mem, "--loop", "example-loop", "--away", id}
	code, out, errs := f.decideOut(t, time.Hour, append(base, "--text", "Ship the fictional banner.")...)
	if code != exitOK || strings.Contains(out, "ended at") {
		t.Fatalf("standing absence = %d %q %s", code, out, errs)
	}
	code, out, errs = f.decideOut(t, 4*time.Hour, append(base, "--text", "Decided after the end time.")...)
	if want := id + " ended at " + stamp(3*time.Hour) + " (its end time passed): the absence no longer stands."; code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("lapsed absence = %d %q %s, want %q", code, out, errs, want)
	}
	awayNow = func() time.Time { return awayT0.Add(5 * time.Hour) }
	f.cmd("back")
	code, out, errs = f.decideOut(t, 6*time.Hour, append(base, "--text", "Decided after the return.")...)
	if want := id + " ended at " + stamp(3*time.Hour) + " (its end time passed)"; code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("lapsed then back = %d %q %s, want %q", code, out, errs, want)
	}
	s := f.summary(t)
	if len(s.Decisions) != 3 || s.Counts.AfterReturn != 2 {
		t.Fatalf("decisions = %+v counts %+v", s.Decisions, s.Counts)
	}
}

func TestADecisionAfterThePersonEndedTheAbsenceIsRecordedAndSaysSo(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	f.afk(t, "--for", "3h")
	id := f.record(t).ID
	mem, err := filepath.EvalSymlinks(f.cortexMemory(t, "example-app", f.repo))
	if err != nil {
		t.Fatal(err)
	}
	awayNow = func() time.Time { return awayT0.Add(time.Hour) }
	f.cmd("back")
	at := awayT0.Add(time.Hour)
	base := []string{"--memory", mem, "--loop", "example-loop", "--away", id}
	code, out, errs := f.decideOut(t, 2*time.Hour, append(base, "--text", "Ship the fictional banner.")...)
	want := id + " ended at " + at.Local().Format("2006-01-02 15:04") + ": the person is back. Ask them as usual."
	if code != exitOK || !strings.Contains(out, want) {
		t.Fatalf("decide = %d %q %s, want %q", code, out, errs, want)
	}
	code, out, errs = f.decideOut(t, 2*time.Hour, append(base, "--json", "--text", "Rerun the fictional check.")...)
	var r struct {
		AwayEndedAt time.Time `json:"awayEndedAt"`
		AwayEndedBy string    `json:"awayEndedBy"`
	}
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil || !r.AwayEndedAt.Equal(at) || r.AwayEndedBy != away.EndPerson {
		t.Fatalf("json = %d %q %s", code, out, errs)
	}
	code, out, errs = f.decideOut(t, 30*time.Minute, append(base, "--text", "Decided by a clock behind the return.")...)
	if code != exitOK || strings.Contains(out, "ended at") {
		t.Fatalf("clock before the end = %d %q %s", code, out, errs)
	}
	s := f.summary(t)
	if len(s.Decisions) != 3 || s.Counts.AfterReturn != 2 {
		t.Fatalf("decisions = %+v counts %+v", s.Decisions, s.Counts)
	}
}
