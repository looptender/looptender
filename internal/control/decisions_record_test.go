//go:build unix

package control

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestObserveDecisionsRecordTable(t *testing.T) {
	dir := t.TempDir()
	plain := filepath.Join(dir, "decisions.md")
	os.WriteFile(plain, []byte("2030-01-02 · scope · fictional\n"), 0o600)
	link := filepath.Join(dir, "link.md")
	os.Symlink(plain, link)
	sub := filepath.Join(dir, "folder")
	os.Mkdir(sub, 0o700)
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	os.MkdirAll(filepath.Join(repo, "notes"), 0o700)
	inRepo := filepath.Join(repo, "notes", "decisions.md")
	os.WriteFile(inRepo, nil, 0o600)
	linked := filepath.Join(dir, "linked")
	os.Mkdir(linked, 0o700)
	os.WriteFile(filepath.Join(linked, ".git"), []byte("gitdir: /fictional\n"), 0o600)
	inLinked := filepath.Join(linked, "decisions.md")
	os.WriteFile(inLinked, nil, 0o600)
	for _, c := range []struct {
		name, path, state string
	}{
		{"present", plain, DecisionsRecordPresent},
		{"missing", filepath.Join(dir, "absent.md"), DecisionsRecordMissing},
		{"symbolic link", link, DecisionsRecordUnsupported},
		{"directory", sub, DecisionsRecordUnsupported},
		{"inside a repository", inRepo, DecisionsRecordUnsupported},
		{"inside a linked worktree", inLinked, DecisionsRecordUnsupported},
		{"relative", "decisions.md", DecisionsRecordUnsupported},
		{"unclean", dir + "/folder/../decisions.md", DecisionsRecordUnsupported},
	} {
		t.Run(c.name, func(t *testing.T) {
			o := ObserveDecisionsRecord(c.path)
			if o.State != c.state {
				t.Fatalf("state %q, want %q (%s)", o.State, c.state, o.Reason)
			}
			if c.state == DecisionsRecordUnsupported && o.Reason == "" {
				t.Fatal("unsupported without a reason")
			}
		})
	}
}

// An observation is lstat calls only: a record nobody can open is still
// seen as present, and nothing but lstat is reached.
func TestObserveDecisionsRecordNeverOpens(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "decisions.md")
	os.WriteFile(path, []byte("fictional private decision text"), 0o000)
	var calls []string
	previous := decisionsLstat
	decisionsLstat = func(p string) (os.FileInfo, error) { calls = append(calls, p); return previous(p) }
	t.Cleanup(func() { decisionsLstat = previous })
	o := ObserveDecisionsRecord(path)
	if o.State != DecisionsRecordPresent || o.Stamp.Size != int64(len("fictional private decision text")) {
		t.Fatalf("unreadable record: %+v", o)
	}
	if len(calls) == 0 || calls[0] != path {
		t.Fatalf("lstat calls: %v", calls)
	}
	if _, err := os.ReadFile(path); err == nil && os.Geteuid() != 0 {
		t.Fatal("fixture should not be readable")
	}
}

func TestDecisionsRecordUnchangedAndRoundTrip(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "decisions.md")
	os.WriteFile(path, nil, 0o600)
	base := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(path, base, base)
	o := ObserveDecisionsRecord(path)
	r := DecisionsRecord{Path: path, By: "person", NamedAt: base, Baseline: o.Stamp}
	if !r.Unchanged(o) {
		t.Fatal("just named: should be unchanged")
	}
	os.WriteFile(path, []byte("2030-01-03 entry\n"), 0o600)
	if r.Unchanged(ObserveDecisionsRecord(path)) {
		t.Fatal("size changed: should be changed")
	}
	os.WriteFile(path, nil, 0o600)
	later := base.Add(time.Hour)
	os.Chtimes(path, later, later)
	if r.Unchanged(ObserveDecisionsRecord(path)) {
		t.Fatal("time changed: should be changed")
	}
	if r.Unchanged(DecisionsRecordObservation{State: DecisionsRecordMissing}) {
		t.Fatal("missing is never unchanged")
	}

	state := t.TempDir()
	if got, err := LoadDecisionsRecord(state); got != nil || err != nil {
		t.Fatalf("none: %v %v", got, err)
	}
	if err := SaveDecisionsRecord(state, r); err != nil {
		t.Fatal(err)
	}
	got, err := LoadDecisionsRecord(state)
	if err != nil || got.Path != path || got.Version != 1 || !got.Baseline.ModTime.Equal(r.Baseline.ModTime) {
		t.Fatalf("round trip: %+v %v", got, err)
	}
	if info, _ := os.Stat(filepath.Join(state, DecisionsRecordFileName)); info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode())
	}
	if err := SaveDecisionsRecord(state, DecisionsRecord{Path: "relative.md", By: "person", NamedAt: base, Baseline: o.Stamp}); err == nil {
		t.Fatal("relative path saved")
	}
	os.WriteFile(filepath.Join(state, DecisionsRecordFileName), []byte(`{"version":2}`), 0o600)
	if _, err := LoadDecisionsRecord(state); err != ErrDecisionsRecordUnreadable {
		t.Fatalf("unknown version: %v", err)
	}
	if err := ClearDecisionsRecord(state); err != nil || ClearDecisionsRecord(state) != nil {
		t.Fatal("clear")
	}
	if _, err := os.Stat(path); err != nil {
		t.Fatal("clearing the reference touched the record")
	}
}
