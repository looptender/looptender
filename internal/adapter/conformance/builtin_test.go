package conformance

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/testturn"
)

type rig struct {
	dir             string
	stateDir        string
	turns           bool
	supports        map[Situation]bool
	retainAgent     func(int) error
	stageSequence   int
	pendingQuit     string
	pendingDeadline time.Time
}

func (r *rig) Supports(s Situation) bool     { return r.supports[s] }
func (r *rig) CodedClass() decide.ErrorClass { return decide.ErrRateLimit }
func (r *rig) ReportedSession() string       { return standInSession }
func (r *rig) set(s Situation) error {
	b, _ := os.ReadFile(filepath.Join(r.dir, "epoch"))
	epoch, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if err := os.WriteFile(filepath.Join(r.dir, "epoch"), []byte(strconv.Itoa(epoch+1)), 0o600); err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(r.dir, "situation"), []byte(s), 0o600)
}

func (r *rig) Sent() ([]Sent, error) {
	f, err := os.Open(filepath.Join(r.dir, "sent.jsonl"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Sent
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for sc.Scan() {
		var s Sent
		if err := json.Unmarshal(sc.Bytes(), &s); err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, sc.Err()
}

func (r *rig) Stage(ctx context.Context, a adapter.Adapter, s Situation) error {
	if err := r.waitQuitConsumption(ctx); err != nil {
		return err
	}
	if err := r.set(s); err != nil {
		return err
	}
	if !r.turns {
		return nil
	}
	r.stageSequence++
	generation := fmt.Sprintf("stage-%d", r.stageSequence)
	if err := os.WriteFile(filepath.Join(r.dir, "stage-generation"), []byte(generation), 0600); err != nil {
		return err
	}
	os.Remove(filepath.Join(r.dir, "quit"))
	before, _ := r.running()
	var stagedBefore int
	if s == Active {
		sent, err := r.Sent()
		if err != nil {
			return err
		}
		stagedBefore = len(sent)
	}
	if err := a.Send(ctx, "stand-in staging turn", adapter.ModeAuto); err != nil {
		return err
	}
	if s == Active {
		for deadline := time.Now().Add(20 * time.Second); ; {
			sent, err := r.Sent()
			if err != nil {
				return err
			}
			if len(sent) > stagedBefore {
				if len(sent) != stagedBefore+1 || sent[stagedBefore].Prompt != "stand-in staging turn" {
					return errors.New("unexpected prompt while staging working agent")
				}
				return nil
			}
			if time.Now().After(deadline) {
				return errors.New("working stand-in did not receive staging prompt")
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(10 * time.Millisecond):
			}
		}
	}
	if s == Hanging {
		return nil
	}
	if s == Crashed {
		deadline := time.Now().Add(20 * time.Second)
		for ; ; time.Sleep(10 * time.Millisecond) {
			if now, _ := r.running(); now > before {
				break
			}
			if time.Now().After(deadline) {
				return errors.New("the stand-in agent did not begin")
			}
		}
		st, err := runner.Dir(filepath.Join(r.stateDir, "targets", "primary")).Status()
		if err != nil || st.Phase != runner.Running {
			return fmt.Errorf("the staging turn reads as %s: %v", st.Phase, err)
		}
		b, err := os.ReadFile(filepath.Join(r.dir, "agent-process"))
		if err != nil {
			return err
		}
		fields := strings.Fields(string(b))
		if len(fields) != 3 || fields[2] != generation {
			return errors.New("invalid fixture agent identity")
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			return err
		}
		parent, err := strconv.Atoi(fields[1])
		if err != nil || parent != st.Record.PID {
			return errors.New("fixture agent does not belong to the owned wrapper")
		}
		if err := r.retainAgent(pid); err != nil {
			return err
		}
		current, err := runner.Dir(filepath.Join(r.stateDir, "targets", "primary")).Status()
		if err != nil || current.Phase != runner.Running || current.Record.StopKey != st.Record.StopKey {
			return errors.New("fixture wrapper ownership changed during agent capture")
		}
		wrapper, err := os.FindProcess(st.Record.PID)
		if err != nil {
			return err
		}
		killErr := wrapper.Kill()
		if err := errors.Join(killErr, wrapper.Release()); err != nil {
			return err
		}
		r.pendingQuit = fmt.Sprintf("%s %d", generation, pid)
		r.pendingDeadline = deadline
		if err := os.WriteFile(filepath.Join(r.dir, "quit"), []byte(r.pendingQuit), 0o600); err != nil {
			return err
		}
		if err := r.waitQuitConsumption(ctx); err != nil {
			return err
		}
	}
	return r.Settle(ctx, a)
}

func (r *rig) waitQuitConsumption(ctx context.Context) error {
	for r.pendingQuit != "" {
		b, err := os.ReadFile(filepath.Join(r.dir, "quit-ack"))
		if err == nil && string(b) == r.pendingQuit {
			r.pendingQuit = ""
			return nil
		}
		if err != nil && !os.IsNotExist(err) {
			return err
		}
		if time.Now().After(r.pendingDeadline) {
			return fmt.Errorf("stand-in did not acknowledge quit %q within staging deadline (receipt %q)", r.pendingQuit, b)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	return nil
}

func (r *rig) running() (int, error) {
	b, err := os.ReadFile(filepath.Join(r.dir, "live"))
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	return strings.Count(string(b), "begin\n") - strings.Count(string(b), "finish\n"), err
}

func (r *rig) Settle(ctx context.Context, a adapter.Adapter) error {
	if !r.turns {
		return nil
	}
	dir := runner.Dir(filepath.Join(r.stateDir, "targets", "primary"))
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		st, err := dir.Status()
		if st.Phase != "" && st.Phase != runner.Running {
			return nil
		}
		if time.Now().After(deadline) {
			_ = a.Stop(ctx)
			return fmt.Errorf("the stand-in turn did not end: %v", err)
		}
	}
}

type turnRig struct{ *rig }

func (r turnRig) Running() (int, error) { return r.running() }

func (r turnRig) StartForeign() (func() bool, func(), error) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), envPart+"=sleep", envDir+"="+r.dir)
	if err := cmd.Start(); err != nil {
		return nil, nil, err
	}
	exited := make(chan struct{})
	go func() { cmd.Wait(); close(exited) }()
	dir := filepath.Join(r.stateDir, "targets", "primary")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, nil, err
	}
	rec, _ := json.Marshal(runner.Record{PID: cmd.Process.Pid, StartedAt: time.Now(), Argv0: "foreign"})
	if err := os.WriteFile(filepath.Join(dir, "run.json"), rec, 0o600); err != nil {
		return nil, nil, err
	}
	alive := func() bool {
		select {
		case <-exited:
			return false
		default:
			return true
		}
	}
	end := func() {
		cmd.Process.Kill()
		<-exited
		os.Remove(filepath.Join(dir, "run.json"))
	}
	return alive, end, nil
}

func subject(t *testing.T, kind string) Subject {
	t.Helper()
	root := t.TempDir()
	testturn.EndAtCleanup(t, root)
	r := &rig{dir: filepath.Join(root, "stand-in"), stateDir: filepath.Join(root, "state")}
	project, home, temp := filepath.Join(root, "project"), filepath.Join(root, "home"), filepath.Join(root, "tmp")
	r.retainAgent = trackFixtureWrappers(t, project)
	for _, dir := range []string{r.dir, r.stateDir, project, home, temp} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("fictional project\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"HOME", "USERPROFILE"} {
		t.Setenv(name, home)
	}
	for _, name := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(name, temp)
	}
	env := map[string]string{envPart: kind, envDir: r.dir, "GORACE": "atexit_sleep_ms=0"}
	all := map[Situation]bool{Idle: true, Active: true, FailedCoded: true, FailedProse: true, Garbage: true, Hanging: true, Oversized: true,
		ExitNonZero: true, FailedUnmapped: true, FailedStderr: true}
	var agent config.Agent
	s := Subject{Name: kind, Rig: r, Protected: []string{project, home, temp}, CallLimit: 10 * time.Second, StateDir: r.stateDir}
	switch kind {
	case "process":
		s.Rig = processRig{r}
		all[Waiting] = true
		self := os.Args[0]
		agent = config.Agent{Adapter: "process", Process: &config.Process{
			StatusCommand: []string{self, "status"}, ResumeCommand: []string{self, "resume"}, StopCommand: []string{self, "stop"},
			Env: env, Timeout: config.Duration{Duration: 2 * time.Second}}}
	case "bb":
		s.Rig = bbRig{r}
		all[Waiting] = true
		t.Setenv(envPart, kind)
		t.Setenv(envDir, r.dir)
		t.Setenv("GORACE", "atexit_sleep_ms=0")
		agent = config.Agent{Adapter: "bb", BB: &config.BB{Thread: "thr_example_conformance", CLI: os.Args[0]}}
	case "claude":
		r.turns = true
		all[RateLimitedSuccess] = true
		agent = config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: os.Args[0], Workdir: project, Env: env}}
	case "codex":
		r.turns = true
		agent = config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: os.Args[0], Workdir: project, Env: env}}
	case "custom":
		r.turns = true
		agent = customAgent(t, project, env)
		s.Rig = turnRig{r}
		all[Waiting], all[Crashed], all[MissingTerminal] = true, true, true
	case "cursor":
		r.turns = true
		agent = config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: os.Args[0], Workdir: project, Env: env}}
		s.Rig = turnRig{r}
		all[Crashed], all[MissingTerminal] = true, true
		all[FailedCoded], all[FailedUnmapped] = false, false
	}
	if _, ok := runner.SpecFor(kind); ok {
		s.Rig = turnRig{r}
		all[Crashed] = true
		all[MissingTerminal] = true
	}
	s.Declared = declaredBy(t, kind)
	if kind == "custom" {
		s.Declared = declaredByDefinition(*agent.Custom)
	}
	r.supports = all
	s.New = func() (adapter.Adapter, error) {
		a, err := factory.New(agent, r.stateDir, "primary")
		if b, ok := a.(*bb.Adapter); ok {
			b.Timeout = 2 * time.Second
		}
		return a, err
	}
	return s
}

func TestBuiltInAdaptersKeepTheContract(t *testing.T) {
	for _, kind := range builtInSubjects {
		t.Run(kind, func(t *testing.T) {
			opt := Options{Fresh: func() (Subject, error) { return subject(t, kind), nil }}
			results := Run(context.Background(), subject(t, kind), opt)
			if kind == "process" {
				checkProcessStaging(t, opt, results)
			}
			seen := map[string]bool{}
			for _, r := range results {
				seen[r.ID] = true
				switch {
				case r.Outcome == Fail:
					t.Errorf("%s: %s\n  contract: %s\n  %s", kind, r.ID, r.Contract, r.Detail)
				case r.ID == "failed-is-not-healthy" && r.Outcome != Pass:
					t.Errorf("%s must pass: %s", r.ID, r.Detail)
				case r.Outcome == Skipped:
					t.Logf("skipped [%s] %s: %s", kind, r.ID, r.Detail)
				}
			}
			for _, c := range Cases() {
				if !seen[c.ID] {
					t.Errorf("%s: case %s produced no result", kind, c.ID)
				}
			}
		})
	}
}

type bbRig struct{ *rig }

func (bbRig) observerExitCode() int { return 3 }

type processRig struct{ *rig }

func (processRig) observerExitCode() int { return 3 }

type faultyObserver struct {
	adapter.Adapter
	obs       decide.Observation
	dropError bool
}

func (a faultyObserver) Observe(ctx context.Context) (decide.Observation, error) {
	_, err := a.Adapter.Observe(ctx)
	if a.dropError {
		err = nil
	}
	return a.obs, err
}

func TestFailedStatusReadRejectsTrustedFactsAndMissingError(t *testing.T) {
	for _, tc := range []struct {
		name      string
		obs       decide.Observation
		dropError bool
	}{
		{"healthy output", decide.Observation{State: decide.Idle}, false},
		{"missing error", decide.Observation{State: decide.Unknown}, true},
		{"failed turn", decide.Observation{State: decide.Error, ErrorClass: decide.ErrUnknown}, false},
		{"gone", decide.Observation{State: decide.Unknown, Gone: true}, false},
		{"classified", decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrUnknown}, false},
		{"queued", decide.Observation{State: decide.Unknown, Queued: 1}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := subject(t, "bb")
			a, err := s.New()
			if err != nil {
				t.Fatal(err)
			}
			want := "unknown without any other facts"
			if tc.dropError {
				want = "observer's exit error"
			}
			err = caseNotHealthy(&run{ctx: context.Background(), s: s, a: faultyObserver{a, tc.obs, tc.dropError}})
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Fatalf("want failure containing %q, got %v", want, err)
			}
		})
	}
}
