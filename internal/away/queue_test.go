package away

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func queueDir(t *testing.T, r Record) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), DirName)
	if _, err := Update(dir, func(*Record, bool) (Change, error) { return Change{Next: &r}, nil }); err != nil {
		t.Fatal(err)
	}
	return dir
}

func askerOf(loop, project string) Asker {
	return Asker{Loop: loop, Key: keyOf("loop " + loop), ProjectKey: keyOf(project)}
}

func TestAskQueuesOncePerLoopAndText(t *testing.T) {
	dir := queueDir(t, began(t, start(Routine, "project:example-app")))
	from := askerOf("example-loop", "example-app")
	q, again, err := Ask(dir, from, "Which fictional colour?", t0.Add(time.Hour))
	if err != nil || again || q.ID != "aw-7f3c" || q.Loop != "example-loop" || q.Digest != QuestionDigest([]byte("Which fictional colour?")) {
		t.Fatalf("ask = %+v %v %v", q, again, err)
	}
	if same, again, err := Ask(dir, from, "Which fictional colour?", t0.Add(2*time.Hour)); err != nil || !again || same.Question != q.Question || !same.At.Equal(q.At) {
		t.Fatalf("the same text again = %+v %v %v", same, again, err)
	}
	if _, again, err := Ask(dir, askerOf("example-other", "example-app"), "Which fictional colour?", t0.Add(time.Hour)); err != nil || again {
		t.Fatalf("another loop's same text = %v %v", again, err)
	}
	got, err := Questions(dir, "aw-7f3c")
	if err != nil || len(got) != 2 {
		t.Fatalf("queue = %+v %v", got, err)
	}
	line, _ := os.ReadFile(filepath.Join(dir, QueueName))
	if strings.Contains(string(line), "colour") {
		t.Fatalf("the queue record carries the text: %s", line)
	}
	if b, err := os.ReadFile(QuestionPath(dir, q)); err != nil || string(b) != "Which fictional colour?" {
		t.Fatalf("text file = %q %v", b, err)
	}
}

func TestAskRefusals(t *testing.T) {
	standing := began(t, start(Routine, "project:example-app"))
	ended, _ := Finish(standing, EndPerson, t0.Add(time.Hour))
	in := askerOf("example-loop", "example-app")
	for _, c := range []struct {
		name string
		r    Record
		from Asker
		text string
		at   time.Time
		err  error
	}{
		{"ended", ended, in, "Which?", t0.Add(2 * time.Hour), ErrNotCovered},
		{"lapsed", standing, in, "Which?", t0.Add(25 * time.Hour), ErrNotCovered},
		{"another project", standing, askerOf("example-loop", "example-web"), "Which?", t0.Add(time.Hour), ErrNotCovered},
		{"empty", standing, in, "", t0.Add(time.Hour), ErrQuestionSize},
		{"too long", standing, in, strings.Repeat("a", MaxQuestionBytes+1), t0.Add(time.Hour), ErrQuestionSize},
	} {
		dir := queueDir(t, c.r)
		if _, _, err := Ask(dir, c.from, c.text, c.at); !errors.Is(err, c.err) {
			t.Errorf("%s: err = %v, want %v", c.name, err, c.err)
		}
		if _, err := os.Lstat(filepath.Join(dir, QueueName)); !os.IsNotExist(err) {
			t.Errorf("%s: something was queued", c.name)
		}
	}
	none := filepath.Join(t.TempDir(), DirName)
	if _, _, err := Ask(none, in, "Which?", t0); !errors.Is(err, ErrNotCovered) {
		t.Errorf("nobody away: %v", err)
	}
	if _, err := os.Lstat(none); !os.IsNotExist(err) {
		t.Error("a refused question created the away folder")
	}
}

func TestAskStopsAtTheCap(t *testing.T) {
	dir := queueDir(t, began(t, start(Routine, "project:example-app")))
	from := askerOf("example-loop", "example-app")
	for i := range MaxQuestions {
		if _, _, err := Ask(dir, from, fmt.Sprintf("Fictional question %d?", i), t0.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := Ask(dir, from, "One more?", t0.Add(time.Hour)); !errors.Is(err, ErrQuestionCap) {
		t.Fatalf("past the cap: %v", err)
	}
	if _, again, err := Ask(dir, from, "Fictional question 3?", t0.Add(time.Hour)); err != nil || !again {
		t.Fatalf("a question already queued at the cap: %v %v", again, err)
	}
}

func TestAskDropsTextsOfAbsencesLongPast(t *testing.T) {
	first := began(t, start(Routine, "project:example-app"))
	dir := queueDir(t, first)
	from := askerOf("example-loop", "example-app")
	old, _, err := Ask(dir, from, "An old fictional question?", t0.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for i, at := range []time.Time{t0.Add(20 * 24 * time.Hour), t0.Add(40 * 24 * time.Hour)} {
		s := start(Routine, "project:example-app")
		s.ID = fmt.Sprintf("aw-000%d", i+1)
		next, _, err := Begin(nil, s, at)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := Update(dir, func(*Record, bool) (Change, error) { return Change{Next: &next}, nil }); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Ask(dir, from, "A new fictional question?", at.Add(time.Hour)); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(QuestionPath(dir, old)); os.IsNotExist(err) != (i == 1) {
			t.Fatalf("after %d absences the first text: %v", i+1, err)
		}
	}
	if q, _ := Questions(dir, "aw-0001"); len(q) != 1 {
		t.Fatalf("second absence's queue = %+v", q)
	} else if _, err := os.Lstat(QuestionPath(dir, q[0])); err != nil {
		t.Fatalf("a recent absence lost its text: %v", err)
	}
}

func TestSummaryCountsDelegatedDecisionsAndFlagsThoseAfterReturn(t *testing.T) {
	r := summaryRecord(t)
	loops := []Loop{{Key: "k-api", Name: "example-api", ProjectKey: keyOf("example-app"), EventsRead: true, SendsRead: true, Decisions: []Decision{
		{File: "before.md", At: t0.Add(-time.Hour), By: "loop", Away: r.ID},
		{File: "plain.md", At: t0.Add(time.Hour), By: "loop"},
		{File: "under.md", At: t0.Add(2 * time.Hour), By: "loop", Away: r.ID},
		{File: "other.md", At: t0.Add(3 * time.Hour), By: "loop", Away: "aw-0000"},
		{File: "late.md", At: t0.Add(7 * time.Hour), By: "loop", Away: r.ID},
		{File: "late-plain.md", At: t0.Add(7 * time.Hour), By: "loop"},
	}}}
	s := Build(r, loops, 0, t0.Add(8*time.Hour))
	var got []string
	for _, d := range s.Decisions {
		got = append(got, fmt.Sprintf("%s %s %v", d.File, d.Away, d.AfterReturn))
	}
	want := "late.md aw-7f3c true|other.md  false|under.md aw-7f3c false|plain.md  false"
	if strings.Join(got, "|") != want || s.Counts.Decided != 3 || s.Counts.Delegated != 1 || s.Counts.AfterReturn != 1 {
		t.Fatalf("decisions = %s counts %+v, want %s", strings.Join(got, "|"), s.Counts, want)
	}
}

func TestSummaryWithQuestions(t *testing.T) {
	r := summaryRecord(t)
	clear := Build(r, nil, 0, t0.Add(8*time.Hour))
	if s := clear.WithQuestions(nil, true); !s.AllClear || s.Counts.NeedsYou != 0 {
		t.Fatalf("no questions = %+v", s)
	}
	if s := clear.WithQuestions(nil, false); s.AllClear || len(s.Unread) != 1 {
		t.Fatalf("an unreadable queue reads as clear: %+v", s)
	}
	s := clear.WithQuestions([]Question{{Question: "q-000000000001", Loop: "example-api", At: t0.Add(time.Hour), Bytes: 12}}, true)
	if s.AllClear || s.Counts.NeedsYou != 1 || s.Counts.Questions != 1 || len(s.Questions) != 1 || s.Questions[0].Text != "" {
		t.Fatalf("one question = %+v", s)
	}
}

func TestADamagedQueueLineIsReportedAndStopsNoQuestion(t *testing.T) {
	dir := queueDir(t, began(t, start(Routine, "project:example-app")))
	from := askerOf("example-loop", "example-app")
	if _, _, err := Ask(dir, from, "Which fictional colour?", t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, QueueName)
	damage := func(line string) {
		b, _ := os.ReadFile(path)
		if err := os.WriteFile(path, append(b, line+"\n"...), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	damage(`{"id":"aw-0000","question":`)
	if got, err := Questions(dir, "aw-7f3c"); err != nil || len(got) != 1 {
		t.Fatalf("another absence's damaged line = %+v %v", got, err)
	}
	damage(`{"id":"aw-7f3c","question":`)
	if got, err := Questions(dir, "aw-7f3c"); !errors.Is(err, ErrQueueDamaged) || len(got) != 1 {
		t.Fatalf("this absence's damaged line = %+v %v", got, err)
	}
	if _, again, err := Ask(dir, from, "Which fictional shape?", t0.Add(time.Hour)); err != nil || again {
		t.Fatalf("a damaged line stopped a question: %v %v", again, err)
	}
}

func TestAQueueLineWithABadLoopNameIsDamage(t *testing.T) {
	for _, name := range []string{"", "example\x1b[2Jloop", "example\nloop", "Example Loop", strings.Repeat("a", 65), "../example"} {
		dir := queueDir(t, began(t, start(Routine, "project:example-app")))
		q, _, err := Ask(dir, askerOf("example-loop", "example-app"), "Which fictional colour?", t0.Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		q.Loop, q.Question = name, "q-0123456789ab"
		line, _ := json.Marshal(q)
		path := filepath.Join(dir, QueueName)
		b, _ := os.ReadFile(path)
		if err := os.WriteFile(path, append(b, string(line)+"\n"...), 0o600); err != nil {
			t.Fatal(err)
		}
		if got, err := Questions(dir, "aw-7f3c"); !errors.Is(err, ErrQueueDamaged) || len(got) != 1 || got[0].Loop != "example-loop" {
			t.Errorf("%q: %+v %v", name, got, err)
		}
	}
}
