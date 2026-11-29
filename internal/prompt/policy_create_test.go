package prompt

import (
	"errors"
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
func TestPolicyCreateCanonicalAndDefault(t *testing.T) {
	g := newCreationGuardFixture(t)
	p := filepath.Join(t.TempDir(), "prompt.md")
	raw := []byte(GeneratedPrompt("looptender", "example.yaml", "Fictional task"))
	_ = os.WriteFile(p, raw, 0600)
	if e := RecordPolicyWithCreation(p, raw, g); e != nil {
		t.Fatal(e)
	}
	want, e := policyRecordBytes(raw)
	if e != nil {
		t.Fatal(e)
	}
	got, e := os.ReadFile(PolicyRecordPath(p))
	if e != nil || string(got) != string(want) {
		t.Fatal("canonical bytes")
	}
	next := []byte(GeneratedPrompt("looptender", "example.yaml", "Changed fictional task"))
	if e = RecordPolicy(p, next); e != nil {
		t.Fatal("default replacement", e)
	}
	want, _ = policyRecordBytes(next)
	got, _ = os.ReadFile(PolicyRecordPath(p))
	if string(got) != string(want) {
		t.Fatal("default changed")
	}
}
func TestPolicyCreateAppearedAndCleanup(t *testing.T) {
	for _, which := range []string{"appeared", "cleanup"} {
		t.Run(which, func(t *testing.T) {
			g := newCreationGuardFixture(t)
			p := filepath.Join(t.TempDir(), "prompt.md")
			raw := []byte(GeneratedPrompt("looptender", "example.yaml", "Fictional task"))
			_ = os.WriteFile(p, raw, 0600)
			foreign := ""
			if which == "appeared" {
				g.before = func(step snapshot.CreationStep, paths []string) {
					if step == snapshot.BeforePublish {
						foreign = paths[1]
						_ = os.WriteFile(foreign, []byte("sentinel"), 0600)
					}
				}
			} else {
				g.before = func(step snapshot.CreationStep, paths []string) {
					if step != snapshot.BeforeValidate || len(paths) != 1 || paths[0] != PolicyRecordPath(p) {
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
			if e := RecordPolicyWithCreation(p, raw, g); e == nil {
				t.Fatal("inner failure hidden")
			}
			b, e := os.ReadFile(foreign)
			if e != nil || string(b) != "sentinel" {
				t.Fatal("foreign removed")
			}
		})
	}
	if e := RecordPolicyWithCreation("unused", nil, nil); !errors.Is(e, snapshot.ErrCreation) {
		t.Fatal("nil scope")
	}
}
