//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/state"
)

func placeSomethingElse(t *testing.T, kind, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	switch kind {
	case "named pipe", "link to a named pipe":
		at := path
		if kind != "named pipe" {
			at = filepath.Join(t.TempDir(), "pipe")
			leadTo(t, path, at)
		}
		if err := syscall.Mkfifo(at, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if w, err := os.OpenFile(at, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
				w.Close()
			}
		})
	case "socket":
		short, err := os.MkdirTemp("/tmp", "s")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { os.RemoveAll(short) })
		l, err := net.Listen("unix", filepath.Join(short, "s"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
		leadTo(t, path, filepath.Join(short, "s"))
	case "device":
		leadTo(t, path, os.DevNull)
	default:
		if err := os.Mkdir(path, 0o700); err != nil {
			t.Fatal(err)
		}
	}
}

func answersInTime(t *testing.T, f *fixture, args ...string) (int, string) {
	t.Helper()
	type answer struct {
		code int
		text string
	}
	done := make(chan answer, 1)
	go func() {
		if args[0] != "client" {
			args = append(args, "-c", f.cfg)
		}
		var out, errs bytes.Buffer
		code := run(context.Background(), args, &out, &errs)
		done <- answer{code, out.String() + errs.String()}
	}()
	select {
	case a := <-done:
		return a.code, a.text
	case <-time.After(8 * time.Second):
		t.Fatalf("%s did not answer", strings.Join(args, " "))
	}
	return 0, ""
}

func TestAConfigurationThatIsNotAFileIsTreatedAsUnloadable(t *testing.T) {
	for _, kind := range []string{"named pipe", "link to a named pipe", "socket", "device", "folder"} {
		for _, name := range []string{"configuration", "fallbacks"} {
			for _, command := range []string{"stop", "stop --immediately", "pause", "status", "tick", "client stop", "client review stop --all"} {
				t.Run(kind+" "+name+" "+command, func(t *testing.T) {
					f := laneFixture(t)
					dir := filepath.Join(f.dir, "state")
					reg, _ := laneRegistry(t, f)
					at := f.cfg
					if name == "fallbacks" {
						at = filepath.Join(f.dir, "fallbacks.yaml")
					}
					recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
					placeSomethingElse(t, kind, at)
					args := strings.Fields(command)
					switch command {
					case "client stop":
						args = append(args, "--id", registeredID(t, reg), "--directory", reg, "--json")
					case "client review stop --all":
						args = append(args, "--directory", reg, "--json")
					}
					code, text := answersInTime(t, f, args...)
					ctl := holdsOf(t, dir)
					if command == "tick" {
						if code != exitSkipped || !ctl.AwaitingUser {
							t.Errorf("%d %s %+v", code, text, ctl)
						}
						return
					}
					if code != exitOK {
						t.Errorf("%d %s", code, text)
					}
					if stops := strings.Contains(command, "stop") && !strings.Contains(command, "review"); ctl.Stop != stops || ctl.Paused != (command == "pause") {
						t.Errorf("%s %+v", text, ctl)
					}
				})
			}
		}
	}
}

func TestARecordThatIsNotAFileDoesNotKeepACommandWaiting(t *testing.T) {
	for _, kind := range []string{"named pipe", "device", "folder"} {
		for _, name := range []string{"control.json", "state.json"} {
			for _, command := range []string{"stop", "stop --immediately", "pause", "status", "tick", "client stop", "client review stop --all"} {
				t.Run(kind+" "+name+" "+command, func(t *testing.T) {
					ownWritableHome(t)
					f := laneFixture(t)
					dir := filepath.Join(f.dir, "state")
					reg, _ := laneRegistry(t, f)
					f.run("enable")
					f.tick()
					placeSomethingElse(t, kind, filepath.Join(dir, name))
					args := strings.Fields(command)
					switch command {
					case "client stop":
						args = append(args, "--id", registeredID(t, reg), "--directory", reg, "--json")
					case "client review stop --all":
						args = append(args, "--directory", reg, "--json")
					}
					code, text := answersInTime(t, f, args...)
					holds := command == "stop" || command == "stop --immediately" || command == "pause" || command == "client stop"
					if name == "state.json" {
						ctl := holdsOf(t, dir)
						if holds && !ctl.Stop && !ctl.Paused || !holds && (ctl.Stop || ctl.Paused) {
							t.Errorf("%d %s %+v", code, text, ctl)
						}
						if command == "tick" && code == exitOK {
							t.Errorf("a check went on: %s", text)
						}
						return
					}
					answers := holds && command != "stop --immediately" || command == "client review stop --all"
					if answers != (code == exitOK) || holds != keptOutside(t, f.cfg) {
						t.Errorf("%d %s", code, text)
					}
					if kind != "device" && holds && command != "client stop" && (!strings.Contains(text, "the loop's controls in ") || strings.Contains(text, "was not saved") || !strings.Contains(text, "put a regular file back at this path")) {
						t.Error(text)
					}
				})
			}
		}
	}
}

func TestAFileFarOverTheLimitIsTreatedAsUnloadable(t *testing.T) {
	for _, name := range []string{"configuration", "fallbacks", "control.json", "state.json"} {
		for _, command := range []string{"stop", "tick"} {
			t.Run(name+" "+command, func(t *testing.T) {
				ownWritableHome(t)
				f := laneFixture(t)
				dir := filepath.Join(f.dir, "state")
				laneRegistry(t, f)
				f.run("enable")
				f.tick()
				recordedBeforeAnEdit(t, f.cfg, dir, configChangedNote)
				at := map[string]string{"configuration": f.cfg, "fallbacks": filepath.Join(f.dir, "fallbacks.yaml")}[name]
				if at == "" {
					at = filepath.Join(dir, name)
					recordAsLoaded(t, f.cfg)
				}
				if err := os.Truncate(at, 64<<30); err != nil {
					t.Skip(err)
				}
				code, text := answersInTime(t, f, command)
				if name == "control.json" {
					if (code == exitOK) != (command == "stop") || keptOutside(t, f.cfg) != (command == "stop") || !strings.Contains(text, "too large to be read") {
						t.Errorf("%d %s", code, text)
					}
					return
				}
				ctl := holdsOf(t, dir)
				if command == "stop" && (code != exitOK || !ctl.Stop) || command == "tick" && code == exitOK {
					t.Errorf("%d %s %+v", code, text, ctl)
				}
			})
		}
	}
}

func TestAnImmediateStopEndsTheTurnWhenTheControlFileIsNotAFile(t *testing.T) {
	for _, kind := range []string{"named pipe", "folder"} {
		for _, changed := range []bool{false, true} {
			for _, command := range []string{"stop --immediately", "client stop --immediately", "stop", "pause", "client stop"} {
				name := kind + " " + command
				if changed {
					name += " with a changed configuration"
				}
				t.Run(name, func(t *testing.T) {
					ownWritableHome(t)
					r := newRunningTurn(t, state.Primary, codexStandIn)
					if changed {
						recordedBeforeAnEdit(t, r.cfg, r.dir, configChangedNote)
					}
					placeSomethingElse(t, kind, filepath.Join(r.dir, "control.json"))
					args := strings.Fields(command)
					if args[0] == "client" {
						args = append(args, "--id", registeredID(t, r.reg), "--directory", r.reg, "--json")
					}
					code, text := answersInTime(t, r.fixture, args...)
					if code != exitOK || !keptOutside(t, r.cfg) {
						t.Errorf("%d %s", code, text)
					}
					ends := strings.HasSuffix(command, "--immediately") || changed && command != "pause"
					if running := r.phase(t) == runner.Running; running == ends {
						t.Errorf("running %v: %s", running, text)
					}
					said := map[string]string{"stop --immediately": "was ended with its process group", "client stop --immediately": `"turnEnded":true`, "stop": "saved outside them", "pause": controlUnusableGoesOn, "client stop": `"controlSave":"confirmed"`}[command]
					if !strings.Contains(text, said) || args[0] != "client" && !strings.Contains(text, "the loop's controls in ") || strings.Contains(text, "was not saved") {
						t.Error(text)
					}
					r.kill(t)
				})
			}
		}
	}
}
