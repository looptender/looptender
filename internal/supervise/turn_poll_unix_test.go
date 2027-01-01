//go:build unix

package supervise

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type processWorld struct {
	*world
	files string
}

func newProcessWorld(t *testing.T) *processWorld {
	t.Helper()
	w := &processWorld{world: newWorld(t, true, false), files: t.TempDir()}
	status, resume := filepath.Join(w.files, "status.sh"), filepath.Join(w.files, "resume.sh")
	testexec.Script(t, status, "#!/bin/sh\necho x >> '"+w.files+"/reads'\ncat '"+w.files+"/answer'\n")
	testexec.Script(t, resume, "#!/bin/sh\ncat > /dev/null\necho x >> '"+w.files+"/sends'\n")
	w.cfg.Loop.Agent = config.Agent{Adapter: "process", Provider: "process", Group: "process", Process: &config.Process{
		StatusCommand: []string{status}, ResumeCommand: []string{resume}, Timeout: config.Duration{Duration: 20 * time.Second}}}
	w.answer(t, `{"state":"idle"}`)
	return w
}

func (w *processWorld) answer(t *testing.T, json string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(w.files, "answer"), []byte(json), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (w *processWorld) count(name string) int {
	b, _ := os.ReadFile(filepath.Join(w.files, name))
	return strings.Count(string(b), "x")
}

func (w *processWorld) check(t *testing.T) Result {
	t.Helper()
	opts := w.opts(time.Now())
	opts.NewAdapter = factory.New
	r, err := Tick(context.Background(), w.cfg, opts)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func (w *processWorld) poll(t *testing.T) *TurnPoll {
	t.Helper()
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	return NewTurnPoll(w.cfg, st)
}

func TestTurnPollSeesATurnEndOnce(t *testing.T) {
	const ended = `{"state":"idle","endedSecondsAgo":0}`
	for _, tc := range []struct {
		name    string
		answers []string
		want    bool
	}{
		{"seen running, then idle", []string{`{"state":"active"}`, `{"state":"idle"}`}, true},
		{"seen running, then failed", []string{`{"state":"active"}`, `{"state":"error"}`}, true},
		{"seen running, then gone", []string{`{"state":"active"}`, `{"state":"idle","gone":true}`}, true},
		{"never seen running, with an end time", []string{ended}, true},
		{"never seen running, without an end time", []string{`{"state":"idle"}`, `{"state":"idle"}`}, false},
		{"an end from before the last check", []string{`{"state":"idle","endedSecondsAgo":600}`}, false},
		{"still running", []string{`{"state":"active"}`, `{"state":"active"}`}, false},
		{"paused", []string{`{"state":"active"}`, `{"state":"pending"}`}, false},
		{"cannot be read", []string{`{"state":"active"}`, `words`}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newProcessWorld(t)
			if r := w.check(t); r.Action != "wake" {
				t.Fatalf("%+v", r)
			}
			rewindChecks(t, w.dir, 31*time.Second)
			p, got := w.poll(t), false
			if p == nil || p.Every != 30*time.Second {
				t.Fatalf("poll %+v", p)
			}
			for _, answer := range tc.answers {
				w.answer(t, answer)
				got = p.Ended(context.Background(), w.cfg, nil)
			}
			if got != tc.want || w.count("sends") != 1 {
				t.Fatalf("ended %v with %d sends", got, w.count("sends"))
			}
		})
	}
}

func TestTurnPollRunsOnlyWhileATurnMayRun(t *testing.T) {
	w := newProcessWorld(t)
	w.check(t)
	if p := w.poll(t); p == nil {
		t.Fatal("no poll after a send")
	}
	st, err := state.Load(w.dir)
	if err != nil {
		t.Fatal(err)
	}
	st.CheckedAt, st.LastState = st.CheckedAt.Add(time.Minute), "idle"
	if p := NewTurnPoll(w.cfg, st); p != nil {
		t.Fatalf("polls an idle agent that was sent nothing: %+v", p)
	}
	w.answer(t, `{"state":"active"}`)
	w.check(t)
	if p := w.poll(t); p == nil {
		t.Fatal("no poll while the last check saw a turn running")
	}
	w.cfg.Loop.Agent.Process.TurnEndPoll = &config.Duration{}
	if p := w.poll(t); p != nil {
		t.Fatalf("polls although turned off: %+v", p)
	}
}

func TestTurnPollReadsNothingWhenTheLoopMayNotAct(t *testing.T) {
	for name, block := range map[string]func(*processWorld){
		"stopped":   func(w *processWorld) { control.Save(w.dir, control.File{Enabled: true, Stop: true}) },
		"paused":    func(w *processWorld) { control.Save(w.dir, control.File{Enabled: true, Paused: true}) },
		"held":      func(w *processWorld) { control.Save(w.dir, control.File{Enabled: true, AwaitingUser: true}) },
		"completed": func(w *processWorld) { control.Save(w.dir, control.File{Enabled: true, Completed: true}) },
		"sends used up": func(w *processWorld) {
			w.cfg.Loop.Limits.MaxSends = 1
			if _, err := state.Reserve(w.dir, 1, 0, state.SendIntent{At: time.Now(), Action: "wake", Target: state.Primary}); err != nil {
				panic(err)
			}
		},
		"early checks off": func(w *processWorld) {
			os.WriteFile(filepath.Join(w.dir, state.EarlyChecksFileName), []byte(`{"version":1,"facts":"same","unchanged":5}`), 0o600)
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newProcessWorld(t)
			w.check(t)
			rewindChecks(t, w.dir, time.Minute)
			w.answer(t, `{"state":"idle","endedSecondsAgo":0}`)
			p := w.poll(t)
			block(w)
			before := w.count("reads")
			if p.Ended(context.Background(), w.cfg, nil) || w.count("reads") != before {
				t.Fatalf("woke, or read the agent %d time(s)", w.count("reads")-before)
			}
		})
	}
}

func TestProcessTurnTimesDecideWhetherEarlyChecksStay(t *testing.T) {
	for _, tc := range []struct {
		name string
		turn time.Duration
		told bool
		off  bool
	}{
		{"long turns", 3 * time.Minute, true, false},
		{"short turns", time.Minute, true, true},
		{"long turns without an end time", 3 * time.Minute, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newProcessWorld(t)
			for i := range state.MaxUnchangedEarlyChecks + 1 {
				if i > 0 {
					rewindChecks(t, w.dir, 10*time.Minute)
					r, err := state.LoadEarlyChecks(w.dir)
					if err != nil {
						t.Fatal(err)
					}
					r.LastWakeAt = r.LastWakeAt.Add(-10 * time.Minute)
					if err := state.SaveEarlyChecks(w.dir, r); err != nil {
						t.Fatal(err)
					}
					if tc.told {
						w.answer(t, fmt.Sprintf(`{"state":"idle","endedSecondsAgo":%d}`, int((10*time.Minute-tc.turn).Seconds())))
					}
				}
				if r := w.check(t); r.Action != "wake" {
					t.Fatalf("check %d: %+v", i, r)
				}
			}
			if off := state.EarlyChecksOff(w.dir); off != tc.off {
				t.Fatalf("early checks off = %v", off)
			}
		})
	}
}

func TestProcessFailedTurnsBringChecksForwardWithinTheErrorLimits(t *testing.T) {
	w := newProcessWorld(t)
	checkEarlyErrorTurns(t, w.world, func() Result { return w.check(t) },
		func() { w.answer(t, `{"state":"error","errorClass":"unknown","endedSecondsAgo":0}`) },
		func() bool {
			p := w.poll(t)
			return p != nil && p.Ended(context.Background(), w.cfg, nil)
		},
		func() int { return w.count("sends") })
}
