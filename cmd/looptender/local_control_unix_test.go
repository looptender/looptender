//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"golang.org/x/sys/unix"
)

type localFixture struct {
	runtime, cfg, inc string
	wire              []byte
}

func localFixtureAt(t *testing.T) localFixture {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := localFixture{runtime: filepath.Join(root, "fixture café"), cfg: filepath.Join(root, "loop.yaml"), inc: strings.Repeat("1", 32)}
	if err := os.Mkdir(f.runtime, 0700); err != nil {
		t.Fatal(err)
	}
	write(t, f.cfg, "version: 1\nloop:\n  name: example-loop\n  adapter: antigravity\n  antigravity:\n    workdir: "+root+"\n  state_dir: "+f.runtime+"\n  prompt: Example.\n", 0600)
	c, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	owner := control.LocalOwner{Kind: "local", Principal: "example-coordinator", Incarnation: f.inc, Generation: 4, EnrollmentRef: "example:decision", Coordinator: control.LocalCoordinator{SelectedConfig: f.cfg, CanonicalConfig: f.cfg, Runtime: f.runtime, Target: "primary", Sources: c.SourcesDigest()}}
	payload := map[string]any{"enabled": false, "paused": false, "stop": false, "awaitingUser": true, "completed": true, "ownership": owner, "updatedAt": time.Now().UTC(), "note": "example"}
	f.wire, err = json.Marshal([]any{control.LocalControlTag, payload})
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(f.runtime, "control.json"), string(f.wire), 0600)
	write(t, filepath.Join(f.runtime, "control.lock"), "", 0600)
	return f
}
func localInvoke(t *testing.T, want int, args ...string) {
	t.Helper()
	var out, errs bytes.Buffer
	got := run(context.Background(), args, &out, &errs)
	if got != want {
		t.Fatalf("%s exit %d, want %d: %s %s", args[0], got, want, out.String(), errs.String())
	}
}
func TestLocalControlCommand(t *testing.T) {
	f := localFixtureAt(t)
	tick, err := lock.Acquire(f.runtime)
	if err != nil {
		t.Fatal(err)
	}
	defer tick.Release()
	localInvoke(t, exitOK, "pause", "-c", f.cfg)
	localInvoke(t, exitUsage, "stop", "-c", f.cfg, "--immediately")
	localInvoke(t, exitUsage, "stop", "-c", f.cfg, "--lanes")
	localInvoke(t, exitOK, "stop", "-c", f.cfg)
	p := filepath.Join(f.runtime, control.FileName)
	check := func() {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = control.DecodeLocalControl(raw); err != nil || !bytes.Contains(raw, []byte(`"paused":true`)) || !bytes.Contains(raw, []byte(`"stop":true`)) || !bytes.Contains(raw, []byte(`"awaitingUser":true`)) {
			t.Fatal("gate or claim lost")
		}
	}
	check()
	if err := os.Remove(f.cfg); err != nil {
		t.Fatal(err)
	}
	args := []string{"control", "stop", "--local-runtime", f.runtime, "--incarnation", f.inc}
	localInvoke(t, exitOK, args...)
	check()
	l, err := lock.AcquireNamed(f.runtime, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitSkipped, args...)
	l.Release()
	localInvoke(t, exitFailed, append(args[:4:4], "--incarnation", strings.Repeat("2", 32))...)
	for _, name := range []string{"control.lock", "control.json"} {
		target := filepath.Join(f.runtime, name)
		if err := os.Rename(target, target+".retained"); err != nil {
			t.Fatal(err)
		}
		localInvoke(t, exitFailed, args...)
		if _, err := os.Lstat(target); !os.IsNotExist(err) {
			t.Fatal("missing file created", name)
		}
		if err := os.Symlink(target+".retained", target); err != nil {
			t.Fatal(err)
		}
		if name == "control.lock" {
			localInvoke(t, exitOK, args...)
			if info, err := os.Lstat(target); err != nil || !info.Mode().IsRegular() {
				t.Fatal("the lock was not made fresh", err)
			}
		} else {
			localInvoke(t, exitFailed, args...)
		}
		if err := os.Remove(target); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(target+".retained", target); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Rename(f.runtime, f.runtime+".retained"); err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitFailed, args...)
	if _, err := os.Lstat(f.runtime); !os.IsNotExist(err) {
		t.Fatal("runtime recreated")
	}
	if err := os.Symlink(f.runtime+".retained", f.runtime); err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitFailed, args...)
}

func TestLocalControlReplacedDuringSave(t *testing.T) {
	for _, name := range []string{"control.lock", "control.json", "edited", "runtime", "cancelled"} {
		t.Run(name, func(t *testing.T) {
			f := localFixtureAt(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			p := filepath.Join(f.runtime, control.FileName)
			expected := f.wire
			err := saveLocalHold(ctx, localHoldRequest{runtime: f.runtime, incarnation: f.inc, gate: "stop"}, func() {
				switch name {
				case "runtime":
					if err := os.Rename(f.runtime, f.runtime+".old"); err != nil {
						t.Fatal(err)
					}
					if err := os.Mkdir(f.runtime, 0700); err != nil {
						t.Fatal(err)
					}
					write(t, p, string(expected), 0600)
					write(t, filepath.Join(f.runtime, "control.lock"), "", 0600)
				case "cancelled":
					cancel()
				case "edited":
					expected = append([]byte(" "), expected...)
					write(t, p, string(expected), 0600)
				default:
					path := filepath.Join(f.runtime, name)
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					contents := ""
					if name == "control.json" {
						contents = string(expected)
					}
					write(t, path, contents, 0600)
				}
			})
			if !errors.Is(err, control.ErrLocalControl) {
				t.Fatalf("replacement accepted: %v", err)
			}
			raw, e := os.ReadFile(p)
			if e != nil || !bytes.Equal(raw, expected) {
				t.Fatal("replacement was rewritten")
			}
			if name == "runtime" {
				raw, e = os.ReadFile(filepath.Join(f.runtime+".old", "control.json"))
				if e != nil || !bytes.Equal(raw, f.wire) {
					t.Fatal("retained directory modified")
				}
			}
		})
	}
}

func TestLocalControlPublicationEvidence(t *testing.T) {
	for _, stage := range []string{"write", "close", "rename", "uncertain_rename", "directory_sync"} {
		t.Run(stage, func(t *testing.T) {
			f := localFixtureAt(t)
			ops := localPublicationOps()
			fault := errors.New("fixture error")
			switch stage {
			case "write":
				ops.write = func(*os.File, []byte) (int, error) { return 0, fault }
			case "close":
				ops.close = func(f *os.File) error { return errors.Join(f.Close(), fault) }
			case "rename":
				ops.replace = func(int, string, int, string) error { return fault }
			case "uncertain_rename":
				ops.replace = func(a int, b string, c int, d string) error { return errors.Join(unix.Renameat(a, b, c, d), fault) }
			case "directory_sync":
				ops.syncDir = func(*os.File) error { return fault }
			}
			err := saveLocalHoldWith(context.Background(), localHoldRequest{runtime: f.runtime, incarnation: f.inc, gate: "stop"}, nil, ops)
			if !errors.Is(err, fault) {
				t.Fatal("publication reported wrong outcome", err)
			}
			raw, err := os.ReadFile(filepath.Join(f.runtime, control.FileName))
			if err != nil {
				t.Fatal(err)
			}
			committed := stage == "uncertain_rename" || stage == "directory_sync"
			if committed {
				if _, err := control.DecodeLocalControl(raw); err != nil || !bytes.Contains(raw, []byte(`"stop":true`)) {
					t.Fatal("missing published hold")
				}
			} else if !bytes.Equal(raw, f.wire) {
				t.Fatal("failed save changed the record")
			}
		})
	}
}

func TestLocalControlRegisteredHold(t *testing.T) {
	f := localFixtureAt(t)
	d := filepath.Join(t.TempDir(), "registry")
	entry, err := registry.Add(d, "example-loop", f.cfg, f.runtime)
	if err != nil {
		t.Fatal(err)
	}
	for _, op := range []string{"pause", "stop"} {
		r, code := applyClientHold(context.Background(), d, entry.ID, op)
		if code != exitOK || r.ControlSave != "confirmed" || (op == "stop" && r.CarriedOut != "saved_only") {
			t.Fatal(code, r)
		}
	}
	report, code := applyClientHoldWith(context.Background(), d, entry.ID, "stop", "", "", holdOptions{Now: true})
	if code == exitOK || report.ControlSave != "not_attempted" {
		t.Fatal(report)
	}
}

func TestLocalControlConfiguredSourceChange(t *testing.T) {
	f := localFixtureAt(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	req, ok := configuredLocalHold(cfg, "paused")
	if !ok || req.check == nil {
		t.Fatal("missing fixture binding")
	}
	err = saveLocalHold(context.Background(), req, func() { write(t, f.cfg, "# replaced", 0600) })
	if !errors.Is(err, control.ErrLocalControl) {
		t.Fatal("changed source admitted", err)
	}
	data, err := os.ReadFile(filepath.Join(f.runtime, control.FileName))
	if err != nil || !bytes.Equal(data, f.wire) {
		t.Fatal("changed control")
	}
}

func TestLocalControlConfiguredIdentity(t *testing.T) {
	ownWritableHome(t)
	f := localFixtureAt(t)
	cfg, err := config.Load(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	req, ok := configuredLocalHold(cfg, "paused")
	if !ok || req.check == nil {
		t.Fatal("missing fixture binding")
	}
	p := filepath.Join(f.runtime, control.FileName)
	if err := os.Rename(p, p+".original"); err != nil {
		t.Fatal(err)
	}
	write(t, p, string(f.wire), 0600)
	if err := saveLocalHold(context.Background(), req, nil); !errors.Is(err, control.ErrLocalControl) {
		t.Fatal("replaced preflight snapshot admitted", err)
	}
	if problem, _ := controlFreezeDiagnostic(cfg); problem != "local_control" {
		t.Fatal(problem)
	}
	alias := f.cfg + ".alias"
	if err := os.Symlink(f.cfg, alias); err != nil {
		t.Fatal(err)
	}
	localInvoke(t, exitOK, "pause", "-c", alias)
	if h, _, err := loadSavedHold(alias); err != nil || h == nil || !h.Paused {
		t.Fatalf("%+v %v", h, err)
	}
	raw, err := os.ReadFile(p)
	if err != nil || !bytes.Equal(raw, f.wire) {
		t.Fatal("source mismatch changed control")
	}
}

func TestLocalControlInvalidRuntimeRecord(t *testing.T) {
	f := localFixtureAt(t)
	p := filepath.Join(f.runtime, control.FileName)
	wire := string(f.wire)
	for _, raw := range []string{
		strings.Replace(wire, control.LocalControlTag, "future-tag", 1),
		wire + " true", wire[:len(wire)-1],
		strings.Replace(wire, `"paused":false`, `"paused":true,"paused":false`, 1),
		strings.Replace(wire, `"paused":false`, `"paused":null`, 1),
		strings.Replace(wire, `"kind":"local"`, `"kind":"local","threadId":"thr_example"`, 1),
		strings.Repeat(" ", control.LocalControlLimit) + wire,
	} {
		write(t, p, raw, 0600)
		localInvoke(t, exitFailed, "control", "stop", "--local-runtime", f.runtime, "--incarnation", f.inc)
		got, err := os.ReadFile(p)
		if err != nil || string(got) != raw {
			t.Fatal("invalid wire changed")
		}
	}
}

func TestLocalControlStageAcquisition(t *testing.T) {
	for _, step := range []string{"reopen", "reader_stat", "creator_stat", "replaced"} {
		t.Run(step, func(t *testing.T) {
			f := localFixtureAt(t)
			ops := localPublicationOps()
			fault := errors.New("injected staging acquisition failure")
			var calls int
			ops.stat = func(fd int, info *unix.Stat_t) error {
				calls++
				if (step == "creator_stat" && calls == 1) || (step == "reader_stat" && calls == 2) {
					return fault
				}
				return unix.Fstat(fd, info)
			}
			ops.reopen = func(dir int, name string, flags int) (*os.File, error) {
				switch step {
				case "reopen":
					return nil, fault
				case "replaced":
					path := filepath.Join(f.runtime, name)
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					write(t, path, "replacement", 0600)
				}
				return localOpenAt(dir, name, flags)
			}
			err := saveLocalHoldWith(context.Background(), localHoldRequest{runtime: f.runtime, incarnation: f.inc, gate: "stop"}, nil, ops)
			want := fault
			if step == "replaced" {
				want = control.ErrLocalControl
			}
			if !errors.Is(err, want) {
				t.Fatalf("failure source: got %v, want %v", err, want)
			}
			retained := step == "creator_stat" || step == "replaced"
			if errors.Is(err, errLocalStageCleanup) != retained {
				t.Fatalf("cleanup evidence: %v", err)
			}
			raw, e := os.ReadFile(filepath.Join(f.runtime, control.FileName))
			if e != nil || !bytes.Equal(raw, f.wire) {
				t.Fatal("original control or claim changed")
			}
			names, e := filepath.Glob(filepath.Join(f.runtime, ".local-control-*"))
			if e != nil || (!retained && len(names) != 0) || (retained && len(names) != 1) {
				t.Fatalf("unexpected staging entries: %v (%v)", names, e)
			}
			if retained {
				wantBytes := ""
				if step == "replaced" {
					wantBytes = "replacement"
				}
				data, e := os.ReadFile(names[0])
				if e != nil || string(data) != wantBytes {
					t.Fatal("retained entry changed")
				}
			}
		})
	}
}
