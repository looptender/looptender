//go:build unix

package cut

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func withUmask(t *testing.T, mask int) {
	t.Helper()
	old := syscall.Umask(mask)
	t.Cleanup(func() { syscall.Umask(old) })
}

func modeOf(t *testing.T, path string) fs.FileMode {
	t.Helper()
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	return info.Mode()
}

func TestLogCanBeReadWithoutSudoWhateverTheUmask(t *testing.T) {
	withUmask(t, 0o077)
	m := newMachine(t)
	m.cut(t, time.Hour)
	if got := modeOf(t, m.cutter.Paths.Log); got != 0o644 {
		t.Fatalf("the log's mode is %v, want 0644", got)
	}
	if got := modeOf(t, m.cutter.state()); got != 0o600 {
		t.Fatalf("the state's mode is %v, want 0600", got)
	}
}

func TestLogThatExistsKeepsItsMode(t *testing.T) {
	m := newMachine(t)
	if err := os.WriteFile(m.cutter.Paths.Log, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	m.cut(t, time.Hour)
	if got := modeOf(t, m.cutter.Paths.Log); got != 0o600 {
		t.Fatalf("the log's mode became %v", got)
	}
	if log := m.logged(t); strings.Count(log, "\n") != 2 || !strings.HasPrefix(log, "{}\n") {
		t.Fatalf("log:\n%s", log)
	}
}

func TestLogIsNeverWrittenThroughALink(t *testing.T) {
	for name, exists := range map[string]bool{"to a file": true, "to nothing": false} {
		t.Run(name, func(t *testing.T) {
			m := newMachine(t)
			target := filepath.Join(t.TempDir(), "example")
			if exists {
				if err := os.WriteFile(target, []byte("example"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Symlink(target, m.cutter.Paths.Log); err != nil {
				t.Fatal(err)
			}
			if err := m.cutter.Allow(); err != nil {
				t.Fatal(err)
			}
			if _, err := m.cutter.Cut(time.Hour); err == nil {
				t.Fatal("a cut was recorded through a link")
			}
			m.restored(t)
			b, err := os.ReadFile(target)
			if exists && (err != nil || string(b) != "example" || modeOf(t, target) != 0o600) {
				t.Fatalf("the link's target changed: %q, %v", b, err)
			}
			if !exists && !os.IsNotExist(err) {
				t.Fatalf("the link's target was created: %v", err)
			}
		})
	}
}
