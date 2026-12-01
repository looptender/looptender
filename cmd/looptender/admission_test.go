package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/state"
)

func pinLoad(t *testing.T, load float64) {
	t.Helper()
	r := hostcheck.Fixed()
	r.LoadAverage = func() (float64, error) { return load, nil }
	r.Cores = func() int { return 18 }
	hostcheck.PinForTests(r)
	t.Cleanup(func() { hostcheck.PinForTests(hostcheck.Fixed()) })
}

// admission check: exit 0 and "admitted" below the level, exit 75 and
// "deferred" at or above it, the person's level from the settings, and an
// unreadable load admits.
func TestAdmissionCheck(t *testing.T) {
	run := func(args ...string) (int, string) {
		var out, errb bytes.Buffer
		code := admissionCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, args)
		return code, out.String() + errb.String()
	}
	pinLoad(t, 6)
	if code, out := run("check"); code != exitOK || !strings.HasPrefix(out, "admitted: load below the admission level (high)") {
		t.Fatalf("light: %d %q", code, out)
	}
	pinLoad(t, 150)
	code, out := run("check")
	if code != exitSkipped || !strings.HasPrefix(out, "deferred: this computer is overloaded (load 150.0 on 18 cores, 8.3 per core)") || !strings.HasSuffix(out, "; wait before starting new work\n") {
		t.Fatalf("load 150: %d %q", code, out)
	}
	var r admissionReport
	code, out = run("check", "--json")
	if err := json.Unmarshal([]byte(out), &r); err != nil || code != exitSkipped || r.Admitted || r.Level != "overloaded" || r.DeferAt != "high" || r.Source != "default" || r.Cores != 18 {
		t.Fatalf("json: %d %+v %v", code, r, err)
	}
	admission.PinForTests(admission.Settings{DeferAt: decide.DeferAtOff, Source: "/example/admission.yaml"})
	t.Cleanup(func() { admission.PinForTests(admission.Default()) })
	if code, out := run("check"); code != exitOK || !strings.Contains(out, "admission is off") {
		t.Fatalf("off: %d %q", code, out)
	}
	admission.PinForTests(admission.Default())
	r2 := hostcheck.Fixed()
	r2.LoadAverage = nil
	hostcheck.PinForTests(r2)
	if code, out := run("check"); code != exitOK || !strings.Contains(out, "could not be read; new work is admitted") {
		t.Fatalf("unreadable: %d %q", code, out)
	}
	if code, _ := run("wait"); code != exitUsage {
		t.Fatalf("usage: %d", code)
	}
}

// Status shows a recorded deferral while the loop would otherwise run, and
// not while it is paused.
func TestLoopDeferralOnlyWhileTheLoopRuns(t *testing.T) {
	dir := t.TempDir()
	since := time.Date(2026, 12, 1, 10, 42, 0, 0, time.Local)
	d := &state.Deferral{Since: since, CheckedAt: since.Add(10 * time.Minute), Level: "overloaded", Load1: 150, Cores: 18, PerCore: 8.3, DeferAt: "high",
		Reason: "deferred: this computer is overloaded (load 150.0 on 18 cores, 8.3 per core); new work waits until the load is below high"}
	if err := state.SaveDeferral(dir, d); err != nil {
		t.Fatal(err)
	}
	got := loopDeferral(dir, control.File{Enabled: true})
	line := admissionLine(got)
	if got == nil || line != "deferring new work since 10:42 (last check 10:52): this computer is overloaded (load 150.0 on 18 cores, 8.3 per core); new work waits until the load is below high"+decide.AdmissionSuffix {
		t.Fatalf("line: %q", line)
	}
	if loopDeferral(dir, control.File{Enabled: true, Paused: true}) != nil {
		t.Fatal("shown while paused")
	}
}
