package lanedisk

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, p string, n int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, make([]byte, n), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSizeCountsRegularFilesAndNeverFollowsLinks(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "tree", "a"), 100)
	write(t, filepath.Join(root, "tree", "sub", "b"), 23)
	write(t, filepath.Join(root, "elsewhere", "big"), 5000)
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(root, "elsewhere"), filepath.Join(root, "tree", "link")); err != nil {
			t.Fatal(err)
		}
	}
	n, complete := Size(context.Background(), filepath.Join(root, "tree"))
	if n != 123 || !complete {
		t.Fatalf("got %d %t", n, complete)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, complete := Size(ctx, filepath.Join(root, "tree")); complete {
		t.Fatal("an ended measurement is complete")
	}
	if _, complete := Size(context.Background(), filepath.Join(root, "missing")); complete {
		t.Fatal("a missing tree is complete")
	}
}

func TestCachesListsOnlyNamedDirectories(t *testing.T) {
	root := t.TempDir()
	write(t, filepath.Join(root, "thr_example", "gocache", "x"), 1)
	write(t, filepath.Join(root, "thr_example", "pip-cache", "x"), 1)
	write(t, filepath.Join(root, "thr_example", "notes", "x"), 1)
	write(t, filepath.Join(root, "thr_example", "npm-cache"), 1) // a file, not a directory
	got := Caches(root, "thr_example")
	if len(got) != 2 || got[0].Name != "gocache" || got[1].Name != "pip-cache" || got[0].Path != filepath.Join(root, "thr_example", "gocache") {
		t.Fatalf("%+v", got)
	}
	for _, bad := range []string{"../thr_example", "thr_missing", "example"} {
		if c := Caches(root, bad); c != nil {
			t.Fatalf("%s: %+v", bad, c)
		}
	}
	if c := Caches("relative", "thr_example"); c != nil {
		t.Fatalf("relative root: %+v", c)
	}
	if runtime.GOOS != "windows" {
		if err := os.Symlink(filepath.Join(root, "thr_example", "notes"), filepath.Join(root, "thr_example", "npm-cache-link")); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(root, "thr_example", "npm-cache")); err != nil {
			t.Fatal(err)
		}
		if err := os.Rename(filepath.Join(root, "thr_example", "npm-cache-link"), filepath.Join(root, "thr_example", "npm-cache")); err != nil {
			t.Fatal(err)
		}
		if got := Caches(root, "thr_example"); len(got) != 2 {
			t.Fatalf("a link counted as a cache: %+v", got)
		}
	}
}

func TestIsCachePath(t *testing.T) {
	root := filepath.Join(string(filepath.Separator), "example", "thread-storage")
	for p, want := range map[string]bool{
		filepath.Join(root, "thr_example", "gocache"):            true,
		filepath.Join(root, "thr_example", "npm-cache"):          true,
		filepath.Join(root, "thr_example", "notes"):              false,
		filepath.Join(root, "thr_example"):                       false,
		filepath.Join(root, "thr_example", "gocache", "sub"):     false,
		filepath.Join(root, "_shared-gocache"):                   false,
		filepath.Join(root, "..", "thr_example", "gocache"):      false,
		filepath.Join(root, "thr_example", "..", "x", "gocache"): false,
		"relative/thr_example/gocache":                           false,
	} {
		if got := IsCachePath(root, p); got != want {
			t.Errorf("%s: got %t", p, got)
		}
	}
}
