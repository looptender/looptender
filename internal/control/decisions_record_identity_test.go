package control

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeIdentity is a FileInfo whose identity is a name chosen by the test.
type fakeIdentity struct{ id string }

func (f fakeIdentity) Name() string       { return f.id }
func (f fakeIdentity) Size() int64        { return 0 }
func (f fakeIdentity) Mode() fs.FileMode  { return fs.ModeDir }
func (f fakeIdentity) ModTime() time.Time { return time.Time{} }
func (f fakeIdentity) IsDir() bool        { return true }
func (f fakeIdentity) Sys() any           { return f.id }

// TestDecisionsRecordUnderIdentity models a case-insensitive volume without
// depending on the one the test runs on: every spelling of a folder has the
// same identity, and only the folders listed exist.
func TestDecisionsRecordUnderIdentity(t *testing.T) {
	sep := string(filepath.Separator)
	root := filepath.Join(sep+"fictional", "Config", "looptender")
	exists := map[string]bool{
		strings.ToLower(filepath.Join(sep+"fictional", "config", "looptender")):       true,
		strings.ToLower(filepath.Join(sep+"fictional", "config", "looptender-notes")): true,
		strings.ToLower(filepath.Join(sep+"fictional", "config")):                     true,
		strings.ToLower(sep + "fictional"):                                            true,
		strings.ToLower(sep):                                                          true,
	}
	prevStat, prevSame, prevResolve := decisionsStat, decisionsSame, decisionsResolve
	t.Cleanup(func() { decisionsStat, decisionsSame, decisionsResolve = prevStat, prevSame, prevResolve })
	decisionsResolve = func(p string) (string, error) { return p, nil }
	decisionsStat = func(p string) (fs.FileInfo, error) {
		id := strings.ToLower(filepath.Clean(p))
		if !exists[id] {
			return nil, fs.ErrNotExist
		}
		return fakeIdentity{id}, nil
	}
	decisionsSame = func(a, b fs.FileInfo) bool { return a.Sys() == b.Sys() }

	for _, c := range []struct {
		path string
		want bool
	}{
		{filepath.Join(sep+"fictional", "Config", "looptender", "routes.yaml"), true},
		{filepath.Join(sep+"fictional", "Config", "LOOPTENDER", "routes.yaml"), true},
		{filepath.Join(sep+"fictional", "CONFIG", "LoopTender", "accounts", "x.md"), true},
		{filepath.Join(sep+"fictional", "Config", "LOOPTENDER"), true},
		{filepath.Join(sep+"fictional", "Config", "LOOPTENDER-notes", "x.md"), false},
		{filepath.Join(sep+"fictional", "Config", "elsewhere", "x.md"), false},
	} {
		if got := DecisionsRecordUnder(c.path, []string{"", root}); got != c.want {
			t.Errorf("%s: got %v, want %v", c.path, got, c.want)
		}
	}
}

// TestDecisionsRecordUnderCaseVariantOnDisk runs where the test's temporary
// volume is case-insensitive, such as the default macOS volume.
func TestDecisionsRecordUnderCaseVariantOnDisk(t *testing.T) {
	dir := resolvedTemp(t)
	root := filepath.Join(dir, "looptender")
	if err := os.Mkdir(root, 0o700); err != nil {
		t.Fatal(err)
	}
	variant := filepath.Join(dir, "LOOPTENDER")
	a, errA := os.Stat(root)
	b, errB := os.Stat(variant)
	if errA != nil || errB != nil || !os.SameFile(a, b) {
		t.Skip("the temporary volume is case-sensitive, so no other spelling names the same folder; TestDecisionsRecordUnderIdentity covers the comparison")
	}
	if !DecisionsRecordUnder(filepath.Join(variant, "routes.yaml"), []string{root}) {
		t.Errorf("case variant of looptender's own directory was not refused")
	}
}

func TestDecisionsRecordUnderSymlinkedParentAndSibling(t *testing.T) {
	dir := resolvedTemp(t)
	root := filepath.Join(dir, "looptender")
	sibling := filepath.Join(dir, "looptender-notes")
	for _, d := range []string{root, sibling} {
		if err := os.Mkdir(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "elsewhere")
	if err := os.Symlink(root, link); err != nil {
		t.Skipf("symbolic links unavailable here: %v", err)
	}
	if !DecisionsRecordUnder(filepath.Join(link, "routes.yaml"), []string{root}) {
		t.Errorf("path through a symbolic link to looptender's own directory was not refused")
	}
	if DecisionsRecordUnder(filepath.Join(sibling, "decisions.md"), []string{root}) {
		t.Errorf("unrelated sibling with a similar name was refused")
	}
}
