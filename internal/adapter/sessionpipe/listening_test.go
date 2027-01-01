package sessionpipe

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
)

const listeningStatus = `{"version":"0.22.1","waiting":["` + harness + ":" + session + `"]}`

func fakeControlStatus(status string) int {
	switch status {
	case "":
		status = listeningStatus
	case "fail":
		fmt.Println(listeningStatus)
		return 1
	case "long":
		status = `{"waiting":["` + harness + ":" + session + `"],"name":"` + strings.Repeat("x", maxControlStatus) + `"}`
	}
	fmt.Println(status)
	return 0
}

func TestReadListeningNeedsTheExactSessionInAReadableList(t *testing.T) {
	ref := harness + ":" + session
	for name, c := range map[string]struct{ out, want string }{
		"listed":                       {listeningStatus, ""},
		"listed among others":          {`{"waiting":["codex:other","` + ref + `"]}`, ""},
		"an empty list":                {`{"version":"0.22.1","waiting":[]}`, CodeNotListening},
		"another session":              {`{"waiting":["claude-code:another"]}`, CodeNotListening},
		"a longer ID":                  {`{"waiting":["` + ref + `0"]}`, CodeNotListening},
		"the ID alone":                 {`{"waiting":["` + session + `"]}`, CodeNotListening},
		"only mid-turn":                {`{"waiting":[],"mid_turn":["` + ref + `"],"sdk":["` + ref + `"]}`, CodeNotListening},
		"no list, with a version":      {`{"version":"0.1.0","mid_turn":["` + ref + `"]}`, CodeSessionpipeTooOld},
		"no list and no version":       {`{"mid_turn":[]}`, CodeListeningUnknown},
		"a null list":                  {`{"version":"0.22.1","waiting":null}`, CodeListeningUnknown},
		"a list that is text":          {`{"version":"0.22.1","waiting":"` + ref + `"}`, CodeListeningUnknown},
		"an entry that is not text":    {`{"waiting":["` + ref + `",7]}`, CodeListeningUnknown},
		"a null entry":                 {`{"waiting":["` + ref + `",null]}`, CodeListeningUnknown},
		"cut off":                      {`{"waiting":["` + ref + `"`, CodeListeningUnknown},
		"nothing":                      {"", CodeListeningUnknown},
		"null":                         {"null", CodeListeningUnknown},
		"the service is not answering": {"  the control daemon isn't running\n", CodeNoDaemon},
		"other words":                  {"Fictional words " + ref, CodeListeningUnknown},
	} {
		if got := readListening([]byte(c.out), ref); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestAWakeIsSentToAClaudeCodeSessionOnlyWhileItListens(t *testing.T) {
	for name, c := range map[string]struct{ status, code string }{
		"listening":       {"", ""},
		"not listening":   {`{"version":"0.22.1","waiting":[]}`, CodeNotListening},
		"an old version":  {`{"version":"0.1.0"}`, CodeSessionpipeTooOld},
		"no service":      {"  the control daemon isn't running", CodeNoDaemon},
		"a failed read":   {"fail", CodeListeningUnknown},
		"too much output": {"long", CodeListeningUnknown},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWakeFixture(t, "answer")
			w.a.ackWindow = time.Minute
			w.a.extraEnv = append(w.a.extraEnv, "FAKE_SESSIONPIPE_STATUS="+c.status)
			target := config.Sessionpipe{Session: harness + ":" + session}
			err := w.a.Send(t.Context(), "Fictional wake text.", adapter.ModeAuto)
			_, statErr := os.Stat(w.log)
			if c.code == "" {
				if err != nil || statErr != nil || w.outcome(t).Outcome != "answered" {
					t.Fatalf("a listening session was not woken: %v, %v", err, statErr)
				}
				return
			}
			if !errors.As(err, new(adapter.ErrNotStarted)) || !errors.Is(statErr, os.ErrNotExist) {
				t.Fatalf("send: %v, ask run: %v; want nothing sent and no ask", err, statErr == nil)
			}
			if !strings.Contains(err.Error(), StartListening) {
				t.Errorf("%q does not say what to type", err)
			}
			if code, notSent := LastWakeNotSent(w.a.dir, target, time.Now()); !notSent || code != c.code {
				t.Errorf("recorded %q %v, want %q", code, notSent, c.code)
			}
			if held, outcome, _, _ := WakeHold(w.a.dir, target, time.Now(), time.Hour); held {
				t.Errorf("the next wake is held (%s), want nothing held", outcome)
			}
		})
	}
}

func TestOnlyClaudeCodeSessionsAreAskedWhetherTheyListen(t *testing.T) {
	for _, other := range []string{"codex", "antigravity", "gemini-cli"} {
		a := New(config.Sessionpipe{Session: other + ":example", CLI: "absent-sessionpipe", Send: config.SessionpipeSendWakeOnly}, t.TempDir())
		if text, heldBack := a.WakeHeldBack(t.Context()); heldBack {
			t.Errorf("%s: held back: %s", other, text)
		}
	}
	a := New(config.Sessionpipe{Session: harness + ":example", CLI: "absent-sessionpipe", Send: config.SessionpipeSendWakeOnly}, t.TempDir())
	if text, heldBack := a.WakeHeldBack(t.Context()); !heldBack || text != NotListeningText(CodeListeningUnknown) {
		t.Errorf("a Claude Code session with no sessionpipe command: %v %q", heldBack, text)
	}
}

func TestALookNeverReplacesAWakeStillBeingAnswered(t *testing.T) {
	w := newWakeFixture(t, "deliver")
	rec := askRecord{PID: os.Getpid(), StartedAt: time.Now().Add(-time.Minute), Outcome: "delivering"}
	if err := w.a.saveAsk(rec); err != nil {
		t.Fatal(err)
	}
	w.a.extraEnv = append(w.a.extraEnv, `FAKE_SESSIONPIPE_STATUS={"waiting":[]}`)
	if text, heldBack := w.a.WakeHeldBack(t.Context()); heldBack {
		t.Fatalf("held back while a wake is answered: %s", text)
	}
	if got, ok := w.a.loadAsk(); !ok || got.Outcome != "delivering" || got.PID != rec.PID {
		t.Fatalf("the record of the wake being answered became %+v", got)
	}
}
