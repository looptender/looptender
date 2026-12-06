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
	"github.com/looptender/looptender/internal/daemoninfo"
)

// Publish actual adoption before Query, without relying on a daemon poll racing
// enable. The endpoint is disposable and never supervises or invokes a provider.
func TestOwnershipReportAlreadyAdoptedFirstClaim(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir()
	f := control.File{Enabled: true, Completed: true}
	lease := leaseOf(f)
	if err := control.ClaimOwner(&f, "thr_example_owner", false); err != nil {
		t.Fatal(err)
	}
	if err := control.Save(dir, f); err != nil {
		t.Fatal(err)
	}
	before, err := os.ReadFile(filepath.Join(dir, "control.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := checkOwnership(dir, lease); err != nil {
		t.Fatal(err)
	}
	if lease.thread != f.Ownership.ThreadID || lease.generation != 1 || lease.identity != "" {
		t.Fatalf("claim not adopted: %+v", lease)
	}
	s, err := daemoninfo.Start(dir, "example-build", false)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	publishLease(s, lease)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	snap, err := daemoninfo.Query(ctx, dir)
	if err != nil || snap.Owner == nil || !snap.Owner.Bound || snap.Owner.Generation != 1 || snap.Owner.Identity != "" {
		t.Fatalf("adoption not published: %+v %v", snap.Owner, err)
	}
	var out, errs bytes.Buffer
	reportRunningDaemon(env{ctx: ctx, stdout: &out, stderr: &errs}, dir, "example-loop", nil, f, nil)
	if !strings.Contains(out.String(), "keeps supervising") || errs.Len() != 0 {
		t.Fatalf("already-adopted claim reported incorrectly: stdout=%q stderr=%q", out.String(), errs.String())
	}
	after, err := os.ReadFile(filepath.Join(dir, "control.json"))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("report changed control state", err)
	}
}

func TestOwnershipReportSnapshotBoundaries(t *testing.T) {
	first := control.File{Ownership: &control.Ownership{ThreadID: "thr_example_owner", Generation: 1}}
	later := control.File{Ownership: &control.Ownership{ThreadID: "thr_example_owner", Generation: 2}}
	transfer := first
	transfer.BBTarget = "thr_example_owner"
	for _, tc := range []struct {
		name  string
		owner *daemoninfo.Owner
		file  control.File
		want  string
	}{
		{"before adoption", &daemoninfo.Owner{}, first, "keeps supervising"},
		{"claimant before adoption", &daemoninfo.Owner{Identity: identityHash("thr_example_owner")}, first, "keeps supervising"},
		{"current terminal", &daemoninfo.Owner{Bound: true, Generation: 1}, first, "keeps supervising"},
		{"current matching identity", &daemoninfo.Owner{Bound: true, Generation: 1, Identity: identityHash("thr_example_owner")}, first, "keeps supervising"},
		// Startup identity does not describe the claim a daemon is bound to now.
		{"current other startup identity", &daemoninfo.Owner{Bound: true, Generation: 2, Identity: identityHash("thr_example_starter")}, later, "keeps supervising"},
		{"older takeover matching identity", &daemoninfo.Owner{Bound: true, Generation: 1, Identity: identityHash("thr_example_owner")}, later, "will stop"},
		{"competing identity", &daemoninfo.Owner{Identity: identityHash("thr_example_other")}, first, "will stop"},
		{"unbound transfer", &daemoninfo.Owner{}, transfer, "will stop"},
		{"legacy unknown", nil, first, "does not say which owner"},
		{"unbound nonzero", &daemoninfo.Owner{Generation: 1}, first, "cannot determine"},
		{"bound zero", &daemoninfo.Owner{Bound: true}, first, "cannot determine"},
		{"malformed current identity", &daemoninfo.Owner{Bound: true, Generation: 1, Identity: "not-a-hash"}, first, "cannot determine"},
		{"short current identity", &daemoninfo.Owner{Bound: true, Generation: 1, Identity: "ab"}, first, "cannot determine"},
		{"malformed unbound identity", &daemoninfo.Owner{Identity: "not-a-hash"}, first, "cannot determine"},
		{"newer snapshot", &daemoninfo.Owner{Bound: true, Generation: 2}, first, "cannot determine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := control.Save(dir, tc.file); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(filepath.Join(dir, "control.json"))
			if err != nil {
				t.Fatal(err)
			}
			s, err := daemoninfo.Start(dir, "example-build", false)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if tc.owner != nil {
				s.SetOwner(*tc.owner)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			var out, errs bytes.Buffer
			reportRunningDaemon(env{ctx: ctx, stdout: &out, stderr: &errs}, dir, "example-loop", nil, tc.file, nil)
			text := out.String() + errs.String()
			if !strings.Contains(text, tc.want) {
				t.Fatalf("want %q: stdout=%q stderr=%q", tc.want, out.String(), errs.String())
			}
			if tc.want == "keeps supervising" {
				if errs.Len() != 0 {
					t.Fatal("continuing daemon warned", errs.String())
				}
			} else if out.Len() != 0 {
				t.Fatal("uncertain/stopping daemon claimed continuation", out.String())
			}
			if tc.want == "cannot determine" && strings.Contains(text, "will stop") {
				t.Fatal("uncertain snapshot claimed definite stop", text)
			}
			if strings.Contains(text, "thr_example_") {
				t.Fatal("diagnostic leaked thread identity", text)
			}
			after, err := os.ReadFile(filepath.Join(dir, "control.json"))
			if err != nil || !bytes.Equal(before, after) {
				t.Fatal("report changed control state", err)
			}
		})
	}
}

// A daemon bound to the earlier owner may see a take-over at its next control
// poll and stop before the command asks it anything. The warning is judged
// from its answer before the write, so that stop is still announced; with no
// earlier answer and nobody answering now, nothing is said (the control).
func TestOwnershipReportWarnsWhenTheDaemonStoppedBeforeTheQuery(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	dir := t.TempDir() // no daemon endpoint: the daemon has already stopped
	f := control.File{Enabled: true, Completed: true}
	if err := control.ClaimOwner(&f, "thr_example_first", false); err != nil {
		t.Fatal(err)
	}
	earlierOwner := *f.Ownership
	if err := control.ClaimOwner(&f, "thr_example_second", true); err != nil {
		t.Fatal(err)
	}
	if f.Ownership.Generation != earlierOwner.Generation+1 {
		t.Fatalf("take-over not recorded: %+v", f.Ownership)
	}
	earlier := daemoninfo.Snapshot{Owner: &daemoninfo.Owner{Bound: true, Generation: earlierOwner.Generation, Identity: identityHash("thr_example_first")}}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var out, errs bytes.Buffer
	reportRunningDaemon(env{ctx: ctx, stdout: &out, stderr: &errs}, dir, "example-loop", &earlierOwner, f, &earlier)
	if !strings.Contains(errs.String(), "will stop") || !strings.Contains(errs.String(), "looptender start --background") || strings.Contains(out.String(), "keeps supervising") {
		t.Fatalf("a daemon that stopped before the query went unannounced: stdout=%q stderr=%q", out.String(), errs.String())
	}
	out.Reset()
	errs.Reset()
	reportRunningDaemon(env{ctx: ctx, stdout: &out, stderr: &errs}, dir, "example-loop", &earlierOwner, f, nil)
	if out.Len() != 0 || errs.Len() != 0 {
		t.Fatalf("with no earlier answer and no daemon, nothing is said: stdout=%q stderr=%q", out.String(), errs.String())
	}
}
