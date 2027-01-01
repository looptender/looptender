package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/supervise"
	"gopkg.in/yaml.v3"
)

const journeyCursorSession = "00000000-0000-4000-8000-0000000000c1"

func cursorJourneyHelper() {
	root := os.Getenv("KEEPGOING_CURSOR_JOURNEY")
	if root == "" {
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		version := "2026.09.18-9a7762b"
		if b, err := os.ReadFile(filepath.Join(root, "cli-version")); err == nil {
			version = string(b)
		}
		fmt.Println(version)
		os.Exit(0)
	}
	input, err := io.ReadAll(os.Stdin)
	if err != nil {
		os.Exit(2)
	}
	var turn string
	for n := 1; n <= 20; n++ {
		turn = filepath.Join(root, fmt.Sprintf("turn-%d", n))
		err = os.Mkdir(turn, 0700)
		if err == nil {
			break
		}
		if !os.IsExist(err) || n == 20 {
			os.Exit(2)
		}
	}
	capture, _ := json.Marshal(struct {
		Args   []string
		Prompt string
	}{os.Args[1:], string(input)})
	if os.WriteFile(filepath.Join(turn, "capture"), capture, 0600) != nil {
		os.Exit(2)
	}
	if _, err := os.Stat(filepath.Join(root, "refuse-before-start")); err == nil {
		if os.WriteFile(filepath.Join(turn, "ready"), nil, 0600) != nil {
			os.Exit(2)
		}
		fmt.Fprintln(os.Stderr, "fictional workspace trust notice")
		os.Exit(1)
	}
	fmt.Printf("{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":%q}\n", journeyCursorSession)
	if os.WriteFile(filepath.Join(turn, "ready"), nil, 0600) != nil {
		os.Exit(2)
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if mode, err := os.ReadFile(filepath.Join(turn, "release")); err == nil && len(mode) > 0 {
			reconnecting := fmt.Sprintf("{\"type\":\"connection\",\"subtype\":\"reconnecting\",\"session_id\":%q,\"attempt\":1}\n", journeyCursorSession)
			switch string(mode) {
			case "success":
				fmt.Printf("{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":%q}\n", journeyCursorSession)
				os.Exit(0)
			case "connection-lost":
				fmt.Print(reconnecting, reconnecting)
			case "reconnected":
				fmt.Print(reconnecting)
				fmt.Printf("{\"type\":\"connection\",\"subtype\":\"reconnected\",\"session_id\":%q}\n", journeyCursorSession)
				fmt.Printf("{\"type\":\"result\",\"subtype\":\"success\",\"is_error\":false,\"session_id\":%q}\n", journeyCursorSession)
				os.Exit(0)
			}
			fmt.Fprintln(os.Stderr, "fictional rate limit 429 authentication network failure")
			os.Exit(1)
		}
		time.Sleep(10 * time.Millisecond)
	}
	os.Exit(3)
}

type cursorJourney struct {
	t         *testing.T
	root, cfg string
	target    runner.Dir
	now       time.Time
}

type noParents struct{}

func (noParents) parent(int) (int, int, error)  { return 0, os.Getuid(), nil }
func (noParents) environ(int) ([]string, error) { return nil, nil }

func fromAPersonsTerminal(t *testing.T) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "unset-by-test")
		os.Unsetenv(name)
	}
	old := replyChain
	replyChain = noParents{}
	t.Cleanup(func() { replyChain = old })
}

func newCursorJourney(t *testing.T) *cursorJourney {
	t.Helper()
	fromAPersonsTerminal(t)
	root := filepath.Join(t.TempDir(), "café-项目")
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(root, "state")
	cfg := config.Config{Version: 1, Loop: config.Loop{Name: "cursor-fixture", StateDir: stateDir,
		Agent:  config.Agent{Adapter: "cursor", Cursor: &config.Cursor{CLI: self, Workdir: root, Model: "example-model", Env: map[string]string{"KEEPGOING_CURSOR_JOURNEY": root}}},
		Prompt: "fictional café\n项目 task", Errors: config.ErrorRules{MaxReprompts: 2, Backoff: config.Duration{Duration: time.Minute}},
	}}
	body, err := yaml.Marshal(cfg)
	if err != nil {
		t.Fatal(err)
	}
	j := &cursorJourney{t: t, root: root, cfg: filepath.Join(root, "loop.yaml"), target: runner.Dir(filepath.Join(stateDir, "targets", "primary")), now: time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)}
	if err := os.WriteFile(j.cfg, body, 0600); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		trackCursorWrappers(t, root)
	}
	t.Cleanup(func() {
		st, err := j.target.Status()
		if err == nil && st.Phase == runner.Running {
			if err := j.target.Stop(); err != nil {
				t.Errorf("fixture cleanup: %v", err)
				return
			}
			j.waitPhase(runner.Crashed)
		}
	})
	j.command("enable")
	return j
}

func trackCursorWrappers(t *testing.T, root string) {
	t.Helper()
	var mu sync.Mutex
	var wrappers []*os.Process
	remove := runner.ObserveSpawnsForTest(func(p *os.Process, workdir string) {
		if workdir == root {
			mu.Lock()
			wrappers = append(wrappers, p)
			mu.Unlock()
		}
	})
	t.Cleanup(func() {
		remove()
		deadline := time.Now().Add(15 * time.Second)
		for _, p := range wrappers {
			for {
				err := p.Signal(syscall.Signal(0))
				if errors.Is(err, os.ErrProcessDone) {
					break
				}
				if err != nil {
					t.Errorf("checking Cursor fixture wrapper %d: %v", p.Pid, err)
					break
				}
				if time.Now().After(deadline) {
					t.Errorf("Cursor fixture wrapper %d still running at cleanup", p.Pid)
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
	})
}

func (j *cursorJourney) command(command string, extra ...string) []byte {
	j.t.Helper()
	args := append([]string{command, "-c", j.cfg}, extra...)
	var out, errOut bytes.Buffer
	if code := run(context.Background(), args, &out, &errOut); code != 0 {
		j.t.Fatalf("%v exit %d: %s %s", args, code, &out, &errOut)
	}
	return out.Bytes()
}
func (j *cursorJourney) tick() supervise.Result {
	j.t.Helper()
	var result supervise.Result
	raw := j.command("tick", "--now", j.now.Format(time.RFC3339))
	if err := json.Unmarshal(raw, &result); err != nil {
		j.t.Fatalf("tick JSON: %v %s", err, raw)
	}
	j.now = j.now.Add(time.Second)
	return result
}
func (j *cursorJourney) expectAction(action string) supervise.Result {
	j.t.Helper()
	got := j.tick()
	if got.Action != action {
		j.t.Fatalf("wanted %s: %+v", action, got)
	}
	return got
}
func (j *cursorJourney) waitPhase(phase runner.Phase) {
	j.t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		st, err := j.target.Status()
		if err == nil && st.Phase == phase {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	st, err := j.target.Status()
	j.t.Fatalf("wanted %s, got %+v %v", phase, st, err)
}
func (j *cursorJourney) capture(n int, resume bool) {
	j.t.Helper()
	turn := filepath.Join(j.root, fmt.Sprintf("turn-%d", n))
	deadline := time.Now().Add(15 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(turn, "ready")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			j.t.Fatal("fixture not ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	var got struct {
		Args   []string
		Prompt string
	}
	body, err := os.ReadFile(filepath.Join(turn, "capture"))
	if err != nil {
		j.t.Fatal(err)
	}
	if err := json.Unmarshal(body, &got); err != nil {
		j.t.Fatal(err)
	}
	want := []string{"-p", "--output-format", "stream-json", "--model", "example-model"}
	if resume {
		want = append(want, "--resume="+journeyCursorSession)
	}
	if !reflect.DeepEqual(got.Args, want) || got.Prompt != "fictional café\n项目 task" {
		j.t.Fatalf("unexpected invocation: %+v", got)
	}
}
func (j *cursorJourney) release(n int, mode string) {
	j.t.Helper()
	dir := filepath.Join(j.root, fmt.Sprintf("turn-%d", n))
	staged := filepath.Join(dir, "release.staged")
	if err := os.WriteFile(staged, []byte(mode), 0600); err != nil {
		j.t.Fatal(err)
	}
	if err := os.Rename(staged, filepath.Join(dir, "release")); err != nil {
		j.t.Fatal(err)
	}
	j.waitPhase(runner.Finished)
}
func (j *cursorJourney) count(want int) {
	j.t.Helper()
	entries, err := filepath.Glob(filepath.Join(j.root, "turn-*"))
	if err != nil || len(entries) != want {
		j.t.Fatalf("turns %v, want %d: %v", entries, want, err)
	}
}
func (j *cursorJourney) resume() { j.command("resume"); j.command("enable") }

func TestCursorCommandActiveHoldsAndResume(t *testing.T) {
	for _, hold := range []string{"pause", "await-user", "complete", "disable"} {
		t.Run(hold, func(t *testing.T) {
			j := newCursorJourney(t)
			j.expectAction("wake")
			j.capture(1, false)
			j.command(hold)
			j.expectAction("none")
			j.expectAction("none")
			j.waitPhase(runner.Running)
			j.count(1)
			j.release(1, "success")
			j.expectAction("none")
			j.count(1)
			j.resume()
			j.expectAction("wake")
			j.capture(2, true)
			j.command("complete")
			j.release(2, "success")
			j.expectAction("none")
			j.count(2)
		})
	}
}

func TestCursorCommandStopOverridesActiveHolds(t *testing.T) {
	for _, hold := range []string{"pause", "await-user", "complete", "disable"} {
		t.Run(hold, func(t *testing.T) {
			j := newCursorJourney(t)
			j.expectAction("wake")
			j.capture(1, false)
			j.command(hold)
			j.command("stop")
			j.expectAction("stop")
			j.waitPhase(runner.Crashed)
			j.expectAction("none")
			j.count(1)
			j.resume()
			got := j.expectAction("reprompt")
			if got.ErrorClass != "unknown" || got.Handoff != nil {
				t.Fatalf("stopped partial stream: %+v", got)
			}
			j.capture(2, true)
			j.command("complete")
			j.release(2, "success")
			j.expectAction("none")
			j.count(2)
		})
	}
}

func TestCursorCommandUnknownRecoveryIsBounded(t *testing.T) {
	j := newCursorJourney(t)
	j.expectAction("wake")
	j.capture(1, false)
	j.release(1, "failure")
	for n := 2; n <= 3; n++ {
		got := j.expectAction("reprompt")
		if got.ErrorClass != "unknown" || got.Handoff != nil || len(got.Probes) != 0 {
			t.Fatalf("stderr classified or failed over: %+v", got)
		}
		j.capture(n, true)
		j.release(n, "failure")
		if n == 2 {
			j.expectAction("none")
			j.count(2)
			j.now = j.now.Add(time.Minute)
		}
	}
	got := j.expectAction("await_user")
	if got.ErrorClass != "unknown" {
		t.Fatalf("failure class: %+v", got)
	}
	j.now = j.now.Add(time.Hour)
	j.expectAction("none")
	j.expectAction("none")
	j.count(3)
}

func TestCursorCommandConnectionLossResumesExactSessionOnce(t *testing.T) {
	j := newCursorJourney(t)
	j.expectAction("wake")
	j.capture(1, false)
	if got := j.expectAction("none"); got.State != "active" {
		t.Fatalf("running turn: %+v", got)
	}
	j.count(1)
	j.release(1, "connection-lost")
	got := j.expectAction("reprompt")
	if got.ErrorClass != "unknown" || got.Handoff != nil || len(got.Probes) != 0 || got.ResetsAt != nil {
		t.Fatalf("connection loss classified, probed or failed over: %+v", got)
	}
	j.capture(2, true)
	j.count(2)
	if obs := j.lastObservation(); obs.Category != "connection_error" || obs.ErrorClass != "unknown" || obs.Source != "cursor_events" {
		t.Fatalf("recorded observation: %+v", obs)
	}
	j.expectAction("none")
	j.expectAction("none")
	j.count(2)
	j.release(2, "connection-lost")
	if got := j.expectAction("none"); got.Reason != "backing off after error" {
		t.Fatalf("backoff: %+v", got)
	}
	j.count(2)
	j.now = j.now.Add(time.Minute)
	j.expectAction("reprompt")
	j.capture(3, true)
	j.count(3)
	j.release(3, "reconnected")
	got = j.expectAction("wake")
	if got.ErrorClass != "" || got.Reprompts != 0 {
		t.Fatalf("recovered turn: %+v", got)
	}
	j.capture(4, true)
	j.count(4)
	if id, err := j.target.InspectSession(); err != nil || id != journeyCursorSession {
		t.Fatalf("session %q %v", id, err)
	}
	j.release(4, "success")
}

func (j *cursorJourney) lastObservation() incident.Observation {
	j.t.Helper()
	journal, err := incident.Load(filepath.Join(j.root, "state"))
	if err != nil || len(journal.Records) == 0 {
		j.t.Fatalf("incident journal: %v", err)
	}
	return journal.Records[len(journal.Records)-1].Observation
}

func (j *cursorJourney) mark(name, content string, present bool) {
	j.t.Helper()
	path := filepath.Join(j.root, name)
	if !present {
		if err := os.Remove(path); err != nil {
			j.t.Fatal(err)
		}
		return
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		j.t.Fatal(err)
	}
}

func TestCursorCommandRefusalBeforeStartIsRetriedWithinBoundsThenHeld(t *testing.T) {
	j := newCursorJourney(t)
	j.mark("refuse-before-start", "", true)
	j.expectAction("wake")
	j.capture(1, false)
	j.waitPhase(runner.Finished)
	got := j.expectAction("reprompt")
	if got.ErrorClass != "unknown" || got.Handoff != nil || len(got.Probes) != 0 {
		t.Fatalf("refusal classified, probed or failed over: %+v", got)
	}
	j.capture(2, false)
	j.waitPhase(runner.Finished)
	if obs := j.lastObservation(); obs.Category == "connection_error" || obs.ErrorClass != "unknown" {
		t.Fatalf("recorded observation: %+v", obs)
	}
	if got := j.expectAction("none"); got.Reason != "backing off after error" {
		t.Fatalf("backoff: %+v", got)
	}
	j.count(2)
	j.now = j.now.Add(time.Minute)
	j.expectAction("reprompt")
	j.capture(3, false)
	j.waitPhase(runner.Finished)
	if got := j.expectAction("await_user"); got.ErrorClass != "unknown" {
		t.Fatalf("hold: %+v", got)
	}
	j.now = j.now.Add(time.Hour)
	j.expectAction("none")
	j.expectAction("none")
	j.count(3)
	if id, err := j.target.InspectSession(); err != nil || id != "" {
		t.Fatalf("a session was recorded: %q %v", id, err)
	}
	j.mark("refuse-before-start", "", false)
	j.resume()
	j.expectAction("reprompt")
	j.capture(4, false)
	j.release(4, "success")
	j.expectAction("wake")
	j.capture(5, true)
	j.count(5)
	j.release(5, "success")
}

func TestCursorCommandRefusalBeforeStartOnUnverifiedVersionHolds(t *testing.T) {
	j := newCursorJourney(t)
	j.mark("refuse-before-start", "", true)
	j.mark("cli-version", "2030.01.02-abcdef0", true)
	j.expectAction("wake")
	j.capture(1, false)
	j.waitPhase(runner.Finished)
	for attempt := 0; attempt < 2; attempt++ {
		var out, errOut bytes.Buffer
		args := []string{"tick", "-c", j.cfg, "--now", j.now.Format(time.RFC3339)}
		code := run(context.Background(), args, &out, &errOut)
		var got supervise.Result
		if err := json.Unmarshal(out.Bytes(), &got); err != nil {
			t.Fatalf("tick JSON: %v %s", err, &out)
		}
		if got.Action != "reprompt" || !strings.Contains(errOut.String(), "not a version whose start order has been verified") || strings.Contains(errOut.String(), "2030.01.02") {
			t.Fatalf("attempt %d: exit %d %+v %s", attempt, code, got, &errOut)
		}
		j.count(1)
		j.now = j.now.Add(time.Minute)
	}
	j.expectAction("await_user")
	j.count(1)
	j.editConfig(func(c *config.Config) {
		c.Loop.Agent.Cursor.FreshStartVersions = []string{"2030.01.02-abcdef0"}
		c.Loop.Errors.MaxReprompts = 3
	})
	j.mark("refuse-before-start", "", false)
	j.resume()
	j.expectAction("reprompt")
	j.capture(2, false)
	j.count(2)
	j.release(2, "success")
}

func (j *cursorJourney) editConfig(edit func(*config.Config)) {
	j.t.Helper()
	raw, err := os.ReadFile(j.cfg)
	if err != nil {
		j.t.Fatal(err)
	}
	var cfg config.Config
	if err := yaml.Unmarshal(raw, &cfg); err != nil {
		j.t.Fatal(err)
	}
	edit(&cfg)
	body, err := yaml.Marshal(cfg)
	if err != nil {
		j.t.Fatal(err)
	}
	if err := os.WriteFile(j.cfg, body, 0600); err != nil {
		j.t.Fatal(err)
	}
}
