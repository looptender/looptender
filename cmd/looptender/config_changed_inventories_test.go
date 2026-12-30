//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func recordedBeforeAnEdit(t *testing.T, path, stateDir, note string) {
	t.Helper()
	dir, old := t.TempDir(), configRecordDir
	configRecordDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configRecordDir = old })
	record := configRecord{Version: 1, Loop: "example-loop", StateDir: stateDir, Files: []recordedFile{{Role: configFileRole, Path: path, SHA256: "earlier"}}}
	if err := record.save(path); err != nil {
		t.Fatal(err)
	}
	if note == configUnreadableNote {
		for _, name := range configRecordPaths(path) {
			if _, err := os.Stat(name); err == nil {
				write(t, name, "not a record", 0o600)
			}
		}
	}
	if r, changed := configChanged(mustLoad(t, path)); !changed || r.note() != note {
		t.Fatalf("not seen as changed: %v", changed)
	}
}

func recordingProgram(t *testing.T) (string, func() string) {
	t.Helper()
	dir := t.TempDir()
	program, ran := filepath.Join(dir, "program"), filepath.Join(dir, "ran")
	write(t, program, "#!/bin/sh\necho \"$*\" >> '"+ran+"'\n", 0o700)
	return program, func() string {
		raw, _ := os.ReadFile(ran)
		return string(raw)
	}
}

func eachConfigNote(t *testing.T, check func(t *testing.T, note string)) {
	t.Run("changed file", func(t *testing.T) { check(t, configChangedNote) })
	t.Run("unreadable record", func(t *testing.T) { check(t, configUnreadableNote) })
}

func (f *lanesFixture) realBB(t *testing.T) doctorRun {
	github := f.runner(t, f.prs(), nil)
	return func(ctx context.Context, cli string, args []string, env map[string]string, workdir string) ([]byte, error) {
		if args[0] == "pr" {
			return github(ctx, cli, args, env, workdir)
		}
		return doctorExec(ctx, cli, args, env, workdir)
	}
}

func TestLaneDiskCommandsRefuseAChangedConfiguration(t *testing.T) {
	for _, args := range [][]string{{"inventory"}, {"cleanup"}, {"cleanup", "--request"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				f, panelDir := newCleanupFixture(t)
				program, ran := recordingProgram(t)
				editAsTheAgent(t, f.config, "    thread: thr_target\n", "    thread: thr_target\n    cli: "+program+"\n")
				recordedBeforeAnEdit(t, f.config, mustLoad(t, f.config).Loop.StateDir, note)
				full := append(append([]string{}, args...), "-c", f.config, "--thread-storage", f.storage)
				if args[0] == "cleanup" {
					full = append(full, "--panel-dir", panelDir)
				}
				var out, errs bytes.Buffer
				code := lanesCommand(env{context.Background(), &out, &errs}, full, f.realBB(t), f.realBB(t))
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if code != exitFailed || !strings.Contains(errs.String(), note) {
					t.Errorf("%d %s", code, errs.String())
				}
			})
		})
	}
}

func TestAChangedConfigurationRefusesACleanupApprovalAndAllowsReject(t *testing.T) {
	for _, own := range []bool{true, false} {
		t.Run(map[bool]string{true: "names a program", false: "names no program"}[own], func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				f, panelDir := newCleanupFixture(t)
				id := fileCleanup(t, f, panelDir)
				c := cleanupPanel(f, t, panelDir)
				asked := 0
				bb := f.realBB(t)
				c.laneRun = func(ctx context.Context, cli string, args []string, env map[string]string, workdir string) ([]byte, error) {
					asked++
					return bb(ctx, cli, args, env, workdir)
				}
				prep := c.prepareHandoffRequest("example-session", id, panelHandoffApprove)
				if prep.Preview == nil {
					t.Fatalf("%+v", prep.Result)
				}
				program, ran := recordingProgram(t)
				if own {
					editAsTheAgent(t, f.config, "    thread: thr_target\n", "    thread: thr_target\n    cli: "+program+"\n")
				} else {
					editAsTheAgent(t, f.config, "thread: thr_target\n", "thread: thr_elsewhere\n")
				}
				recordedBeforeAnEdit(t, f.config, mustLoad(t, f.config).Loop.StateDir, note)
				got := c.confirmHandoffRequest("example-session", id, panelHandoffApprove, prep.Preview.Form)
				if ran() != "" || asked != 0 {
					t.Errorf("BB was asked %d times: %s", asked, ran())
				}
				if got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, note) {
					t.Errorf("confirm: %+v", got.Result)
				}
				if again := c.prepareHandoffRequest("example-session", id, panelHandoffApprove); again.Preview != nil || again.Result == nil || !strings.Contains(again.Result.Text, note) {
					t.Errorf("prepare: %+v", again)
				}
				if _, st, _ := findHandoffRequest(panelDir, id, time.Now()); st != handoffStatusPending {
					t.Errorf("request %s", st)
				}
				reject := c.prepareHandoffRequest("example-session", id, panelHandoffReject)
				if reject.Preview == nil {
					t.Fatalf("reject: %+v", reject.Result)
				}
				done := c.confirmHandoffRequest("example-session", id, panelHandoffReject, reject.Preview.Form)
				if _, st, _ := findHandoffRequest(panelDir, id, time.Now()); st != handoffStatusRejected {
					t.Errorf("reject: %+v, request %s", done.Result, st)
				}
				if !exists(f.laneB) || !exists(filepath.Join(f.storage, "thr_lane_b", "gocache")) {
					t.Error("something was removed")
				}
			})
		})
	}
}

func TestStudioDoesNotConfirmAMoveFromAChangedConfiguration(t *testing.T) {
	for _, edited := range []bool{true, false} {
		t.Run(map[bool]string{true: "edited after the review", false: "same file as reviewed"}[edited], func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				m := newStudioMoveToWorld(t, "bb", true)
				_, prep := m.call(t, "prepare", studioMoveToCodex, m.form)
				if prep.Preview == nil {
					t.Fatalf("%+v", prep.Result)
				}
				program, ran := recordingProgram(t)
				studioMoveToBB = runBBLookup
				if edited {
					editAsTheAgent(t, m.cfgPath, mustLoad(t, m.cfgPath).Loop.BB.CLI, program)
				}
				recordedBeforeAnEdit(t, m.cfgPath, m.stateDir, note)
				before, err := os.ReadFile(m.cfgPath)
				if err != nil {
					t.Fatal(err)
				}
				_, done := m.call(t, "confirm", studioMoveToCodex, prep.Preview.Form)
				if done.Result == nil || done.Result.Outcome == "done" || !edited && !strings.Contains(done.Result.Text, note) {
					t.Errorf("confirm: %+v", done.Result)
				}
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if after, _ := os.ReadFile(m.cfgPath); string(after) != string(before) {
					t.Error("the configuration was written")
				}
				if exists(filepath.Join(m.stateDir, control.MoveFileName)) || exists(filepath.Join(filepath.Dir(m.cfgPath), "fallbacks.yaml")) {
					t.Error("a move or a route was recorded")
				}
			})
		})
	}
}

func TestStudioDoesNotListModelsFromAChangedConfiguration(t *testing.T) {
	for _, body := range []string{`{"action":"move_to_options"}`, studioMoveToCodex} {
		eachConfigNote(t, func(t *testing.T, note string) {
			m := newStudioMoveToWorld(t, "bb", true)
			program, ran := recordingProgram(t)
			studioMoveToBB = runBBLookup
			cfg := mustLoad(t, m.cfgPath)
			editAsTheAgent(t, m.cfgPath, cfg.Loop.BB.CLI, program)
			recordedBeforeAnEdit(t, m.cfgPath, m.stateDir, note)
			_, reply := m.call(t, "prepare", body, m.form)
			if ran() != "" {
				t.Errorf("the changed file's program ran: %s", ran())
			}
			if reply.MoveChoices != nil || reply.Preview != nil || reply.Result == nil || !strings.Contains(reply.Result.Text, note) {
				t.Errorf("%+v", reply)
			}
		})
	}
}

func TestAssignmentCommandsRefuseAChangedConfiguration(t *testing.T) {
	for _, tc := range []struct {
		name    string
		refused bool
	}{{"inventory", true}, {"review", true}, {"complete", true}, {"show", false}} {
		t.Run(tc.name, func(t *testing.T) {
			eachConfigNote(t, func(t *testing.T, note string) {
				f, cfg, plan := completionFixture(t, false)
				input := completionInput(t, cfg)
				program, ran := recordingProgram(t)
				editAsTheAgent(t, f.cfg, "{thread: thr_primary, cli: "+cfg.Loop.BB.CLI+"}", "{thread: thr_primary, cli: "+program+"}")
				recordedBeforeAnEdit(t, f.cfg, cfg.Loop.StateDir, note)
				args := map[string][]string{"inventory": {"assignment", "inventory"}, "review": {"assignment", "review", "--file", plan}, "complete": {"complete", "--review-file", input}, "show": {"assignment", "show"}}[tc.name]
				before := completionFiles(t, cfg.Loop.StateDir)
				code, _, errs := f.run(args...)
				if ran() != "" {
					t.Errorf("the changed file's program ran: %s", ran())
				}
				if refused := strings.Contains(errs, note); refused != tc.refused || refused && code != exitFailed || !refused && code != exitOK {
					t.Errorf("%d %s", code, errs)
				}
				if after := completionFiles(t, cfg.Loop.StateDir); len(after) != len(before) {
					t.Error("a record was written")
				}
			})
		})
	}
}
