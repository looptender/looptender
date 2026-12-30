//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

func TestCommandsThatStartAProgramRefuseAChangedConfiguration(t *testing.T) {
	old := openByPerson
	openByPerson = func() bool { return true }
	t.Cleanup(func() { openByPerson = old })
	const move = "move_00000000000000000000000000000000"
	for _, tc := range []struct {
		name    string
		args    []string
		refused bool
	}{
		{"open --launch", []string{"open", "--launch", "codex-terminal"}, true},
		{"open", []string{"open"}, false},
		{"fallbacks add", []string{"fallbacks", "add", "--agent", "bb"}, true},
		{"transfer preview", []string{"transfer", "preview", "--thread", "thr_other"}, true},
		{"transfer preview offline", []string{"transfer", "preview", "--thread", "thr_other", "--offline"}, false},
		{"transfer inventory", []string{"transfer", "inventory"}, true},
		{"transfer apply", []string{"transfer", "apply", "--from", "thr_example", "--thread", "thr_other"}, true},
		{"transfer recover", []string{"transfer", "recover", "--id", move}, true},
		{"transfer replace-children", []string{"transfer", "replace-children", "--dry-run"}, true},
		{"transfer reconcile preview", []string{"transfer", "reconcile", "preview"}, true},
		{"transfer reconcile apply", []string{"transfer", "reconcile", "apply", "--digest", strings.Repeat("a", 64)}, true},
		{"transfer reconcile show", []string{"transfer", "reconcile", "show"}, false},
		{"transfer replace-children discard", []string{"transfer", "replace-children", "--discard-pending-successor"}, false},
		{"fallbacks add non-interactive", []string{"fallbacks", "add", "--non-interactive", "--agent", "bb", "--new-thread", "--provider", "claude-code", "--model", "example-model"}, true},
		{"fallbacks arm", []string{"fallbacks", "arm", "--provider", "claude-code", "--model", "example-model", "--yes"}, true},
		{"fallbacks arm dry run", []string{"fallbacks", "arm", "--provider", "claude-code", "--model", "example-model", "--dry-run"}, true},
		{"transfer supersede", []string{"transfer", "supersede", "--from", "thr_example", "--successor-thread", "thr_other"}, false},
	} {
		check := func(t *testing.T, note string) {
			f := newLocationFixture(t)
			t.Setenv("BB_THREAD_ID", "")
			write(t, filepath.Join(os.Getenv("HOME"), "programs", "bb"), "#!/bin/sh\nexit 1\n", 0o700)
			ran := filepath.Join(f.outside, "ran")
			program := filepath.Join(f.inside, "program")
			write(t, program, "#!/bin/sh\necho \"$*\" >> "+ran+"\n", 0o700)
			path := f.config(t, f.inside, sandboxedCodex, "")
			var out, errs bytes.Buffer
			recordConfigLocation(env{context.Background(), &out, &errs}, mustLoad(t, path))
			ctl := control.File{Enabled: true, Paused: true}
			if tc.args[0] == "open" {
				editAsTheAgent(t, path, "codex: {", "codex: {cli: "+program+", ")
				target := filepath.Join(f.state, "targets", "primary")
				if err := os.MkdirAll(target, 0o700); err != nil {
					t.Fatal(err)
				}
				write(t, filepath.Join(target, "session"), openExampleSession+"\n", 0o600)
			} else {
				editAsTheAgent(t, path, "  adapter: codex\n  codex: {workdir: "+f.project+", sandbox: workspace-write}", "  adapter: bb\n  provider: codex\n  group: example\n  bb: {thread: thr_example, cli: "+program+"}")
			}
			if tc.name == "transfer recover" {
				cfg := mustLoad(t, path)
				edit, err := cfg.PrepareBBProviderTransfer("thr_other", nil)
				if err != nil {
					t.Fatal(err)
				}
				ctl = control.File{AwaitingUser: true, PendingTransfer: &control.PendingBBTransfer{Version: 1, ID: move, From: "thr_example", To: "thr_other", Before: cfg.SourceDigest(), After: edit.AfterDigest()}}
			}
			if err := control.Save(f.state, ctl); err != nil {
				t.Fatal(err)
			}
			args := append(append([]string{}, tc.args...), "-c", path)
			if tc.name == "transfer reconcile preview" || tc.name == "transfer reconcile apply" {
				args = append(append([]string{}, tc.args...), changedPredecessor(t, f, path)...)
			}
			if note == configUnreadableNote {
				for _, record := range configRecordPaths(path) {
					if _, err := os.Stat(record); err == nil {
						write(t, record, "not a record", 0o600)
					}
				}
			}
			if tc.name == "transfer replace-children discard" {
				pending := state.File{ChildSuccessors: &state.ChildSuccessors{Intent: &state.ChildSuccessorIntent{Title: "example-successor"}}}
				if err := state.Save(f.state, pending); err != nil {
					t.Fatal(err)
				}
			}
			answers := filepath.Join(f.outside, "answers")
			write(t, answers, "yes\n1\n", 0o600)
			in, err := os.Open(answers)
			if err != nil {
				t.Fatal(err)
			}
			defer in.Close()
			stdin := os.Stdin
			os.Stdin = in
			code := run(context.Background(), args, &out, &errs)
			os.Stdin = stdin
			if raw, err := os.ReadFile(ran); err == nil {
				t.Errorf("the changed file's program ran: %s", raw)
			}
			if refused := strings.Contains(errs.String(), note); refused != tc.refused || refused && code != exitFailed {
				t.Errorf("%d %s", code, errs.String())
			}
			if tc.args[0] == "fallbacks" && (out.Len() != 0 || !strings.Contains(errs.String(), "fallbacks "+tc.args[1]+" refused: ")) {
				t.Errorf("printed %q and %q", out.String(), errs.String())
			}
			if tc.name == "transfer replace-children discard" && (code != exitOK || !strings.Contains(out.String(), "Discarded the pending successor")) {
				t.Errorf("%d %s", code, out.String())
			}
		}
		t.Run(tc.name+"/changed file", func(t *testing.T) { check(t, configChangedNote) })
		t.Run(tc.name+"/unreadable record", func(t *testing.T) { check(t, configUnreadableNote) })
	}
}

func changedPredecessor(t *testing.T, f locationFixture, path string) []string {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	next := f.state + "-successor"
	text := strings.NewReplacer("thr_example", "thr_successor", f.state, next, "name: example-loop", "name: example-successor").Replace(string(raw))
	dest := filepath.Join(f.outside, "successor.yaml")
	write(t, dest, text, 0o600)
	write(t, filepath.Join(f.outside, "prompt.md"), "Example.\n", 0o600)
	plans := filepath.Join(f.outside, "plans")
	for _, dir := range []string{next, plans} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := control.Save(next, control.File{Paused: true}); err != nil {
		t.Fatal(err)
	}
	plan := filepath.Join(plans, "plan.json")
	write(t, plan, `{"assignments":[{"id":"website","summary":"example","declaredState":"dormant","laneThread":"thr_lane"}]}`, 0o600)
	return []string{"-c", dest, "--source-config", path, "--file", plan}
}

func recordAsRead(t *testing.T, path string) {
	t.Helper()
	dir, old := t.TempDir(), configRecordDir
	configRecordDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configRecordDir = old })
	addRecordAsRead(t, path)
}

func addRecordAsRead(t *testing.T, path string) {
	t.Helper()
	cfg := mustLoad(t, path)
	record := configRecord{Version: 1, Loop: cfg.Loop.Name, StateDir: cfg.Loop.StateDir, Files: []recordedFile{{Role: configFileRole, Path: cfg.Path(), SHA256: cfg.SourceDigest()}}}
	if err := record.save(path); err != nil {
		t.Fatal(err)
	}
}

func TestAnInterruptedTransferOfARecordedConfigurationCanBeRecovered(t *testing.T) {
	for _, boundary := range []string{"none", "held", "state", "config"} {
		t.Run(boundary, func(t *testing.T) {
			path, dir := transferApplyFixture(t)
			recordAsRead(t, path)
			code, out := callTransferApply(t, path, func(step string) error {
				if step == boundary {
					return errors.New("fixture interruption")
				}
				return nil
			}, "apply", "--from", "thr_source", "--thread", "thr_destination")
			if boundary != "none" {
				ctl, err := control.Load(dir)
				if code != exitFailed || err != nil || ctl.PendingTransfer == nil {
					t.Fatalf("%d %s", code, out)
				}
				code, out = callTransferApply(t, path, nil, "recover", "--id", ctl.PendingTransfer.ID)
			}
			cfg := mustLoad(t, path)
			if code != exitOK || cfg.Loop.BB.Thread != "thr_destination" {
				t.Fatalf("%d %s", code, out)
			}
			record, changed := configChanged(cfg)
			if changed || record == nil || record.Files[0].SHA256 != cfg.SourceDigest() || record.Files[0].Planned != "" {
				t.Fatalf("changed %v, record %+v", changed, record)
			}
			editAsTheAgent(t, path, "thr_destination", "thr_elsewhere")
			if _, changed := configChanged(mustLoad(t, path)); !changed {
				t.Fatal("a later edit is not noticed")
			}
		})
	}
}

func TestAnEditDuringAnInterruptedTransferIsStillRefused(t *testing.T) {
	path, dir := transferApplyFixture(t)
	recordAsRead(t, path)
	callTransferApply(t, path, func(step string) error {
		if step == "config" {
			return errors.New("fixture interruption")
		}
		return nil
	}, "apply", "--from", "thr_source", "--thread", "thr_destination")
	ctl, err := control.Load(dir)
	if err != nil || ctl.PendingTransfer == nil {
		t.Fatal("no pending transfer")
	}
	editAsTheAgent(t, path, "thr_destination", "thr_elsewhere")
	if code, out := callTransferApply(t, path, nil, "recover", "--id", ctl.PendingTransfer.ID); code != exitFailed || !strings.Contains(out, configChangedNote) {
		t.Fatalf("%d %s", code, out)
	}
}

func TestReconcileChecksBothConfigurationsAndShowStaysUsable(t *testing.T) {
	for _, successor := range []bool{true, false} {
		t.Run(map[bool]string{true: "successor", false: "predecessor"}[successor], func(t *testing.T) {
			t.Setenv("BB_THREAD_ID", "")
			f := newReconcileFixture(t)
			recordAsRead(t, f.dest)
			addRecordAsRead(t, f.f.config)
			code, preview, errs := f.command(t, "preview")
			digest, _ := preview["digest"].(string)
			if code != exitOK {
				t.Fatalf("%d %s", code, errs)
			}
			if code, _, errs := f.command(t, "apply", "--digest", digest); code != exitOK {
				t.Fatalf("%d %s", code, errs)
			}
			edited := f.f.config
			if successor {
				edited = f.dest
			}
			editAsTheAgent(t, edited, "version: 1\n", "version: 1\n\n")
			calls, answer := 0, f.run
			f.run = func(ctx context.Context, cli string, args []string, env map[string]string, dir string) ([]byte, error) {
				calls++
				return answer(ctx, cli, args, env, dir)
			}
			for _, args := range [][]string{{"preview"}, {"apply", "--digest", digest}} {
				if code, _, errs := f.command(t, args[0], args[1:]...); code != exitFailed || !strings.Contains(errs, "transfer reconcile refused: "+configChangedNote) {
					t.Errorf("%s: %d %s", args[0], code, errs)
				}
			}
			if calls != 0 {
				t.Errorf("BB was asked %d times", calls)
			}
			if code, _, errs := f.command(t, "show"); code != exitOK {
				t.Errorf("show: %d %s", code, errs)
			}
		})
	}
}

func TestStudioDoesNotOpenASessionFromAChangedConfiguration(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, true)
	if err := control.Save(stateDir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	const body = `{"action":"open_session","way":"claude-desktop"}`
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	if prep.Preview == nil {
		t.Fatalf("not offered: %+v", prep.Result)
	}
	path := filepath.Join(filepath.Dir(stateDir), config.FileName)
	if _, err := os.Stat(path); err != nil {
		path = filepath.Join(filepath.Dir(stateDir), config.LegacyFileName)
	}
	record := configRecord{Version: 1, Loop: "example-loop", StateDir: stateDir, Files: []recordedFile{{Role: configFileRole, Path: path, SHA256: "earlier"}}}
	if err := record.save(path); err != nil {
		t.Fatal(err)
	}
	studioOpenStart = func(*exec.Cmd) error {
		t.Error("the changed file's program was started")
		return nil
	}
	if r := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); r.Result == nil || !strings.Contains(r.Result.Text, configChangedNote) {
		t.Fatalf("confirm: %+v", r.Result)
	}
	if r := studioMoveCall(t, w, key, "prepare", body, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, configChangedNote) {
		t.Fatalf("prepare: %+v", r)
	}
}
