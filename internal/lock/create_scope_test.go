package lock

import (
	"errors"
	"github.com/looptender/looptender/internal/snapshot"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

type creationGuardFixture struct {
	made    map[string]os.FileInfo
	unknown bool
	before  func(snapshot.CreationStep, []string)
	removal func(string)
}

func (g *creationGuardFixture) Check(s snapshot.CreationStep, p ...string) error {
	if g.before != nil {
		g.before(s, p)
	}
	if g.unknown {
		return snapshot.ErrCreation
	}
	return nil
}
func (g *creationGuardFixture) Created(p string, i os.FileInfo) error      { g.made[p] = i; return nil }
func (g *creationGuardFixture) Written(string, [32]byte, int64) error      { return nil }
func (g *creationGuardFixture) Published(a, b string, i os.FileInfo) error { g.made[b] = i; return nil }
func (g *creationGuardFixture) RetainUnknown(...string)                    { g.unknown = true }
func (g *creationGuardFixture) RemoveCreated(p string) error {
	if g.removal != nil {
		g.removal(p)
	}
	if g.unknown {
		return snapshot.ErrCreation
	}
	i, e := os.Lstat(p)
	if e != nil || g.made[p] == nil || !os.SameFile(i, g.made[p]) {
		return snapshot.ErrCreation
	}
	if e = os.Remove(p); e != nil {
		return snapshot.ErrCreation
	}
	delete(g.made, p)
	return nil
}
func newCreationGuardFixture(t *testing.T) *creationGuardFixture {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native creation unsupported")
	}
	return &creationGuardFixture{made: map[string]os.FileInfo{}}
}
func TestLockCreatedExclusiveAndDefault(t *testing.T) {
	g := newCreationGuardFixture(t)
	dir := t.TempDir()
	path := filepath.Join(dir, Tick+".lock")
	_ = os.WriteFile(path, []byte("foreign"), 0600)
	if _, e := AcquireNamedCreated(dir, Tick, g); e == nil || len(g.made) != 0 {
		t.Fatal("adopted existing lock")
	}
	b, _ := os.ReadFile(path)
	if string(b) != "foreign" {
		t.Fatal("changed existing")
	}
	l, e := AcquireNamed(dir, Tick)
	if e != nil {
		t.Fatal("changed default", e)
	}
	if l.Release() != nil {
		t.Fatal("release")
	}
	if _, e := AcquireNamedCreated(dir, Daemon, g); e == nil {
		t.Fatal("unexpected named lock")
	}
}
func TestLockCreatedFailureAndRelease(t *testing.T) {
	for _, closeFails := range []bool{false, true} {
		g := newCreationGuardFixture(t)
		dir := t.TempDir()
		closed := false
		_, e := acquireNamedCreated(dir, Tick, g, func(*os.File) error { return ErrHeld }, func(f *os.File) error {
			closed = true
			_ = f.Close()
			if closeFails {
				return errors.New("private close")
			}
			return nil
		})
		if e == nil || !closed || len(g.made) != 1 || g.unknown != closeFails {
			t.Fatal("creation/close accounting", e)
		}
	}
	g := newCreationGuardFixture(t)
	dir := t.TempDir()
	l, e := AcquireNamedCreated(dir, Control, g)
	if e != nil {
		t.Fatal(e)
	}
	if len(g.made) != 1 {
		t.Fatal("not recorded")
	}
	if l.Release() != nil {
		t.Fatal("release")
	}
	if e = g.RemoveCreated(filepath.Join(dir, "control.lock")); e != nil {
		t.Fatal("cleanup", e)
	}
}
