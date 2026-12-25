package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/tools/networkcut/cut"
	"github.com/looptender/looptender/tools/networkcut/evidence"
)

type standIn struct {
	t         *testing.T
	now       time.Time
	virtual   bool
	marker    string
	missing   []string
	asked     bool
	offline   bool
	until     time.Time
	log       []byte
	failAfter time.Duration
	endsEarly bool
	noReply   bool
	noLanes   bool
	stuck     int
	gap       bool
	cutFails  bool
	onStart   func()
	each      func(*standIn)
	sessions  []*standInLoop
}

type standInLoop struct {
	w        *standIn
	leg      Leg
	started  bool
	closed   bool
	state    string
	lanes    []string
	control  string
	sends    int64
	retries  int
	waiting  int
	sent     int
	downAt   time.Time
	runs     []byte
	next     time.Time
	turnEnds time.Time
	failAt   time.Time
	cutSeen  bool
	retried  bool
}

func newStandIn(t *testing.T) *standIn {
	return &standIn{t: t, now: time.Date(2030, 3, 4, 9, 0, 0, 0, time.UTC), virtual: true, failAfter: 15 * time.Minute}
}

func (w *standIn) Now() time.Time              { return w.now }
func (w *standIn) Virtual() bool               { return w.virtual }
func (w *standIn) Supervised() string          { return w.marker }
func (w *standIn) Versions() string            { return "looptender: example\n" }
func (w *standIn) Cuts() ([]byte, error)       { return w.log, nil }
func (w *standIn) Missing(legs []Leg) []string { w.asked = true; return w.missing }

func (w *standIn) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	for end := w.now.Add(d); w.now.Before(end); {
		w.now = w.now.Add(min(time.Second, end.Sub(w.now)))
		if w.offline && !w.now.Before(w.until) {
			w.entry(cut.Entry{At: w.now, Event: "restored", By: cut.ByTimeLimit})
			w.offline = false
		}
		for _, s := range w.sessions {
			s.advance()
		}
	}
	if w.each != nil {
		w.each(w)
	}
	return nil
}

func (w *standIn) entry(e cut.Entry) {
	b, err := json.Marshal(e)
	if err != nil {
		w.t.Fatal(err)
	}
	w.log = append(append(w.log, b...), '\n')
}

func (w *standIn) Cut(limit time.Duration) error {
	w.offline, w.until = true, w.now.Add(limit)
	w.entry(cut.Entry{At: w.now, Event: "cut", Until: &w.until})
	if w.cutFails {
		return errors.New("the cut could not be recorded")
	}
	return nil
}

func (w *standIn) Restore() error {
	if w.stuck > 0 {
		w.stuck--
		return errors.New("sudo: a password is required")
	}
	if w.offline {
		w.entry(cut.Entry{At: w.now, Event: "restored", By: cut.ByStop})
	}
	w.offline = false
	if w.gap {
		w.now = w.now.Add(2 * time.Second)
		for _, s := range w.sessions {
			if s.started && !s.closed {
				s.next = w.now.Add(Interval)
				s.check()
			}
		}
	}
	return nil
}

func (w *standIn) Open(leg Leg, dir string) Session {
	s := &standInLoop{w: w, leg: leg, control: "enabled"}
	w.sessions = append(w.sessions, s)
	return s
}

func (s *standInLoop) Start(context.Context) error {
	if s.w.onStart != nil {
		s.w.onStart()
	}
	s.started, s.state, s.next = true, "active", s.w.now.Add(7*time.Second)
	if !s.leg.WithLanes() {
		s.turnEnds = s.w.now.Add(10 * time.Second)
	}
	return nil
}

func (s *standInLoop) StartLane(_ context.Context, n int) error {
	if s.w.offline {
		return errors.New("a lane was started during a cut")
	}
	if !s.w.noLanes {
		s.lanes = append(s.lanes, "active")
	}
	return nil
}

func (s *standInLoop) Threads() ([]Thread, error) {
	if !s.started {
		return nil, nil
	}
	threads := []Thread{{State: s.state}}
	for _, state := range s.lanes {
		threads = append(threads, Thread{State: state})
	}
	return threads, nil
}

func (s *standInLoop) Status() ([]byte, error) {
	state := map[string]any{"sendsRecorded": s.sends, "reprompts": s.retries}
	if !s.downAt.IsZero() {
		state["networkDownSince"] = s.downAt
	}
	return json.Marshal(map[string]any{"controlState": s.control, "replies": map[string]any{"pending": s.waiting, "sentToday": s.sent}, "state": state})
}

func (s *standInLoop) Runs() ([]byte, error) { return s.runs, nil }

func (s *standInLoop) Reply(ctx context.Context, limit time.Duration) error {
	if s.w.noReply {
		s.w.Sleep(ctx, limit)
		return fmt.Errorf("none was typed within %s", limit)
	}
	s.w.Sleep(ctx, 30*time.Second)
	s.waiting = 1
	return nil
}

func (s *standInLoop) Control(verb string) error {
	s.control = map[string]string{"pause": "paused", "stop": "stop requested"}[verb]
	return nil
}

func (s *standInLoop) Close() []string {
	s.closed = true
	return nil
}

func (s *standInLoop) advance() {
	if !s.started || s.closed {
		return
	}
	now := s.w.now
	if s.w.offline && !s.cutSeen {
		s.cutSeen = true
		if s.leg.WithLanes() && s.w.failAfter > 0 {
			s.failAt = now.Add(s.w.failAfter)
		}
	}
	if !s.failAt.IsZero() && !now.Before(s.failAt) && s.w.offline {
		s.failAt, s.state = time.Time{}, "error"
		for i := range s.lanes {
			s.lanes[i] = "error"
		}
	}
	if !s.turnEnds.IsZero() && !now.Before(s.turnEnds) {
		s.turnEnds, s.state = time.Time{}, "idle"
	}
	if !now.Before(s.next) {
		s.next = s.next.Add(Interval)
		s.check()
	}
}

func (s *standInLoop) check() {
	now := s.w.now
	record := map[string]any{"at": now, "event": "tick", "action": "none", "reason": "example", "state": s.state, "outcome": "succeeded"}
	switch {
	case s.control == "stop requested":
		record["action"] = "stop"
	case s.control == "paused":
	case s.state == "active":
	case s.w.offline:
		record["reason"] = decide.NetworkDownReason
		if s.downAt.IsZero() {
			s.downAt = now
		}
	default:
		if !s.downAt.IsZero() {
			record["extra"] = map[string]any{"warnings": []string{"network back: example"}}
			s.downAt = time.Time{}
		}
		if s.state == "error" {
			record["action"] = "reprompt"
			s.retries++
			s.sends++
			s.state, s.retried = "active", true
			if s.leg.Judge.RetryLanes {
				s.sends += int64(len(s.lanes))
				for i := range s.lanes {
					s.lanes[i] = "active"
				}
			} else if len(s.lanes) > 0 {
				s.sends++
			}
			if s.w.endsEarly {
				s.turnEnds = now.Add(46 * time.Second)
			}
		} else {
			record["action"] = "wake"
			s.sends++
			s.sent += s.waiting
			s.waiting = 0
			s.state, s.turnEnds = "active", now.Add(10*time.Second)
		}
	}
	b, err := json.Marshal(record)
	if err != nil {
		s.w.t.Fatal(err)
	}
	s.runs = append(append(s.runs, b...), '\n')
}

func runLegs(t *testing.T, w *standIn, legs []Leg, ctx context.Context) ([]Outcome, string, string, error) {
	t.Helper()
	var out bytes.Buffer
	dir := filepath.Join(t.TempDir(), "run")
	r := &Runner{Bench: w, Out: &out, Dir: dir, Poll: Poll}
	outcomes, err := r.Run(ctx, legs)
	return outcomes, out.String(), dir, err
}

func requireClean(t *testing.T, w *standIn) {
	t.Helper()
	if w.offline {
		t.Error("the network was left cut")
	}
	for _, s := range w.sessions {
		if !s.closed {
			t.Errorf("the %s leg's loop and threads were not stopped", s.leg.Name)
		}
	}
}

func TestEveryLegIsJudgedAndLeavesItsEvidence(t *testing.T) {
	w := newStandIn(t)
	outcomes, out, dir, err := runLegs(t, w, All, context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireClean(t, w)
	if len(outcomes) != len(All) || ExitCode(outcomes) != 0 {
		t.Fatalf("outcomes %+v\n%s", outcomes, out)
	}
	for i, o := range outcomes {
		if o.Result != Pass || o.Passed == 0 || o.Passed != o.Findings || o.CutSeconds == 0 || o.Seconds < o.CutSeconds {
			t.Errorf("%s: %+v", o.Leg, o)
		}
		for _, name := range []string{"runs.jsonl", "cuts.jsonl", "snapshots.jsonl", "report.json", "outcome.json", "steps.txt"} {
			if b, err := os.ReadFile(filepath.Join(dir, o.Leg, name)); err != nil || len(b) == 0 {
				t.Errorf("%s/%s: %v, %d bytes", o.Leg, name, err, len(b))
			}
		}
		if lanes := len(w.sessions[i].lanes); lanes != All[i].Judge.Lanes {
			t.Errorf("%s: the command started %d lanes, want %d", o.Leg, lanes, All[i].Judge.Lanes)
		}
	}
	for _, name := range []string{"versions.txt", "summary.txt", "summary.json"} {
		if b, err := os.ReadFile(filepath.Join(dir, name)); err != nil || len(b) == 0 {
			t.Errorf("%s: %v, %d bytes", name, err, len(b))
		}
	}
	table, err := os.ReadFile(filepath.Join(dir, "summary.txt"))
	if err != nil || !strings.HasSuffix(out, string(table)) || strings.Count(string(table), "\n") != 1+len(All) {
		t.Errorf("the table is not the last thing printed, with one row for each leg:\n%s", table)
	}
	for _, o := range outcomes[1:] {
		if o.CutSeconds < int((15*time.Minute)/time.Second) {
			t.Errorf("%s: the cut ended after %ds, before the turns had failed", o.Leg, o.CutSeconds)
		}
	}
}

func TestALegWithLanesWaitsForTheFirstCheckThatWaits(t *testing.T) {
	for _, failAfter := range []time.Duration{8 * time.Minute, 25 * time.Minute, 38 * time.Minute} {
		w := newStandIn(t)
		w.failAfter = failAfter
		outcomes, out, _, err := runLegs(t, w, All[1:2], context.Background())
		if err != nil || outcomes[0].Result != Pass {
			t.Fatalf("turns failing %s into the cut: %v %+v\n%s", failAfter, err, outcomes, out)
		}
		if cut := time.Duration(outcomes[0].CutSeconds) * time.Second; cut < failAfter+2*Interval || cut > failAfter+4*Interval {
			t.Errorf("turns failing %s into the cut: the cut lasted %s", failAfter, cut)
		}
		requireClean(t, w)
	}
}

func TestATurnThatNeverFailsIsHungAndSaysWhatItSaw(t *testing.T) {
	w := newStandIn(t)
	w.failAfter = 0
	outcomes, out, dir, err := runLegs(t, w, All[1:], context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireClean(t, w)
	o := outcomes[0]
	if o.Result != Hung || ExitCode(outcomes) != 3 {
		t.Fatalf("%+v\n%s", o, out)
	}
	for _, want := range []string{"thread active, lane 1 active, lane 2 active", "20 checks since the cut: 0 waited for the network, 20 sent nothing for another reason, 0 acted", "control enabled"} {
		if !strings.Contains(o.Saw, want) {
			t.Errorf("what it saw lacks %q: %s", want, o.Saw)
		}
	}
	if !strings.Contains(out, "Saw: "+o.Saw) || !strings.Contains(out, "Still waiting. Saw: thread active") {
		t.Errorf("what it saw was not printed:\n%s", out)
	}
	if cut := time.Duration(o.CutSeconds) * time.Second; cut < HungAfter || cut > HungAfter+time.Minute {
		t.Errorf("the cut lasted %s, want the %s limit", cut, HungAfter)
	}
	for _, later := range outcomes[1:] {
		if later.Result != NotRun {
			t.Errorf("%s ran after a leg that was not judged: %+v", later.Leg, later)
		}
	}
	if len(w.sessions) != 1 {
		t.Errorf("%d legs were started", len(w.sessions))
	}
	if _, err := os.Stat(filepath.Join(dir, o.Leg, "report.json")); err == nil {
		t.Error("a hung leg was judged")
	}
}

func TestLaterWakesAfterTheRetryAreJudgedNotStopped(t *testing.T) {
	w := newStandIn(t)
	w.endsEarly = true
	outcomes, out, dir, err := runLegs(t, w, All[2:3], context.Background())
	if err != nil || outcomes[0].Result != Pass {
		t.Fatalf("%v %+v\n%s", err, outcomes, out)
	}
	report, err := os.ReadFile(filepath.Join(dir, "failed-alone", "report.json"))
	if err != nil || !strings.Contains(string(report), `"saw": "sends 0 to 4, 2 wakes"`) {
		t.Fatalf("the report does not count the two wakes: %v\n%s", err, report)
	}
}

func TestControlCRestoresTheNetworkAndStopsTheLoop(t *testing.T) {
	for _, leg := range All {
		w := newStandIn(t)
		ctx, cancel := context.WithCancel(context.Background())
		w.each = func(w *standIn) {
			if w.offline && w.now.Sub(w.until.Add(-leg.Cut)) > 4*time.Minute {
				cancel()
			}
		}
		outcomes, out, dir, err := runLegs(t, w, []Leg{leg}, ctx)
		cancel()
		if err != nil || outcomes[0].Result != Interrupted || ExitCode(outcomes) != 130 {
			t.Fatalf("%s: %v %+v\n%s", leg.Name, err, outcomes, out)
		}
		requireClean(t, w)
		if !strings.Contains(out, "Restoring the network.") || !strings.Contains(out, "Saw: thread ") {
			t.Errorf("%s: the stop does not say what was done and seen:\n%s", leg.Name, out)
		}
		cuts, err := evidence.ReadCuts(w.log)
		if err != nil || len(cuts) != 1 || cuts[0].By != cut.ByStop {
			t.Errorf("%s: cuts %+v %v", leg.Name, cuts, err)
		}
		if b, err := os.ReadFile(filepath.Join(dir, leg.Name, "cuts.jsonl")); err != nil || !bytes.Equal(b, w.log) {
			t.Errorf("%s: the cut log was not kept: %v", leg.Name, err)
		}
	}
}

func TestASendDuringTheCutEndsTheRun(t *testing.T) {
	w := newStandIn(t)
	w.each = func(w *standIn) {
		if s := w.sessions[0]; w.offline && w.now.Sub(w.until.Add(-s.leg.Cut)) > 5*time.Minute {
			s.sends = 1
		}
	}
	outcomes, out, _, err := runLegs(t, w, All[3:], context.Background())
	if err != nil {
		t.Fatal(err)
	}
	requireClean(t, w)
	if outcomes[0].Result != Stopped || !strings.Contains(outcomes[0].Note, "A send was counted during the cut (0 to 1)") || outcomes[1].Result != NotRun {
		t.Fatalf("%+v\n%s", outcomes, out)
	}
}

func TestStopsThatNeedAPerson(t *testing.T) {
	cases := map[string]struct {
		leg   Leg
		setup func(*standIn)
		note  string
		saw   string
	}{
		"no reply is typed":   {All[0], func(w *standIn) { w.noReply = true }, "No reply was stored: none was typed within 12m0s", "thread idle; 6 checks since the cut: 6 waited for the network"},
		"a lane never starts": {All[1], func(w *standIn) { w.noLanes = true }, "The thread and 2 lanes were not all working within 7m0s", "thread active, BB lists 0 of 2 lanes; 4 checks before any cut"},
		"the cut reaches its time limit": {All[0], func(w *standIn) {
			w.each = func(w *standIn) {
				if w.offline {
					w.until = w.now
				}
			}
		}, "The cut ended at its time limit before this step was done", "thread idle"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newStandIn(t)
			c.setup(w)
			outcomes, out, _, err := runLegs(t, w, []Leg{c.leg}, context.Background())
			if err != nil {
				t.Fatal(err)
			}
			requireClean(t, w)
			o := outcomes[0]
			if o.Result != Stopped || !strings.Contains(o.Note, c.note) || !strings.Contains(o.Saw, c.saw) {
				t.Fatalf("%+v\n%s", o, out)
			}
		})
	}
}

func TestARestoreIsTriedAgainAndWhatIsLeftIsSaid(t *testing.T) {
	w := newStandIn(t)
	w.stuck = 4
	outcomes, out, _, err := runLegs(t, w, All[:1], context.Background())
	if err != nil || outcomes[0].Result != Stopped || len(outcomes[0].Left) != 0 {
		t.Fatalf("%v %+v", err, outcomes)
	}
	requireClean(t, w)
	if !strings.Contains(out, "The network is not back yet (try 3 of 10)") || !strings.Contains(out, "The network is back.") {
		t.Fatalf("the restore was not tried again:\n%s", out)
	}

	w = newStandIn(t)
	w.stuck = 1000
	outcomes, out, dir, err := runLegs(t, w, All[:2], context.Background())
	if err != nil {
		t.Fatal(err)
	}
	o := outcomes[0]
	if len(o.Left) != 1 || !strings.Contains(o.Left[0], "THE NETWORK WAS NOT RESTORED by this command after 10 tries") || !strings.Contains(o.Left[0], "sudo networkcut stop") {
		t.Fatalf("the person is not told to restore the network: %+v\n%s", o, out)
	}
	if !w.sessions[0].closed {
		t.Error("the loop and threads were left running because the restore failed")
	}
	if strings.Contains(out, "its threads are stopped") {
		t.Errorf("the run says everything is stopped:\n%s", out)
	}
	table, _ := os.ReadFile(filepath.Join(dir, "summary.txt"))
	if !strings.Contains(string(table), "LEFT FOR YOU: THE NETWORK WAS NOT RESTORED") || outcomes[1].Result != NotRun {
		t.Errorf("the table does not say what is left:\n%s", table)
	}
}

func TestACutThatFailsAfterTakingEffectIsRestored(t *testing.T) {
	for _, leg := range All[:2] {
		w := newStandIn(t)
		w.cutFails = true
		outcomes, out, _, err := runLegs(t, w, []Leg{leg}, context.Background())
		if err != nil || outcomes[0].Result != Stopped || !strings.Contains(outcomes[0].Note, "The network was not cut") {
			t.Fatalf("%v %+v\n%s", err, outcomes, out)
		}
		requireClean(t, w)
	}
}

func TestAnInterruptStartsNothingMore(t *testing.T) {
	w := newStandIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	w.onStart = cancel
	outcomes, out, _, err := runLegs(t, w, All[1:3], ctx)
	if err != nil || outcomes[0].Result != Interrupted || outcomes[1].Result != NotRun {
		t.Fatalf("%v %+v\n%s", err, outcomes, out)
	}
	if len(w.sessions) != 1 || len(w.sessions[0].lanes) != 0 || len(w.log) != 0 {
		t.Errorf("after the interrupt %d legs and %d lanes were started", len(w.sessions), len(w.sessions[0].lanes))
	}
	requireClean(t, w)

	w = newStandIn(t)
	ctx, cancel = context.WithCancel(context.Background())
	cancel()
	outcomes, out, _, err = runLegs(t, w, All, ctx)
	if err != nil || outcomes[0].Result != Interrupted || outcomes[1].Result != NotRun || ExitCode(outcomes) != 130 {
		t.Fatalf("%v %+v\n%s", err, outcomes, out)
	}
	for _, s := range w.sessions {
		if s.started {
			t.Error("a leg was started after the interrupt")
		}
	}

	w = newStandIn(t)
	ctx, cancel = context.WithCancel(context.Background())
	first := true
	w.onStart = func() {
		if !first {
			t.Error("the second leg was started after the interrupt")
		}
		first = false
	}
	closing := &closeHook{standIn: w, cancel: cancel}
	var buf bytes.Buffer
	r := &Runner{Bench: closing, Out: &buf, Dir: filepath.Join(t.TempDir(), "run"), Poll: Poll}
	outcomes, err = r.Run(ctx, All[:2])
	if err != nil || outcomes[0].Result != Pass || outcomes[1].Result != Interrupted || !strings.Contains(outcomes[1].Note, "before this leg started anything") {
		t.Fatalf("%v %+v\n%s", err, outcomes, &buf)
	}
	if len(w.sessions) != 1 {
		t.Errorf("%d legs were opened", len(w.sessions))
	}
}

type closeHook struct {
	*standIn
	cancel context.CancelFunc
}

func (c *closeHook) Open(leg Leg, dir string) Session {
	return &closing{Session: c.standIn.Open(leg, dir), cancel: c.cancel}
}

type closing struct {
	Session
	cancel context.CancelFunc
}

func (c *closing) Close() []string {
	left := c.Session.Close()
	c.cancel()
	return left
}

func TestACheckRecordedWhileTheRestoreRunsIsCounted(t *testing.T) {
	for _, leg := range []Leg{All[0], All[1], All[3]} {
		w := newStandIn(t)
		w.gap = true
		outcomes, out, _, err := runLegs(t, w, []Leg{leg}, context.Background())
		if err != nil || outcomes[0].Result != Pass {
			t.Fatalf("%s: %v %+v\n%s", leg.Name, err, outcomes, out)
		}
	}
}

func TestTheIdleLegStaysInsideOneUTCDay(t *testing.T) {
	if DayMargin < IdleLimit {
		t.Fatalf("the margin %s is shorter than the idle leg's limits %s", DayMargin, IdleLimit)
	}
	for start, waits := range map[time.Duration]bool{23*time.Hour + 10*time.Minute: false, 23*time.Hour + 20*time.Minute: true, 23*time.Hour + 58*time.Minute: true} {
		w := newStandIn(t)
		w.now = time.Date(2030, 3, 4, 0, 0, 0, 0, time.UTC).Add(start)
		w.noReply = true
		outcomes, out, _, err := runLegs(t, w, All[:1], context.Background())
		if err != nil || outcomes[0].Result != Stopped {
			t.Fatalf("%v %+v\n%s", err, outcomes, out)
		}
		if waited := strings.Contains(out, "Waiting for the next one"); waited != waits {
			t.Errorf("started at %s: waited for the next day: %t, want %t", start, waited, waits)
		}
		if day := w.sessions[0].w.now.Day(); !waits && day != 4 {
			t.Errorf("started at %s: a leg at its limits ended on day %d", start, day)
		}
	}
}

func TestAnEvidenceFolderInsideACheckoutIsRefused(t *testing.T) {
	repo := t.TempDir()
	if err := os.Mkdir(filepath.Join(repo, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	w := newStandIn(t)
	var out bytes.Buffer
	r := &Runner{Bench: w, Out: &out, Dir: filepath.Join(repo, "evidence", "run"), Poll: Poll}
	outcomes, err := r.Run(context.Background(), All)
	if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "inside the Git checkout") || outcomes != nil || w.asked || len(w.sessions) != 0 {
		t.Fatalf("%v %+v, asked %t, %d legs", err, outcomes, w.asked, len(w.sessions))
	}
}

type lostTerminal struct{}

func (lostTerminal) Write([]byte) (int, error) { return 0, errors.New("input/output error") }

func TestStepsAreKeptWhenTheTerminalIsGone(t *testing.T) {
	w := newStandIn(t)
	dir := filepath.Join(t.TempDir(), "run")
	r := &Runner{Bench: w, Out: lostTerminal{}, Dir: dir, Poll: Poll}
	outcomes, err := r.Run(context.Background(), All[:1])
	if err != nil || outcomes[0].Result != Pass {
		t.Fatalf("%v %+v", err, outcomes)
	}
	steps, err := os.ReadFile(filepath.Join(dir, "idle", "steps.txt"))
	if err != nil || !strings.Contains(string(steps), "Leg idle: pass") || !strings.Contains(string(steps), "its threads are stopped") {
		t.Fatalf("%v\n%s", err, steps)
	}
}

func TestRefusalsStartNothing(t *testing.T) {
	cases := map[string]struct {
		setup   func(*standIn)
		outside bool
		want    error
		says    []string
	}{
		"outside a virtual machine": {func(w *standIn) { w.virtual = false }, false, ErrRefused,
			[]string{"this is not a virtual machine", "real agent conversations", "cut this machine's whole network", "--outside-a-virtual-machine"}},
		"from an agent's session": {func(w *standIn) { w.marker = "BB_THREAD_ID" }, false, ErrRefused, []string{"BB_THREAD_ID is set", "ordinary terminal"}},
		"not ready": {func(w *standIn) {
			w.missing = []string{"Claude Code is not signed in: run claude and sign in.", "BB does not answer."}
		}, false, ErrNotReady, []string{"missing  Claude Code is not signed in: run claude and sign in.\nmissing  BB does not answer.\nNot ready. Nothing was started and nothing was cut.\n"}},
		"outside, with the flag, and not ready": {func(w *standIn) {
			w.virtual = false
			w.missing = []string{"This machine is not marked."}
		}, true, ErrNotReady, []string{"The cut itself still refuses", "missing  This machine is not marked."}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			w := newStandIn(t)
			c.setup(w)
			var out bytes.Buffer
			dir := filepath.Join(t.TempDir(), "run")
			r := &Runner{Bench: w, Out: &out, Dir: dir, Poll: Poll, OutsideMachine: c.outside}
			outcomes, err := r.Run(context.Background(), All)
			if !errors.Is(err, c.want) || outcomes != nil || len(w.sessions) != 0 || len(w.log) != 0 {
				t.Fatalf("%v %+v, %d legs started", err, outcomes, len(w.sessions))
			}
			if _, statErr := os.Stat(dir); statErr == nil {
				t.Error("a refused run left a folder")
			}
			if w.asked != errors.Is(c.want, ErrNotReady) {
				t.Errorf("readiness asked: %t", w.asked)
			}
			for _, want := range c.says {
				if !strings.Contains(out.String()+err.Error(), want) {
					t.Errorf("the refusal lacks %q:\n%s%v", want, &out, err)
				}
			}
		})
	}
}

func TestChooseAndExitCode(t *testing.T) {
	if legs, err := Choose(""); err != nil || len(legs) != 5 {
		t.Fatalf("%v %v", legs, err)
	}
	if legs, err := Choose("stop, idle"); err != nil || len(legs) != 2 || legs[0].Name != "stop" || legs[1].Name != "idle" {
		t.Fatalf("%v %v", legs, err)
	}
	for _, bad := range []string{"example", "idle,idle", "idle,"} {
		if _, err := Choose(bad); err == nil {
			t.Errorf("%q was accepted", bad)
		}
	}
	for want, results := range map[int][]string{0: {Pass, Pass}, 1: {Pass, Fail}, 3: {Fail, Hung, NotRun}, 130: {Pass, Interrupted, NotRun}} {
		var outcomes []Outcome
		for _, r := range results {
			outcomes = append(outcomes, Outcome{Result: r})
		}
		if got := ExitCode(outcomes); got != want {
			t.Errorf("%v: exit %d, want %d", results, got, want)
		}
	}
}
