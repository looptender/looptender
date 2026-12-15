package projectnames

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func realDir(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func mkdir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

var now = time.Date(2026, 12, 15, 12, 0, 0, 0, time.UTC)

func TestSpellingIsKeptPerResolvedFolder(t *testing.T) {
	root := realDir(t)
	store := filepath.Join(root, "store")
	project := mkdir(t, filepath.Join(root, "work", "example-notes"))
	if e, ok, err := Get(store, project); ok || err != nil || e.Name != "" {
		t.Fatalf("nothing kept yet: %+v %v %v", e, ok, err)
	}
	if err := Set(store, project, "  Example\tNotes ", now); err != nil {
		t.Fatal(err)
	}
	if e, ok, err := Get(store, project); !ok || err != nil || e.Name != "Example Notes" || !e.At.Equal(now) {
		t.Fatalf("kept: %+v %v %v", e, ok, err)
	}
	link := filepath.Join(root, "notes-link")
	if err := os.Symlink(project, link); err != nil {
		t.Fatal(err)
	}
	if e, ok, err := Get(store, link); !ok || err != nil || e.Name != "Example Notes" {
		t.Fatalf("a link to the folder is the same folder: %+v %v %v", e, ok, err)
	}
	moved := filepath.Join(root, "work", "renamed-notes")
	if err := os.Rename(project, moved); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := Get(store, moved); ok || err != nil {
		t.Fatalf("a renamed folder must ask again: %v %v", ok, err)
	}
	if removed, err := Forget(store, project); !removed || err != nil {
		t.Fatalf("forget a folder that is gone: %v %v", removed, err)
	}
	if removed, err := Forget(store, moved); removed || err != nil {
		t.Fatalf("forget with nothing kept: %v %v", removed, err)
	}
	info, err := os.Stat(filepath.Join(store, FileName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("record mode: %v %v", info, err)
	}
}

func TestSpellingRefusals(t *testing.T) {
	root := realDir(t)
	store := filepath.Join(root, "store")
	project := mkdir(t, filepath.Join(root, "example"))
	for _, bad := range []string{"", " \n ", strings.Repeat("x", MaxName+1)} {
		if err := Set(store, project, bad, now); !errors.Is(err, ErrName) {
			t.Fatalf("name %q: %v", bad, err)
		}
	}
	file := filepath.Join(root, "a-file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"", filepath.Join(root, "missing"), file} {
		if err := Set(store, p, "Example", now); !errors.Is(err, ErrProject) {
			t.Fatalf("project %q: %v", p, err)
		}
	}
	if err := Set("relative/store", project, "Example", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("relative store: %v", err)
	}
	for name, body := range map[string]string{
		"unknown field":   `{"version":1,"projects":{},"extra":1}`,
		"unknown version": `{"version":2,"projects":{}}`,
		"relative key":    `{"version":1,"projects":{"example":{"name":"Example","at":"2026-12-15T12:00:00Z"}}}`,
		"unclean name":    `{"version":1,"projects":{"/example":{"name":" Example","at":"2026-12-15T12:00:00Z"}}}`,
		"no time":         `{"version":1,"projects":{"/example":{"name":"Example"}}}`,
		"not json":        `projects: none`,
	} {
		d := mkdir(t, filepath.Join(root, "bad", strings.ReplaceAll(name, " ", "-")))
		if err := os.WriteFile(filepath.Join(d, FileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, _, err := Get(d, project); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s read: %v", name, err)
		}
		if err := Set(d, project, "Example", now); !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s overwritten: %v", name, err)
		}
		if b, _ := os.ReadFile(filepath.Join(d, FileName)); string(b) != body {
			t.Fatalf("%s changed", name)
		}
	}
}

func TestSpellingStoreRefusesLinksAndNeverBlocks(t *testing.T) {
	root := realDir(t)
	project := mkdir(t, filepath.Join(root, "example"))
	outside := mkdir(t, filepath.Join(root, "outside"))
	if err := Set(outside, project, "Example", now); err != nil {
		t.Fatal(err)
	}
	linkedStore := filepath.Join(root, "linked-store")
	if err := os.Symlink(outside, linkedStore); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Get(linkedStore, project); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("read through a linked store: %v", err)
	}
	if err := Set(linkedStore, project, "Other", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("wrote through a linked store: %v", err)
	}
	parent := filepath.Join(root, "linked-parent")
	if err := os.Symlink(root, parent); err != nil {
		t.Fatal(err)
	}
	if err := Set(filepath.Join(parent, "outside"), project, "Other", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("wrote through a linked parent: %v", err)
	}
	linkedFile := mkdir(t, filepath.Join(root, "linked-file"))
	if err := os.Symlink(filepath.Join(outside, FileName), filepath.Join(linkedFile, FileName)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Get(linkedFile, project); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("read a linked record: %v", err)
	}
	if err := Set(linkedFile, project, "Other", now); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("replaced a linked record: %v", err)
	}
	if e, ok, err := Get(outside, project); !ok || err != nil || e.Name != "Example" {
		t.Fatalf("the outside record changed: %+v %v %v", e, ok, err)
	}
}

func TestSpellingStoreKeepsEveryConcurrentChangeAndEvictsTheOldest(t *testing.T) {
	root := realDir(t)
	store := filepath.Join(root, "store")
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := 0; i < 8; i++ {
		p := mkdir(t, filepath.Join(root, "p", fmt.Sprint(i)))
		wg.Add(1)
		go func(i int, p string) {
			defer wg.Done()
			errs <- Set(store, p, fmt.Sprintf("Example %d", i), now)
		}(i, p)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	for i := 0; i < 8; i++ {
		if e, ok, err := Get(store, filepath.Join(root, "p", fmt.Sprint(i))); !ok || err != nil || e.Name != fmt.Sprintf("Example %d", i) {
			t.Fatalf("lost change %d: %+v %v %v", i, e, ok, err)
		}
	}
	evict := filepath.Join(root, "evict")
	first := mkdir(t, filepath.Join(root, "q", "first"))
	if err := Set(evict, first, "First", now); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= MaxEntries; i++ {
		p := mkdir(t, filepath.Join(root, "q", fmt.Sprint(i)))
		if err := Set(evict, p, "Example", now.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	if _, ok, err := Get(evict, first); ok || err != nil {
		t.Fatalf("the oldest was kept past the limit: %v %v", ok, err)
	}
	if _, ok, err := Get(evict, filepath.Join(root, "q", fmt.Sprint(MaxEntries))); !ok || err != nil {
		t.Fatalf("the newest was dropped: %v %v", ok, err)
	}
}
