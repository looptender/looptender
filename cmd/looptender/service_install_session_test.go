//go:build darwin || linux

package main

import (
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func TestServiceInstallIsRefusedFromASupervisedSession(t *testing.T) {
	markers := []string{"LOOPTENDER_SUPERVISED_LOOP", "KEEPGOING_SUPERVISED_LOOP"}
	for _, marker := range markers {
		t.Run(marker, func(t *testing.T) {
			f := newServiceFixture(t)
			for _, name := range markers {
				t.Setenv(name, "")
			}
			t.Setenv(marker, "example-loop")
			for _, args := range [][]string{nil, {"--dry-run"}} {
				code, out, errs := f.call(t, "install", args...)
				if code != exitFailed || out != "" || !strings.Contains(errs, "service install refused, nothing changed") || len(f.manager.calls) != 0 {
					t.Fatalf("%v: %d %s %s %v", args, code, out, errs, f.manager.calls)
				}
			}
			if _, exists, err := readServicePlan(f.host, f.cfg.Loop.StateDir); exists || err != nil {
				t.Fatalf("a refused install left a record: %v %v", exists, err)
			}
			t.Setenv(marker, "")
			f.installed(t)
			t.Setenv(marker, "example-loop")
			if code, _, errs := f.call(t, "status"); code != exitOK {
				t.Fatalf("status: %d %s", code, errs)
			}
			if code, _, errs := f.call(t, "remove"); code != exitOK {
				t.Fatalf("remove: %d %s", code, errs)
			}
		})
	}
}

func TestServiceInstallFromABBThreadNeedsTheOwningThread(t *testing.T) {
	f := newServiceFixture(t)
	t.Setenv("LOOPTENDER_SUPERVISED_LOOP", "")
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
	if err := control.Save(f.cfg.Loop.StateDir, control.File{Ownership: &control.Ownership{ThreadID: "thr_example", Generation: 1}}); err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_exampleother")
	if code, _, errs := f.call(t, "install"); code == exitOK || !strings.Contains(errs, "owned by BB thread") || len(f.manager.calls) != 0 {
		t.Fatalf("another thread: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	f.installed(t)
}
