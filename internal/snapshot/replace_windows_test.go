package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

func TestWindowsControlSnapshotRenameFailurePreservesFiles(t *testing.T) {
	for _, code := range []syscall.Errno{50, 87, syscall.ERROR_ACCESS_DENIED, 32} {
		t.Run(code.Error(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "café-项目")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			source, target := filepath.Join(dir, "staging"), filepath.Join(dir, "control.json")
			if err := os.WriteFile(source, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			var slept time.Duration
			err := replaceSnapshotWith(source, target, func(handle syscall.Handle, info *snapshotRenameInfo, size uint32) error {
				calls++
				if handle == syscall.InvalidHandle || info.Flags != snapshotReplaceExisting|snapshotPOSIXSemantics || info.RootDirectory != 0 {
					t.Fatal("unexpected rename authority")
				}
				if info.FileNameLength%2 != 0 || syscall.UTF16ToString(info.FileName[:info.FileNameLength/2]) != target {
					t.Fatal("incorrect target encoding")
				}
				if size != uint32(unsafe.Offsetof(info.FileName))+info.FileNameLength+2 {
					t.Fatal("incorrect rename buffer size")
				}
				return code
			}, func(d time.Duration) { slept += d })
			held := code == syscall.ERROR_ACCESS_DENIED || code == 32
			want := 1
			if held {
				want = len(delaysUntilBudget()) + 1
			}
			if !errors.Is(err, code) || calls != want || (held && (slept < retryBudget || slept >= retryBudget+maxRetryDelay)) {
				t.Fatalf("rename error/calls/slept: %v / %d / %s", err, calls, slept)
			}
			for path, want := range map[string]string{source: "new", target: "old"} {
				got, err := os.ReadFile(path)
				if err != nil || string(got) != want {
					t.Fatalf("failure changed %s: %q %v", filepath.Base(path), got, err)
				}
			}
			name, err := syscall.UTF16PtrFromString(source)
			if err != nil {
				t.Fatal(err)
			}
			handle, err := syscall.CreateFile(name, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
			if err != nil {
				t.Fatalf("staging handle not released: %v", err)
			}
			if err := syscall.CloseHandle(handle); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestWindowsControlSnapshotReplaceFallsBackOnlyWhenUnsupported(t *testing.T) {
	for _, tc := range []struct {
		code     syscall.Errno
		fallback bool
	}{
		{1, true},
		{50, true},
		{87, true},
		{120, true},
		{syscall.ERROR_ACCESS_DENIED, false},
		{32, false},
		{2, false},
	} {
		t.Run(tc.code.Error(), func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "café-项目")
			if err := os.Mkdir(dir, 0700); err != nil {
				t.Fatal(err)
			}
			source, target := filepath.Join(dir, "staging"), filepath.Join(dir, "state.json")
			if err := os.WriteFile(source, []byte("new"), 0600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(target, []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			calls := 0
			err := replaceWithFallback(source, target, func(syscall.Handle, *snapshotRenameInfo, uint32) error {
				calls++
				return tc.code
			}, func(time.Duration) {})
			held := tc.code == syscall.ERROR_ACCESS_DENIED || tc.code == 32
			want := 1
			if held {
				want = len(delaysUntilBudget()) + 1
			}
			if calls != want {
				t.Fatalf("rename attempts: %d", calls)
			}
			got, readErr := os.ReadFile(target)
			if readErr != nil {
				t.Fatal(readErr)
			}
			if tc.fallback {
				if err != nil || string(got) != "new" {
					t.Fatalf("unsupported rename did not fall back: %q %v", got, err)
				}
				if _, statErr := os.Stat(source); !os.IsNotExist(statErr) {
					t.Fatal("staging file left behind")
				}
				return
			}
			if !errors.Is(err, tc.code) || string(got) != "old" {
				t.Fatalf("failure changed the target, or was not returned: %q %v", got, err)
			}
			if staged, _ := os.ReadFile(source); string(staged) != "new" {
				t.Fatal("failure changed the staging file")
			}
		})
	}
	dir := t.TempDir()
	source, target := filepath.Join(dir, "staging"), filepath.Join(dir, "control.json")
	for path, content := range map[string]string{source: "new", target: "old"} {
		if err := os.WriteFile(path, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	err := replaceSnapshotWith(source, target, func(syscall.Handle, *snapshotRenameInfo, uint32) error { return syscall.Errno(50) }, func(time.Duration) {})
	if got, _ := os.ReadFile(target); !errors.Is(err, syscall.Errno(50)) || string(got) != "old" {
		t.Fatalf("strict replacement fell back: %q %v", got, err)
	}
}

func TestWindowsReplaceWaitsOutAFileHeldForAMoment(t *testing.T) {
	for _, code := range []syscall.Errno{syscall.ERROR_ACCESS_DENIED, 32} {
		for name, replace := range map[string]func(string, string, func(syscall.Handle, *snapshotRenameInfo, uint32) error, func(time.Duration)) error{
			"Replace": replaceWithFallback, "ReplaceStrict": replaceSnapshotWith,
		} {
			t.Run(name+"/"+code.Error(), func(t *testing.T) {
				dir := t.TempDir()
				source, target := filepath.Join(dir, "staging"), filepath.Join(dir, "control.json")
				if err := os.WriteFile(source, []byte("new"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("old"), 0o600); err != nil {
					t.Fatal(err)
				}
				calls := 0
				err := replace(source, target, func(h syscall.Handle, info *snapshotRenameInfo, size uint32) error {
					if calls++; calls <= 2 {
						return code
					}
					return setSnapshotRename(h, info, size)
				}, func(time.Duration) {})
				got, _ := os.ReadFile(target)
				if err != nil || calls != 3 || string(got) != "new" {
					t.Fatalf("err %v after %d calls; target %q", err, calls, got)
				}
			})
		}
	}
}
