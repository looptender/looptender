package supervise

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
	"github.com/looptender/looptender/internal/state"
)

func TestCursorHoldsSuppressProviderWork(t *testing.T) {
	for _, hold := range []string{"disabled", "paused", "completed", "awaiting", "stop"} {
		t.Run(hold, func(t *testing.T) {
			w := newWorld(t, true, false)
			// The real factory constructs Cursor. A native stand-in records ANY
			// invocation, including a version query, without contacting a provider.
			self, err := os.Executable()
			if err != nil {
				t.Fatal(err)
			}
			receipt := filepath.Join(w.dir, "provider-invoked")
			w.cfg.Loop.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{CLI: self, Workdir: w.dir, Env: map[string]string{"KEEPGOING_SUPERVISE_CURSOR_RECEIPT": receipt}}}
			_, err = control.Update(w.dir, func(f *control.File) {
				switch hold {
				case "disabled":
					f.Enabled = false
				case "paused":
					f.Paused = true
				case "completed":
					f.Completed = true
				case "awaiting":
					f.AwaitingUser = true
				case "stop":
					f.Stop = true
				}
			})
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				result, err := Tick(context.Background(), w.cfg, Options{Now: time.Now()})
				if err != nil || result.Action == "wake" || result.Action == "reprompt" || result.Action == "handoff" {
					t.Fatalf("hold %s: %+v %v", hold, result, err)
				}
			}
			if _, err := os.Stat(receipt); !os.IsNotExist(err) {
				t.Fatal("held loop invoked provider executable")
			}
			used, err := state.LoadSends(w.dir)
			if err != nil || used != 0 {
				t.Fatalf("held loop spent sends: %d %v", used, err)
			}
			target := filepath.Join(w.dir, "targets", "primary")
			if hold != "stop" {
				if _, err := os.Stat(target); !os.IsNotExist(err) {
					t.Fatal("non-stop hold observed or created target state")
				}
				return
			}
			// Stop deliberately observes first. NeverRun observation needs only
			// the inert operation lock: no turn, session or version may appear.
			entries, err := os.ReadDir(target)
			if err != nil || len(entries) != 1 || entries[0].Name() != lock.CursorOperation+".lock" {
				t.Fatalf("stop observation created provider turn state: %v %v", entries, err)
			}
			info, err := entries[0].Info()
			if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
				t.Fatalf("operation guard is not an empty regular file: %v %v", info, err)
			}
			guard, err := lock.HoldFile(filepath.Join(target, entries[0].Name()))
			if err != nil {
				t.Fatalf("stop observation leaked operation ownership: %v", err)
			}
			guard.Release()
		})
	}
}

// Prove the receipt detects the harmless native stand-in, so an absent receipt
// in the hold test cannot be explained by an unusable command or environment.
func TestCursorHoldProviderReceipt(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	receipt := filepath.Join(t.TempDir(), "provider-invoked")
	cmd := exec.Command(self, "--version")
	cmd.Env = append(os.Environ(), "KEEPGOING_SUPERVISE_CURSOR_RECEIPT="+receipt)
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(receipt)
	if err != nil || string(b) != "invoked" {
		t.Fatalf("receipt: %q %v", b, err)
	}
}

func TestCursorStopPreservesNeverRunMetadata(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{CLI: filepath.Join(w.dir, "must-not-run"), Workdir: w.dir}}
	target := filepath.Join(w.dir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	// NeverRun must skip session inspection, even if unrelated metadata is
	// malformed. Stop observation must not repair or replace these bytes.
	saved := map[string]string{"session": "unverified identity\n", "cursor-version": "unverified marker\n"}
	for name, b := range saved {
		if err := os.WriteFile(filepath.Join(target, name), []byte(b), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := control.Update(w.dir, func(f *control.File) { f.Stop = true }); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		result, err := Tick(context.Background(), w.cfg, Options{Now: time.Now()})
		if err != nil || result.State != "idle" || result.Action != "none" {
			t.Fatalf("stop: %+v %v", result, err)
		}
	}
	for name, want := range saved {
		b, err := os.ReadFile(filepath.Join(target, name))
		if err != nil || string(b) != want {
			t.Fatalf("stop changed %s: %q %v", name, b, err)
		}
	}
	entries, err := os.ReadDir(target)
	if err != nil || len(entries) != len(saved)+1 {
		t.Fatalf("stop added turn state: %v %v", entries, err)
	}
}

func TestCursorStopInitializesOnlyIncompleteAdmission(t *testing.T) {
	w := newWorld(t, false, false)
	w.cfg.Loop.Agent = config.Agent{Adapter: "cursor", Provider: "cursor", Cursor: &config.Cursor{CLI: filepath.Join(w.dir, "must-not-run"), Workdir: w.dir}}
	target := filepath.Join(w.dir, "targets", "primary")
	if e := os.MkdirAll(target, 0700); e != nil {
		t.Fatal(e)
	}
	p := filepath.Join(target, admission.Name)
	if e := os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := control.Update(w.dir, func(f *control.File) { f.Stop = true; f.Paused = true }); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		res, e := Tick(context.Background(), w.cfg, Options{Now: time.Now()})
		if e != nil || res.State != "idle" {
			t.Fatal(res, e)
		}
	}
	b, e := os.ReadFile(p)
	if e != nil || string(b) != "1" {
		t.Fatal("incomplete stop observation not initialized", b, e)
	}
	entries, e := os.ReadDir(target)
	if e != nil || len(entries) != 2 {
		t.Fatal("stop changed turn state", entries, e)
	}
	for _, entry := range entries {
		if entry.Name() != admission.Name && entry.Name() != lock.CursorOperation+".lock" {
			t.Fatal("unexpected provider record", entry.Name())
		}
	}
	used, e := state.LoadSends(w.dir)
	if e != nil || used != 0 {
		t.Fatal("stop initialization spent sends", used, e)
	}
}
