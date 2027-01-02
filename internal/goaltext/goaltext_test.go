package goaltext

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var noon = time.Date(2027, 1, 2, 12, 0, 0, 0, time.UTC)

func TestCaptureThenLoad(t *testing.T) {
	dir := t.TempDir()
	const text = "Add a page.\nAdd a test."
	rec, err := Capture(dir, text, 1, noon)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Version != 1 || rec.Bytes != len(text) || rec.SHA256 != Digest(text) || rec.GoalRevision != 1 || !rec.CapturedAt.Equal(noon) {
		t.Fatalf("record %+v", rec)
	}
	got, loaded, err := Load(dir, Path(dir))
	if err != nil || got != text || loaded != rec {
		t.Fatalf("got %q %+v %v", got, loaded, err)
	}
	for _, name := range []string{FileName, RecordName} {
		info, err := os.Stat(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm()&0o077 != 0 && os.PathSeparator == '/' {
			t.Errorf("%s is readable by others: %v", name, info.Mode())
		}
	}
	if _, err := Capture(dir, "Another goal.", 2, noon); !errors.Is(err, ErrExists) {
		t.Errorf("a second capture: %v", err)
	}
	if got, _, _ := Load(dir, Path(dir)); got != text {
		t.Errorf("a refused capture changed the text to %q", got)
	}
}

func TestCaptureRefuses(t *testing.T) {
	for _, c := range []struct {
		name     string
		text     string
		revision uint64
		now      time.Time
		want     error
	}{
		{"empty", "", 1, noon, ErrText},
		{"only spaces", " \n\t", 1, noon, ErrText},
		{"not text", "Add\xff", 1, noon, ErrText},
		{"one byte over 64 KiB", strings.Repeat("a", MaxBytes+1), 1, noon, ErrText},
		{"no revision", "Add a page.", 0, noon, ErrRecord},
		{"no time", "Add a page.", 1, time.Time{}, ErrRecord},
	} {
		dir := t.TempDir()
		if _, err := Capture(dir, c.text, c.revision, c.now); !errors.Is(err, c.want) {
			t.Errorf("%s: got %v, want %v", c.name, err, c.want)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s: a refused capture left %d files", c.name, len(entries))
		}
	}
	if _, err := Capture("relative", "Add a page.", 1, noon); !errors.Is(err, ErrRecord) {
		t.Errorf("a relative folder: %v", err)
	}
	dir := t.TempDir()
	if _, err := Capture(dir, strings.Repeat("a", MaxBytes), 1, noon); err != nil {
		t.Errorf("exactly 64 KiB: %v", err)
	}
}

func TestLoadHoldsOnAnythingUnexpected(t *testing.T) {
	const text = "Add a page."
	for _, c := range []struct {
		name   string
		change func(t *testing.T, dir string)
		want   error
	}{
		{"the text was edited", func(t *testing.T, dir string) { write(t, Path(dir), "Add a page!") }, ErrChanged},
		{"the text grew", func(t *testing.T, dir string) { write(t, Path(dir), text+"\nAnd more.") }, ErrChanged},
		{"the text is far too long", func(t *testing.T, dir string) { write(t, Path(dir), strings.Repeat("a", MaxBytes+1)) }, ErrChanged},
		{"the text is gone", func(t *testing.T, dir string) { remove(t, Path(dir)) }, ErrMissing},
		{"the record is gone", func(t *testing.T, dir string) { remove(t, filepath.Join(dir, RecordName)) }, ErrMissing},
		{"the record is not JSON", func(t *testing.T, dir string) { write(t, filepath.Join(dir, RecordName), "{") }, ErrRecord},
		{"the record has another version", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, RecordName), `{"version":2,"sha256":"`+Digest(text)+`","bytes":11,"capturedAt":"2027-01-02T12:00:00Z","goalRevision":1}`)
		}, ErrRecord},
		{"the record has a field this build does not know", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, RecordName), `{"version":1,"sha256":"`+Digest(text)+`","bytes":11,"capturedAt":"2027-01-02T12:00:00Z","goalRevision":1,"extra":true}`)
		}, ErrRecord},
		{"the record names another digest", func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, RecordName), `{"version":1,"sha256":"`+Digest("other")+`","bytes":11,"capturedAt":"2027-01-02T12:00:00Z","goalRevision":1}`)
		}, ErrChanged},
		{"the record is very large", func(t *testing.T, dir string) { write(t, filepath.Join(dir, RecordName), strings.Repeat(" ", 8<<10)) }, ErrRecord},
		{"the text is a folder", func(t *testing.T, dir string) {
			remove(t, Path(dir))
			if err := os.Mkdir(Path(dir), 0o700); err != nil {
				t.Fatal(err)
			}
		}, ErrPlace},
	} {
		dir := t.TempDir()
		if _, err := Capture(dir, text, 1, noon); err != nil {
			t.Fatal(err)
		}
		c.change(t, dir)
		got, _, err := Load(dir, Path(dir))
		if !errors.Is(err, c.want) || got != "" {
			t.Errorf("%s: got %q and %v, want %v", c.name, got, err, c.want)
		}
		if !Unusable(err) {
			t.Errorf("%s: %v does not hold the loop", c.name, err)
		}
	}
}

func TestLoadReadsOnlyTheLoopsOwnFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := Capture(dir, "Add a page.", 1, noon); err != nil {
		t.Fatal(err)
	}
	other := t.TempDir()
	write(t, filepath.Join(other, FileName), "Add a page.")
	for name, path := range map[string]string{
		"another folder":        filepath.Join(other, FileName),
		"another name":          filepath.Join(dir, "other.md"),
		"a folder below":        filepath.Join(dir, "sub", FileName),
		"a relative path":       FileName,
		"no path":               "",
		"a path that climbs up": filepath.Join(dir, "..", filepath.Base(other), FileName),
	} {
		if got, _, err := Load(dir, path); !errors.Is(err, ErrPlace) || got != "" {
			t.Errorf("%s: got %q and %v", name, got, err)
		}
		if Inside(dir, path) {
			t.Errorf("%s counts as inside", name)
		}
	}
	if !Inside(dir, filepath.Join(dir, ".", FileName)) {
		t.Error("the loop's own file does not count as inside")
	}
	if Unusable(errors.New("disk full")) || Unusable(nil) {
		t.Error("an unrelated error holds the loop")
	}
}

func TestHeading(t *testing.T) {
	h := Heading(Record{GoalRevision: 3, Bytes: 11, SHA256: Digest("Add a page.")})
	for _, want := range []string{"revision 3", "11 bytes", Digest("Add a page."), "grants no permission"} {
		if !strings.Contains(h, want) {
			t.Errorf("heading %q lacks %q", h, want)
		}
	}
	if strings.Contains(h, "\n") {
		t.Error("the heading is more than one line")
	}
}

func write(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func remove(t *testing.T, path string) {
	t.Helper()
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
}

func TestCaptureFinishesAHalfWrittenPair(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(Path(dir), []byte("A text left by a capture that did not finish."), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir, Path(dir)); !errors.Is(err, ErrMissing) || !Unusable(err) {
		t.Fatalf("a text without its record was read: %v", err)
	}
	rec, err := Capture(dir, "Add a page.", 1, noon)
	if err != nil {
		t.Fatalf("a capture over a half-written pair: %v", err)
	}
	if got, loaded, err := Load(dir, Path(dir)); err != nil || got != "Add a page." || loaded.SHA256 != rec.SHA256 || loaded.Bytes != rec.Bytes || !loaded.CapturedAt.Equal(rec.CapturedAt) {
		t.Fatalf("after the capture: %q %+v %v", got, loaded, err)
	}
	if _, err := Capture(dir, "Another goal.", 1, noon); !errors.Is(err, ErrExists) {
		t.Fatalf("a finished pair was replaced: %v", err)
	}
	other := t.TempDir()
	if err := os.Mkdir(Path(other), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Capture(other, "Add a page.", 1, noon); !errors.Is(err, ErrPlace) {
		t.Fatalf("a folder in the text's place: %v", err)
	}
	if info, err := os.Lstat(Path(other)); err != nil || !info.IsDir() {
		t.Fatalf("the folder was removed: %v", err)
	}
	third := t.TempDir()
	if err := os.WriteFile(filepath.Join(third, RecordName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Capture(third, "Add a page.", 1, noon); !errors.Is(err, ErrExists) {
		t.Fatalf("a record without its text was replaced: %v", err)
	}
}

func TestRecordFormat(t *testing.T) {
	dir := t.TempDir()
	if _, err := Capture(dir, "Add a page.", 3, noon); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, RecordName))
	if err != nil {
		t.Fatal(err)
	}
	want := "{\n  \"version\": 1,\n  \"sha256\": \"" + Digest("Add a page.") + "\",\n  \"bytes\": 11,\n  \"capturedAt\": \"" + noon.UTC().Format(time.RFC3339) + "\",\n  \"goalRevision\": 3\n}\n"
	if string(b) != want {
		t.Fatalf("the saved record changed shape; a change needs a new version\n got %s\nwant %s", b, want)
	}
	if Version != 1 || FileName != "goal.md" || RecordName != "goal-text.json" {
		t.Fatalf("names or version changed: %d %s %s", Version, FileName, RecordName)
	}
	newer := strings.Replace(want, "\"version\": 1", "\"version\": 2", 1)
	if err := os.WriteFile(filepath.Join(dir, RecordName), []byte(newer), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := Load(dir, Path(dir)); !errors.Is(err, ErrRecord) || !Unusable(err) {
		t.Fatalf("a record from a newer build was read: %v", err)
	}
	if after, _ := os.ReadFile(filepath.Join(dir, RecordName)); string(after) != newer {
		t.Fatal("a record from a newer build was rewritten")
	}
	if text, _ := os.ReadFile(Path(dir)); string(text) != "Add a page." {
		t.Fatal("the text was changed")
	}
}
