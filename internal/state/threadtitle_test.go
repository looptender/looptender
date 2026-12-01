package state

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestThreadTitleIsCleanedAndWrittenOnlyWhenItChanges(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if f, err := LoadThreadTitle(dir); f != nil || err != nil {
		t.Fatalf("missing: %+v %v", f, err)
	}
	if err := NoteThreadTitle(dir, "thr_example1", "  Fix\tthe\nexample  ", nil, now); err != nil {
		t.Fatal(err)
	}
	f, err := LoadThreadTitle(dir)
	if err != nil || f.Thread != "thr_example1" || f.Title != "Fix the example" || !f.ReadAt.Equal(now) {
		t.Fatalf("%+v %v", f, err)
	}
	// The same title again: not rewritten.
	if err := NoteThreadTitle(dir, "thr_example1", "Fix the example", nil, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if f, _ := LoadThreadTitle(dir); !f.ReadAt.Equal(now) {
		t.Fatalf("rewritten: %+v", f)
	}
	// Nothing for an empty title or an unexpected thread.
	for _, c := range [][2]string{{"thr_example1", " \t"}, {"../x", "A title"}, {"", "A title"}} {
		if err := NoteThreadTitle(dir, c[0], c[1], nil, now.Add(2*time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if f, _ := LoadThreadTitle(dir); f.Title != "Fix the example" {
		t.Fatalf("changed: %+v", f)
	}
	if err := os.WriteFile(filepath.Join(dir, ThreadTitleName), []byte(`{"version":1,"thread":"thr_example1","title":"a\u0007b","readAt":"2030-01-01T00:00:00Z"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadThreadTitle(dir); err != ErrThreadTitle {
		t.Fatalf("uncleaned title accepted: %v", err)
	}
}

func TestObservedRenameDoesNotRewriteDisplayNameProvenance(t *testing.T) {
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, source := range []string{DisplayNameThreadTitle, DisplayNameTitleTrimmed, DisplayNameInheritedTitle, DisplayNameSet, DisplayNameInherited} {
		t.Run(source, func(t *testing.T) {
			dir := t.TempDir()
			if err := SaveDisplayName(dir, "Old task (Claude)", source, now); err != nil {
				t.Fatal(err)
			}
			if err := NoteThreadTitle(dir, "thr_example1", "New task (Codex)", []string{"Codex"}, now.Add(time.Hour)); err != nil {
				t.Fatal(err)
			}
			dn, err := LoadDisplayName(dir)
			if err != nil {
				t.Fatal(err)
			}
			if dn.Name != "Old task (Claude)" || dn.Source != source {
				t.Fatalf("display provenance changed %+v", dn)
			}
			title, _ := LoadThreadTitle(dir)
			if title == nil || title.Title != "New task (Codex)" {
				t.Fatalf("cache %+v", title)
			}

			if err := NoteThreadTitle(dir, "thr_example1", "New task (Codex)", nil, now.Add(2*time.Hour)); err != nil {
				t.Fatal(err)
			}
			again, _ := LoadDisplayName(dir)
			if !again.At.Equal(dn.At) {
				t.Fatal("unchanged name was rewritten")
			}
		})
	}
}

func TestCleanDisplayNameIdempotentAtBoundary(t *testing.T) {
	// 79 chars + space + more text: slicing at MaxDisplayName (80) must trim the trailing space so LoadDisplayName accepts it.
	raw := "Example · COORDINATOR " + "012345678901234567890123456789012345678901234567890123456" + " trailing"
	cleaned := CleanDisplayName(raw)
	if CleanDisplayName(cleaned) != cleaned {
		t.Fatalf("CleanDisplayName not idempotent: %q vs %q", cleaned, CleanDisplayName(cleaned))
	}
	dir := t.TempDir()
	now := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	if err := SaveDisplayName(dir, raw, DisplayNameSet, now); err != nil {
		t.Fatal(err)
	}
	if dn, err := LoadDisplayName(dir); err != nil || dn == nil || dn.Name != cleaned {
		t.Fatalf("LoadDisplayName = %+v, %v; want %q", dn, err, cleaned)
	}
}
