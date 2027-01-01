package sessionpipe

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
)

const copySession = "0f1e2d3c-4b5a-4678-9abc-def012345678"

func TestAnswerSessionDecodesOnlyTheSessionField(t *testing.T) {
	ref := harness + ":" + session
	cases := []struct {
		name string
		head string
		want string
		ok   bool
	}{
		{"the shape sessionpipe 0.22.1 prints", `{"ask_id":"01FICTIONALASK","session":"` + ref + `","reply":"FICTIONAL reply","ms":12}`, ref, true},
		{"cut off inside the reply", `{"ask_id":"01FICTIONALASK","session":"` + ref + `","reply":"FICTIONAL rep`, ref, true},
		{"session first", `{"session":"` + ref + `"`, ref, true},
		{"spaces and a number before it", "{ \"ms\" : 12 ,\n \"session\" : \"" + ref + "\" }", ref, true},
		{"a reply with escapes before it", `{"reply":"FICTIONAL \"quoted\" \\ words","session":"` + ref + `"}`, ref, true},
		{"cut off before the session", `{"ask_id":"01FICTIONALASK","sess`, "", false},
		{"cut off inside the session", `{"session":"claude-code:8c13`, "", false},
		{"cut off inside a reply that comes first", `{"reply":"FICTIONAL \"session\":\"` + ref + `\" words`, "", false},
		{"a session only inside the reply", `{"reply":"{\"session\":\"` + ref + `\"}","ms":12}`, "", false},
		{"an escape in the session", `{"session":"claude-code:\u0038c132906"}`, "", false},
		{"a session that is not a string", `{"session":12}`, "", false},
		{"a nested value before it", `{"extra":{"session":"` + ref + `"},"session":"` + ref + `"}`, "", false},
		{"an array", `["session","` + ref + `"]`, "", false},
		{"plain text, as without --json", "FICTIONAL-ANSWER-TEXT\n", "", false},
		{"nothing", "", "", false},
		{"no session", `{"ask_id":"01FICTIONALASK","ms":12}`, "", false},
	}
	for _, c := range cases {
		got, ok := answerSession([]byte(c.head))
		if got != c.want || ok != c.ok {
			t.Errorf("%s: read %q %v, want %q %v", c.name, got, ok, c.want, c.ok)
		}
	}
}

func TestAnsweredByTellsACopyFromTheSessionNamed(t *testing.T) {
	result := func(s string) string {
		return `{"ask_id":"01FICTIONALASK","session":"` + s + `","reply":"FICTIONAL","ms":1}`
	}
	cases := []struct {
		name string
		head string
		want answerer
	}{
		{"the session named", result(harness + ":" + session), answeredByNamed},
		{"another session of the harness", result(harness + ":" + copySession), answeredByAnother},
		{"the same id under another harness", result("codex:" + session), answeredByAnother},
		{"a bare id", result(session), answererUnknown},
		{"words, not a session", result("FICTIONAL words"), answererUnknown},
		{"an empty session", result(""), answererUnknown},
		{"plain text", "FICTIONAL-ANSWER-TEXT", answererUnknown},
		{"no output", "", answererUnknown},
	}
	for _, c := range cases {
		if got := answeredBy(harness, session, []byte(c.head)); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAWakeAnsweredByACopyIsRecordedWithoutItsIDOrText(t *testing.T) {
	cases := []struct {
		name    string
		mode    string
		outcome string
		held    bool
	}{
		{"answered by a copy", "json:" + harness + ":" + copySession, outcomeCopy, true},
		{"answered by the session named", "json:" + harness + ":" + session, "answered", false},
		{"a result naming no session", "json:FICTIONAL words", "answered", false},
		{"plain text, as an older sessionpipe prints", "answer", "answered", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			w := newWakeFixture(t, c.mode)
			w.a.ackWindow = time.Minute
			if err := w.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto); err != nil {
				t.Fatalf("send: %v", err)
			}
			rec := w.outcome(t)
			if rec.Outcome != c.outcome || rec.PID != 0 || rec.Code != "" {
				t.Fatalf("record %+v, want outcome %q with no process and no code", rec, c.outcome)
			}
			if (c.outcome == outcomeCopy) != !rec.EndedAt.IsZero() {
				t.Errorf("record %+v: only a copy keeps when the answer came", rec)
			}
			b, err := os.ReadFile(w.a.askPath())
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{"FICTIONAL", copySession, "01FICTIONALASK"} {
				if strings.Contains(string(b), private) {
					t.Errorf("the wake record keeps %q from sessionpipe's result: %s", private, b)
				}
			}
			target := config.Sessionpipe{Session: harness + ":" + session}
			held, outcome, code, until := WakeHold(w.a.dir, target, time.Now().Add(30*24*time.Hour), time.Hour)
			if held != c.held {
				t.Fatalf("a month later the next wake is held %v (%s), want %v", held, outcome, c.held)
			}
			if c.held && (outcome != WakeAnsweredByCopy || code != "" || !until.IsZero()) {
				t.Errorf("held as %q %q until %s, want a copy with no code and no time", outcome, code, until)
			}
		})
	}
}

func TestACopyHoldsWakesUntilTheSessionsNextTurnOrARelease(t *testing.T) {
	started := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	ended := started.Add(10 * time.Minute)
	target := config.Sessionpipe{Session: harness + ":" + session}
	cases := []struct {
		name   string
		record askRecord
		events []string
		seenAt time.Time
		now    time.Time
		held   bool
	}{
		{"no turn since", askRecord{StartedAt: started, Outcome: outcomeCopy, EndedAt: ended}, nil, time.Time{}, ended.Add(time.Minute), true},
		{"long after the wake interval", askRecord{StartedAt: started, Outcome: outcomeCopy, EndedAt: ended}, nil, time.Time{}, ended.Add(72 * time.Hour), true},
		{"a turn while the copy was answering", askRecord{StartedAt: started, Outcome: outcomeCopy, EndedAt: ended},
			[]string{line("turn.ended", 1, started.Add(5*time.Minute), map[string]any{"reason": "stop"})}, started.Add(5 * time.Minute), ended.Add(time.Minute), true},
		{"the session's next turn, ended", askRecord{StartedAt: started, Outcome: outcomeCopy, EndedAt: ended},
			[]string{line("turn.ended", 1, ended.Add(5*time.Minute), map[string]any{"reason": "stop"})}, ended.Add(5 * time.Minute), ended.Add(6 * time.Minute), false},
		{"the session's next turn, still working", askRecord{StartedAt: started, Outcome: outcomeCopy, EndedAt: ended},
			[]string{line("turn.started", 1, ended.Add(5*time.Minute), nil)}, ended.Add(5 * time.Minute), ended.Add(6 * time.Minute), true},
		{"a copy recorded with no end time", askRecord{StartedAt: started, Outcome: outcomeCopy},
			[]string{line("turn.ended", 1, started.Add(5*time.Minute), map[string]any{"reason": "stop"})}, started.Add(5 * time.Minute), started.Add(6 * time.Minute), false},
		{"a copy recorded in the future", askRecord{StartedAt: started.Add(3 * time.Hour), Outcome: outcomeCopy, EndedAt: started.Add(4 * time.Hour)}, nil, time.Time{}, started, false},
		{"released by a person", askRecord{StartedAt: started, Outcome: outcomeCopyReleased, EndedAt: ended}, nil, time.Time{}, ended.Add(time.Minute), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			if err := f.a.saveAsk(c.record); err != nil {
				t.Fatal(err)
			}
			if len(c.events) > 0 {
				f.append(c.events...)
				f.observe(c.seenAt)
			}
			held, outcome, _, until := WakeHold(f.a.dir, target, c.now, time.Hour)
			if held != c.held {
				t.Fatalf("held %v (%s), want %v", held, outcome, c.held)
			}
			if held && (outcome != WakeAnsweredByCopy || !until.IsZero()) {
				t.Errorf("held as %q until %s, want a copy with no time", outcome, until)
			}
		})
	}
}

func TestReleaseCopyHoldReleasesOnlyACopy(t *testing.T) {
	started := time.Date(2026, 11, 24, 9, 0, 0, 0, time.UTC)
	target := config.Sessionpipe{Session: harness + ":" + session}
	for _, c := range []struct {
		outcome string
		after   string
		held    bool
	}{
		{outcomeCopy, outcomeCopyReleased, false},
		{"refused", "refused", true},
		{"delivering", "delivering", false},
		{"answered", "answered", false},
	} {
		f := newFixture(t)
		if err := f.a.saveAsk(askRecord{StartedAt: started, Outcome: c.outcome, Code: "folder"}); err != nil {
			t.Fatal(err)
		}
		if err := ReleaseCopyHold(f.a.dir); err != nil {
			t.Fatal(err)
		}
		rec, ok := f.a.loadAsk()
		if !ok || rec.Outcome != c.after || !rec.StartedAt.Equal(started) {
			t.Errorf("%s: after a release the record is %+v (read %v), want outcome %q", c.outcome, rec, ok, c.after)
		}
		if held, _, _, _ := WakeHold(f.a.dir, target, started.Add(time.Minute), time.Hour); held != c.held {
			t.Errorf("%s: after a release the next wake is held %v, want %v", c.outcome, held, c.held)
		}
	}
	if err := ReleaseCopyHold(t.TempDir()); err != nil {
		t.Errorf("a release with no wake record: %v", err)
	}
}
