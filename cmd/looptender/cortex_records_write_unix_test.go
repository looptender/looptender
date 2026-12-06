//go:build darwin || linux

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/sys/unix"
)

// A target that no longer holds the validated bytes is left alone: no
// replacement and no temporary file.
func TestReplaceCortexRecordFileRefusesChangedTarget(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "feedback.md")
	current := []byte("# Fictional feedback, current\n")
	for name, before := range map[string][]byte{
		"same length, other bytes": []byte("# Fictional feedback, earlier\n"[:len(current)]),
		"file grown by one byte":   current[:len(current)-1],
	} {
		t.Run(name, func(t *testing.T) {
			if len(before) == len(current) && string(before) == string(current) {
				t.Fatal("control needs differing bytes")
			}
			if err := os.WriteFile(target, current, 0600); err != nil {
				t.Fatal(err)
			}
			err := replaceCortexRecordFile(target, before, []byte("replacement\n"))
			if err == nil || err.Error() != "file_changed" {
				t.Fatalf("want file_changed, got %v", err)
			}
			if got, _ := os.ReadFile(target); string(got) != string(current) {
				t.Fatalf("target changed: %q", got)
			}
			entries, _ := os.ReadDir(dir)
			for _, e := range entries {
				if strings.HasPrefix(e.Name(), ".feedback.md.append-") {
					t.Fatalf("temporary file left: %s", e.Name())
				}
			}
		})
	}
	// Nearby permitted case: matching bytes are replaced.
	if err := os.WriteFile(target, current, 0600); err != nil {
		t.Fatal(err)
	}
	if err := replaceCortexRecordFile(target, current, []byte("replacement\n")); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(target); string(got) != "replacement\n" {
		t.Fatalf("not replaced: %q", got)
	}
}

// lockFixture writes a fictional target and resets the seams after the test.
func lockFixture(t *testing.T) (dir, target string, original []byte) {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	target = filepath.Join(dir, "feedback.md")
	original = []byte("# Fictional feedback\n")
	if err := os.WriteFile(target, original, 0600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cortexRecordLock, cortexRecordSameFile = true, true
		cortexRecordBeforeLock, cortexRecordAfterCompare = nil, nil
		cortexRecordDirSync = unix.Fsync
	})
	return dir, target, original
}

func noTempLeft(t *testing.T, dir string) {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Fatalf("temporary file left: %s", e.Name())
		}
	}
}

// Two writers validated against the same bytes race. With the lock, the one
// that arrives while the other holds the file is refused and the first
// write survives; with the lock off (the control), both succeed and the
// second write is silently overwritten.
func TestReplaceCortexRecordFileLockRefusesConcurrentWriter(t *testing.T) {
	for _, locked := range []bool{true, false} {
		t.Run(map[bool]string{true: "locked", false: "control lock off"}[locked], func(t *testing.T) {
			dir, target, original := lockFixture(t)
			cortexRecordLock = locked
			var second error
			cortexRecordAfterCompare = func() {
				cortexRecordAfterCompare = nil
				second = replaceCortexRecordFile(target, original, []byte("second\n"))
			}
			first := replaceCortexRecordFile(target, original, []byte("first\n"))
			got, _ := os.ReadFile(target)
			if first != nil || string(got) != "first\n" {
				t.Fatalf("first writer: %v, file %q", first, got)
			}
			if locked {
				if second == nil || second.Error() != "file_locked" {
					t.Fatalf("want file_locked for the second writer, got %v", second)
				}
				// Refused, not lost: a retry from a fresh read succeeds.
				if err := replaceCortexRecordFile(target, got, []byte("first\nsecond\n")); err != nil {
					t.Fatal(err)
				}
			} else if second != nil {
				t.Fatalf("control: second writer should succeed and be lost, got %v", second)
			}
			noTempLeft(t, dir)
		})
	}
}

// A writer that opened the target before another writer's rename, and locks
// it only after that writer has released it, holds the old file. The
// same-file check refuses it; with the check off (the control) it compares
// the old file's unchanged bytes and overwrites the first write.
func TestReplaceCortexRecordFileRefusesLockOnReplacedFile(t *testing.T) {
	for _, check := range []bool{true, false} {
		t.Run(map[bool]string{true: "same-file check", false: "control check off"}[check], func(t *testing.T) {
			dir, target, original := lockFixture(t)
			cortexRecordSameFile = check
			var first error
			cortexRecordBeforeLock = func() {
				cortexRecordBeforeLock = nil
				first = replaceCortexRecordFile(target, original, []byte("first\n"))
			}
			second := replaceCortexRecordFile(target, original, []byte("second\n"))
			if first != nil {
				t.Fatal(first)
			}
			got, _ := os.ReadFile(target)
			if check {
				if second == nil || second.Error() != "file_changed" || string(got) != "first\n" {
					t.Fatalf("want file_changed and the first write kept, got %v, %q", second, got)
				}
			} else if second != nil || string(got) != "second\n" {
				t.Fatalf("control: want the first write lost, got %v, %q", second, got)
			}
			noTempLeft(t, dir)
		})
	}
}

// A failed directory sync after the rename is reported, and the new file is
// in place.
func TestReplaceCortexRecordFileSyncUnconfirmed(t *testing.T) {
	dir, target, original := lockFixture(t)
	cortexRecordDirSync = func(int) error { return unix.EIO }
	err := replaceCortexRecordFile(target, original, []byte("replacement\n"))
	if err == nil || err.Error() != "file_sync_unconfirmed" {
		t.Fatalf("want file_sync_unconfirmed, got %v", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "replacement\n" {
		t.Fatalf("replacement not in place: %q", got)
	}
	noTempLeft(t, dir)
}

// Two appends of different observations to one file through the command.
// The second runs while the first holds the file. Both records end up in
// the file or the second is refused; never two exits of 0 with one lost.
// The control with the lock off shows the loss the lock prevents.
func TestCortexRecordsAppendConcurrentWriters(t *testing.T) {
	recs := appendFixture(t)
	observation := func(dir, id string) string {
		b, _ := json.Marshal(recs[1])
		var obj map[string]any
		_ = json.Unmarshal(b, &obj)
		obj["id"] = id
		b, _ = json.Marshal(obj)
		p := filepath.Join(dir, id+".json")
		if err := os.WriteFile(p, b, 0600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for _, locked := range []bool{true, false} {
		t.Run(map[bool]string{true: "locked", false: "control lock off"}[locked], func(t *testing.T) {
			dir, target, _ := lockFixture(t)
			cortexRecordLock = locked
			a, b := observation(dir, "fictional-obs-a"), observation(dir, "fictional-obs-b")
			var codeB int
			var errB string
			cortexRecordAfterCompare = func() {
				cortexRecordAfterCompare = nil
				codeB, _, errB = recordsRun("append", "--file", target, "--record", b)
			}
			codeA, _, errA := recordsRun("append", "--file", target, "--record", a)
			if codeA != 0 {
				t.Fatalf("first append: %d %q", codeA, errA)
			}
			got, _ := os.ReadFile(target)
			hasA, hasB := strings.Contains(string(got), "fictional-obs-a"), strings.Contains(string(got), "fictional-obs-b")
			if locked {
				if codeB != 1 || !strings.Contains(errB, "file_locked") || !hasA || hasB {
					t.Fatalf("want the second refused with file_locked: %d %q, a=%v b=%v", codeB, errB, hasA, hasB)
				}
				if code, _, stderr := recordsRun("append", "--file", target, "--record", b); code != 0 {
					t.Fatalf("retry: %d %q", code, stderr)
				}
				got, _ = os.ReadFile(target)
				if !strings.Contains(string(got), "fictional-obs-a") || !strings.Contains(string(got), "fictional-obs-b") {
					t.Fatalf("both records should survive the retry: %q", got)
				}
			} else if codeB != 0 || !hasA || hasB {
				t.Fatalf("control: want both exits 0 and the second record lost: %d %q, a=%v b=%v", codeB, errB, hasA, hasB)
			}
			noTempLeft(t, dir)
		})
	}
}

// A sync that cannot be confirmed reaches the command's output, with the
// record in place.
func TestCortexRecordsAppendReportsSyncUnconfirmed(t *testing.T) {
	recs := appendFixture(t)
	dir, target, _ := lockFixture(t)
	cortexRecordDirSync = func(int) error { return unix.EIO }
	b, _ := json.Marshal(recs[1])
	rec := filepath.Join(dir, "obs.json")
	if err := os.WriteFile(rec, b, 0600); err != nil {
		t.Fatal(err)
	}
	code, out, _ := recordsRun("append", "--file", target, "--record", rec, "--json")
	if code != 1 || strings.TrimSpace(out) != `{"code":"file_sync_unconfirmed"}` {
		t.Fatalf("got %d %q", code, out)
	}
	if got, _ := os.ReadFile(target); !strings.Contains(string(got), "```cortex-record") {
		t.Fatalf("record not in place: %q", got)
	}
}
