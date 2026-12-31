//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const demoRunExamples = "../../examples/demo-run"

const demoRunLimitSeconds = 30

type demoRunCheck struct {
	At          time.Time `json:"checkStartedAt"`
	Kind        string    `json:"kind"`
	Action      string    `json:"action"`
	Cause       string    `json:"cause"`
	Observation struct {
		Source     string `json:"source"`
		State      string `json:"state"`
		ErrorClass string `json:"errorClass"`
		HTTPStatus *int   `json:"httpStatus"`
	} `json:"observation"`
}

type demoRunTimeline struct {
	Events []struct {
		At       time.Time    `json:"at"`
		Kinds    []string     `json:"kinds"`
		Incident demoRunCheck `json:"incident"`
	} `json:"events"`
}

type demoRunStatus struct {
	UsageLimit *struct {
		Target     string    `json:"target"`
		ResetsAt   time.Time `json:"resetsAt"`
		ObservedAt time.Time `json:"observedAt"`
	} `json:"usageLimit"`
	Control struct {
		Stop bool `json:"stop"`
	} `json:"control"`
	State struct {
		NetworkDownSince time.Time `json:"networkDownSince"`
		LastState        string    `json:"lastState"`
		LastCheck        struct {
			Action string `json:"action"`
		} `json:"lastCheck"`
	} `json:"state"`
}

func demoRunFolder(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), "run")
}

func demoRun(t *testing.T, folder string, env []string, args ...string) (string, int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "sh", append([]string{filepath.Join(demoRunExamples, "demo.sh")}, args...)...)
	cmd.Env = append([]string{"PATH=/usr/local/bin:/usr/bin:/bin", "DEMO_DIR=" + folder}, env...)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	if err == nil {
		return string(out), 0
	}
	exit, ok := err.(*exec.ExitError)
	if !ok {
		t.Fatalf("demo.sh %v: %v: %s", args, err, out)
	}
	return string(out), exit.ExitCode()
}

func demoRunJSON(t *testing.T, path string, v any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, v); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func demoRunIgnoresHostLoad(t *testing.T, path string) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	checks := 0
	for _, line := range strings.Split(string(raw), "\n") {
		var check struct {
			At        time.Time `json:"at"`
			Reason    string    `json:"reason"`
			Admission *struct {
				Deferred bool   `json:"deferred"`
				DeferAt  string `json:"deferAt"`
			} `json:"admission"`
		}
		if json.Unmarshal([]byte(line), &check) != nil || check.Admission == nil {
			continue
		}
		checks++
		if check.Admission.DeferAt != "off" || check.Admission.Deferred {
			t.Errorf("%s: the load of the computer can defer the rehearsal's work (level %q, deferred %t): %s", check.At.Format(time.RFC3339), check.Admission.DeferAt, check.Admission.Deferred, check.Reason)
		}
	}
	if checks == 0 {
		t.Errorf("%s has no check that read the computer's load", path)
	}
}

func TestDemoRunPlaysLimitWaitWakeAndRecovery(t *testing.T) {
	if testing.Short() {
		t.Skip("plays the whole rehearsal, about a minute")
	}
	goBin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go is not on PATH")
	}
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	built := t.TempDir()
	bin, standIn := filepath.Join(built, "looptender"), filepath.Join(built, "claude")
	for out, pkg := range map[string]string{bin: ".", standIn: "../../internal/scenario/standin"} {
		if b, err := exec.Command(goBin, "build", "-o", out, pkg).CombinedOutput(); err != nil {
			t.Fatalf("build %s: %v\n%s", pkg, err, b)
		}
	}
	folder := demoRunFolder(t)
	env := []string{"LOOPTENDER_BIN=" + bin, "DEMO_STAND_IN=" + standIn, "DEMO_STEP_SECONDS=1"}
	t.Cleanup(func() { demoRun(t, folder, env, "remove") })

	out, code := demoRun(t, folder, env, "play")
	if code != 0 {
		supervisor, _ := os.ReadFile(filepath.Join(folder, "supervisor.log"))
		t.Fatalf("play: exit %d\n%s\nsupervisor log:\n%s", code, out, supervisor)
	}
	if !strings.Contains(out, "REHEARSAL: the agent is a stand-in program and every event is simulated.") {
		t.Errorf("the output does not say the run is a rehearsal:\n%s", out)
	}

	demoRunIgnoresHostLoad(t, filepath.Join(folder, "supervisor.log"))

	var held demoRunStatus
	demoRunJSON(t, filepath.Join(folder, "play", "held-status.json"), &held)
	if held.UsageLimit == nil {
		t.Fatalf("status at the limit shows no usage limit:\n%s", out)
	}
	limit := held.UsageLimit
	if limit.Target != "primary" || limit.ResetsAt.IsZero() {
		t.Fatalf("usage limit on %q resets %s", limit.Target, limit.ResetsAt)
	}
	if ahead := limit.ResetsAt.Sub(limit.ObservedAt); ahead <= 0 || ahead > demoRunLimitSeconds*time.Second {
		t.Errorf("the reset is %s after the check that saw the limit, want within %ds ahead", ahead, demoRunLimitSeconds)
	}
	if held.State.LastState != "error" || held.State.LastCheck.Action != "none" {
		t.Errorf("at the limit the last check saw %q and did %q, want error and none", held.State.LastState, held.State.LastCheck.Action)
	}

	var cut demoRunStatus
	demoRunJSON(t, filepath.Join(folder, "play", "cut-status.json"), &cut)
	if cut.State.NetworkDownSince.IsZero() || cut.State.LastCheck.Action != "none" {
		t.Errorf("during the cut: network down since %s, last check did %q", cut.State.NetworkDownSince, cut.State.LastCheck.Action)
	}

	var final demoRunStatus
	demoRunJSON(t, filepath.Join(folder, "play", "final-status.json"), &final)
	if !final.Control.Stop {
		t.Error("the loop is not stopped at the end")
	}

	var timeline demoRunTimeline
	demoRunJSON(t, filepath.Join(folder, "play", "timeline.json"), &timeline)
	var limitSeen, restarted, woken, cutSeen, resumed time.Time
	starts := 0
	for _, e := range timeline.Events {
		c := e.Incident
		for _, kind := range e.Kinds {
			if kind == "handoff" || kind == "switch_back" || kind == "retarget" {
				t.Errorf("%s: a %s is on record; the rehearsal has one route", e.At.Format(time.RFC3339), kind)
			}
		}
		if c.Kind == "daemon_start" {
			starts++
			if !limitSeen.IsZero() && restarted.IsZero() {
				restarted = e.At
			}
		}
		if c.Kind != "tick" {
			continue
		}
		limited := c.Observation.ErrorClass == "rate_limit"
		switch {
		case limited && limitSeen.IsZero():
			limitSeen = c.At
			if c.Observation.Source != "claude_result" || c.Observation.HTTPStatus == nil || *c.Observation.HTTPStatus != 429 {
				t.Errorf("the limit was read from %q with HTTP status %v, want the stand-in's result with 429", c.Observation.Source, c.Observation.HTTPStatus)
			}
			if c.Action != "none" || c.Cause != "limit_failover_disabled" {
				t.Errorf("the check that saw the limit did %q for %q", c.Action, c.Cause)
			}
		case limited && c.At.Before(limit.ResetsAt):
			if c.Action != "none" {
				t.Errorf("%s: %q before the reset at %s", c.At.Format(time.RFC3339), c.Action, limit.ResetsAt.Format(time.RFC3339))
			}
		case limited && woken.IsZero():
			woken = c.At
			if c.Action != "reprompt" {
				t.Errorf("the first check after the reset did %q for %q, want reprompt", c.Action, c.Cause)
			}
		case !woken.IsZero() && c.Cause == "network_down" && cutSeen.IsZero():
			cutSeen = c.At
			if c.Action != "none" {
				t.Errorf("the check that found the network down did %q", c.Action)
			}
		case !cutSeen.IsZero() && c.Action == "wake" && resumed.IsZero():
			resumed = c.At
		}
	}
	if limitSeen.IsZero() || woken.IsZero() {
		t.Fatalf("limit seen at %s, woken at %s:\n%s", limitSeen, woken, out)
	}
	if woken.Before(limit.ResetsAt) {
		t.Errorf("woken at %s, before the reset at %s", woken, limit.ResetsAt)
	}
	if starts != 2 || restarted.IsZero() || !restarted.Before(woken) {
		t.Errorf("%d supervisor starts, the second at %s; want it between the limit and the wake at %s", starts, restarted, woken)
	}
	if cutSeen.IsZero() || resumed.IsZero() {
		t.Errorf("network cut seen at %s, work resumed at %s", cutSeen, resumed)
	}

	done, err := os.ReadFile(filepath.Join(folder, "world", "done.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if steps := strings.Count(string(done), "\n"); steps < 3 {
		t.Errorf("the stand-in finished %d steps, want one before the limit, one after the reset and one after the cut", steps)
	}

	registries := 0
	filepath.WalkDir(filepath.Join(folder, "home"), func(path string, d fs.DirEntry, err error) error {
		if err == nil && d.Name() == "registry.json" {
			registries++
		}
		return nil
	})
	if registries != 1 {
		t.Errorf("%d loop registries inside the rehearsal's own home folder, want 1", registries)
	}

	if out, code := demoRun(t, folder, env, "remove"); code != 0 {
		t.Fatalf("remove: exit %d: %s", code, out)
	}
	if _, err := os.Stat(folder); !os.IsNotExist(err) {
		t.Errorf("the rehearsal folder is still there after remove: %v", err)
	}
}

func TestDemoRunTouchesOnlyAFolderItCreated(t *testing.T) {
	folder := demoRunFolder(t)
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	kept := filepath.Join(folder, "notes.txt")
	if err := os.WriteFile(kept, []byte("fictional notes\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{"LOOPTENDER_BIN=/usr/bin/true", "DEMO_STAND_IN=/usr/bin/true"}
	for _, command := range []string{"start", "play", "remove", "status", "limit", "kill-supervisor", "stop"} {
		out, code := demoRun(t, folder, env, command)
		if code == 0 {
			t.Errorf("%s: exit 0 in a folder the rehearsal did not create: %s", command, out)
		}
		if _, err := os.Stat(kept); err != nil {
			t.Fatalf("%s: %v", command, err)
		}
		entries, err := os.ReadDir(folder)
		if err != nil || len(entries) != 1 {
			t.Fatalf("%s: the folder now holds %d entries (%v)", command, len(entries), err)
		}
	}
}
