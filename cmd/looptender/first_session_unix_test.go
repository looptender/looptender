//go:build unix

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

type firstSessionFixture struct {
	goalFixture
	cfg      *config.Config
	received string
}

func standInAgent(t *testing.T, f goalFixture) string {
	t.Helper()
	standIn, _ := f.lookPath("claude")
	if err := os.MkdirAll(filepath.Dir(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	testexec.Script(t, standIn, standInClaudeReceiving)
	received := filepath.Join(f.root, "received.txt")
	t.Setenv("EXAMPLE_RECEIVED", received)
	t.Setenv("PATH", filepath.Dir(standIn)+string(os.PathListSeparator)+os.Getenv("PATH"))
	return received
}

func newFirstSessionFixture(t *testing.T, name string) firstSessionFixture {
	t.Helper()
	f := firstSessionFixture{goalFixture: newGoalFixture(t, name)}
	f.received = standInAgent(t, f.goalFixture)
	if code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n"); code != exitOK {
		t.Fatalf("setup: %d\n%s\n%s", code, errOut, out)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	f.cfg = cfg
	return f
}

func (f firstSessionFixture) setUpOnly(t *testing.T) firstSessionFixture {
	t.Helper()
	if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.By != firstSessionByStart || !rec.Counted || rec.Sent {
		t.Fatalf("the start left this record: %+v %v", rec, err)
	}
	removeFirstSession(f.cfg.Loop.StateDir)
	return f
}

func (f firstSessionFixture) as(t *testing.T, caller string) {
	t.Helper()
	switch caller {
	case "a person":
		startFirstSessionByPerson = func() bool { return true }
	case "nobody at a terminal":
		startFirstSessionByPerson = func() bool { return false }
	case "a BB thread":
		startFirstSessionByPerson = func() bool { return false }
		t.Setenv("BB_THREAD_ID", "thr_example0001")
	case "a supervised session":
		startFirstSessionByPerson = func() bool { return false }
		t.Setenv(control.SupervisedLoopVar, filepath.Join(f.root, "example-other-loop"))
	case "a session supervised under the earlier name":
		startFirstSessionByPerson = func() bool { return false }
		t.Setenv("KEEPGOING_SUPERVISED_LOOP", filepath.Join(f.root, "example-other-loop"))
	default:
		t.Fatalf("no caller %q", caller)
	}
}

func (f firstSessionFixture) command(wait time.Duration, args ...string) (int, string) {
	ctx := context.Background()
	if wait > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, wait)
		defer cancel()
	}
	var out, errOut bytes.Buffer
	code := run(ctx, append(args, "-c", f.cfgPath), &out, &errOut)
	return code, errOut.String()
}

func (f firstSessionFixture) check(how string) (int, string) {
	if how == "daemon" {
		return f.command(5*time.Second, "daemon")
	}
	return f.command(0, "tick")
}

func (f firstSessionFixture) got() bool {
	b, err := os.ReadFile(f.received)
	return err == nil && len(b) > 0
}

func (f firstSessionFixture) launches(t *testing.T) int {
	t.Helper()
	_, entries := terminalLaunchRecord(t)
	return len(entries)
}

func (f firstSessionFixture) controls(t *testing.T) control.File {
	t.Helper()
	ctl, err := control.Load(f.cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	return ctl
}

func (f firstSessionFixture) turnOn(t *testing.T) {
	t.Helper()
	if _, err := control.Update(f.cfg.Loop.StateDir, func(c *control.File) { c.Enabled = true }); err != nil {
		t.Fatal(err)
	}
}

func TestFirstSessionGateByCheckAndCaller(t *testing.T) {
	callers := []string{"a person", "nobody at a terminal", "a BB thread", "a supervised session", "a session supervised under the earlier name"}
	n := 0
	for _, how := range []string{"tick", "daemon"} {
		for _, caller := range callers {
			n++
			name := "example-gate-" + string(rune('a'+n))
			t.Run(how+" by "+caller, func(t *testing.T) {
				f := newFirstSessionFixture(t, name).setUpOnly(t)
				f.as(t, caller)
				code, errOut := f.command(0, "enable")
				if caller == "a person" {
					if code != exitOK {
						t.Fatalf("enable: %d %s", code, errOut)
					}
					if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.By != firstSessionByEnable || rec.Counted || rec.Sent {
						t.Fatalf("record after enable: %+v %v", rec, err)
					}
					f.check(how)
					if !f.got() || f.launches(t) != 2 {
						t.Fatalf("first message received %v, %d launch entries", f.got(), f.launches(t))
					}
					rec, err := readFirstSession(f.cfg.Loop.StateDir)
					if err != nil || rec == nil || !rec.Counted || !rec.Sent {
						t.Fatalf("record after the check: %+v %v", rec, err)
					}
					if ctl := f.controls(t); ctl.AwaitingUser {
						t.Errorf("the loop is held: %q", ctl.Note)
					}
					return
				}
				if code != exitFailed || !strings.Contains(errOut, "enable refused, nothing changed") || f.controls(t).Enabled {
					t.Fatalf("enable: %d %s", code, errOut)
				}
				f.turnOn(t)
				f.check(how)
				if f.got() || f.launches(t) != 1 {
					t.Fatalf("first message received %v, %d launch entries", f.got(), f.launches(t))
				}
				if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.Admitted || rec.Sent || rec.By != firstSessionByNobody {
					t.Fatalf("record after the refused check: %+v %v", rec, err)
				}
				f.check(how)
				if f.got() || f.launches(t) != 1 {
					t.Fatalf("a second check: first message received %v, %d launch entries", f.got(), f.launches(t))
				}
				ctl := f.controls(t)
				if held := caller == "nobody at a terminal"; ctl.AwaitingUser != held || (held && ctl.Note != firstSessionHold(f.cfg.Path())) {
					t.Fatalf("held %v, note %q", ctl.AwaitingUser, ctl.Note)
				}
			})
		}
	}
}

func TestAPersonsResumeAdmitsALoopHeldForItsFirstSession(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-resume").setUpOnly(t)
	f.as(t, "nobody at a terminal")
	f.turnOn(t)
	f.check("tick")
	if ctl := f.controls(t); !ctl.AwaitingUser || ctl.Note != firstSessionHold(f.cfg.Path()) || f.got() {
		t.Fatalf("held %v, note %q, received %v", ctl.AwaitingUser, ctl.Note, f.got())
	}
	t.Setenv("BB_THREAD_ID", "thr_example0001")
	if code, errOut := f.command(0, "resume"); code == exitOK {
		if rec, _ := readFirstSession(f.cfg.Loop.StateDir); rec == nil || rec.Admitted {
			t.Fatalf("a thread's resume admitted the loop: %+v %s", rec, errOut)
		}
		f.check("tick")
		if f.got() {
			t.Fatal("a check after a thread's resume sent the first message")
		}
		if _, err := control.Update(f.cfg.Loop.StateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, firstSessionHold(f.cfg.Path()) }); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("BB_THREAD_ID", "")
	os.Unsetenv("BB_THREAD_ID")
	f.as(t, "a person")
	if code, errOut := f.command(0, "resume"); code != exitOK {
		t.Fatalf("resume: %d %s", code, errOut)
	}
	if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.By != firstSessionByResume || rec.Counted {
		t.Fatalf("record after resume: %+v %v", rec, err)
	}
	f.as(t, "nobody at a terminal")
	f.check("tick")
	if !f.got() || f.launches(t) != 2 {
		t.Fatalf("first message received %v, %d launch entries", f.got(), f.launches(t))
	}
}

func TestAFirstSessionIsCountedOnceAfterEachStart(t *testing.T) {
	starts := map[string]func(t *testing.T) (firstSessionFixture, int){
		"start --goal": func(t *testing.T) (firstSessionFixture, int) {
			return newFirstSessionFixture(t, "example-once-then-goal"), 1
		},
		"start": func(t *testing.T) (firstSessionFixture, int) {
			f := newFirstSessionFixture(t, "example-once-then-plain").setUpOnly(t)
			if code, out, errOut := f.plainStart(t); code != exitOK {
				t.Fatalf("%d\n%s\n%s", code, errOut, out)
			}
			return f, 2
		},
		"goals review": func(t *testing.T) (firstSessionFixture, int) {
			r := newGoalsReviewFixture(t, fictionalOfferedGoal)
			f := firstSessionFixture{goalFixture: r.goalFixture}
			f.received = standInAgent(t, f.goalFixture)
			if code, out, errOut := r.review("yes"); code != exitOK {
				t.Fatalf("%d\n%s\n%s", code, errOut, out)
			}
			cfg, err := config.Load(f.cfgPath)
			if err != nil {
				t.Fatal(err)
			}
			f.cfg = cfg
			return f, 1
		},
		"a launch from Studio": func(t *testing.T) (firstSessionFixture, int) {
			f := newFirstSessionFixture(t, "example-once-then-studio").setUpOnly(t)
			e := env{withStudioCoordinatorLaunch(context.Background()), &bytes.Buffer{}, &bytes.Buffer{}}
			if admitted, ok := startAdmitsFirstSession(e, f.cfg, nil, nil); !admitted || !ok {
				t.Fatalf("admitted %v, ok %v", admitted, ok)
			}
			if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.By != firstSessionByStudio || !rec.Counted {
				t.Fatalf("record: %+v %v", rec, err)
			}
			return f, 1
		},
	}
	for name, start := range starts {
		t.Run(name, func(t *testing.T) {
			f, want := start(t)
			f.as(t, "nobody at a terminal")
			f.turnOn(t)
			f.check("tick")
			if !f.got() {
				t.Fatal("the supervisor's first check did not send the first message")
			}
			f.check("tick")
			if n := f.launches(t); n != want {
				t.Errorf("%d launch entries, want %d", n, want)
			}
			if ctl := f.controls(t); ctl.AwaitingUser && ctl.Note == firstSessionHold(f.cfg.Path()) {
				t.Error("the loop is held for its first session")
			}
		})
	}
}

func TestALoopFromAnEarlierBuildIsNotHeldForItsFirstSession(t *testing.T) {
	t.Run("its first message was sent and no session is saved yet", func(t *testing.T) {
		f := newFirstSessionFixture(t, "example-earlier-sent")
		f.as(t, "nobody at a terminal")
		f.turnOn(t)
		f.check("tick")
		if !f.got() {
			t.Fatal("no first message")
		}
		removeFirstSession(f.cfg.Loop.StateDir)
		_ = os.Remove(filepath.Join(f.cfg.Loop.StateDir, "targets", state.Primary, "session"))
		if first, err := startOpensFirstSession(f.cfg); !first || err != nil {
			t.Fatalf("a session is saved: %v %v", first, err)
		}
		before := f.launches(t)
		g := &firstSessionGate{cfg: f.cfg, caller: firstSessionUnattended}
		if err := g.before(state.Primary); err != nil || g.hold != "" {
			t.Fatalf("refused %v, hold %q", err, g.hold)
		}
		if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec == nil || rec.By != firstSessionByExisting || !rec.Sent {
			t.Fatalf("record: %+v %v", rec, err)
		}
		f.check("tick")
		f.check("tick")
		if ctl := f.controls(t); ctl.AwaitingUser && (ctl.Note == firstSessionHold(f.cfg.Path()) || ctl.Note == firstSessionUnknownHold) {
			t.Fatalf("the loop is held: %q", ctl.Note)
		}
		if n := f.launches(t); n != before {
			t.Errorf("%d launch entries, want %d", n, before)
		}
	})
	t.Run("its agent has a session", func(t *testing.T) {
		f := newFirstSessionFixture(t, "example-earlier-session").setUpOnly(t)
		if err := runner.Dir(filepath.Join(f.cfg.Loop.StateDir, "targets", state.Primary)).SaveSession("00000000-0000-4000-8000-000000000001"); err != nil {
			t.Fatal(err)
		}
		for _, caller := range []firstSessionCaller{firstSessionUnattended, firstSessionAgent, firstSessionPerson} {
			g := &firstSessionGate{cfg: f.cfg, caller: caller}
			if err := g.before(state.Primary); err != nil || g.hold != "" || g.slot != nil {
				t.Fatalf("caller %d: refused %v, hold %q", caller, err, g.hold)
			}
		}
		if rec, err := readFirstSession(f.cfg.Loop.StateDir); err != nil || rec != nil {
			t.Fatalf("a record was written: %+v %v", rec, err)
		}
		f.as(t, "a BB thread")
		if p := firstSessionEnableProblem(f.cfg, f.cfgPath); p != "" {
			t.Errorf("enable is refused for a loop with a session: %s", p)
		}
	})
}

func TestTheFirstSessionGateLeavesOtherRoutesAndLoopsAlone(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-others").setUpOnly(t)
	g := &firstSessionGate{cfg: f.cfg, caller: firstSessionAgent}
	if err := g.before("example-fallback"); err != nil {
		t.Errorf("a send to another route is refused: %v", err)
	}
	f.as(t, "a BB thread")
	dir := t.TempDir()
	for _, adapterName := range []string{"bb", "process", config.SessionpipeAdapter, config.CustomAdapter} {
		cfg := &config.Config{}
		cfg.Loop.Name, cfg.Loop.StateDir, cfg.Loop.Agent.Adapter = "example-loop", dir, adapterName
		if p := firstSessionEnableProblem(cfg, filepath.Join(dir, config.FileName)); p != "" {
			t.Errorf("%s: enable is refused: %s", adapterName, p)
		}
		other := &firstSessionGate{cfg: cfg, caller: firstSessionAgent}
		if err := other.before(state.Primary); err != nil || other.hold != "" {
			t.Errorf("%s: a send is refused: %v %q", adapterName, err, other.hold)
		}
	}
}

func TestASessionResetByAPersonMakesTheNextSendAFirstSession(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-reset")
	dir := f.cfg.Loop.StateDir
	sent := firstSessionRecord{AdmittedAt: time.Now().UTC(), By: firstSessionByStart, Admitted: true, Counted: true, Sent: true, SentAt: time.Now().UTC()}
	if err := saveFirstSession(dir, sent); err != nil {
		t.Fatal(err)
	}
	f.as(t, "a BB thread")
	firstSessionAfterReset(f.cfg, state.Primary)
	if rec, _ := readFirstSession(dir); rec == nil || rec.By != firstSessionByStart || !rec.Sent {
		t.Fatalf("a thread's reset changed the record: %+v", rec)
	}
	os.Unsetenv("BB_THREAD_ID")
	f.as(t, "a person")
	firstSessionAfterReset(f.cfg, "example-fallback")
	if rec, _ := readFirstSession(dir); rec == nil || rec.By != firstSessionByStart {
		t.Fatalf("a reset of another route changed the record: %+v", rec)
	}
	firstSessionAfterReset(f.cfg, state.Primary)
	if rec, _ := readFirstSession(dir); rec == nil || rec.By != firstSessionByReset || rec.Sent || rec.Counted {
		t.Fatalf("record after a person's reset: %+v", rec)
	}
	g := &firstSessionGate{cfg: f.cfg, caller: firstSessionUnattended}
	if err := g.before(state.Primary); err != nil || g.slot == nil {
		t.Fatalf("the next send: %v, place taken %v", err, g.slot != nil)
	}
	g.after(state.Primary, nil)
	if n := f.launches(t); n != 2 {
		t.Errorf("%d launch entries, want 2", n)
	}
}

func TestAFirstSendWithoutAClearResultHoldsTheLoop(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-unknown").setUpOnly(t)
	dir := f.cfg.Loop.StateDir
	g := &firstSessionGate{cfg: f.cfg, caller: firstSessionPerson}
	if err := g.before(state.Primary); err != nil {
		t.Fatal(err)
	}
	g.after(state.Primary, adapter.ErrNotStarted{Reason: "a fictional refusal"})
	g.settle(env{context.Background(), &bytes.Buffer{}, &bytes.Buffer{}})
	_, entries := terminalLaunchRecord(t)
	if len(entries) != 2 || entries[1].Outcome != coordinatorLaunchFailed {
		t.Fatalf("launch record: %+v", entries)
	}
	if rec, _ := readFirstSession(dir); rec == nil || rec.Sent || !rec.Counted {
		t.Fatalf("record after a send that was not started: %+v", rec)
	}
	if f.controls(t).AwaitingUser {
		t.Fatal("a send that was not started held the loop")
	}
	if err := g.before(state.Primary); err != nil || g.slot != nil {
		t.Fatalf("the second try: %v, second place %v", err, g.slot != nil)
	}
	var errOut bytes.Buffer
	g.after(state.Primary, errors.New("a fictional failure"))
	g.settle(env{context.Background(), &bytes.Buffer{}, &errOut})
	if ctl := f.controls(t); !ctl.AwaitingUser || ctl.Note != firstSessionUnknownHold || !strings.Contains(errOut.String(), "held for a person") {
		t.Fatalf("held %v, note %q, said %q", ctl.AwaitingUser, ctl.Note, errOut.String())
	}
	if rec, _ := readFirstSession(dir); rec == nil || !rec.Sent {
		t.Fatalf("record after an unknown outcome: %+v", rec)
	}
	if err := g.before(state.Primary); err != nil || g.slot != nil || f.launches(t) != 2 {
		t.Fatalf("after the hold: %v, %d launch entries", err, f.launches(t))
	}

	other := newFirstSessionFixture(t, "example-gate-unknown-counted").setUpOnly(t)
	counted := &firstSessionGate{cfg: other.cfg, caller: firstSessionPerson}
	if err := counted.before(state.Primary); err != nil {
		t.Fatal(err)
	}
	counted.after(state.Primary, errors.New("a fictional failure"))
	counted.settle(env{context.Background(), &bytes.Buffer{}, &bytes.Buffer{}})
	launches, entries := terminalLaunchRecord(t)
	if len(entries) != 2 || entries[1].Outcome != coordinatorLaunchUncertain || entries[1].Detail != firstSendNotConfirmed {
		t.Fatalf("launch record: %+v", entries)
	}
	if err := coordinatorLaunchProbe(launches); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

func TestAFirstSessionWaitsAtTheLaunchCapWithoutAHold(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-capped").setUpOnly(t)
	fillTerminalLaunchDay(t)
	g := &firstSessionGate{cfg: f.cfg, caller: firstSessionPerson}
	err := g.before(state.Primary)
	var refused adapter.ErrNotStarted
	if !errors.As(err, &refused) || !strings.Contains(refused.Reason, terminalLaunchCap(coordinatorLaunchesPerDay)) || g.hold != "" {
		t.Fatalf("%v, hold %q", err, g.hold)
	}
	if rec, _ := readFirstSession(f.cfg.Loop.StateDir); rec == nil || !rec.Admitted || rec.Counted || rec.Sent {
		t.Fatalf("record at the cap: %+v", rec)
	}
	if n := f.launches(t); n != coordinatorLaunchesPerDay {
		t.Errorf("%d launch entries", n)
	}
}

func TestARecordThatCannotBeReadStartsNoFirstSession(t *testing.T) {
	f := newFirstSessionFixture(t, "example-gate-unread").setUpOnly(t)
	for name, content := range map[string]string{
		"another version":  `{"version":2,"admittedAt":"2027-01-01T00:00:00Z","by":"start","admitted":true,"counted":true,"sent":true}`,
		"an unknown field": `{"version":1,"admittedAt":"2027-01-01T00:00:00Z","by":"start","admitted":true,"counted":true,"sent":true,"example":1}`,
		"not a record":     `{`,
	} {
		if err := os.WriteFile(firstSessionPath(f.cfg.Loop.StateDir), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		g := &firstSessionGate{cfg: f.cfg, caller: firstSessionPerson}
		var refused adapter.ErrNotStarted
		if err := g.before(state.Primary); !errors.As(err, &refused) || refused.Reason != firstSessionUnread {
			t.Errorf("%s: %v", name, err)
		}
		if b, _ := os.ReadFile(firstSessionPath(f.cfg.Loop.StateDir)); string(b) != content {
			t.Errorf("%s: the record was rewritten", name)
		}
	}
}

func TestAGoalStartThatIsRefusedIsRecordedFailedAndNotHeld(t *testing.T) {
	refusing := func(starts *int) func(env, string, string, bool) int {
		return func(e env, _, _ string, _ bool) int {
			*starts++
			e.errf("start refused, nothing changed: a fictional refusal")
			startNothingRan(e.ctx)
			return exitFailed
		}
	}
	t.Run("start --goal", func(t *testing.T) {
		f := newGoalFixture(t, "example-goal-refused")
		startDetached = refusing(f.starts)
		code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n")
		if code == exitOK || !strings.Contains(errOut, "no supervisor was started and the loop is not held") || strings.Contains(errOut, "without a clear result") {
			t.Fatalf("%d\n%s\n%s", code, errOut, out)
		}
		_, entries := terminalLaunchRecord(t)
		if len(entries) != 1 || entries[0].Outcome != coordinatorLaunchFailed {
			t.Fatalf("launch record: %+v", entries)
		}
		cfg, err := config.Load(f.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
			t.Fatalf("the loop is held: %+v %v", ctl, err)
		}
		if rec, err := readFirstSession(cfg.Loop.StateDir); err != nil || rec != nil {
			t.Fatalf("a refused start left a record: %+v %v", rec, err)
		}
	})
	t.Run("goals review", func(t *testing.T) {
		f := newGoalsReviewFixture(t, fictionalOfferedGoal)
		startDetached = refusing(f.starts)
		code, out, errOut := f.review("yes")
		if code == exitOK || !strings.Contains(errOut, "no supervisor was started and the loop is not held") {
			t.Fatalf("%d\n%s\n%s", code, errOut, out)
		}
		_, entries := terminalLaunchRecord(t)
		if len(entries) != 1 || entries[0].Outcome != coordinatorLaunchFailed {
			t.Fatalf("launch record: %+v", entries)
		}
		offers := f.entries(t)
		if len(offers) != 1 || offers[0].State != goalinbox.Failed {
			t.Fatalf("offers: %+v", offers)
		}
		cfg, err := config.Load(f.cfgPath)
		if err != nil {
			t.Fatal(err)
		}
		if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
			t.Fatalf("the loop is held: %+v %v", ctl, err)
		}
	})
}
