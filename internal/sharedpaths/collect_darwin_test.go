package sharedpaths

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func fixtureGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("/usr/bin/git", append([]string{"-c", "core.hooksPath=/dev/null", "-c", "protocol.allow=never", "-c", "user.name=Fictional User", "-c", "user.email=fixture@example.com"}, args...)...)
	cmd.Dir = dir
	cmd.Env = []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TZ=UTC", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1"}
	b, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("fixture git %s: %v %s", args[0], e, b)
	}
	return strings.TrimSpace(string(b))
}
func fixtureRepo(t *testing.T) (string, string) {
	t.Helper()
	dir, e := filepath.EvalSymlinks(t.TempDir())
	if e != nil {
		t.Fatal(e)
	}
	fixtureGit(t, dir, "init", "-q", "--initial-branch=main")
	if e = os.WriteFile(filepath.Join(dir, "alpha"), []byte("base\n"), 0600); e != nil {
		t.Fatal(e)
	}
	fixtureGit(t, dir, "add", "alpha")
	fixtureGit(t, dir, "commit", "-qm", "fixture base")
	return dir, fixtureGit(t, dir, "rev-parse", "HEAD")
}

type inventoryEntry struct {
	Mode       fs.FileMode
	Size       int64
	Mtime      int64
	Hash, Link string
}

func fixtureInventory(t *testing.T, root string) map[string]inventoryEntry {
	t.Helper()
	out := map[string]inventoryEntry{}
	e := filepath.WalkDir(root, func(p string, d fs.DirEntry, e error) error {
		if e != nil {
			return e
		}
		info, e := os.Lstat(p)
		if e != nil {
			return e
		}
		rel, e := filepath.Rel(root, p)
		if e != nil {
			return e
		}
		row := inventoryEntry{Mode: info.Mode(), Size: info.Size(), Mtime: info.ModTime().UnixNano()}
		if info.Mode().IsRegular() {
			raw, e := os.ReadFile(p)
			if e != nil {
				return e
			}
			sum := sha256.Sum256(raw)
			row.Hash = hex.EncodeToString(sum[:])
		} else if info.Mode()&os.ModeSymlink != 0 {
			row.Link, e = os.Readlink(p)
			if e != nil {
				return e
			}
		}
		out[rel] = row
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	return out
}
func fixtureCollect(t *testing.T, root, base string, members ...string) ([]memberPaths, error) {
	t.Helper()
	in := make([]memberInput, len(members))
	for i, p := range members {
		in[i] = memberInput{path: p}
	}
	return collectRepositories(context.Background(), budget{end: time.Now().Add(20 * time.Second), now: time.Now}, []repositoryInput{{root: root, base: base}}, in)
}
func TestSharedPathsNativeNetAndOriginalInventory(t *testing.T) {
	tests := []struct {
		name   string
		change func(*testing.T, string)
		want   []string
	}{
		{"clean", func(*testing.T, string) {}, nil},
		{"committed", func(t *testing.T, r string) {
			if e := os.WriteFile(filepath.Join(r, "alpha"), []byte("new!\n"), 0600); e != nil {
				t.Fatal(e)
			}
			fixtureGit(t, r, "add", "alpha")
			fixtureGit(t, r, "commit", "-qm", "fixture change")
		}, []string{"alpha"}},
		{"committed cancellation", func(t *testing.T, r string) {
			_ = os.WriteFile(filepath.Join(r, "alpha"), []byte("new!\n"), 0600)
			fixtureGit(t, r, "add", "alpha")
			fixtureGit(t, r, "commit", "-qm", "fixture change")
			_ = os.WriteFile(filepath.Join(r, "alpha"), []byte("base\n"), 0600)
		}, nil},
		{"staged cancellation", func(t *testing.T, r string) {
			_ = os.WriteFile(filepath.Join(r, "alpha"), []byte("new!\n"), 0600)
			fixtureGit(t, r, "add", "alpha")
			_ = os.WriteFile(filepath.Join(r, "alpha"), []byte("base\n"), 0600)
		}, nil},
		{"untracked exclusion", func(t *testing.T, r string) { _ = os.WriteFile(filepath.Join(r, "untracked"), []byte("new\n"), 0600) }, nil},
		{"tracked Unicode", func(t *testing.T, r string) {
			_ = os.WriteFile(filepath.Join(r, "é試験\n\t"), []byte("new\n"), 0600)
			fixtureGit(t, r, "add", "--", "é試験\n\t")
		}, []string{"é試験\n\t"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r, base := fixtureRepo(t)
			tt.change(t, r)
			before := fixtureInventory(t, r)
			out, e := fixtureCollect(t, r, base, r)
			after := fixtureInventory(t, r)
			if !reflect.DeepEqual(before, after) {
				a, _ := json.Marshal(before)
				b, _ := json.Marshal(after)
				t.Fatalf("original inventory changed before=%s after=%s", a, b)
			}
			if e != nil {
				t.Logf("collector refusal: %v", e)
				// Identity context only: a matching build does not explain every
				// collector refusal. Do not substitute PATH's checkout Git.
				t.Logf("diagnostic /usr/bin/git --version=%.128q (at most 128 runes)", fixtureGit(t, r, "--version"))
				t.Fatal(e)
			}
			var got []string
			for p := range out[0].paths {
				got = append(got, p)
			}
			sort.Strings(got)
			if !reflect.DeepEqual(got, tt.want) {
				t.Fatalf("paths %q want %q", got, tt.want)
			}
		})
	}
}
func TestSharedPathsNativeRefusals(t *testing.T) {
	for _, tt := range []struct {
		name   string
		change func(*testing.T, string)
	}{
		{"worktree attributes", func(t *testing.T, r string) {
			_ = os.WriteFile(filepath.Join(r, ".gitattributes"), []byte("* text\n"), 0600)
		}},
		{"symlink attributes", func(t *testing.T, r string) {
			if e := os.Symlink("missing", filepath.Join(r, ".gitattributes")); e != nil {
				t.Fatal(e)
			}
		}},
		{"helper config", func(t *testing.T, r string) { fixtureGit(t, r, "config", "filter.fixture.clean", "/fictional/helper") }},
		{"masked index", func(t *testing.T, r string) { fixtureGit(t, r, "update-index", "--assume-unchanged", "alpha") }},
		{"split index", func(t *testing.T, r string) { fixtureGit(t, r, "update-index", "--split-index") }},
		{"index lock", func(t *testing.T, r string) { _ = os.WriteFile(filepath.Join(r, ".git/index.lock"), nil, 0600) }},
		{"detached HEAD", func(t *testing.T, r string) { fixtureGit(t, r, "checkout", "--detach", "-q") }},
	} {
		t.Run(tt.name, func(t *testing.T) {
			r, base := fixtureRepo(t)
			tt.change(t, r)
			before := fixtureInventory(t, r)
			out, e := fixtureCollect(t, r, base, r)
			if e == nil || out != nil {
				t.Fatal("expected refusal")
			}
			if !reflect.DeepEqual(before, fixtureInventory(t, r)) {
				t.Fatal("refusal modified original")
			}
		})
	}
}

func TestSharedPathsNativeAdmissionStages(t *testing.T) {
	r, _ := fixtureRepo(t)
	b := budget{end: time.Now().Add(20 * time.Second), now: time.Now}
	a := newAcquisition(b)
	repo, e := a.associate(r)
	if e != nil {
		t.Fatal("associate", e)
	}
	if _, e = a.associate(r); e != nil {
		t.Fatal("repeat association", e)
	}
	s, e := newScratch(a, []string{repo.work, repo.admin, repo.common})
	if e != nil {
		t.Fatal("scratch", e)
	}
	defer func() {
		if e := s.cleanup(); e != nil {
			t.Error("cleanup", e)
		}
	}()
	if e = s.create("empty", nil, nil); e != nil {
		t.Fatal("create", e)
	}
	for _, n := range []string{"hooks", "parser"} {
		if e = s.mkdir(n); e != nil {
			t.Fatal("mkdir", e)
		}
		if e = s.empty(n); e != nil {
			t.Fatal("empty", e)
		}
	}
	program, e := acquireGuardianExecutable()
	if e != nil {
		t.Fatal(e)
	}
	defer program.close()
	g := gitSession{program: program, s: s, b: b, ctx: context.Background(), settled: true}
	result, e := g.run(nil, "", "--version")
	if e != nil || result.code != 0 {
		t.Fatalf("version result=%+v err=%v hooks=%v parser=%v empty=%v", result, e, s.empty("hooks"), s.empty("parser"), s.verify("empty", nil))
	}
	t.Logf("native version %q", result.out)
	raw, e := a.read(filepath.Join(repo.common, "config"), maxConfig)
	if e != nil {
		t.Fatal("config acquisition", e)
	}
	if e = s.create("config-0", raw, nil); e != nil {
		t.Fatal("config snapshot", e)
	}
	result, e = g.run(nil, "", "config", "--file", filepath.Join(s.path, "config-0"), "--no-includes", "--null", "--list")
	if e != nil || result.code != 0 || configPolicy(result.out) != nil {
		t.Fatalf("config policy %q err=%v code=%d", result.out, e, result.code)
	}
	raw, e = a.read(filepath.Join(repo.admin, "index"), maxIndex)
	if e != nil {
		t.Fatal("index read", e)
	}
	if _, e = parseIndex(raw); e != nil {
		t.Fatal("index parser", e)
	}
	if e = a.closeBracket(); e != nil {
		t.Fatal("bracket", e)
	}
}
