//go:build unix

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/testexec"
)

type spawnControlFixture struct {
	t                          *testing.T
	cfg, stateDir, repo, brief string
}

func newSpawnControlFixture(t *testing.T) *spawnControlFixture {
	t.Helper()
	for _, name := range []string{"CLAUDE_CONFIG_DIR", "BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP", nativelane.EnvLaneID} {
		t.Setenv(name, "")
	}
	f := newFixture(t)
	fake := filepath.Join(f.dir, "fake")
	if err := os.Mkdir(fake, 0o700); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(fake, "release"), "", 0o600)
	claude := filepath.Join(f.dir, "bin", "claude-lanes")
	testexec.Script(t, claude, fmt.Sprintf(fakeLaneClaude, fake))
	x := &spawnControlFixture{t: t, cfg: filepath.Join(f.dir, "coordinator.yaml"), stateDir: filepath.Join(f.dir, "coordinator-state"),
		repo: filepath.Join(f.dir, "repo"), brief: filepath.Join(f.dir, "brief.md")}
	gitInit(t, x.repo)
	write(t, x.cfg, fmt.Sprintf("version: 1\nloop:\n  name: example-coordinator\n  state_dir: coordinator-state\n  prompt: Continue the fictional coordination task.\n  adapter: claude\n  claude: {workdir: %s, cli: %s}\n", x.repo, claude), 0o600)
	write(t, x.brief, "Fictional brief: update the example docs page.\n", 0o600)
	prevPerson, prevAdmit := lanesEnableByPerson, lanesAdmitted
	t.Cleanup(func() { lanesEnableByPerson, lanesAdmitted = prevPerson, prevAdmit })
	lanesEnableByPerson = func() bool { return true }
	lanesAdmitted = func() (bool, string) { return true, "admitted" }
	if code, out, errs := x.cli("lanes", "enable", "-c", x.cfg, "--max-active", "2", "--max-per-day", "4", "--yes"); code != exitOK {
		t.Fatalf("lanes enable: %d %s %s", code, out, errs)
	}
	return x
}

func (x *spawnControlFixture) cli(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

func (x *spawnControlFixture) spawn() (int, string, string) {
	return x.cli("lanes", "spawn", "-c", x.cfg, "--id", "docs", "--route", "primary", "--repo", x.repo, "--base", "main", "--branch", "lt/docs", "--prompt-file", x.brief)
}

func (x *spawnControlFixture) checkStarted(want bool) {
	x.t.Helper()
	_, err := os.Stat(nativelane.LaneDir(x.stateDir, "docs"))
	if started := err == nil; started != want {
		x.t.Fatalf("lane started %t, want %t", started, want)
	}
	if want {
		waitUntil(x.t, "the lane's turn to end", func() bool {
			st, err := runner.Dir(nativelane.TurnDir(x.stateDir, "docs")).Status()
			return err == nil && st.Phase == runner.Finished
		})
	}
}

func TestLanesSpawnReadsTheControlRecord(t *testing.T) {
	const starts, startsWithNote, refuses = "starts", "starts with a note", "refuses"
	for _, tc := range []struct {
		name          string
		ctl           *control.File
		damaged       bool
		agent, person string
		state         string
	}{
		{name: "enabled", ctl: &control.File{Enabled: true}, agent: starts, person: starts},
		{name: "stopped", ctl: &control.File{Enabled: true, Stop: true}, agent: refuses, person: refuses, state: "stop"},
		{name: "stopped and paused", ctl: &control.File{Enabled: true, Stop: true, Paused: true}, agent: refuses, person: refuses, state: "stop"},
		{name: "stopped and disabled", ctl: &control.File{Stop: true}, agent: refuses, person: refuses},
		{name: "paused", ctl: &control.File{Enabled: true, Paused: true}, agent: refuses, person: startsWithNote, state: `"paused"`},
		{name: "awaiting a person", ctl: &control.File{Enabled: true, AwaitingUser: true}, agent: refuses, person: startsWithNote, state: `"awaiting user"`},
		{name: "completed", ctl: &control.File{Enabled: true, Completed: true}, agent: refuses, person: startsWithNote, state: `"completed"`},
		{name: "superseded", ctl: &control.File{Enabled: true, SupersededBy: "example-successor"}, agent: refuses, person: startsWithNote, state: `"superseded"`},
		{name: "disabled", ctl: &control.File{}, agent: refuses, person: startsWithNote, state: `"disabled"`},
		{name: "no record", agent: refuses, person: startsWithNote, state: `"disabled"`},
		{name: "damaged record", damaged: true, agent: refuses, person: refuses, state: "cannot be read"},
	} {
		for _, caller := range []string{"agent", "person"} {
			t.Run(tc.name+"/"+caller, func(t *testing.T) {
				x := newSpawnControlFixture(t)
				if tc.ctl != nil {
					if err := control.Save(x.stateDir, *tc.ctl); err != nil {
						t.Fatal(err)
					}
				}
				if tc.damaged {
					write(t, filepath.Join(x.stateDir, control.FileName), "{", 0o600)
				}
				want := tc.person
				if caller == "agent" {
					want = tc.agent
					t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
				}
				code, out, errs := x.spawn()
				if want == refuses {
					if code != exitFailed || !strings.Contains(errs, "lanes spawn refused, nothing started") || !strings.Contains(errs, tc.state) {
						t.Fatalf("spawn: %d %s %s", code, out, errs)
					}
					if resume := "looptender resume -c " + x.cfg; caller == "person" && !tc.damaged && !strings.Contains(errs, resume) {
						t.Fatalf("the refusal does not name %q: %s", resume, errs)
					}
					x.checkStarted(false)
					return
				}
				if code != exitOK {
					t.Fatalf("spawn: %d %s %s", code, out, errs)
				}
				lines := 0
				for _, line := range strings.Split(out, "\n") {
					if strings.Contains(line, "control state is") {
						lines++
						if !strings.Contains(line, tc.state) {
							t.Errorf("state line %q lacks %s", line, tc.state)
						}
					}
				}
				if (lines == 1) != (want == startsWithNote) || lines > 1 {
					t.Errorf("%d state lines, want %s:\n%s", lines, want, out)
				}
				x.checkStarted(true)
			})
		}
	}
}

func TestAStopWrittenWhileLanesSpawnRunsWins(t *testing.T) {
	for _, session := range []string{"agent", "person"} {
		t.Run(session, func(t *testing.T) {
			x := newSpawnControlFixture(t)
			if err := control.Save(x.stateDir, control.File{Enabled: true}); err != nil {
				t.Fatal(err)
			}
			if session == "agent" {
				t.Setenv("LOOPTENDER_SUPERVISED_LOOP", x.stateDir)
			}
			lanesAdmitted = func() (bool, string) {
				if err := control.Save(x.stateDir, control.File{Enabled: true, Stop: true}); err != nil {
					t.Error(err)
				}
				return true, "admitted"
			}
			if code, out, errs := x.spawn(); code != exitFailed || !strings.Contains(errs, "nothing started") {
				t.Fatalf("spawn: %d %s %s", code, out, errs)
			}
			x.checkStarted(false)
		})
	}
}

func TestEverySessionMarkerIsAnAgentToLanesSpawnControl(t *testing.T) {
	for _, marker := range []string{"BB_THREAD_ID", "LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"} {
		t.Run(marker, func(t *testing.T) {
			x := newSpawnControlFixture(t)
			if err := control.Save(x.stateDir, control.File{Enabled: true, Paused: true}); err != nil {
				t.Fatal(err)
			}
			cfg, err := config.Load(x.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if note, err := lanesSpawnControl(cfg); err != nil || note == "" {
				t.Fatalf("a person on a paused loop: %q %v", note, err)
			}
			t.Setenv(marker, "example-session")
			if note, err := lanesSpawnControl(cfg); err == nil {
				t.Fatalf("%s on a paused loop was admitted: %q", marker, note)
			}
		})
	}
}
