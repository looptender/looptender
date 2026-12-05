package control

import (
	"errors"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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
func TestGoalCreateCanonicalAndRelease(t *testing.T) {
	g := newCreationGuardFixture(t)
	dir := t.TempDir()
	spec := GoalSpec{Title: "Example", ObjectiveRefs: []string{"task.md"}, AcceptanceRefs: []string{"task.md"}}
	goal, e := WriteGoalWithCreation(dir, "example-loop", "", spec, g)
	if e != nil || goal == nil || goal.Summary().Revision != 1 || !goalID.MatchString(goal.ID) {
		t.Fatal("canonical create", e)
	}
	loaded, e := LoadGoal(dir)
	if e != nil || loaded.ID != goal.ID || loaded.OwningLoop != "example-loop" {
		t.Fatal("load", e)
	}
	b, e := os.ReadFile(filepath.Join(dir, GoalName))
	if e != nil || b[len(b)-1] != '\n' {
		t.Fatal("canonical newline")
	}
	if _, e := WriteGoalWithCreation(t.TempDir(), "example-loop", "", GoalSpec{}, newCreationGuardFixture(t)); e == nil {
		t.Fatal("invalid spec bypassed")
	}
	if _, e := WriteGoal(dir, "example-loop", "", spec, goal.ID, 1); e != nil {
		t.Fatal("default revision", e)
	}
}
func TestGoalCreateAppearedCleanupRelease(t *testing.T) {
	for _, which := range []string{"appeared", "cleanup", "release"} {
		t.Run(which, func(t *testing.T) {
			g := newCreationGuardFixture(t)
			dir := t.TempDir()
			spec := GoalSpec{Title: "Example", ObjectiveRefs: []string{"task.md"}, AcceptanceRefs: []string{"task.md"}}
			foreign := ""
			if which == "appeared" {
				g.before = func(step snapshot.CreationStep, paths []string) {
					if step == snapshot.BeforePublish {
						foreign = paths[1]
						_ = os.WriteFile(foreign, []byte("sentinel"), 0600)
					}
				}
			}
			if which == "cleanup" {
				g.before = func(step snapshot.CreationStep, paths []string) {
					if step != snapshot.BeforeValidate || len(paths) != 1 || paths[0] != filepath.Join(dir, GoalName) {
						return
					}
					for name := range g.made {
						if strings.HasPrefix(filepath.Base(name), ".wake-policy-") || strings.HasPrefix(filepath.Base(name), ".goal.json-") {
							foreign = name
							_ = os.Rename(name, name+"-own")
							_ = os.WriteFile(name, []byte("sentinel"), 0600)
							break
						}
					}
				}
			}
			release := (*lock.Lock).Release
			if which == "release" {
				release = func(l *lock.Lock) error { _ = l.Release(); return errors.New("private release") }
			}
			goal, e := writeGoal(dir, "example-loop", "", spec, "", 0, g, release, nil)
			if e == nil || goal != nil {
				t.Fatal("failure returned successful goal", e)
			}
			if which == "release" {
				if !g.unknown {
					t.Fatal("release uncertainty lost")
				}
			} else {
				b, e := os.ReadFile(foreign)
				if e != nil || string(b) != "sentinel" {
					t.Fatal("foreign removed")
				}
			}
		})
	}
}
