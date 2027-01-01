package scenario

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/looptender/looptender/internal/hostcheck"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/testexec"
	"github.com/looptender/looptender/internal/testhome"
	"github.com/looptender/looptender/internal/testturn"
)

var keepgoingBin, standinDir, gitProxyDir, buildScratch string

func TestMain(m *testing.M) {
	os.Setenv("LOOPTENDER_BACKGROUND_LAUNCH", "child")
	if _, err := exec.LookPath("go"); err != nil {
		if _, err := os.Stat(filepath.Join(runtime.GOROOT(), "bin", "go"+exe)); err != nil {
			fmt.Fprintln(os.Stderr, "scenario suite NOT RUN: it builds the keepgoing command and a stand-in, and the Go toolchain is not available")
			os.Exit(0)
		}
	}
	guard := testhome.Isolate()
	dir := guard.Folder("keepgoing-scenario-build-")
	buildScratch = dir
	code := func() int {
		keepgoingBin = os.Getenv("KEEPGOING_TEST_BINARY")
		if keepgoingBin == "" {
			built, err := testexec.NewDir(filepath.Join(dir, "built"))
			if err == nil {
				keepgoingBin, err = built.Build("keepgoing", "../../cmd/looptender", nil, "version")
			}
			if err != nil {
				fmt.Fprintln(os.Stderr, err)
				return 2
			}
		} else if !filepath.IsAbs(keepgoingBin) {
			fmt.Fprintln(os.Stderr, "KEEPGOING_TEST_BINARY must be an absolute path")
			return 2
		}
		if err := installStandins(filepath.Join(dir, "bin"), filepath.Join(dir, "warm")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 2
		}
		return m.Run()
	}()
	os.Exit(guard.Finish(code))
}

var exe = map[bool]string{true: ".exe"}[runtime.GOOS == "windows"]

func installStandins(bin, scratch string) error {
	if err := os.MkdirAll(scratch, 0o700); err != nil {
		return err
	}
	d, err := testexec.NewDir(bin)
	if err != nil {
		return err
	}
	env := []string{"SCENARIO_WORLD=" + scratch}
	if _, err := d.Build("bb", "./standin", env, "thread", "show", "thr_example_warm", "--json"); err != nil {
		return err
	}
	for name, args := range map[string][]string{
		"claude":        {"-p", "warm"},
		"codex":         {"app-server"},
		"agent":         {"--version"},
		"example-agent": {"warm"},
	} {
		if _, err := d.Alias("bb", name, env, args...); err != nil {
			return err
		}
	}
	if err := d.Host("git"); err != nil {
		return err
	}
	standinDir = d.Path
	proxy, err := testexec.NewDir(bin + "-git-proxy")
	if err != nil {
		return err
	}
	if _, err := proxy.Build("git", "./standin", append(env, "SCENARIO_REAL_GIT="+d.File("git")), "--version"); err != nil {
		return err
	}
	gitProxyDir = proxy.Path
	return testexec.RunOnce(keepgoingBin, nil, "version")
}

const (
	primaryThread = "thr_example_primary"
	childThread   = "thr_example_child"
	scenarioTask  = "Finish the fictional example task and report what changed."
	webhookKey    = "fictional-scenario-signing-key-0123456789"
)

func webhookSecret() string {
	return "whsec_" + base64.StdEncoding.EncodeToString([]byte(webhookKey))
}

type World struct {
	t                 *testing.T
	Name              string
	Root              string
	Project           string
	Config            string
	Now               time.Time
	AllowSignalExits  bool
	Net               *Connectivity
	Hooks             *Receiver
	Threads           map[string]*Thread
	otherLoops        bool
	Headless          string
	sendsUnrecordable bool

	began            time.Time
	bin, world, home string
	env              []string

	sendsSeen, callsSeen, hooksSeen, probesSeen, movesSeen int
	probeAccountsSeen                                      int
	sendsTotal                                             int
	Journal                                                []*Step
}

func NewWorld(t *testing.T, start time.Time) *World {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	testturn.EndAtCleanup(t, root)
	w := &World{t: t, Name: t.Name(), Root: root, began: time.Now(), Now: start.UTC(), Threads: map[string]*Thread{},
		bin: standinDir, world: filepath.Join(root, "world"), home: filepath.Join(root, "home"),
		Project: filepath.Join(root, "project")}
	for _, d := range []string{w.world, w.home, w.Project, filepath.Join(root, "tmp")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	w.Net = newConnectivity(t)
	w.Net.world = w.world
	w.Hooks = newReceiver(t)
	w.env = []string{
		"PATH=" + w.bin,
		"HOME=" + w.home,
		"USERPROFILE=" + w.home,
		"XDG_CONFIG_HOME=" + filepath.Join(w.home, ".config"),
		"XDG_STATE_HOME=" + filepath.Join(w.home, ".local", "state"),
		"TMPDIR=" + filepath.Join(root, "tmp"),
		"LANG=C",
		"SCENARIO_WORLD=" + w.world,
		hostcheck.FixedEnv + "=1",
		"KEEPGOING_WEBHOOK_URL=" + w.Hooks.URL,
		"KEEPGOING_WEBHOOK_SECRET=" + webhookSecret(),
		"KEEPGOING_NET_PROBE_URL=" + w.Net.URL,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Example", "GIT_AUTHOR_EMAIL=example@example.com",
		"GIT_COMMITTER_NAME=Example", "GIT_COMMITTER_EMAIL=example@example.com",
	}
	if runtime.GOOS == "windows" {
		w.env = append(w.env, "SystemRoot="+os.Getenv("SystemRoot"),
			"APPDATA="+filepath.Join(w.home, "AppData", "Roaming"),
			"LOCALAPPDATA="+filepath.Join(w.home, "AppData", "Local"))
	}
	w.git("init", "-q")
	w.Commit("test: initialize fictional project")
	t.Cleanup(func() {
		if t.Failed() {
			t.Log(w.Transcript())
		}
	})
	return w
}

func (w *World) git(args ...string) {
	w.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + filepath.Join(w.Root, "no-hooks")}, args...)...)
	cmd.Dir = w.Project
	cmd.Env = w.env
	if out, err := cmd.CombinedOutput(); err != nil {
		w.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func (w *World) Commit(msg string) {
	w.t.Helper()
	w.git("commit", "--allow-empty", "-q", "-m", msg)
}

func (w *World) Advance(d time.Duration) { w.Now = w.Now.Add(d) }

func (w *World) At(t time.Time) {
	w.t.Helper()
	if t.Before(w.Now) {
		w.t.Fatalf("clock moved backwards: %s -> %s", w.Now, t)
	}
	w.Now = t.UTC()
}

func (w *World) stamp() string { return w.Now.Format(time.RFC3339) }

type Result struct {
	Args           []string
	Code           int
	Stdout, Stderr string
}

func (w *World) Run(args ...string) Result { return w.RunAs("", args...) }

func (w *World) RunAs(thread string, args ...string) Result {
	w.t.Helper()
	cmd := exec.Command(keepgoingBin, args...)
	cmd.Dir = w.Root
	cmd.Env = append(append([]string{}, w.env...), "BB_THREAD_ID="+thread)
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	var exit *exec.ExitError
	switch {
	case errors.As(err, &exit):
		code = exit.ExitCode()
	case err != nil:
		w.t.Fatalf("keepgoing %v: %v", args, err)
	}
	return Result{Args: args, Code: code, Stdout: out.String(), Stderr: errb.String()}
}

func (w *World) Must(args ...string) Result {
	w.t.Helper()
	r := w.Run(args...)
	if r.Code != 0 {
		w.t.Fatalf("keepgoing %v: exit %d\n%s%s", args, r.Code, r.Stdout, r.Stderr)
	}
	return r
}

func initConfig(dir string) string {
	if p := filepath.Join(dir, "looptender.yaml"); fileExists(p) {
		return p
	}
	return filepath.Join(dir, "keepgoing.yaml")
}

func fileExists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func (w *World) Init(events ...string) {
	w.t.Helper()
	dir := filepath.Join(w.Root, "setup")
	w.Must("init", "--non-interactive", "--name", "example-loop", "--agent", "bb", "--thread", primaryThread,
		"--provider", "claude-code", "--project", w.Project, "--directory", dir, "--task", scenarioTask)
	w.initCalls()
	w.Config = initConfig(dir)
	w.Thread(primaryThread)
	if len(events) > 0 {
		w.EditConfig(func(loop map[string]any) {
			loop["report"] = map[string]any{"events": events, "timeout": "5s"}
		})
	}
}

func (w *World) Providers(models map[string]string) {
	w.t.Helper()
	var list []map[string]any
	for _, p := range []string{"claude-code", "codex"} {
		list = append(list, map[string]any{"id": p, "displayName": p, "available": models[p] != ""})
		if m := models[p]; m != "" {
			b, _ := json.Marshal([]map[string]any{{"id": m, "model": m, "displayName": m, "isDefault": true}})
			if err := os.WriteFile(filepath.Join(w.world, "models."+p), b, 0o600); err != nil {
				w.t.Fatal(err)
			}
		}
	}
	b, _ := json.Marshal(list)
	if err := os.WriteFile(filepath.Join(w.world, "providers.list"), b, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) InitWith(flags ...string) Result {
	w.t.Helper()
	dir := filepath.Join(w.Root, "setup")
	r := w.Must(append([]string{"init", "--non-interactive", "--name", "example-loop", "--agent", "bb", "--thread", primaryThread,
		"--provider", "claude-code", "--project", w.Project, "--directory", dir, "--task", scenarioTask}, flags...)...)
	w.initCalls()
	w.Config = initConfig(dir)
	w.Thread(primaryThread)
	return r
}

func (w *World) initCalls() {
	w.t.Helper()
	var calls [][]string
	readLines(w.t, filepath.Join(w.world, "calls.jsonl"), &calls)
	for _, c := range calls[w.callsSeen:] {
		if len(c) < 2 || c[0] != "provider" {
			w.t.Fatalf("init ran bb %v", c)
		}
	}
	w.callsSeen = len(calls)
}

func (w *World) EditConfig(edit func(loop map[string]any)) {
	w.t.Helper()
	b, err := os.ReadFile(w.Config)
	if err != nil {
		w.t.Fatal(err)
	}
	var doc map[string]any
	if err := yaml.Unmarshal(b, &doc); err != nil {
		w.t.Fatal(err)
	}
	loop, _ := doc["loop"].(map[string]any)
	edit(loop)
	if b, err = yaml.Marshal(doc); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(w.Config, b, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) BinPath(name string) string { return filepath.Join(w.bin, name+exe) }

func (w *World) Fallbacks(text string, loop func(map[string]any)) {
	w.t.Helper()
	path := filepath.Join(filepath.Dir(w.Config), "fallbacks.yaml")
	if err := os.WriteFile(path, []byte(fmt.Sprintf(text, filepath.ToSlash(w.bin))), 0o600); err != nil {
		w.t.Fatal(err)
	}
	w.EditConfig(func(l map[string]any) {
		l["fallbacks"] = "fallbacks.yaml"
		if loop != nil {
			loop(l)
		}
	})
}

func (w *World) SpawnOutcomes(modes ...string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.world, "spawn.modes"), []byte(strings.Join(modes, "\n")), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) ListUnderTitle(id, title string) {
	w.t.Helper()
	var listed []map[string]any
	b, err := os.ReadFile(filepath.Join(w.world, "place.list"))
	if err == nil {
		json.Unmarshal(b, &listed)
	}
	w.writeJSON("place.list", append(listed, map[string]any{"id": id, "title": title}))
}

func (w *World) ProbeLimited(model string, limited bool) {
	w.t.Helper()
	path := filepath.Join(w.world, "probe-limited."+model)
	if !limited {
		os.Remove(path)
		return
	}
	if err := os.WriteFile(path, nil, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) Control(cmd string, extra ...string) *Step {
	w.t.Helper()
	r := w.Run(append([]string{cmd, "-c", w.Config}, extra...)...)
	return w.record(cmd, r, nil)
}

func (w *World) AgentRuns(cmd string, extra ...string) *Step {
	w.t.Helper()
	r := w.RunAs(primaryThread, append([]string{cmd, "-c", w.Config}, extra...)...)
	return w.record("agent: "+cmd, r, nil)
}

func (w *World) Tick() *Step {
	w.t.Helper()
	w.settle()
	r := w.Run("tick", "-c", w.Config, "--now", w.stamp())
	var line map[string]any
	if r.Code == 0 {
		if err := json.Unmarshal([]byte(strings.TrimSpace(r.Stdout)), &line); err != nil {
			w.t.Fatalf("tick output is not one JSON line: %v\n%s", err, r.Stdout)
		}
	}
	return w.record("tick", r, line)
}

func (w *World) settle() {
	w.t.Helper()
	if err := w.turnsEnd(testturn.Limit); err != nil {
		w.t.Fatal(err)
	}
}

func (w *World) turnsEnd(limit time.Duration) error {
	return testturn.End(w.Root, w.began, limit)
}

func (w *World) environmentTrouble(stderr string) string {
	w.t.Helper()
	w.settle()
	return standinTrouble(w.world, stderr)
}

func (w *World) InitHeadless(cli string, events ...string) {
	w.t.Helper()
	dir := filepath.Join(w.Root, "setup")
	w.Must("init", "--non-interactive", "--name", "example-loop", "--agent", cli,
		"--project", w.Project, "--directory", dir, "--task", scenarioTask)
	w.Config = initConfig(dir)
	w.Headless = cli
	if len(events) > 0 {
		w.EditConfig(func(loop map[string]any) {
			loop["report"] = map[string]any{"events": events, "timeout": "5s"}
		})
	}
}

func (w *World) HeadlessMode(mode string) {
	w.t.Helper()
	if err := os.WriteFile(filepath.Join(w.world, "headless.mode"), []byte(mode), 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func standinTrouble(world, stderr string) string {
	size := func(name string) int64 {
		info, err := os.Stat(filepath.Join(world, name))
		if err != nil {
			return 0
		}
		return info.Size()
	}
	started, ended := size("standin.started"), size("standin.ended")
	held := size("standin.held") - size("standin.released")
	switch {
	case started-ended != held && held > 0:
		return fmt.Sprintf("%d stand-in processes started and %d ended on their own, with %d held at the show gate", started, ended, held)
	case started-ended != held:
		return fmt.Sprintf("%d stand-in processes started and %d ended on their own", started, ended)
	case strings.Contains(stderr, "signal: killed"):
		return "a process the command ran was killed: " + strings.TrimSpace(stderr)
	}
	return ""
}

type Step struct {
	Label     string
	At        time.Time
	Result    Result
	Tick      map[string]any
	Sent      []Send
	Calls     [][]string
	Probes    [][]string
	ProbedOn  []string
	Moves     []Move
	Reports   []Report
	NetChecks int
	Status    Status
	Timeline  Timeline
	Runs      Runs
}

type Send struct {
	Kind      string `json:"kind"`
	Thread    string `json:"thread"`
	Mode      string `json:"mode"`
	Title     string `json:"title,omitempty"`
	Message   string `json:"message"`
	Parent    string `json:"parent,omitempty"`
	Provider  string `json:"provider,omitempty"`
	Model     string `json:"model,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
	Account   string `json:"account,omitempty"`
}

type Move struct {
	Child string `json:"child"`
	From  string `json:"from"`
	To    string `json:"to"`
}

func (s *Step) Holds() []string {
	c := s.Status.Control
	var h []string
	for name, on := range map[string]bool{"awaitingUser": c.AwaitingUser, "paused": c.Paused, "stop": c.Stop, "completed": c.Completed} {
		if on {
			h = append(h, name)
		}
	}
	if !c.Enabled {
		h = append(h, "disabled")
	}
	return h
}

func (s *Step) action() string { a, _ := s.Tick["action"].(string); return a }
func (s *Step) reason() string { r, _ := s.Tick["reason"].(string); return r }

type Status struct {
	ControlState string `json:"controlState"`
	Target       string `json:"target"`
	TargetAgent  struct {
		BBThread string `json:"bbThread"`
		Model    string `json:"model"`
		Account  struct {
			Label string `json:"label"`
		} `json:"account"`
	} `json:"targetAgent"`
	NewThreads struct {
		Created int  `json:"created"`
		Pending bool `json:"pending"`
	} `json:"newThreads"`
	Control struct {
		Enabled, Paused, Stop, AwaitingUser, Completed bool
		Note                                           string
	} `json:"control"`
	State struct {
		LastCheck struct {
			At      time.Time `json:"at"`
			Action  string    `json:"action"`
			Reason  string    `json:"reason"`
			Outcome string    `json:"outcome"`
		} `json:"lastCheck"`
	} `json:"state"`
	Raw string `json:"-"`
}

type Timeline struct {
	Control struct {
		State string `json:"state"`
	} `json:"control"`
	Sources timelineSources `json:"sources"`
	Summary struct {
		LatestCheck *struct {
			Sequence    int       `json:"sequence"`
			At          time.Time `json:"at"`
			Description string    `json:"description"`
		} `json:"latestCheck"`
		RetainedChecks int `json:"retainedChecks"`
		HeldChecks     int `json:"heldChecks"`
	} `json:"summary"`
	Raw string `json:"-"`
}

type timelineSources []struct {
	Source       string `json:"source"`
	Availability string `json:"availability"`
	Retained     int    `json:"retained"`
}

func (ts timelineSources) retained(source string) int {
	for _, x := range ts {
		if x.Source == source {
			return x.Retained
		}
	}
	return 0
}

func (ts timelineSources) availability(source string) string {
	for _, x := range ts {
		if x.Source == source {
			return x.Availability
		}
	}
	return ""
}

type Runs struct {
	Loops []struct {
		Control struct {
			Availability string `json:"availability"`
			State        string `json:"state"`
		} `json:"control"`
		Current *struct {
			ID       string `json:"id"`
			State    string `json:"state"`
			Attempts struct {
				Total  int       `json:"total"`
				Latest []Attempt `json:"latest"`
			} `json:"attempts"`
		} `json:"current"`
		Recent []struct {
			State    string `json:"state"`
			Attempts struct {
				Total int `json:"total"`
			} `json:"attempts"`
		} `json:"recent"`
	} `json:"loops"`
	Raw string `json:"-"`
}

type Attempt struct {
	Target  string `json:"target"`
	Action  string `json:"action"`
	Outcome string `json:"outcome"`
}

func (r Runs) ControlState() string {
	if len(r.Loops) != 1 {
		return fmt.Sprintf("%d loops", len(r.Loops))
	}
	if c := r.Loops[0].Control; c.Availability == "not_recorded" {
		return "disabled"
	} else {
		return c.State
	}
}

func (r Runs) Attempts() int {
	n := 0
	for _, l := range r.Loops {
		if l.Current != nil {
			n += l.Current.Attempts.Total
		}
		for _, x := range l.Recent {
			n += x.Attempts.Total
		}
	}
	return n
}

func (w *World) record(label string, r Result, line map[string]any) *Step {
	w.t.Helper()
	if trouble := w.environmentTrouble(r.Stderr); trouble != "" && !w.AllowSignalExits {
		w.t.Fatalf("ENVIRONMENT FAILURE in %s at %s (%s): %s. Nothing in keepgoing or in this harness ends a stand-in early, so this step's result says nothing about the product. Run the scenario again; if it keeps happening, look for what is killing processes on this machine.",
			w.Name, w.stamp(), label, trouble)
	}
	s := &Step{Label: label, At: w.Now, Result: r, Tick: line}
	var sends []Send
	readLines(w.t, filepath.Join(w.world, "sends.jsonl"), &sends)
	s.Sent = sends[w.sendsSeen:]
	w.sendsSeen = len(sends)
	for _, m := range s.Sent {
		if m.Kind != "spawn" || m.Parent == "" {
			w.sendsTotal++
		}
	}
	var calls [][]string
	readLines(w.t, filepath.Join(w.world, "calls.jsonl"), &calls)
	s.Calls = calls[w.callsSeen:]
	w.callsSeen = len(calls)
	var probes [][]string
	readLines(w.t, filepath.Join(w.world, "probes.jsonl"), &probes)
	s.Probes = probes[w.probesSeen:]
	w.probesSeen = len(probes)
	var probedOn []string
	readLines(w.t, filepath.Join(w.world, "probe-accounts.jsonl"), &probedOn)
	s.ProbedOn = probedOn[w.probeAccountsSeen:]
	w.probeAccountsSeen = len(probedOn)
	var moves []Move
	readLines(w.t, filepath.Join(w.world, "moves.jsonl"), &moves)
	s.Moves = moves[w.movesSeen:]
	w.movesSeen = len(moves)
	all := w.Hooks.Events()
	s.Reports = all[w.hooksSeen:]
	w.hooksSeen = len(all)
	s.NetChecks = w.Net.take()
	w.read(s)
	w.Journal = append(w.Journal, s)
	for _, m := range s.Sent {
		if m.Kind == "spawn" {
			th := w.adopt(m.Thread)
			th.Provider, th.Permission = m.Provider, m.Mode
			if m.Parent != "" {
				th.Parent = m.Parent
				p := w.Thread(m.Parent)
				p.children = append(p.children, m.Thread)
			}
			th.Set("active")
			continue
		}
		if th := w.Threads[m.Thread]; th != nil {
			th.received(m)
		}
	}
	for _, m := range s.Moves {
		w.moved(m)
	}
	w.invariants(s)
	return s
}

func (w *World) read(s *Step) {
	w.t.Helper()
	st := w.Run("status", "-c", w.Config, "--json", "--now", w.stamp())
	if st.Code != 0 || json.Unmarshal([]byte(st.Stdout), &s.Status) != nil {
		w.t.Fatalf("status --json: exit %d\n%s%s", st.Code, st.Stdout, st.Stderr)
	}
	s.Status.Raw = st.Stdout
	tl := w.Run("timeline", "-c", w.Config, "--json", "--stale-after", "87600h")
	if tl.Code != 0 || json.Unmarshal([]byte(tl.Stdout), &s.Timeline) != nil {
		w.t.Fatalf("timeline --json: exit %d\n%s%s", tl.Code, tl.Stdout, tl.Stderr)
	}
	s.Timeline.Raw = tl.Stdout
	rn := w.Run("runs", "-c", w.Config, "--json", "--stale-after", "87600h")
	if rn.Code != 0 || json.Unmarshal([]byte(rn.Stdout), &s.Runs) != nil {
		w.t.Fatalf("runs --json: exit %d\n%s%s", rn.Code, rn.Stdout, rn.Stderr)
	}
	s.Runs.Raw = rn.Stdout
}

func (w *World) invariants(s *Step) {
	w.t.Helper()
	if s.Label == "tick" && len(w.Journal) > 1 {
		before := w.Journal[len(w.Journal)-2].Status.Control
		if (before.AwaitingUser || before.Paused || before.Stop || before.Completed || !before.Enabled) && len(s.Sent) > 0 {
			w.Failf(s, "a check on a hold sent %s", describeSends(s.Sent))
		}
	}
	if s.Label == "tick" {
		if s.Result.Code != 0 {
			w.Failf(s, "tick exited %d: %s", s.Result.Code, s.Result.Stderr)
			return
		}
		lc := s.Status.State.LastCheck
		if !lc.At.Equal(s.At) || lc.Action != s.action() {
			w.Failf(s, "status lastCheck %s %q does not match the check at %s %q", lc.At, lc.Action, s.At, s.action())
		}
		if latest := s.Timeline.Summary.LatestCheck; latest == nil || !latest.At.Equal(s.At) || !strings.Contains(latest.Description, "action "+s.action()) {
			w.Failf(s, "timeline latest check does not describe this check (%s %s)", s.At, s.action())
		}
	}
	if got, want := strings.ReplaceAll(s.Timeline.Control.State, "_", " "), s.Status.ControlState; got != want {
		w.Failf(s, "timeline control state %q, status %q", got, want)
	}
	if got := strings.ReplaceAll(s.Runs.ControlState(), "_", " "); got != s.Status.ControlState {
		w.Failf(s, "runs control state %q, status %q", got, s.Status.ControlState)
	}
	if got := s.Runs.Attempts(); got < w.sendsTotal && !w.sendsUnrecordable && !w.otherLoops {
		w.Failf(s, "runs records %d send attempts; the agents received %d", got, w.sendsTotal)
	}
	for _, c := range s.Calls {
		plugin := len(c) == 4 && c[0] == "provider-retry" && (c[1] == "explain" || c[1] == "status") && c[3] == "--json"
		providers := (len(c) == 3 && c[0] == "provider" && c[1] == "list" && c[2] == "--json") || (len(c) == 4 && c[0] == "provider" && c[1] == "models" && c[3] == "--json")
		concurrency := len(c) == 3 && c[0] == "concurrency-limit" && c[1] == "status" && c[2] == "--json"
		usage := len(c) >= 4 && c[0] == "settings" && c[1] == "usage" && c[2] == "--refresh" && c[3] == "--json"
		version := len(c) == 1 && c[0] == "--version"
		if !plugin && !providers && !concurrency && !usage && !version && (len(c) < 2 || c[0] != "thread") {
			w.Failf(s, "unexpected bb command %v", c)
		}
	}
}

func (w *World) Failf(s *Step, format string, args ...any) {
	w.t.Helper()
	w.t.Errorf("%s at %s (%s): %s", w.Name, s.At.Format(time.RFC3339), s.Label, fmt.Sprintf(format, args...))
}

func (w *World) Check(s *Step, name string, err error) {
	w.t.Helper()
	if err != nil {
		w.Failf(s, "%s: %v", name, err)
	}
}

func signalTermination(s *Step) string {
	if warnings, _ := s.Tick["warnings"].([]any); len(warnings) > 0 {
		for _, w := range warnings {
			if text, _ := w.(string); strings.Contains(text, "terminated by a Unix signal") {
				return text
			}
		}
	}
	return ""
}

type Waiting string

func (w *World) Known(s *Step, waiting []Waiting, name string, err error) {
	w.t.Helper()
	var names []string
	for _, x := range waiting {
		names = append(names, string(x))
	}
	on := strings.Join(names, "; ")
	if err != nil {
		w.t.Logf("KNOWN FAILURE [%s] %s at %s: %s: %v", on, w.Name, s.At.Format(time.RFC3339), name, err)
		return
	}
	w.t.Errorf("FIXED KNOWN FAILURE [%s] %s at %s: %s now passes; remove its Known marker so it is enforced", on, w.Name, s.At.Format(time.RFC3339), name)
}

func Waits(w ...Waiting) []Waiting { return w }

func (w *World) Transcript() string {
	var b strings.Builder
	fmt.Fprintf(&b, "scenario journal for %s:\n", w.Name)
	for i, s := range w.Journal {
		fmt.Fprintf(&b, "%2d %s %-16s exit=%d action=%s reason=%q holds=%v net=%d\n", i, s.At.Format(time.RFC3339), s.Label, s.Result.Code, s.action(), s.reason(), s.Holds(), s.NetChecks)
		for _, m := range s.Sent {
			fmt.Fprintf(&b, "     sent %s to %s (%s), %d bytes\n", m.Kind, m.Thread, m.Mode, len(m.Message))
		}
		for _, r := range s.Reports {
			fmt.Fprintf(&b, "     reported %s\n", r.Type)
		}
		if s.Result.Stderr != "" {
			fmt.Fprintf(&b, "     stderr: %s\n", strings.TrimSpace(s.Result.Stderr))
		}
	}
	return b.String()
}

func readLines[T any](t *testing.T, path string, out *[]T) {
	t.Helper()
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if line == "" {
			continue
		}
		var v T
		if err := json.Unmarshal([]byte(line), &v); err != nil {
			t.Fatalf("%s: %v", path, err)
		}
		*out = append(*out, v)
	}
}

type Thread struct {
	w          *World
	ID         string
	Parent     string
	Provider   string
	Permission string
	status     string
	events     []map[string]any
	children   []string
	queued     int
	failedTurn map[string]any
	OnSend     func(th *Thread, m Send)
}

const (
	exampleProject     = "proj_example"
	exampleEnvironment = "env_example"
)

func (w *World) adopt(id string) *Thread {
	th := &Thread{w: w, ID: id, status: "active", OnSend: reactToNetwork}
	w.Threads[id] = th
	th.writeLog()
	return th
}

func (w *World) Thread(id string) *Thread {
	if th := w.Threads[id]; th != nil {
		return th
	}
	th := &Thread{w: w, ID: id, OnSend: reactToNetwork}
	w.Threads[id] = th
	th.Set("idle")
	th.writeLog()
	return th
}

func (th *Thread) RateLimited(reset time.Time) {
	th.Event("provider/error", map[string]any{"willRetry": false, "errorInfo": map[string]any{"category": "rate-limit", "httpStatusCode": 429, "providerCode": "rate_limit_event"}})
	th.Event("provider/rateLimits/updated", map[string]any{"rateLimits": map[string]any{"status": "blocked", "windows": []any{map[string]any{"status": "blocked", "resetsAtMs": reset.UnixMilli()}}}})
	th.Set("error")
}

func (th *Thread) Child(id string) *Thread {
	c := th.w.Thread(id)
	c.Parent = th.ID
	c.Set(c.status)
	th.children = append(th.children, id)
	list := []map[string]any{}
	for _, cid := range th.children {
		list = append(list, map[string]any{"id": cid, "visibility": "hidden"})
	}
	th.w.writeJSON(th.ID+".children", list)
	return c
}

func (w *World) moved(m Move) {
	c := w.Thread(m.Child)
	c.Parent = m.To
	if from := w.Threads[m.From]; from != nil {
		kept := []string{}
		for _, id := range from.children {
			if id != m.Child {
				kept = append(kept, id)
			}
		}
		from.children = kept
	}
	to := w.Thread(m.To)
	for _, id := range to.children {
		if id == m.Child {
			return
		}
	}
	to.children = append(to.children, m.Child)
}

func (th *Thread) Set(status string) {
	th.status = status
	t := map[string]any{"id": th.ID, "status": status, "projectId": exampleProject, "environmentId": exampleEnvironment, "archivedAt": nil, "deletedAt": nil}
	if th.Parent != "" {
		t["parentThreadId"] = th.Parent
	}
	if th.Parent != "" || th.queued > 0 {
		t["queuedMessageCount"] = th.queued
	}
	if th.failedTurn != nil && status == "error" {
		t["failedTurn"] = th.failedTurn
	}
	if th.Provider != "" {
		t["providerId"] = th.Provider
	}
	if th.Permission != "" {
		t["permissionMode"] = th.Permission
	}
	env := map[string]any{"id": exampleEnvironment, "projectId": exampleProject, "hostId": "host_example", "path": th.w.Project}
	th.w.writeJSON(th.ID+".show", map[string]any{"thread": t, "environment": env})
}

func (th *Thread) RunsModel(model string) {
	th.w.writeJSON(th.ID+".options", map[string]string{"model": model, "reasoningLevel": "medium", "permissionMode": "accept-edits"})
}

func (th *Thread) Model() string {
	var options map[string]string
	b, err := os.ReadFile(filepath.Join(th.w.world, th.ID+".options"))
	if err != nil || json.Unmarshal(b, &options) != nil {
		th.w.t.Fatalf("%s has no model on record: %v", th.ID, err)
	}
	return options["model"]
}

func (th *Thread) Queue(n int) {
	th.queued = n
	th.Set(th.status)
}

func (th *Thread) QueueOwnRetry(at time.Time) {
	th.QueueRetry(at, func(row, failed map[string]any) {})
}

func (th *Thread) QueueRetry(at time.Time, change func(row, failed map[string]any)) {
	request := "creq_example_" + th.ID
	row := map[string]any{"id": "qm_example1", "threadId": th.ID, "state": "scheduled", "sendAt": at.UnixMilli(), "waitingOn": map[string]any{"kind": "time"},
		"payload": map[string]any{"kind": "retry", "retryOfTurnRequestId": request, "attempt": 2, "reason": "Rate limited"}}
	failed := map[string]any{"turnRequestId": request, "inputAccepted": true, "retryQueued": true}
	change(row, failed)
	th.failedTurn = failed
	th.w.writeJSON(th.ID+".queue", []any{row})
	th.w.writeJSON(th.ID+".retries", map[string]any{"retries": []any{map[string]any{"id": row["id"], "threadId": th.ID, "sendAt": row["sendAt"]}}})
	th.w.writeJSON(th.ID+".retry-decision", map[string]any{"threadId": th.ID, "diagnostic": map[string]any{
		"requestId": request, "observedAt": th.w.Now.UnixMilli(), "availability": map[string]any{"kind": "not-routed"},
		"decision": map[string]any{"kind": "retry", "reason": "Rate limited", "sendAt": at.UnixMilli()},
	}})
	th.Queue(th.queued + 1)
}

func (th *Thread) Event(typ string, data map[string]any) {
	if data == nil {
		data = map[string]any{}
	}
	th.events = append(th.events, map[string]any{"seq": len(th.events) + 1, "type": typ, "createdAt": th.w.Now.UnixMilli(), "data": data})
	th.writeLog()
}

func (th *Thread) writeLog() {
	if th.events == nil {
		th.events = []map[string]any{}
	}
	th.w.writeJSON(th.ID+".log", th.events)
}

func (th *Thread) Status() string { return th.status }

func (th *Thread) StartTurn() {
	th.Event("turn/started", nil)
	th.Set("active")
}

func (th *Thread) FinishTurn() {
	th.Event("turn/completed", nil)
	th.Set("idle")
}

func (th *Thread) NetworkError(willRetry bool) {
	th.Event("provider/error", map[string]any{"willRetry": willRetry, "errorInfo": map[string]any{"category": "network", "httpStatusCode": nil, "providerCode": "econnreset"}})
	th.Set("error")
}

func (th *Thread) RetryDeclined() {
	request := "creq_unlogged"
	for i := len(th.events) - 1; i >= 0; i-- {
		if th.events[i]["type"] == "client/turn/requested" {
			if d, ok := th.events[i]["data"].(map[string]any); ok {
				request, _ = d["requestId"].(string)
			}
			break
		}
	}
	th.w.writeJSON(th.ID+".retry-decision", map[string]any{"threadId": th.ID, "diagnostic": map[string]any{
		"requestId": request, "observedAt": th.w.Now.UnixMilli(), "availability": map[string]any{"kind": "not-routed"},
		"decision": map[string]any{"kind": "decline", "reason": "not-retryable"},
	}})
}

func (th *Thread) received(m Send) {
	if th.OnSend != nil {
		th.OnSend(th, m)
	}
}

func reactToNetwork(th *Thread, m Send) {
	th.StartTurn()
	if !th.w.Net.Reachable() {
		th.NetworkError(false)
	}
}

func (w *World) writeJSON(name string, v any) {
	w.t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		w.t.Fatal(err)
	}
	tmp := filepath.Join(w.world, name+".tmp")
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		w.t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(w.world, name)); err != nil {
		w.t.Fatal(err)
	}
}

type Connectivity struct {
	URL   string
	world string
	mode  atomic.Value
	hits  atomic.Int64
}

func newConnectivity(t *testing.T) *Connectivity {
	c := &Connectivity{}
	c.mode.Store("online")
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/portal" {
			rw.Header().Set("Content-Type", "text/html")
			io.WriteString(rw, "<html><body>Fictional sign-in page</body></html>")
			return
		}
		c.hits.Add(1)
		switch c.mode.Load() {
		case "offline":
			if hj, ok := rw.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					conn.Close()
					return
				}
			}
			panic(http.ErrAbortHandler)
		case "portal":
			http.Redirect(rw, r, "/portal", http.StatusFound)
		default:
			rw.WriteHeader(http.StatusNoContent)
		}
	}))
	t.Cleanup(srv.Close)
	c.URL = srv.URL + "/zen"
	return c
}

func (c *Connectivity) Online()  { c.set("online") }
func (c *Connectivity) Offline() { c.set("offline") }
func (c *Connectivity) Portal()  { c.set("portal") }
func (c *Connectivity) Drops()   { c.set("drops") }

func (c *Connectivity) set(mode string) {
	c.mode.Store(mode)
	if c.world != "" {
		tmp := filepath.Join(c.world, "net.mode.tmp")
		os.WriteFile(tmp, []byte(mode), 0o600)
		os.Rename(tmp, filepath.Join(c.world, "net.mode"))
	}
}

func (c *Connectivity) Reachable() bool { return c.mode.Load() == "online" }

func (c *Connectivity) take() int { return int(c.hits.Swap(0)) }

type Receiver struct {
	URL      string
	onReport func(typ string)

	mu     sync.Mutex
	events []Report
	bad    int
}

type Report struct {
	Type string         `json:"type"`
	Body map[string]any `json:"-"`
}

func newReceiver(t *testing.T) *Receiver {
	r := &Receiver{}
	key := webhookSecret()
	srv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, req *http.Request) {
		body, _ := io.ReadAll(req.Body)
		ts, _ := strconv.ParseInt(req.Header.Get("webhook-timestamp"), 10, 64)
		want, _ := report.Sign(key, req.Header.Get("webhook-id"), time.Unix(ts, 0), body)
		r.mu.Lock()
		defer r.mu.Unlock()
		if want == nil || req.Header.Get("webhook-signature") != want["webhook-signature"] {
			r.bad++
			rw.WriteHeader(http.StatusUnauthorized)
			return
		}
		var v map[string]any
		json.Unmarshal(body, &v)
		typ, _ := v["type"].(string)
		r.events = append(r.events, Report{Type: typ, Body: v})
		if r.onReport != nil {
			r.onReport(typ)
		}
		rw.WriteHeader(http.StatusAccepted)
	}))
	t.Cleanup(srv.Close)
	t.Cleanup(func() {
		r.mu.Lock()
		defer r.mu.Unlock()
		if r.bad > 0 {
			t.Errorf("%d reports arrived with a bad signature", r.bad)
		}
	})
	r.URL = srv.URL
	return r
}

func (r *Receiver) OnReport(f func(typ string)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.onReport = f
}

func (r *Receiver) Events() []Report {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]Report(nil), r.events...)
}
