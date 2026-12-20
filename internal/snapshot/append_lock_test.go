package snapshot

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestHelperHoldAppendLock(t *testing.T) {
	path := os.Getenv("SNAPSHOT_HOLD_APPEND_LOCK")
	if path == "" {
		return
	}
	release, err := HoldAppendLockForTest(path)
	if err != nil {
		os.Exit(3)
	}
	defer release()
	os.Stdout.WriteString("locked\n")
	bufio.NewReader(os.Stdin).ReadString('\n')
	os.Exit(0)
}

func TestAppendLockWaitIsBounded(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := AppendLine(path, []byte(`{"n":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldAppendLock$")
	cmd.Env = append(os.Environ(), "SNAPSHOT_HOLD_APPEND_LOCK="+path)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stdin.Close(); cmd.Wait() })
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatalf("helper: %q", line)
	}
	saved := AppendLockWait
	AppendLockWait = 300 * time.Millisecond
	t.Cleanup(func() { AppendLockWait = saved })
	start := time.Now()
	var sawLocked *bool
	err := AppendLineNoting(path, func(locked bool) []byte { sawLocked = &locked; return []byte(`{"n":2}`) }, 0o600)
	waited := time.Since(start)
	if err != nil || sawLocked == nil || *sawLocked {
		t.Fatalf("err %v, locked %v", err, sawLocked)
	}
	if waited < 300*time.Millisecond || waited > 5*time.Second {
		t.Fatalf("waited %s", waited)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\"n\":1}\n{\"n\":2}\n" {
		t.Fatalf("%q", b)
	}
	stdin.Close()
	cmd.Wait()
	if err := AppendLineNoting(path, func(locked bool) []byte { sawLocked = &locked; return []byte(`{"n":3}`) }, 0o600); err != nil || !*sawLocked {
		t.Fatalf("after release: %v %v", err, *sawLocked)
	}
}

func holdFromAnotherProcess(t *testing.T, path string) func() {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperHoldAppendLock$")
	cmd.Env = append(os.Environ(), "SNAPSHOT_HOLD_APPEND_LOCK="+path)
	stdin, _ := cmd.StdinPipe()
	stdout, _ := cmd.StdoutPipe()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	release := sync.OnceFunc(func() { stdin.Close(); cmd.Wait() })
	t.Cleanup(release)
	if line, _ := bufio.NewReader(stdout).ReadString('\n'); strings.TrimSpace(line) != "locked" {
		t.Fatalf("helper: %q", line)
	}
	return release
}

func shortLockWait(t *testing.T, wait, skip time.Duration) {
	t.Helper()
	savedWait, savedSkip := AppendLockWait, AppendLockSkip
	AppendLockWait, AppendLockSkip = wait, skip
	unobtainableMu.Lock()
	unobtainable = map[string]time.Time{}
	unobtainableMu.Unlock()
	t.Cleanup(func() { AppendLockWait, AppendLockSkip = savedWait, savedSkip })
}

func TestNoCutBackWithoutTheLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := AppendLine(path, []byte(`{"n":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	holdFromAnotherProcess(t, path)
	shortLockWait(t, 100*time.Millisecond, time.Minute)
	failing(t, "runs.jsonl", 4)
	if err := AppendLine(path, []byte(`{"n":2}`), 0o600); !errors.Is(err, ENOSPC) {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\"n\":1}\n{\"n\"" {
		t.Fatalf("cut back without the lock, or not written: %q", b)
	}
	InjectWriteFaults(nil)
	if err := AppendLine(path, []byte(`{"n":3}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != "{\"n\":1}\n{\"n\"\n{\"n\":3}\n" {
		t.Fatalf("the next line did not start on its own: %q", b)
	}
}

func TestAStuckHolderCostsOneWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "runs.jsonl")
	if err := AppendLine(path, []byte(`{"n":0}`), 0o600); err != nil {
		t.Fatal(err)
	}
	release := holdFromAnotherProcess(t, path)
	const wait = 400 * time.Millisecond
	const skip = 2 * time.Second
	shortLockWait(t, wait, skip)
	synctest.Test(t, func(t *testing.T) {
		checkAppend := func(n int, wantWait time.Duration, wantLocked bool) {
			t.Helper()
			var called, sawLocked bool
			start := time.Now()
			err := AppendLineNoting(path, func(locked bool) []byte {
				called, sawLocked = true, locked
				return []byte(fmt.Sprintf(`{"n":%d}`, n))
			}, 0o600)
			if err != nil {
				t.Fatalf("append %d: %v", n, err)
			}
			if !called || sawLocked != wantLocked {
				t.Fatalf("append %d: callback called = %t, locked = %t, want %t", n, called, sawLocked, wantLocked)
			}
			if elapsed := time.Since(start); elapsed != wantWait {
				t.Fatalf("append %d waited %s, want %s", n, elapsed, wantWait)
			}
		}
		checkAppend(1, wait, false)
		for i := 2; i < 5; i++ {
			checkAppend(i, 0, false)
		}
		time.Sleep(skip - time.Nanosecond)
		checkAppend(5, 0, false)
		time.Sleep(time.Nanosecond)
		checkAppend(6, wait, false)
		release()
		checkAppend(7, 0, true)
		checkAppend(8, 0, true)
	})
}
