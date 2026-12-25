package live

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/tools/networkcut/cut"
)

const (
	exampleModel  = "example-model"
	exampleConfig = "loop:\n  name: cut-example\n  bb:\n    thread: thr_example_parent\n"
)

type programs struct {
	t        *testing.T
	calls    []string
	attached []string
	fail     map[string]int
	answers  map[string]string
	virtual  bool
	spawned  int
	states   map[string]string
}

var exampleThreads = []string{"thr_example_parent", "thr_example_lane_one", "thr_example_lane_two"}

func (p *programs) listed(ids []string) string {
	var rows []string
	for _, id := range ids {
		rows = append(rows, `{"id":"`+id+`"}`)
	}
	return "[" + strings.Join(rows, ",") + "]"
}

func (p *programs) Virtual() (bool, error)                        { return p.virtual, nil }
func (p *programs) MachineID() (string, error)                    { return "example", nil }
func (p *programs) Superuser() bool                               { return false }
func (p *programs) RootOwned(string) error                        { return nil }
func (p *programs) Run(string, ...string) (string, string, error) { return "", "", nil }
func (p *programs) CopySelf(string) error                         { return nil }
func (p *programs) Now() time.Time                                { return time.Time{} }
func (p *programs) Sleep(time.Duration)                           {}

func (p *programs) exec(_ time.Duration, name string, args ...string) (string, error) {
	call := strings.Join(append([]string{filepath.Base(name)}, args...), " ")
	p.calls = append(p.calls, call)
	for prefix, left := range p.fail {
		if strings.HasPrefix(call, prefix) && left != 0 {
			p.fail[prefix]--
			return "", errors.New("exit status 1")
		}
	}
	for prefix, answer := range p.answers {
		if strings.HasPrefix(call, prefix) {
			return answer, nil
		}
	}
	switch {
	case strings.HasPrefix(call, "bb project create"):
		return `{"id":"proj_example"}`, nil
	case strings.HasPrefix(call, "bb thread spawn"):
		p.spawned++
		p.states[exampleThreads[p.spawned-1]] = "active"
		return `{"thread":{"id":"` + exampleThreads[p.spawned-1] + `"}}`, nil
	case strings.HasPrefix(call, "bb thread show"):
		return `{"thread":{"status":"` + p.states[args[2]] + `"},"executionOptions":{"model":"` + exampleModel + `"}}`, nil
	case strings.HasPrefix(call, "bb thread stop"):
		p.states[args[2]] = "idle"
	case strings.HasPrefix(call, "bb thread list --parent-thread"):
		return p.listed(exampleThreads[min(1, p.spawned):p.spawned]), nil
	case strings.HasPrefix(call, "bb thread list --project"):
		return p.listed(exampleThreads[:p.spawned]), nil
	case strings.HasPrefix(call, "bb thread list"):
		return `[{"status":"idle"}]`, nil
	case strings.HasPrefix(call, "bb provider models"):
		return `[{"id":"` + exampleModel + `"}]`, nil
	case strings.HasPrefix(call, "bb concurrency-limit"):
		return `{"globalLimit":null,"hosts":[{"effectiveLimit":4}]}`, nil
	case strings.HasPrefix(call, "looptender init"):
		dir := args[slices.Index(args, "--directory")+1]
		if err := os.MkdirAll(dir, 0o700); err != nil {
			p.t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "looptender.yaml"), []byte(exampleConfig), 0o600); err != nil {
			p.t.Fatal(err)
		}
	case strings.HasPrefix(call, "looptender doctor"):
		return `{"checks":[{"id":"agent.cli","status":"ok"},{"id":"network.check","status":"ok","message":"The connectivity check reached http://203.0.113.7/ from this process."}]}`, nil
	case strings.HasPrefix(call, "sudo -n networkcut status"):
		return "No cut is active.\n", nil
	}
	return "", nil
}

func (p *programs) attach(_ context.Context, name string, args ...string) error {
	call := strings.Join(append([]string{filepath.Base(name)}, args...), " ")
	p.attached = append(p.attached, call)
	if p.fail["attach "+call] != 0 {
		p.fail["attach "+call]--
		return errors.New("exit status 1")
	}
	return nil
}

func (p *programs) called(prefix string) []string {
	var found []string
	for _, c := range p.calls {
		if strings.HasPrefix(c, prefix) {
			found = append(found, c)
		}
	}
	return found
}

func newPrograms(t *testing.T) (*programs, *Host) {
	t.Helper()
	p := &programs{t: t, fail: map[string]int{}, answers: map[string]string{}, states: map[string]string{}, virtual: true}
	dir := t.TempDir()
	allow := filepath.Join(dir, "allow")
	if err := os.WriteFile(allow, []byte("example\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewHost(cut.Cutter{System: p, Paths: cut.Paths{Allow: allow, Log: filepath.Join(dir, "log.jsonl")}}, "networkcut", "looptender", "bb", exampleModel)
	h.Exec, h.Attach = p.exec, p.attach
	h.Lookup = func(string) (string, bool) { return "", false }
	h.Pause = func(context.Context, time.Duration) error { return nil }
	t.Cleanup(h.Close)
	return p, h
}

func TestTheCommandStartsTheLanesWithProjectAndParentNamed(t *testing.T) {
	p, h := newPrograms(t)
	dir := t.TempDir()
	s := h.Open(All[1], dir)
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= Lanes; n++ {
		if err := s.StartLane(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	spawns := p.called("bb thread spawn")
	if len(spawns) != 3 {
		t.Fatalf("%d threads were started: %q", len(spawns), spawns)
	}
	for i, call := range spawns {
		for _, want := range []string{"--project proj_example", "--provider claude-code --model " + exampleModel, "--prompt " + LaneTask} {
			if !strings.Contains(call, want) {
				t.Errorf("spawn %d lacks %q: %s", i, want, call)
			}
		}
		if parent := strings.Contains(call, "--parent-thread thr_example_parent"); parent != (i > 0) {
			t.Errorf("spawn %d names the parent: %t", i, parent)
		}
		if strings.Contains(call, "--parent-self") {
			t.Errorf("spawn %d leaves the parent to the caller's session: %s", i, call)
		}
	}
	config, err := os.ReadFile(filepath.Join(dir, "loop", "looptender.yaml"))
	if err != nil || !strings.Contains(string(config), "  bb:\n    children: {retry_errored: true}\n    thread: thr_example_parent\n") {
		t.Fatalf("lane retries were not turned on: %v\n%s", err, config)
	}
	init := p.called("looptender init")
	if len(init) != 1 || !strings.Contains(init[0], "--thread thr_example_parent") || !strings.Contains(init[0], "--max-sends 20 --interval 120s --no-idle-spacing") {
		t.Fatalf("init: %q", init)
	}
	order := strings.Join(p.calls, "\n")
	if !(strings.Index(order, "looptender doctor") < strings.Index(order, "looptender start --background") && strings.Index(order, "looptender start --background") < strings.Index(order, "--parent-thread")) {
		t.Errorf("the supervisor must start after doctor and before the lanes:\n%s", order)
	}
	threads, err := s.Threads()
	if err != nil || len(threads) != 3 || threads[2].State != "active" {
		t.Fatalf("threads %+v %v", threads, err)
	}
	if left := s.Close(); len(left) != 0 {
		t.Fatalf("left for a person: %q", left)
	}
	if got := len(p.called("bb thread stop")); got != 3 {
		t.Errorf("%d threads were stopped, want 3", got)
	}
	if len(p.called("looptender stop -c")) != 1 || len(p.called("looptender daemon-shutdown -c")) != 1 {
		t.Errorf("the loop was not stopped and its supervisor ended:\n%s", strings.Join(p.calls, "\n"))
	}
}

func TestALegLeftAloneKeepsLaneRetriesOff(t *testing.T) {
	_, h := newPrograms(t)
	dir := t.TempDir()
	if err := h.Open(All[2], dir).Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	if config, err := os.ReadFile(filepath.Join(dir, "loop", "looptender.yaml")); err != nil || string(config) != exampleConfig {
		t.Fatalf("%v\n%s", err, config)
	}
	if _, err := RetryLanes("loop:\n  bb: {thread: thr_example_parent}\n"); err == nil {
		t.Error("a configuration without block-style bb settings was edited")
	}
	if _, err := RetryLanes(exampleConfig + "    children:\n      retry_errored: false\n"); err == nil {
		t.Error("existing children settings were overwritten")
	}
}

func TestStartStopsOnAnotherModelOrAFailedCheck(t *testing.T) {
	cases := map[string]struct {
		answers map[string]string
		want    string
	}{
		"another model":         {map[string]string{"bb thread show": `{"thread":{"status":"active"},"executionOptions":{"model":"example-larger-model"}}`}, "a thread uses the model example-larger-model, not example-model"},
		"no connectivity check": {map[string]string{"looptender doctor": `{"checks":[{"id":"network.check","status":"warning"}]}`}, "network.check"},
		"the check turned off":  {map[string]string{"looptender doctor": `{"checks":[{"id":"network.check","status":"ok","message":"The connectivity check is off; wakes are attempted whatever the network is doing."}]}`}, "is on and reached its target"},
		"no thread id":          {map[string]string{"bb thread spawn": `{}`}, "BB did not say which thread it started"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p, h := newPrograms(t)
			p.answers = c.answers
			s := h.Open(All[0], t.TempDir())
			if err := s.Start(context.Background()); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("start: %v", err)
			}
			if len(p.called("looptender start")) != 0 {
				t.Error("the supervisor was started")
			}
			s.Close()
		})
	}
}

func TestCloseSaysWhatAPersonMustStillDo(t *testing.T) {
	p, h := newPrograms(t)
	s := h.Open(All[3], t.TempDir())
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.fail["looptender daemon-shutdown"] = -1
	p.fail["bb thread stop thr_example_parent"] = -1
	left := strings.Join(s.Close(), "\n")
	if got := len(p.called("looptender daemon-shutdown")); got != shutdowns {
		t.Errorf("the supervisor was asked to end %d times, want %d", got, shutdowns)
	}
	if got := len(p.called("bb thread stop thr_example_parent")); got != stops {
		t.Errorf("the thread was asked to stop %d times, want %d", got, stops)
	}
	for _, want := range []string{"The supervisor did not end. Run: looptender daemon-shutdown -c ", "A thread still shows as active after 3 stops. Run: bb thread stop thr_example_parent"} {
		if !strings.Contains(left, want) {
			t.Errorf("lacks %q:\n%s", want, left)
		}
	}
}

func TestCloseStopsEveryThreadThatHasNotFinished(t *testing.T) {
	p, h := newPrograms(t)
	s := h.Open(All[1], t.TempDir())
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	for n := 1; n <= Lanes; n++ {
		if err := s.StartLane(context.Background(), n); err != nil {
			t.Fatal(err)
		}
	}
	p.states = map[string]string{"thr_example_parent": "error", "thr_example_lane_one": "starting", "thr_example_lane_two": "pending"}
	if left := s.Close(); len(left) != 0 {
		t.Fatalf("left for a person: %q", left)
	}
	if stopped := p.called("bb thread stop"); !slices.Equal(stopped, []string{"bb thread stop thr_example_lane_one", "bb thread stop thr_example_lane_two"}) {
		t.Errorf("stopped %q", stopped)
	}

	p, h = newPrograms(t)
	s = h.Open(All[0], t.TempDir())
	if err := s.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	p.answers["bb thread show"] = `{}`
	left := strings.Join(s.Close(), "\n")
	if len(p.called("bb thread stop thr_example_parent")) != stops || !strings.Contains(left, "A thread still shows as unreadable after 3 stops") {
		t.Errorf("a thread whose state BB did not show was taken for stopped: %q\n%s", left, strings.Join(p.calls, "\n"))
	}
}

func TestCloseFindsAThreadWhoseStartWasNotReported(t *testing.T) {
	p, h := newPrograms(t)
	p.fail["bb thread spawn"] = 1
	s := h.Open(All[0], t.TempDir())
	if err := s.Start(context.Background()); err == nil {
		t.Fatal("a failed spawn was accepted")
	}
	p.spawned, p.states["thr_example_parent"] = 1, "starting"
	if left := s.Close(); len(left) != 0 {
		t.Fatalf("left for a person: %q", left)
	}
	if len(p.called("bb thread list --project proj_example --include-hidden --json")) != 1 || len(p.called("bb thread stop thr_example_parent")) != 1 {
		t.Fatalf("the thread BB started was not found and stopped:\n%s", strings.Join(p.calls, "\n"))
	}

	p, h = newPrograms(t)
	p.fail["bb thread spawn"] = 1
	p.fail["bb thread list --project"] = -1
	s = h.Open(All[0], t.TempDir())
	s.Start(context.Background())
	if left := s.Close(); len(left) != 1 || !strings.Contains(left[0], "BB did not list the threads of the scratch project proj_example") {
		t.Fatalf("an unlisted project is reported as stopped: %q", left)
	}
}

func TestStartChecksForAnInterruptBeforeEachStep(t *testing.T) {
	for _, after := range []string{"", "bb project create", "bb thread spawn", "looptender doctor"} {
		p, h := newPrograms(t)
		ctx, cancel := context.WithCancel(context.Background())
		real := h.Exec
		h.Exec = func(d time.Duration, name string, args ...string) (string, error) {
			out, err := real(d, name, args...)
			if after != "" && strings.HasPrefix(p.calls[len(p.calls)-1], after) {
				cancel()
			}
			return out, err
		}
		if after == "" {
			cancel()
		}
		s := h.Open(All[1], t.TempDir())
		if err := s.Start(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("after %q: %v", after, err)
		}
		if err := s.StartLane(ctx, 1); !errors.Is(err, context.Canceled) {
			t.Fatalf("after %q: a lane was started: %v", after, err)
		}
		cancel()
		want := map[string][3]int{"": {0, 0, 0}, "bb project create": {1, 0, 0}, "bb thread spawn": {1, 1, 0}, "looptender doctor": {1, 1, 0}}[after]
		got := [3]int{len(p.called("bb project create")), len(p.called("bb thread spawn")), len(p.called("looptender start"))}
		if got != want {
			t.Errorf("after %q: projects, threads and supervisors started %v, want %v", after, got, want)
		}
		if left := s.Close(); len(left) != 0 || len(p.called("bb thread stop")) != want[1] {
			t.Errorf("after %q: left %q, stops %q", after, left, p.called("bb thread stop"))
		}
	}
}

func TestReadinessNamesEachMissingThingOnce(t *testing.T) {
	p, h := newPrograms(t)
	if missing := h.Missing(All); len(missing) != 0 {
		t.Fatalf("a prepared machine is not ready: %q", missing)
	}
	if !slices.Equal(p.attached, []string{"sudo -v"}) {
		t.Fatalf("the password is asked for once, after everything else: %q", p.attached)
	}
	if len(p.called("sudo -n networkcut allowed")) != 1 {
		t.Fatalf("readiness did not ask the cut's own check:\n%s", strings.Join(p.calls, "\n"))
	}
	h.Close()
	h.Close()
	if len(p.called("sudo -k")) != 1 {
		t.Errorf("the administrator rights were not given up once at the end: %q", p.called("sudo"))
	}

	p, h = newPrograms(t)
	p.fail["sudo -n networkcut allowed"] = -1
	if missing := h.Missing(All); len(missing) != 1 || !strings.Contains(missing[0], "The cut is not allowed on this machine") {
		t.Fatalf("a machine the cut would refuse is ready: %q", missing)
	}

	p, h = newPrograms(t)
	h.Paths.Allow = filepath.Join(t.TempDir(), "absent")
	for _, call := range []string{"looptender version", "xcrun --find git", "claude auth status", "pgrep -x caffeinate"} {
		p.fail[call] = -1
	}
	p.answers["bb provider models"] = `[{"id":"example-other-model"}]`
	p.answers["bb thread list --include-hidden"] = `[{"status":"active"},{"status":"active"},{"status":"idle"}]`
	missing := h.Missing(All)
	want := []string{"Looptender does not run", "Apple's developer tools (Git) are not installed", "Claude Code is not signed in", "BB does not offer the model example-model",
		"BB can start 2 more threads at once and a leg needs 3: it runs at most 4 and 2 are working", "not marked as one whose network may be cut", "may go to sleep"}
	if len(missing) != len(want) {
		t.Fatalf("%d lines, want %d:\n%s", len(missing), len(want), strings.Join(missing, "\n"))
	}
	for i, line := range missing {
		if !strings.Contains(line, want[i]) || strings.Contains(line, "\n") {
			t.Errorf("line %d: %q, want %q", i, line, want[i])
		}
	}
	if len(p.attached) != 0 {
		t.Errorf("the password was asked for on a machine that is not ready: %q", p.attached)
	}
	h.Close()
	if len(p.called("sudo")) != 0 {
		t.Errorf("sudo ran without a password having been asked for: %q", p.called("sudo"))
	}
	if only := h.Missing(All[:1]); slices.ContainsFunc(only, func(l string) bool { return strings.Contains(l, "more threads at once") }) {
		t.Errorf("the idle leg alone needs one thread: %q", only)
	}

	p, h = newPrograms(t)
	p.fail["bb provider list"] = -1
	if missing := h.Missing(All); len(missing) != 1 || !strings.Contains(missing[0], "BB does not answer") {
		t.Fatalf("BB not answering is one line: %q", missing)
	}

	p, h = newPrograms(t)
	p.fail["attach sudo -v"] = -1
	if missing := h.Missing(All); len(missing) != 1 || !strings.Contains(missing[0], "No administrator rights") {
		t.Fatalf("%q", missing)
	}

	p, h = newPrograms(t)
	p.answers["sudo -n networkcut status"] = "A cut is active until 2030-03-04T09:20:00Z.\n"
	if missing := h.Missing(All); len(missing) != 1 || !strings.Contains(missing[0], "A cut is already active") {
		t.Fatalf("%q", missing)
	}
}

func TestTheHostRefusesAnAgentsSessionAndAnOrdinaryMachine(t *testing.T) {
	p, h := newPrograms(t)
	if h.Supervised() != "" || !h.Virtual() {
		t.Fatal("a person's terminal in a virtual machine was refused")
	}
	for _, marker := range Markers {
		for _, value := range []string{"example", ""} {
			h.Lookup = func(name string) (string, bool) { return value, name == marker }
			if h.Supervised() != marker {
				t.Errorf("%s=%q was not noticed", marker, value)
			}
		}
	}
	p.virtual = false
	if h.Virtual() {
		t.Error("an ordinary machine was taken for a virtual one")
	}
}

func TestTheCutAndItsRestoreGoThroughSudo(t *testing.T) {
	p, h := newPrograms(t)
	if err := h.Cut(LanesCut); err != nil {
		t.Fatal(err)
	}
	if err := h.Restore(); err != nil {
		t.Fatal(err)
	}
	p.fail["sudo -n networkcut stop"] = 1
	if err := h.Restore(); err != nil {
		t.Fatal(err)
	}
	if want := []string{"sudo -n networkcut cut --minutes 60", "sudo -n networkcut stop", "sudo -n networkcut stop"}; !slices.Equal(p.calls, want) {
		t.Errorf("calls %q", p.calls)
	}
	if !slices.Equal(p.attached, []string{"sudo networkcut stop"}) {
		t.Errorf("a restore that sudo refused was not tried again with the person: %q", p.attached)
	}
}
