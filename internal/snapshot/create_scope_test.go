package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type creationTestGuard struct {
	owned        map[string]os.FileInfo
	unknown      bool
	before       func(CreationStep, []string)
	removeBefore func(string)
}

func (g *creationTestGuard) Check(s CreationStep, p ...string) error {
	if g.before != nil {
		g.before(s, p)
	}
	if g.unknown {
		return ErrCreation
	}
	return nil
}
func (g *creationTestGuard) Created(p string, i os.FileInfo) error      { g.owned[p] = i; return nil }
func (g *creationTestGuard) Written(string, [32]byte, int64) error      { return nil }
func (g *creationTestGuard) Published(a, b string, i os.FileInfo) error { g.owned[b] = i; return nil }
func (g *creationTestGuard) RetainUnknown(...string)                    { g.unknown = true }
func (g *creationTestGuard) RemoveCreated(p string) error {
	if g.removeBefore != nil {
		g.removeBefore(p)
	}
	if g.unknown {
		return ErrCreation
	}
	st, e := os.Lstat(p)
	if e != nil || g.owned[p] == nil || !os.SameFile(st, g.owned[p]) {
		g.unknown = true
		return ErrCreation
	}
	if e = os.Remove(p); e != nil {
		return ErrCreation
	}
	delete(g.owned, p)
	return nil
}
func scopedFixture(t *testing.T) (string, *creationTestGuard) {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("private creation unsupported")
	}
	return filepath.Join(t.TempDir(), "record"), &creationTestGuard{owned: map[string]os.FileInfo{}}
}
func TestCreationScopePublication(t *testing.T) {
	p, g := scopedFixture(t)
	if e := WriteFileNewScoped(p, ".goal.json-*", []byte("complete"), 0600, (*os.File).Sync, g); e != nil {
		t.Fatal(e)
	}
	b, e := os.ReadFile(p)
	if e != nil || string(b) != "complete" || len(g.owned) != 1 {
		t.Fatal("publication identity/membership")
	}
	st, _ := os.Stat(p)
	if !os.SameFile(st, g.owned[p]) {
		t.Fatal("wrong published inode")
	}
}
func TestCreationScopeAppearedFinal(t *testing.T) {
	p, g := scopedFixture(t)
	var identity os.FileInfo
	g.before = func(step CreationStep, paths []string) {
		if step == BeforePublish {
			if e := os.WriteFile(p, []byte("foreign"), 0600); e != nil {
				t.Fatal(e)
			}
			identity, _ = os.Stat(p)
		}
	}
	if e := WriteFileNewScoped(p, ".goal.json-*", []byte("private"), 0600, (*os.File).Sync, g); e == nil {
		t.Fatal("appeared final accepted")
	}
	b, _ := os.ReadFile(p)
	st, _ := os.Stat(p)
	if string(b) != "foreign" || !os.SameFile(st, identity) {
		t.Fatal("appeared final overwritten")
	}
}
func TestCreationScopeCleanupReplacement(t *testing.T) {
	p, g := scopedFixture(t)
	var replacement string
	ops := normalCreationIO()
	ops.write = func(f *os.File, b []byte) error {
		replacement = f.Name()
		_ = os.Rename(replacement, replacement+"-own")
		if e := os.WriteFile(replacement, []byte("foreign"), 0600); e != nil {
			t.Fatal(e)
		}
		return ErrShortWrite
	}
	if e := writeFileNewScoped(p, ".goal.json-*", []byte("private"), 0600, (*os.File).Sync, g, ops); e == nil {
		t.Fatal("cleanup error lost")
	}
	b, e := os.ReadFile(replacement)
	if e != nil || string(b) != "foreign" {
		t.Fatal("foreign cleanup target removed")
	}
}
func TestCreationScopeCloseFlushAndUnknown(t *testing.T) {
	for _, which := range []string{"close", "flush", "write", "link"} {
		t.Run(which, func(t *testing.T) {
			p, g := scopedFixture(t)
			ops := normalCreationIO()
			flush := (*os.File).Sync
			links := 0
			ops.link = func(a, b string) error {
				links++
				if which == "link" {
					_ = os.Link(a, b)
					return errors.New("unknown link result")
				}
				return os.Link(a, b)
			}
			if which == "close" {
				ops.close = func(f *os.File) error { _ = f.Close(); return errors.New("private close") }
			}
			if which == "flush" {
				flush = func(*os.File) error { return errors.New("private flush") }
			}
			if which == "write" {
				ops.write = func(f *os.File, b []byte) error { _, _ = f.Write(b[:1]); return ErrShortWrite }
			}
			e := writeFileNewScoped(p, ".goal.json-*", []byte("private"), 0600, flush, g, ops)
			if e == nil || e.Error() != ErrCreation.Error() {
				t.Fatal("unsanitized/lost failure", e)
			}
			if which == "link" {
				if links != 1 || !g.unknown {
					t.Fatal("unknown replay")
				}
			} else if links != 0 {
				t.Fatal("published failed stage")
			}
			if which == "write" || which == "flush" {
				if len(g.owned) != 0 {
					t.Fatal("known partial not cleaned")
				}
			}
		})
	}
}
func TestCreationScopeExclusiveAndNil(t *testing.T) {
	p, g := scopedFixture(t)
	_ = os.WriteFile(p, []byte("foreign"), 0600)
	if _, e := CreateFileScoped(p, os.O_RDWR, g); e == nil || len(g.owned) != 0 {
		t.Fatal("adopted existing leaf")
	}
	if _, e := CreateFileScoped(p+"nil", os.O_RDWR, nil); e == nil {
		t.Fatal("nil guard")
	}
	if e := WriteFileNewScoped(p+"nil", ".goal.json-*", nil, 0600, (*os.File).Sync, nil); e == nil {
		t.Fatal("nil publish")
	}
}
func TestCreationScopeUnsupported(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Skip("unsupported-platform oracle")
	}
	p := filepath.Join(t.TempDir(), "untouched")
	g := &creationTestGuard{owned: map[string]os.FileInfo{}}
	if _, e := CreateFileScoped(p, os.O_WRONLY, g); e == nil {
		t.Fatal("unsupported creation")
	}
	if _, e := os.Stat(p); !os.IsNotExist(e) {
		t.Fatal("created")
	}
}
