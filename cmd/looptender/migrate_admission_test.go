package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
)

func migrateAdmissionRun(t *testing.T, args ...string) (int, migrateOutput, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := run(context.Background(), append([]string{"migrate", "--json"}, args...), &out, &errOut)
	var result migrateOutput
	if e := json.Unmarshal(out.Bytes(), &result); e != nil {
		t.Fatalf("migration output %s %v", out.String(), e)
	}
	return code, result, errOut.String()
}
func admissionTarget(t *testing.T, h migrateHome) (string, map[string]string) {
	t.Helper()
	dir := filepath.Join(h.inside.StateDir, "targets", "primary")
	g, e := admission.Acquire(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	g.Release()
	o, e := lock.AcquireNamed(dir, lock.CursorOperation)
	if e != nil {
		t.Fatal(e)
	}
	o.Release()
	payload := map[string]string{admission.Name: "1", "run.json": "{}", "session": "00000000-0000-4000-8000-000000000001\n", "cursor-version": "2026.09.18-9a7762b\n"}
	for n, b := range payload {
		if e := os.WriteFile(filepath.Join(dir, n), []byte(b), 0600); e != nil {
			t.Fatal(e)
		}
	}
	return dir, payload
}
func migrateBytes(t *testing.T, h migrateHome, skip map[string]bool) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, root := range []string{h.config, h.state} {
		e := filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.Type().IsRegular() && !skip[p] {
				b, e := os.ReadFile(p)
				if e != nil {
					return e
				}
				m[p] = string(b)
			}
			return nil
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	return m
}
func TestMigrateAdmissionNativeRefusalAndMove(t *testing.T) {
	for _, kind := range []string{"admission", "operation", "both", "empty", "corrupt", "unsafe"} {
		t.Run(kind, func(t *testing.T) {
			h := newMigrateHome(t)
			dir, payload := admissionTarget(t, h)
			p := filepath.Join(dir, admission.Name)
			if kind == "empty" {
				os.WriteFile(p, nil, 0600)
				payload[admission.Name] = ""
			}
			if kind == "corrupt" {
				os.WriteFile(p, []byte("x"), 0600)
			}
			if kind == "unsafe" {
				if e := os.Remove(p); e != nil {
					t.Fatal(e)
				}
				if e := os.Mkdir(p, 0700); e != nil {
					t.Fatal(e)
				}
			}
			before := migrateBytes(t, h, nil)
			tree := h.tree(t)
			skip := map[string]bool{}
			var a *admission.Guard
			var o *lock.Lock
			var e error
			if kind == "admission" || kind == "both" {
				a, e = admission.TryHoldExisting(context.Background(), dir)
				if e != nil {
					t.Fatal(e)
				}
				defer a.Release()
				skip[p] = true
			}
			if kind == "operation" || kind == "both" {
				o, e = lock.AcquireNamed(dir, lock.CursorOperation)
				if e != nil {
					t.Fatal(e)
				}
				defer o.Release()
				skip[filepath.Join(dir, lock.CursorOperation+".lock")] = true
			}
			expected := map[string]string{}
			for p, b := range before {
				if !skip[p] {
					expected[p] = b
				}
			}
			for _, args := range [][]string{nil, {"--apply"}} {
				if kind == "empty" && len(args) > 0 {
					continue
				}
				code, out, _ := migrateRun(t, args...)
				if kind == "empty" {
					if code != exitOK || out.Outcome != "ready" {
						t.Fatal(code, out)
					}
				} else {
					if code != exitFailed || out.Outcome != "refused" {
						t.Fatal("unsafe migration accepted", code, out)
					}
					found := false
					for _, r := range out.Refusals {
						if ((kind == "corrupt" || kind == "unsafe") && r.Code == "not_inspected") || (kind != "corrupt" && kind != "unsafe" && r.Code == "in_use" && (r.Path == p || r.Path == filepath.Join(dir, lock.CursorOperation+".lock"))) {
							found = true
						}
					}
					if !found {
						t.Fatal("missing exact refusal", out)
					}
				}
				if !reflect.DeepEqual(tree, h.tree(t)) || !reflect.DeepEqual(expected, migrateBytes(t, h, skip)) {
					t.Fatal("refusal/preview changed state")
				}
			}
			if a != nil {
				a.Release()
			}
			if o != nil {
				o.Release()
			}
			if !reflect.DeepEqual(before, migrateBytes(t, h, nil)) {
				t.Fatal("held guard bytes changed")
			}
			if kind == "corrupt" || kind == "unsafe" {
				return
			}
			if code, out, _ := migrateRun(t, "--apply"); code != exitOK || out.Outcome != "done" {
				t.Fatal(code, out)
			}
			moved := filepath.Join(h.config, "looptender", "loops", "example-inside", "state", "targets", "primary")
			for n, want := range payload {
				b, e := os.ReadFile(filepath.Join(moved, n))
				if e != nil || string(b) != want {
					t.Fatalf("moved %s %q %v", n, b, e)
				}
			}
		})
	}
}

type countedAdmission struct {
	guard    *admission.Guard
	calls    atomic.Int32
	fail     bool
	released chan struct{}
}

func (g *countedAdmission) Release() admission.ReleaseResult {
	n := g.calls.Add(1)
	r := g.guard.Release()
	if g.fail {
		r.CloseFailed = true
	}
	if n == 1 && g.released != nil {
		close(g.released)
	}
	return r
}
func TestMigrateAdmissionLateResultSoleOwner(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "success", true: "release-failure"}[fail], func(t *testing.T) {
			h := newMigrateHome(t)
			dir, _ := admissionTarget(t, h)
			before := migrateBytes(t, h, nil)
			tree := h.tree(t)
			oldProbe, oldWait := migrateAdmissionProbe, migrateLockWait
			defer func() { migrateAdmissionProbe = oldProbe; migrateLockWait = oldWait }()
			migrateLockWait = 15 * time.Millisecond
			ready, settle := make(chan struct{}), make(chan struct{})
			g, e := admission.TryHoldExisting(context.Background(), dir)
			if e != nil {
				t.Fatal(e)
			}
			defer g.Release()
			counted := &countedAdmission{guard: g, fail: fail, released: make(chan struct{})}
			migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) {
				close(ready)
				<-settle
				return counted, nil
			}
			code, out, _ := migrateAdmissionRun(t, "--apply")
			if code != exitFailed || out.Outcome != "refused" {
				close(settle)
				t.Fatal("timeout moved", code, out)
			}
			if !reflect.DeepEqual(tree, h.tree(t)) {
				t.Fatal("timeout moved directory")
			}
			if counted.calls.Load() != 0 {
				t.Fatal("caller stole unreceived result")
			}
			found := false
			for _, r := range out.Refusals {
				if strings.Contains(r.Message, "settlement remain unknown") {
					found = true
				}
			}
			if !found {
				t.Fatal("timeout claimed settled", out)
			}
			select {
			case <-ready:
			default:
				t.Fatal("actual probe not started")
			}
			close(settle)
			select {
			case <-counted.released:
			case <-time.After(time.Second):
				t.Fatal("late owner did not release")
			}
			if counted.calls.Load() != 1 {
				t.Fatal("two result owners", counted.calls.Load())
			}
			if !reflect.DeepEqual(before, migrateBytes(t, h, nil)) {
				t.Fatal("late result changed state")
			}
			a, e := admission.TryHoldExisting(context.Background(), dir)
			if e != nil {
				t.Fatal("late owner leaked", e)
			}
			a.Release()
			// A late result is never put in a retained collection or used for a move.
			for _, p := range out.Places {
				if p.Done {
					t.Fatal("late result retrospectively moved")
				}
			}
		})
	}
}
func TestMigrateAdmissionJoinedErrorsAreUnknown(t *testing.T) {
	for _, sentinel := range []error{admission.ErrBusy, admission.ErrAbsent} {
		t.Run(sentinel.Error(), func(t *testing.T) {
			h := newMigrateHome(t)
			_, _ = admissionTarget(t, h)
			old := migrateAdmissionProbe
			defer func() { migrateAdmissionProbe = old }()
			migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) {
				return nil, errors.Join(sentinel, admission.ErrCleanup)
			}
			code, out, _ := migrateAdmissionRun(t, "--apply")
			if code != exitFailed || out.Outcome != "refused" {
				t.Fatal(code, out)
			}
			found := false
			for _, r := range out.Refusals {
				if r.Code == "in_use" {
					t.Fatal("cleanup hidden as busy", r)
				}
				if r.Code == "not_inspected" {
					found = true
				}
			}
			if !found {
				t.Fatal("unknown omitted", out)
			}
		})
	}
}

func TestMigrateAdmissionReceivedAtExpiredBudget(t *testing.T) {
	h := newMigrateHome(t)
	dir, _ := admissionTarget(t, h)
	oldProbe, oldWait := migrateAdmissionProbe, migrateLockWait
	defer func() { migrateAdmissionProbe = oldProbe; migrateLockWait = oldWait }()
	migrateLockWait = time.Second
	g, e := admission.TryHoldExisting(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	counted := &countedAdmission{guard: g}
	migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) { return counted, nil }
	expired := false
	held := &migrateHeld{hold: true, now: func() time.Time {
		if expired {
			return time.Now().Add(2 * time.Second)
		}
		return time.Now()
	}, afterProbe: func() { expired = true }}
	if busy, e := held.probe(filepath.Join(dir, admission.Name)); !busy || e != errLockSlow {
		t.Fatal("expired receipt accepted", busy, e)
	}
	if counted.calls.Load() != 1 || len(held.admissions) != 0 {
		t.Fatal("caller/late ownership conflict")
	}
	held.release()
	if counted.calls.Load() != 1 {
		t.Fatal("retained after expiry")
	}
}

func TestMigrateAdmissionOwnedErrorAndCombinedBound(t *testing.T) {
	h := newMigrateHome(t)
	dir, _ := admissionTarget(t, h)
	old := migrateAdmissionProbe
	defer func() { migrateAdmissionProbe = old }()
	g, e := admission.TryHoldExisting(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	counted := &countedAdmission{guard: g, fail: true}
	migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) { return counted, admission.ErrBusy }
	holder := &migrateHeld{hold: true}
	if busy, e := holder.probe(filepath.Join(dir, admission.Name)); busy || e == nil {
		t.Fatal("owned error became busy", busy, e)
	}
	if counted.calls.Load() != 1 || len(holder.admissions) != 0 || holder.release() == nil {
		t.Fatal("owned result not checked/unwound")
	}
	holder = &migrateHeld{hold: true}
	for i := 0; i < migrateHoldLimit; i++ {
		holder.admissions = append(holder.admissions, &countedAdmission{})
	}
	called := false
	migrateAdmissionProbe = func(context.Context, string) (migrateAdmissionGuard, error) { called = true; return nil, nil }
	if _, e := holder.probe(filepath.Join(dir, admission.Name)); e == nil || called {
		t.Fatal("combined bound bypassed")
	}
	holder.release()
}
