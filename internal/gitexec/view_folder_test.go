package gitexec

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestAPatternFileIsCopiedUpToItsOwnLimit(t *testing.T) {
	dir := t.TempDir()
	v := &View{folder: filepath.Join(dir, "view")}
	if err := os.MkdirAll(filepath.Join(v.folder, "info"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, size := range map[string]int64{"within": maxPatternBytes, "over": maxPatternBytes + 1} {
		from := filepath.Join(dir, name)
		if err := os.WriteFile(from, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Truncate(from, size); err != nil {
			t.Fatal(err)
		}
		if err := v.copyPatterns(from, name); err != nil {
			t.Fatalf("%s the limit: %v", name, err)
		}
	}
	if info, err := os.Stat(filepath.Join(v.folder, "info", "within")); err != nil || info.Size() != maxPatternBytes {
		t.Fatalf("a file at the limit was not copied whole: %v, %v", info, err)
	}
	if _, err := os.Lstat(filepath.Join(v.folder, "info", "over")); !os.IsNotExist(err) {
		t.Fatalf("a file over the limit was copied: %v", err)
	}
}

func age(t *testing.T, folder string, by time.Duration) {
	t.Helper()
	at := time.Now().Add(-by)
	if err := os.Chtimes(folder, at, at); err != nil {
		t.Fatal(err)
	}
}

func remains(t *testing.T, folder string, want bool) {
	t.Helper()
	if _, err := os.Lstat(folder); (err == nil) != want {
		t.Fatalf("%s remains: %t, want %t (%v)", filepath.Base(folder), err == nil, want, err)
	}
}

func TestAFolderInUseIsKeptWhateverItsAgeUpToADay(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "git-reads")
	v := &View{}
	if err := v.makeFolder(parent); err != nil {
		t.Fatal(err)
	}
	if v.reading == nil {
		t.Fatal("the folder is not marked as in use")
	}
	age(t, v.folder, viewAbandoned-time.Hour)
	clearAbandonedViews(parent, time.Now())
	remains(t, v.folder, true)
	v.Close()
	remains(t, v.folder, false)
}

func TestAFolderWithoutAMarkIsKeptForADay(t *testing.T) {
	parent := t.TempDir()
	folder := filepath.Join(parent, viewPrefix+"example")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	age(t, folder, time.Hour)
	clearAbandonedViews(parent, time.Now())
	remains(t, folder, true)
	age(t, folder, viewAbandoned+time.Hour)
	clearAbandonedViews(parent, time.Now())
	remains(t, folder, false)
}

const heldViewParent = "LOOPTENDER_TEST_HELD_VIEW"

func TestHoldAFolderForAnotherProcess(t *testing.T) {
	parent := os.Getenv(heldViewParent)
	if parent == "" {
		t.Skip("only run by the test of a killed process")
	}
	v := &View{}
	if err := v.makeFolder(parent); err != nil {
		t.Fatal(err)
	}
	os.Stdout.WriteString("\nheld " + v.folder + "\n")
	time.Sleep(time.Minute)
}

func TestAFolderLeftByAKilledProcessIsRemovedByTheNextRead(t *testing.T) {
	parent := filepath.Join(t.TempDir(), "git-reads")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHoldAFolderForAnotherProcess$")
	cmd.Env = append(os.Environ(), heldViewParent+"="+parent)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill() })
	folder := ""
	for lines := bufio.NewScanner(out); folder == "" && lines.Scan(); {
		if text := lines.Text(); len(text) > 5 && text[:5] == "held " {
			folder = text[5:]
		}
	}
	if folder == "" {
		t.Fatal("the other process made no folder")
	}
	age(t, folder, time.Hour)
	clearAbandonedViews(parent, time.Now())
	remains(t, folder, true)
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = cmd.Wait()
	age(t, folder, viewStarting/2)
	clearAbandonedViews(parent, time.Now())
	remains(t, folder, true)
	age(t, folder, 2*viewStarting)
	clearAbandonedViews(parent, time.Now())
	remains(t, folder, false)
}
