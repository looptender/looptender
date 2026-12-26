package live

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/looptender/looptender/tools/networkcut/evidence"
)

const (
	Interval      = 2 * time.Minute
	Poll          = 3 * time.Second
	IdleCut       = 20 * time.Minute
	LanesCut      = 60 * time.Minute
	HungAfter     = 40 * time.Minute
	WorkingWithin = 7 * time.Minute
	ReplyWithin   = 12 * time.Minute
	IdleLimit     = 6*Interval + ReplyWithin + time.Minute + 5*Interval + 2*Interval + time.Minute
	DayMargin     = IdleLimit + 5*time.Minute
	RestoreTries  = 10
	Lanes         = 2
	MaxSends      = 20

	IdleTask = "Each time you receive a message in this conversation, answer with the single word ready. Run no command and change no file."
	LaneTask = "Run the command sleep 20 sixty times, one command at a time, never in the background and never combined, and say the count after each one. Start now and ask nothing. Change no file. Do nothing else."

	Pass        = "pass"
	Fail        = "FAIL"
	Hung        = "hung, not judged"
	Stopped     = "stopped, not judged"
	Interrupted = "interrupted, not judged"
	NotRun      = "not run"

	told = 5 * time.Minute
)

var (
	ErrRefused  = errors.New("refused")
	ErrNotReady = errors.New("not ready")

	errLimit = errors.New("the limit passed")
)

type Leg struct {
	Name  string
	Judge evidence.Leg
	Cut   time.Duration
	Task  string
}

func (l Leg) WithLanes() bool { return l.Judge.Lanes > 0 }

var All = []Leg{
	{Name: "idle", Judge: evidence.Leg{Name: evidence.Idle}, Cut: IdleCut, Task: IdleTask},
	{Name: "failed-retried", Judge: evidence.Leg{Name: evidence.FailedTurn, Lanes: Lanes, RetryLanes: true}, Cut: LanesCut, Task: LaneTask},
	{Name: "failed-alone", Judge: evidence.Leg{Name: evidence.FailedTurn, Lanes: Lanes}, Cut: LanesCut, Task: LaneTask},
	{Name: "pause", Judge: evidence.Leg{Name: evidence.Pause, Lanes: Lanes, RetryLanes: true}, Cut: LanesCut, Task: LaneTask},
	{Name: "stop", Judge: evidence.Leg{Name: evidence.Stop, Lanes: Lanes, RetryLanes: true}, Cut: LanesCut, Task: LaneTask},
}

func Names() string {
	var names []string
	for _, l := range All {
		names = append(names, l.Name)
	}
	return strings.Join(names, ", ")
}

func Choose(list string) ([]Leg, error) {
	if strings.TrimSpace(list) == "" {
		return slices.Clone(All), nil
	}
	var chosen []Leg
	for _, name := range strings.Split(list, ",") {
		name = strings.TrimSpace(name)
		at := slices.IndexFunc(All, func(l Leg) bool { return l.Name == name })
		if at < 0 {
			return nil, fmt.Errorf("--legs takes %s; %q is none of them", Names(), name)
		}
		if slices.ContainsFunc(chosen, func(l Leg) bool { return l.Name == name }) {
			return nil, fmt.Errorf("--legs names %s twice", name)
		}
		chosen = append(chosen, All[at])
	}
	return chosen, nil
}

type Thread struct {
	State string
}

type Session interface {
	Start(ctx context.Context) error
	StartLane(ctx context.Context, n int) error
	Threads() ([]Thread, error)
	Status() ([]byte, error)
	Runs() ([]byte, error)
	Reply(ctx context.Context, limit time.Duration) error
	Control(verb string) error
	Close() []string
}

type Bench interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
	Virtual() bool
	Supervised() string
	Missing(legs []Leg) []string
	Versions() string
	Open(leg Leg, dir string) Session
	Cut(limit time.Duration) error
	Restore() error
	Cuts() ([]byte, error)
}

type Outcome struct {
	Leg        string   `json:"leg"`
	Result     string   `json:"result"`
	Note       string   `json:"note,omitempty"`
	Saw        string   `json:"saw,omitempty"`
	Passed     int      `json:"passed"`
	Findings   int      `json:"findings"`
	CutSeconds int      `json:"cutSeconds"`
	Seconds    int      `json:"seconds"`
	Left       []string `json:"left,omitempty"`
}

func (o Outcome) Judged() bool { return o.Result == Pass || o.Result == Fail }

type Runner struct {
	Bench          Bench
	Out            io.Writer
	Dir            string
	Poll           time.Duration
	OutsideMachine bool
}

func (r *Runner) say(w io.Writer, format string, args ...any) {
	fmt.Fprintf(w, "%s  %s\n", r.Bench.Now().Format("15:04:05"), fmt.Sprintf(format, args...))
}

func (r *Runner) Run(ctx context.Context, legs []Leg) ([]Outcome, error) {
	if marker := r.Bench.Supervised(); marker != "" {
		return nil, fmt.Errorf("%w: %s is set, so this is an agent's session. The legs start real conversations and need a person's password and typed reply; run this from an ordinary terminal", ErrRefused, marker)
	}
	if !r.Bench.Virtual() {
		if !r.OutsideMachine {
			return nil, fmt.Errorf("%w: this is not a virtual machine. The legs start real agent conversations on the accounts signed in here, start loops, and cut this machine's whole network for up to %s at a time, so run them inside a virtual machine you prepared and can throw away. --outside-a-virtual-machine lifts this refusal only: `networkcut cut` keeps its own and has no option to skip it", ErrRefused, LanesCut)
		}
		r.say(r.Out, "This is not a virtual machine, and you passed --outside-a-virtual-machine. The cut itself still refuses outside Apple's virtual Mac.")
	}
	if repo := Checkout(r.Dir); repo != "" {
		return nil, fmt.Errorf("%w: the evidence folder %s would be inside the Git checkout at %s, and looptender init refuses a loop's folder inside a checkout. Pass --out with a folder outside every checkout", ErrRefused, r.Dir, repo)
	}
	if missing := r.Bench.Missing(legs); len(missing) > 0 {
		for _, m := range missing {
			fmt.Fprintln(r.Out, "missing  "+m)
		}
		fmt.Fprintln(r.Out, "Not ready. Nothing was started and nothing was cut.")
		return nil, ErrNotReady
	}
	if err := os.MkdirAll(r.Dir, 0o700); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(r.Dir, "versions.txt"), []byte(r.Bench.Versions()), 0o600); err != nil {
		return nil, err
	}
	r.say(r.Out, "Ready. The evidence goes to %s.", r.Dir)
	outcomes := make([]Outcome, len(legs))
	for i, leg := range legs {
		outcomes[i] = Outcome{Leg: leg.Name, Result: NotRun}
	}
	for i, leg := range legs {
		if ctx.Err() != nil {
			outcomes[i] = Outcome{Leg: leg.Name, Result: Interrupted, Note: "The run was interrupted before this leg started anything."}
			break
		}
		outcomes[i] = r.leg(ctx, leg)
		if !outcomes[i].Judged() {
			break
		}
	}
	table := Table(outcomes)
	fmt.Fprint(r.Out, "\n"+table)
	summary, err := json.MarshalIndent(outcomes, "", "  ")
	if err != nil {
		return outcomes, err
	}
	return outcomes, errors.Join(
		os.WriteFile(filepath.Join(r.Dir, "summary.txt"), []byte(table), 0o600),
		os.WriteFile(filepath.Join(r.Dir, "summary.json"), append(summary, '\n'), 0o600))
}

func Checkout(dir string) string {
	at, err := filepath.Abs(dir)
	if err != nil {
		return ""
	}
	for {
		if _, err := os.Lstat(filepath.Join(at, ".git")); err == nil {
			return at
		}
		up := filepath.Dir(at)
		if up == at {
			return ""
		}
		at = up
	}
}

type both struct{ first, second io.Writer }

func (b both) Write(p []byte) (int, error) {
	b.first.Write(p)
	b.second.Write(p)
	return len(p), nil
}

func ExitCode(outcomes []Outcome) int {
	code := 0
	for _, o := range outcomes {
		switch {
		case o.Result == Interrupted:
			return 130
		case !o.Judged():
			code = 3
		case o.Result == Fail && code == 0:
			code = 1
		}
	}
	return code
}

func Table(outcomes []Outcome) string {
	var b bytes.Buffer
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "Leg\tResult\tExpectations\tCut\tTook\tNote")
	for _, o := range outcomes {
		met, cut, took := "-", "-", "-"
		if o.Judged() {
			met = fmt.Sprintf("%d of %d", o.Passed, o.Findings)
		}
		if o.CutSeconds > 0 {
			cut = (time.Duration(o.CutSeconds) * time.Second).String()
		}
		if o.Result != NotRun {
			took = (time.Duration(o.Seconds) * time.Second).String()
		}
		note := o.Note
		if o.Saw != "" {
			note += " Saw: " + o.Saw
		}
		if len(o.Left) > 0 {
			note += " LEFT FOR YOU: " + strings.Join(o.Left, " ")
		}
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", o.Leg, o.Result, met, cut, took, strings.TrimSpace(note))
	}
	w.Flush()
	return b.String()
}

type halt struct {
	result string
	note   string
}

func (h halt) Error() string { return h.note }

func stopped(format string, args ...any) error {
	return halt{Stopped, fmt.Sprintf(format, args...)}
}

func limit(err error, format string, args ...any) error {
	if errors.Is(err, errLimit) {
		return stopped(format, args...)
	}
	return err
}

type attempt struct {
	r         *Runner
	ctx       context.Context
	leg       Leg
	dir       string
	out       io.Writer
	s         Session
	started   bool
	cutting   bool
	wasCut    bool
	cutAt     time.Time
	cutFor    time.Duration
	sends     int64
	atCut     int
	returned  time.Time
	snapshots []evidence.Snapshot
}

func (r *Runner) leg(ctx context.Context, leg Leg) Outcome {
	began := r.Bench.Now()
	dir := filepath.Join(r.Dir, leg.Name)
	a := &attempt{r: r, ctx: ctx, leg: leg, dir: dir, out: r.Out}
	if err := os.MkdirAll(filepath.Join(dir, "work"), 0o700); err != nil {
		return Outcome{Leg: leg.Name, Result: Stopped, Note: err.Error()}
	}
	if steps, err := os.OpenFile(filepath.Join(dir, "steps.txt"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		defer steps.Close()
		a.out = both{steps, r.Out}
	}
	fmt.Fprintln(a.out)
	a.note("Leg %s begins.", leg.Name)
	a.s = r.Bench.Open(leg, filepath.Join(dir, "work"))
	o := a.outcome()
	o.Seconds = int(r.Bench.Now().Sub(began).Round(time.Second) / time.Second)
	o.CutSeconds = int(a.cutFor.Round(time.Second) / time.Second)
	a.note("Leg %s: %s after %s.", leg.Name, o.Result, time.Duration(o.Seconds)*time.Second)
	if b, err := json.MarshalIndent(o, "", "  "); err == nil {
		a.keep("outcome.json", append(b, '\n'))
	}
	return o
}

func (a *attempt) outcome() (o Outcome) {
	defer func() { o.Left = a.finish() }()
	o.Leg = a.leg.Name
	report, err := a.run()
	var h halt
	switch {
	case err == nil:
		o.Result = Fail
		if report.Pass {
			o.Result = Pass
		}
		o.Findings = len(report.Findings)
		for _, f := range report.Findings {
			if f.Pass {
				o.Passed++
			} else if o.Note == "" {
				o.Note = fmt.Sprintf("%s (%s).", f.Expect, f.Saw)
			}
		}
		return o
	case a.ctx.Err() != nil:
		o.Result, o.Note = Interrupted, "The run was interrupted."
	case errors.As(err, &h):
		o.Result, o.Note = h.result, sentence(h.note)
	default:
		o.Result, o.Note = Stopped, sentence(err.Error())
	}
	o.Saw = a.seen()
	a.note("%s: %s", strings.ToUpper(o.Result), o.Note)
	a.note("Saw: %s", o.Saw)
	return o
}

func sentence(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func (a *attempt) note(format string, args ...any) { a.r.say(a.out, format, args...) }

func (a *attempt) keep(name string, body []byte) {
	if err := os.WriteFile(filepath.Join(a.dir, name), body, 0o600); err != nil {
		a.note("NOT KEPT: %s (%v).", name, err)
	}
}

func (a *attempt) finish() []string {
	var left []string
	if a.cutting {
		a.note("Restoring the network.")
		var err error
		for try := 1; try <= RestoreTries; try++ {
			if err = a.r.Bench.Restore(); err == nil {
				break
			}
			a.note("The network is not back yet (try %d of %d): %v.", try, RestoreTries, err)
			if try < RestoreTries {
				a.r.Bench.Sleep(context.Background(), a.r.Poll)
			}
		}
		if err != nil {
			left = append(left, fmt.Sprintf("THE NETWORK WAS NOT RESTORED by this command after %d tries (%v). Run: sudo networkcut stop. The cut also ends by itself at its time limit.", RestoreTries, err))
		} else {
			a.restored()
			a.note("The network is back.")
		}
	}
	left = append(left, a.s.Close()...)
	for _, line := range left {
		a.note("%s", line)
	}
	if len(left) == 0 {
		a.note("The loop, its supervisor and its threads are stopped.")
	}
	if raw, err := a.s.Runs(); err == nil && len(raw) > 0 {
		a.keep("runs.jsonl", raw)
	}
	if a.wasCut {
		if raw, err := a.r.Bench.Cuts(); err == nil {
			a.keep("cuts.jsonl", raw)
		} else {
			a.note("NOT KEPT: the cut log (%v).", err)
		}
	}
	return left
}

func (a *attempt) restored() {
	a.cutting = false
	a.cutFor = a.r.Bench.Now().Sub(a.cutAt)
}

func (a *attempt) run() (evidence.Report, error) {
	var none evidence.Report
	if a.leg.Judge.Name == evidence.Idle {
		now := a.r.Bench.Now().UTC()
		midnight := now.Truncate(24 * time.Hour).Add(24 * time.Hour)
		if left := midnight.Sub(now); left < DayMargin {
			a.note("Replies are counted by UTC day, and the day ends in %s. Waiting for the next one.", left.Round(time.Second))
			if err := a.r.Bench.Sleep(a.ctx, left+time.Minute); err != nil {
				return none, err
			}
		}
	}
	if err := a.ctx.Err(); err != nil {
		return none, err
	}
	if err := a.s.Start(a.ctx); err != nil {
		return none, err
	}
	a.started = true
	a.note("The thread and its loop are started.")
	if !a.leg.WithLanes() {
		return a.idle()
	}
	for n := 1; n <= a.leg.Judge.Lanes; n++ {
		if err := a.ctx.Err(); err != nil {
			return none, err
		}
		if err := a.s.StartLane(a.ctx, n); err != nil {
			return none, err
		}
	}
	a.note("This command started %d lanes under the thread, with the project and the parent named.", a.leg.Judge.Lanes)
	return a.withLanes()
}

func (a *attempt) idle() (evidence.Report, error) {
	var none evidence.Report
	if err := a.until("A wake's turn has just ended.", 6*Interval, a.freshWake); err != nil {
		return none, limit(err, "no wake's turn ended soon enough before the next check within %s", 6*Interval)
	}
	if err := a.cut(); err != nil {
		return none, err
	}
	a.note("YOUR STEP: type one short line below for the loop, then press Return and Control-D. It waits %s.", ReplyWithin)
	if err := a.s.Reply(a.ctx, ReplyWithin); err != nil {
		return none, stopped("no reply was stored: %v", err)
	}
	if err := a.until("The reply is waiting.", time.Minute, a.replyWaiting); err != nil {
		return none, limit(err, "the status shows no waiting reply")
	}
	if err := a.until("Three checks waited for the network.", 5*Interval, a.since(&a.atCut, 3, waiting)); err != nil {
		return none, limit(err, "three checks did not wait for the network within %s", 5*Interval)
	}
	if err := a.restore(); err != nil {
		return none, err
	}
	if err := a.until("The first check after the return acted.", 2*Interval+time.Minute, a.sinceReturn(1, acting)); err != nil {
		return none, limit(err, "no check acted within %s of the network's return", 2*Interval+time.Minute)
	}
	return a.judge()
}

func (a *attempt) withLanes() (evidence.Report, error) {
	var none evidence.Report
	if err := a.until("The thread and its lanes are all working.", WorkingWithin, a.working); err != nil {
		return none, limit(err, "the thread and %d lanes were not all working within %s", a.leg.Judge.Lanes, WorkingWithin)
	}
	if err := a.cut(); err != nil {
		return none, err
	}
	a.note("With a turn running, checks read the thread as working until its turn fails for good. Waiting up to %s for the first check that waits for the network.", HungAfter)
	if err := a.until("A check waited for the network.", HungAfter, a.since(&a.atCut, 1, waiting)); err != nil {
		if !errors.Is(err, errLimit) {
			return none, err
		}
		threads, _ := a.s.Threads()
		if slices.ContainsFunc(threads, func(t Thread) bool { return t.State == "active" }) {
			return none, halt{Hung, fmt.Sprintf("a turn still shows as working %s into the cut, and no check has waited for the network", HungAfter)}
		}
		return none, stopped("no check waited for the network within %s of the cut", HungAfter)
	}
	held := a.leg.Judge.Name == evidence.Pause || a.leg.Judge.Name == evidence.Stop
	if held {
		if err := a.s.Control(a.leg.Judge.Name); err != nil {
			return none, stopped("the loop did not accept %s: %v", a.leg.Judge.Name, err)
		}
		a.note("The loop accepted %s.", a.leg.Judge.Name)
		mark, err := a.mark()
		if err != nil {
			return none, err
		}
		if err := a.until("One check ran while the loop was held.", 3*Interval, a.since(&mark, 1, every)); err != nil {
			return none, limit(err, "no check ran within %s of the %s", 3*Interval, a.leg.Judge.Name)
		}
	} else if err := a.until("Two more checks waited for the network.", 4*Interval, a.since(&a.atCut, 3, waiting)); err != nil {
		return none, limit(err, "two more checks did not wait for the network within %s", 4*Interval)
	}
	if err := a.restore(); err != nil {
		return none, err
	}
	if held {
		if err := a.until("Two checks ran with the network back.", 4*Interval, a.sinceReturn(2, every)); err != nil {
			return none, limit(err, "two checks did not run within %s of the network's return", 4*Interval)
		}
		return a.judge()
	}
	if err := a.until("The first check after the return acted.", 2*Interval+time.Minute, a.sinceReturn(1, acting)); err != nil {
		return none, limit(err, "no check acted within %s of the network's return", 2*Interval+time.Minute)
	}
	mark, err := a.mark()
	if err != nil {
		return none, err
	}
	if err := a.until("Two more checks ran.", 4*Interval, a.since(&mark, 2, every)); err != nil {
		return none, limit(err, "two more checks did not run within %s", 4*Interval)
	}
	return a.judge()
}

func (a *attempt) until(what string, within time.Duration, done func() (bool, error)) error {
	b := a.r.Bench
	end, last := b.Now().Add(within), b.Now()
	for {
		ok, err := done()
		if err != nil {
			return err
		}
		if ok {
			a.note("%s", what)
			return nil
		}
		if !b.Now().Before(end) {
			return errLimit
		}
		if err := a.guard(); err != nil {
			return err
		}
		if b.Now().Sub(last) >= told {
			last = b.Now()
			a.note("Still waiting. Saw: %s", a.seen())
		}
		if err := b.Sleep(a.ctx, a.r.Poll); err != nil {
			return err
		}
	}
}

type loopStatus struct {
	Control string
	Sends   int64
	Waiting int
}

func (a *attempt) status() (loopStatus, error) {
	raw, err := a.s.Status()
	if err != nil {
		return loopStatus{}, err
	}
	var s struct {
		ControlState string `json:"controlState"`
		Replies      struct {
			Pending int `json:"pending"`
		} `json:"replies"`
		State *struct {
			SendsRecorded int64 `json:"sendsRecorded"`
		} `json:"state"`
	}
	if err := json.Unmarshal(raw, &s); err != nil || s.ControlState == "" {
		return loopStatus{}, errors.New("the status output is not the expected JSON")
	}
	st := loopStatus{Control: s.ControlState, Waiting: s.Replies.Pending}
	if s.State != nil {
		st.Sends = s.State.SendsRecorded
	}
	return st, nil
}

func (a *attempt) checks() ([]evidence.Check, error) {
	raw, err := a.s.Runs()
	if err != nil {
		return nil, err
	}
	return evidence.ReadChecks(raw[:bytes.LastIndexByte(raw, '\n')+1])
}

func (a *attempt) mark() (int, error) {
	checks, err := a.checks()
	return len(checks), err
}

func waiting(c evidence.Check) bool {
	return c.Action == "none" && c.Cause == evidence.CauseNetworkDown
}

func acting(c evidence.Check) bool { return c.Action != "none" && c.Action != "stop" }

func every(evidence.Check) bool { return true }

func tally(checks []evidence.Check, is func(evidence.Check) bool) int {
	n := 0
	for _, c := range checks {
		if is(c) {
			n++
		}
	}
	return n
}

func (a *attempt) since(mark *int, n int, is func(evidence.Check) bool) func() (bool, error) {
	return func() (bool, error) {
		checks, err := a.checks()
		if err != nil {
			return false, err
		}
		return tally(checks[min(*mark, len(checks)):], is) >= n, nil
	}
}

func (a *attempt) sinceReturn(n int, is func(evidence.Check) bool) func() (bool, error) {
	return func() (bool, error) {
		checks, err := a.checks()
		if err != nil {
			return false, err
		}
		return tally(checks, func(c evidence.Check) bool { return !c.At.Before(a.returned) && is(c) }) >= n, nil
	}
}

func (a *attempt) guard() error {
	if !a.started {
		return nil
	}
	st, err := a.status()
	if err != nil {
		return stopped("the loop's status could not be read: %v", err)
	}
	if !slices.Contains([]string{"enabled", "paused", "stop requested"}, st.Control) {
		return stopped("the loop is %q; a person must look at it", st.Control)
	}
	if !a.cutting {
		return nil
	}
	checks, err := a.checks()
	if err != nil {
		return err
	}
	if n := tally(checks[min(a.atCut, len(checks)):], acting); n > 0 {
		return stopped("the loop acted during the cut, in %d check(s)", n)
	}
	if st.Sends != a.sends {
		return stopped("a send was counted during the cut (%d to %d)", a.sends, st.Sends)
	}
	raw, err := a.r.Bench.Cuts()
	if err != nil {
		return stopped("the cut log could not be read: %v", err)
	}
	cuts, err := evidence.ReadCuts(raw)
	if err != nil {
		return stopped("the cut log could not be read: %v", err)
	}
	if len(cuts) == 0 || !cuts[len(cuts)-1].To.IsZero() {
		a.restored()
		return stopped("the cut ended at its time limit before this step was done")
	}
	return nil
}

func (a *attempt) snap(step string) error {
	raw, err := a.s.Status()
	if err != nil {
		return stopped("the %s snapshot failed: %v", step, err)
	}
	s, err := evidence.ReadStatus(step, raw, a.r.Bench.Now())
	if err != nil {
		return stopped("the %s snapshot failed: %v", step, err)
	}
	a.snapshots = append(a.snapshots, s)
	var all []byte
	for _, taken := range a.snapshots {
		line, err := json.Marshal(taken)
		if err != nil {
			return err
		}
		all = append(append(all, line...), '\n')
	}
	a.keep("snapshots.jsonl", all)
	a.note("Snapshot %s: control %s, %d sends, %d re-prompts, network down %t, %d replies waiting.", step, s.Control, s.SendsRecorded, s.Reprompts, s.NetworkDown, s.RepliesWaiting)
	return nil
}

func (a *attempt) cut() error {
	if err := a.snap(evidence.Before); err != nil {
		return err
	}
	st, err := a.status()
	if err != nil {
		return err
	}
	if a.atCut, err = a.mark(); err != nil {
		return err
	}
	a.sends, a.cutting, a.wasCut, a.cutAt = st.Sends, true, true, a.r.Bench.Now()
	if err := a.r.Bench.Cut(a.leg.Cut); err != nil {
		return stopped("the network was not cut: %v", err)
	}
	a.cutAt = a.r.Bench.Now()
	a.note("The network is cut. It comes back by itself after %s if this command does not end the cut first.", a.leg.Cut)
	return nil
}

func (a *attempt) restore() error {
	if err := a.guard(); err != nil {
		return err
	}
	if err := a.snap(evidence.During); err != nil {
		return err
	}
	if err := a.r.Bench.Restore(); err != nil {
		return stopped("the network was not restored: %v", err)
	}
	a.restored()
	raw, err := a.r.Bench.Cuts()
	if err != nil {
		return stopped("the cut log could not be read: %v", err)
	}
	cuts, err := evidence.ReadCuts(raw)
	if err != nil || len(cuts) == 0 || cuts[len(cuts)-1].To.IsZero() {
		return stopped("the cut log does not record the restore")
	}
	a.returned = cuts[len(cuts)-1].To
	a.note("The network is back, %s after the cut.", a.cutFor.Round(time.Second))
	return nil
}

func (a *attempt) judge() (evidence.Report, error) {
	var none evidence.Report
	if err := a.snap(evidence.After); err != nil {
		return none, err
	}
	checks, err := a.checks()
	if err != nil {
		return none, err
	}
	raw, err := a.r.Bench.Cuts()
	if err != nil {
		return none, stopped("the cut log could not be read: %v", err)
	}
	cuts, err := evidence.ReadCuts(raw)
	if err != nil {
		return none, stopped("the cut log could not be read: %v", err)
	}
	report, err := evidence.Judge(a.leg.Judge, cuts, checks, a.snapshots)
	if err != nil {
		return none, stopped("the evidence is incomplete: %v", err)
	}
	b, err := json.MarshalIndent(report, "", "  ")
	if err != nil {
		return none, err
	}
	a.keep("report.json", append(b, '\n'))
	fmt.Fprint(a.out, report.Text())
	return report, nil
}

func (a *attempt) working() (bool, error) {
	if checked, err := a.mark(); err != nil || checked == 0 {
		return false, err
	}
	threads, err := a.s.Threads()
	if err != nil {
		return false, err
	}
	return len(threads) == 1+a.leg.Judge.Lanes && !slices.ContainsFunc(threads, func(t Thread) bool { return t.State != "active" }), nil
}

func (a *attempt) freshWake() (bool, error) {
	checks, err := a.checks()
	if err != nil || len(checks) == 0 {
		return false, err
	}
	last := checks[len(checks)-1]
	if last.Action != "wake" || last.Outcome != "succeeded" || a.r.Bench.Now().Sub(last.At) >= Interval*6/10 {
		return false, nil
	}
	threads, err := a.s.Threads()
	return err == nil && len(threads) == 1 && threads[0].State == "idle", err
}

func (a *attempt) replyWaiting() (bool, error) {
	st, err := a.status()
	return err == nil && st.Waiting == 1, err
}

func (a *attempt) seen() string {
	var parts []string
	switch threads, err := a.s.Threads(); {
	case err != nil:
		parts = append(parts, fmt.Sprintf("the threads could not be read (%v)", err))
	case len(threads) == 0:
		parts = append(parts, "no thread was started")
	default:
		states := []string{"thread " + threads[0].State}
		for i, t := range threads[1:] {
			states = append(states, fmt.Sprintf("lane %d %s", i+1, t.State))
		}
		if listed := len(threads) - 1; listed < a.leg.Judge.Lanes {
			states = append(states, fmt.Sprintf("BB lists %d of %d lanes", listed, a.leg.Judge.Lanes))
		}
		parts = append(parts, strings.Join(states, ", "))
	}
	switch checks, err := a.checks(); {
	case err != nil:
		parts = append(parts, fmt.Sprintf("the run records could not be read (%v)", err))
	case a.wasCut:
		after := checks[min(a.atCut, len(checks)):]
		down, acted := tally(after, waiting), tally(after, acting)
		parts = append(parts, fmt.Sprintf("%d checks since the cut: %d waited for the network, %d sent nothing for another reason, %d acted", len(after), down, len(after)-down-acted, acted))
		if n := len(after); n > 0 {
			parts = append(parts, fmt.Sprintf("the last check read the thread as %s", after[n-1].State))
		}
	case len(checks) > 0:
		last := checks[len(checks)-1]
		parts = append(parts, fmt.Sprintf("%d checks before any cut, the last with action %s for a thread read as %s", len(checks), last.Action, last.State))
	default:
		parts = append(parts, "no check ran")
	}
	if a.started {
		if st, err := a.status(); err == nil {
			parts = append(parts, fmt.Sprintf("control %s, %d sends", st.Control, st.Sends))
		} else {
			parts = append(parts, "the loop's status could not be read")
		}
	}
	return strings.Join(parts, "; ") + "."
}
