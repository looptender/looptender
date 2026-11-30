//go:build unix

package control

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecisionsRecordSymbolicLinks(t *testing.T) {
	dir := resolvedTemp(t)
	plain := filepath.Join(dir, "decisions.md")
	os.WriteFile(plain, nil, 0o600)
	link := filepath.Join(dir, "link.md")
	os.Symlink(plain, link)
	// The reviewer's probe: a private-looking folder that is a link into a
	// repository.
	repo := filepath.Join(dir, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	os.MkdirAll(filepath.Join(repo, "docs"), 0o700)
	os.WriteFile(filepath.Join(repo, "docs", "decisions.md"), nil, 0o600)
	os.Symlink(filepath.Join(repo, "docs"), filepath.Join(dir, "private-notes"))
	for _, c := range []struct{ name, path, reason string }{
		{"the record is a link", link, "it is a symbolic link"},
		{"a folder is a link into a repository", filepath.Join(dir, "private-notes", "decisions.md"), "a folder on its path is a symbolic link"},
	} {
		if o := ObserveDecisionsRecord(c.path); o.State != DecisionsRecordUnsupported || o.Reason != c.reason && !strings.HasPrefix(o.Reason, c.reason) {
			t.Errorf("%s: %+v", c.name, o)
		}
	}
	if p := DecisionsRecordFolderProblem(filepath.Join(dir, "private-notes")); !strings.Contains(p, "symbolic link") {
		t.Errorf("create in a linked folder: %q", p)
	}
}

// A record nobody may open is still seen as present: an observation needs
// no read. (The static test is what proves no code path opens it.)
func TestDecisionsRecordUnreadableIsPresent(t *testing.T) {
	path := filepath.Join(resolvedTemp(t), "decisions.md")
	os.WriteFile(path, []byte("fictional private decision text"), 0o000)
	if o := ObserveDecisionsRecord(path); o.State != DecisionsRecordPresent || o.Stamp.Size != int64(len("fictional private decision text")) {
		t.Fatalf("unreadable record: %+v", o)
	}
}
