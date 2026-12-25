package schedule

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

type fakeRunner struct {
	jobs   []Job
	result Result
	during func()
}

func (r *fakeRunner) Run(_ context.Context, job Job, started func(int) error) Result {
	r.jobs = append(r.jobs, job)
	if err := started(4242); err != nil {
		return Result{Started: true, Stopped: true}
	}
	if r.during != nil {
		r.during()
	}
	return r.result
}

func ok0() Result { z := 0; return Result{Started: true, ExitCode: &z, Completed: true} }

type fixture struct {
	t      *testing.T
	st     Store
	prompt string
	now    time.Time
	routes map[string]Route
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	dir := t.TempDir()
	f := &fixture{t: t, st: Store{Dir: filepath.Join(dir, "state")}, prompt: filepath.Join(dir, "prompt.md"), now: utc("2026-12-07T09:30:00Z"),
		routes: map[string]Route{"example-large": {ID: "example-large", Provider: "claude-code", Model: "example-large", AccountDir: "/private/example/account"}}}
	if err := os.WriteFile(f.prompt, []byte("Summarise the fictional example backlog.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *fixture) lookup(id string) (Route, error) {
	r, ok := f.routes[id]
	if !ok {
		return Route{}, errors.New("no route")
	}
	return r, nil
}

func (f *fixture) clock() time.Time { return f.now }

func (f *fixture) add(tr Trigger) Schedule {
	f.t.Helper()
	s, err := New(Draft{Name: "Example digest", Route: "example-large", PromptFile: f.prompt, Workdir: filepath.Dir(f.prompt), Trigger: tr}, f.now, f.lookup)
	if err != nil {
		f.t.Fatal(err)
	}
	if err := f.st.Add(s); err != nil {
		f.t.Fatal(err)
	}
	return s
}

func (f *fixture) pass(r Executor) PassReport {
	f.t.Helper()
	rep, err := Pass(context.Background(), f.st, f.clock, r, f.lookup)
	if err != nil {
		f.t.Fatal(err)
	}
	return rep
}

func (f *fixture) load() *File {
	f.t.Helper()
	file, err := f.st.Load()
	if err != nil {
		f.t.Fatal(err)
	}
	return file
}

func (f *fixture) state(id string) string {
	o, ok := f.load().Occurrence(id)
	if !ok {
		return ""
	}
	return o.State + "/" + o.Reason
}

var hourlyUTC = Trigger{Kind: KindCron, Cron: "0 * * * *", Timezone: "UTC"}

func TestNewScheduleIsDisabledAndNeverRuns(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	if s.Enabled() || f.load().Schedules[0].Enabled() {
		t.Fatal("a new schedule was enabled")
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T12:00:30Z")
	f.pass(r)
	if len(r.jobs) != 0 || len(f.load().Occurrences) != 0 {
		t.Fatalf("a disabled schedule ran or recorded: %d jobs", len(r.jobs))
	}
	if err := f.st.Add(Schedule{ID: "sch_x", EnabledRevision: "r1"}); err == nil {
		t.Fatal("an enabled schedule was added")
	}
}

func TestEnabledScheduleRunsOnceWithItsRoute(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	if err := f.st.Enable(s.ID, "rwrong", f.now, f.lookup); err == nil {
		t.Fatal("enabled at a revision that was not reviewed")
	}
	if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T10:00:20Z")
	rep := f.pass(r)
	if len(r.jobs) != 1 || len(rep.Ran) != 1 || rep.Ran[0].State != StateSucceeded {
		t.Fatalf("jobs %d, report %+v", len(r.jobs), rep)
	}
	j := r.jobs[0]
	if j.Route.Model != "example-large" || j.Workdir != filepath.Dir(f.prompt) || !strings.Contains(string(j.Prompt), "fictional") || j.Timeout != DefaultTimeout {
		t.Fatalf("job = %+v", j)
	}
	o, _ := f.load().Occurrence(s.ID + "@20261207T1000Z")
	if o.PID != 4242 || o.Started.IsZero() || o.Ended.IsZero() || o.Attempt != o.ID+"#1" {
		t.Fatalf("occurrence = %+v", o)
	}
	f.now = f.now.Add(10 * time.Second)
	f.pass(r)
	if len(r.jobs) != 1 {
		t.Fatalf("slot ran %d times", len(r.jobs))
	}
}

func TestExecutorGoneLeavesUnknownThatHoldsUntilReconciled(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	f.now = utc("2026-12-07T10:00:20Z")
	f.pass(&fakeRunner{result: ok0()})
	occ := s.ID + "@20261207T1000Z"
	_ = f.st.Update(func(file *File) error {
		o, _ := file.Occurrence(occ)
		o.State, o.Reason, o.Ended, o.ExitCode = StateRunning, "", time.Time{}, nil
		return nil
	})
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T11:00:20Z")
	rep := f.pass(r)
	if len(rep.Unknown) != 1 || rep.Unknown[0] != occ || f.state(occ) != "unknown/executor_gone" {
		t.Fatalf("report %+v, state %s", rep, f.state(occ))
	}
	if len(r.jobs) != 0 || f.state(s.ID+"@20261207T1100Z") != "skipped/unknown_outcome" {
		t.Fatalf("held schedule ran: %d jobs, %s", len(r.jobs), f.state(s.ID+"@20261207T1100Z"))
	}
	if _, err := f.st.RunNow(s.ID, s.Revision, "", f.now, f.lookup); err == nil {
		t.Fatal("run-now accepted while held")
	}
	if err := f.st.Reconcile(s.ID, occ, "maybe", f.now); err == nil {
		t.Fatal("an unknown outcome word was accepted")
	}
	if err := f.st.Reconcile(s.ID, occ, "abandoned", f.now); err != nil {
		t.Fatal(err)
	}
	if f.state(occ) != "reconciled/executor_gone" {
		t.Fatalf("state = %s", f.state(occ))
	}
	f.now = utc("2026-12-07T12:00:20Z")
	f.pass(r)
	if len(r.jobs) != 1 {
		t.Fatalf("reconciled schedule ran %d times", len(r.jobs))
	}
}

func TestRefusalHoldsTheSchedule(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	z := 0
	f.now = utc("2026-12-07T10:00:20Z")
	f.pass(&fakeRunner{result: Result{Started: true, ExitCode: &z, Declined: true, Class: "refused"}})
	if got := f.state(s.ID + "@20261207T1000Z"); got != "held/refused" {
		t.Fatalf("state = %s", got)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T11:00:20Z")
	f.pass(r)
	if len(r.jobs) != 0 || f.state(s.ID+"@20261207T1100Z") != "skipped/held" {
		t.Fatal("a refused schedule kept running")
	}
}

func TestFailureDoesNotHold(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	one := 1
	f.now = utc("2026-12-07T10:00:20Z")
	f.pass(&fakeRunner{result: Result{Started: true, ExitCode: &one}})
	f.pass(&fakeRunner{result: Result{Started: true, TimedOut: true}})
	if got := f.state(s.ID + "@20261207T1000Z"); got != "failed/exit_nonzero" {
		t.Fatalf("state = %s", got)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T11:00:20Z")
	f.pass(r)
	if len(r.jobs) != 1 {
		t.Fatal("a failed run held the schedule")
	}
}

func TestRunNowIsIdempotentAndRunsAtTheNextPass(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	if _, err := f.st.RunNow(s.ID, "rwrong", "k1", f.now, f.lookup); err == nil {
		t.Fatal("run-now at an unreviewed revision")
	}
	a, err := f.st.RunNow(s.ID, s.Revision, "k1", f.now, f.lookup)
	if err != nil {
		t.Fatal(err)
	}
	b, err := f.st.RunNow(s.ID, s.Revision, "k1", f.now, f.lookup)
	if err != nil || a != b || a != s.ID+"@manual-k1" {
		t.Fatalf("second request: %s %s %v", a, b, err)
	}
	if _, err := f.st.RunNow(s.ID, s.Revision, "k2", f.now, f.lookup); err == nil {
		t.Fatal("a second manual run was queued while one is requested")
	}
	r := &fakeRunner{result: ok0()}
	f.pass(r)
	f.pass(r)
	if len(r.jobs) != 1 || f.state(a) != "succeeded/" {
		t.Fatalf("jobs %d state %s", len(r.jobs), f.state(a))
	}
	c, _ := f.st.RunNow(s.ID, s.Revision, "k3", f.now, f.lookup)
	f.now = f.now.Add(5 * time.Minute)
	f.pass(r)
	if len(r.jobs) != 1 || f.state(c) != "requested/" {
		t.Fatalf("spacing not kept: %d jobs, %s", len(r.jobs), f.state(c))
	}
	f.now = f.now.Add(11 * time.Minute)
	f.pass(r)
	if len(r.jobs) != 2 {
		t.Fatal("waiting run-now did not run after the spacing")
	}
}

func TestChangedPromptStopsRunsUntilReEnabled(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	if err := os.WriteFile(f.prompt, []byte("A different fictional prompt.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T10:00:20Z")
	f.pass(r)
	if len(r.jobs) != 0 || f.state(s.ID+"@20261207T1000Z") != "skipped/revision_changed" {
		t.Fatalf("changed prompt ran: %s", f.state(s.ID+"@20261207T1000Z"))
	}
	if err := f.st.Enable(s.ID, s.Revision, f.now, f.lookup); err == nil {
		t.Fatal("enabled at the old revision")
	}
	sc := f.load().Schedules[0]
	rev, _ := sc.CurrentRevision(f.lookup)
	if err := f.st.Enable(s.ID, rev, f.now, f.lookup); err != nil {
		t.Fatal(err)
	}
	f.now = utc("2026-12-07T11:00:20Z")
	f.pass(r)
	if len(r.jobs) != 1 {
		t.Fatal("re-enabled schedule did not run")
	}
	delete(f.routes, "example-large")
	f.now = utc("2026-12-07T12:00:20Z")
	f.pass(r)
	if len(r.jobs) != 1 || f.state(s.ID+"@20261207T1200Z") != "skipped/revision_changed" {
		t.Fatal("ran without its route")
	}
}

func TestSlotDueDuringARunIsAnOverlap(t *testing.T) {
	f := newFixture(t)
	s := f.add(Trigger{Kind: KindEvery, Every: "15m", Anchor: utc("2026-12-07T10:00:00Z")})
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	r := &fakeRunner{result: ok0()}
	r.during = func() { f.now = f.now.Add(20 * time.Minute) }
	f.now = utc("2026-12-07T10:00:20Z")
	f.pass(r)
	if len(r.jobs) != 1 || f.state(s.ID+"@20261207T1015Z") != "skipped/overlap" {
		t.Fatalf("jobs %d, 10:15 = %s", len(r.jobs), f.state(s.ID+"@20261207T1015Z"))
	}
}

func TestSecondExecutorDoesNothing(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	l, err := lock.AcquireNamed(f.st.Dir, executorLock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T10:00:20Z")
	if rep := f.pass(r); !rep.Busy || len(r.jobs) != 0 {
		t.Fatalf("second executor ran: %+v", rep)
	}
}

func TestStoreRefusesAnotherVersion(t *testing.T) {
	f := newFixture(t)
	if err := os.MkdirAll(f.st.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.st.Path(), []byte(`{"version":2,"schedules":[],"occurrences":[]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Load(); err == nil {
		t.Fatal("version 2 was read")
	}
	if err := f.st.Disable("sch_x"); err == nil {
		t.Fatal("version 2 was rewritten")
	}
}

func TestRunStoppedByASignalIsUnknownAndHolds(t *testing.T) {
	f := newFixture(t)
	s := f.add(hourlyUTC)
	_ = f.st.Enable(s.ID, s.Revision, f.now, f.lookup)
	f.now = utc("2026-12-07T10:00:20Z")
	if _, err := Pass(context.Background(), f.st, f.clock, &fakeRunner{result: Result{Started: true, Stopped: true}}, f.lookup); err != nil {
		t.Fatal(err)
	}
	if got := f.state(s.ID + "@20261207T1000Z"); got != "unknown/stopped_by_executor" {
		t.Fatalf("state = %s", got)
	}
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T11:00:20Z")
	f.pass(r)
	if len(r.jobs) != 0 || f.state(s.ID+"@20261207T1100Z") != "skipped/unknown_outcome" {
		t.Fatal("a schedule whose run was stopped mid-turn kept running")
	}
}

func TestLiveOrphanBlocksAllAdmission(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/design/owned-schedules.md: the guard against a leftover process does not apply on Windows")
	}
	f := newFixture(t)
	a := f.add(hourlyUTC)
	b := f.add(hourlyUTC)
	_ = f.st.Enable(a.ID, a.Revision, f.now, f.lookup)
	_ = f.st.Enable(b.ID, b.Revision, f.now, f.lookup)
	orphan := a.ID + "@20261207T0900Z"
	_ = f.st.Update(func(file *File) error {
		file.record(Occurrence{ID: orphan, Schedule: a.ID, Kind: KindScheduled, State: StateRunning, PID: os.Getpid(), Started: f.now})
		return nil
	})
	r := &fakeRunner{result: ok0()}
	f.now = utc("2026-12-07T10:00:20Z")
	rep := f.pass(r)
	if len(r.jobs) != 0 || len(rep.Orphans) != 1 || rep.Orphans[0] != orphan {
		t.Fatalf("ran beside a live orphan: jobs %d, report %+v", len(r.jobs), rep)
	}
	if err := f.st.Reconcile(a.ID, orphan, "abandoned", f.now); err != nil {
		t.Fatal(err)
	}
	f.pass(r)
	if len(r.jobs) != 2 {
		t.Fatalf("after reconcile ran %d", len(r.jobs))
	}
}

func TestTheRouteIsCheckedJustBeforeEachStart(t *testing.T) {
	f := newFixture(t)
	a, b := f.add(hourlyUTC), f.add(hourlyUTC)
	_ = f.st.Enable(a.ID, a.Revision, f.now, f.lookup)
	_ = f.st.Enable(b.ID, b.Revision, f.now, f.lookup)
	off, allowed := false, 0
	lookup := func(id string) (Route, error) {
		r, err := f.lookup(id)
		if off && allowed == 0 {
			return r, &RouteRefusal{Route: id, Reason: ReasonRouteOff, Text: "off"}
		}
		if off {
			allowed--
		}
		return r, err
	}
	pass := func(r Executor) {
		t.Helper()
		if _, err := Pass(context.Background(), f.st, f.clock, r, lookup); err != nil {
			t.Fatal(err)
		}
	}
	r := &fakeRunner{result: ok0(), during: func() { off = true }}
	f.now = utc("2026-12-07T10:00:20Z")
	pass(r)
	if len(r.jobs) != 1 || f.state(b.ID+"@20261207T1000Z") != "skipped/route_off" {
		t.Fatalf("switched off during another run: %d jobs, %s", len(r.jobs), f.state(b.ID+"@20261207T1000Z"))
	}
	_ = f.st.Disable(b.ID)
	allowed = 1
	f.now = utc("2026-12-07T11:00:20Z")
	pass(r)
	o, _ := f.load().Occurrence(a.ID + "@20261207T1100Z")
	if len(r.jobs) != 1 || allowed != 0 || o == nil || o.State != StateSkipped || o.Reason != ReasonRouteOff || o.Attempt != "" {
		t.Fatalf("switched off between planning and starting: %d jobs, %+v", len(r.jobs), o)
	}
}
