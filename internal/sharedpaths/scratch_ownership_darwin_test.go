package sharedpaths

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

func ownedScratchFixture(t *testing.T) *scratch {
	t.Helper()
	s, err := newScratch(newAcquisition(budget{end: time.Now().Add(20 * time.Second), now: time.Now}), nil)
	if err != nil {
		t.Fatal(err)
	}
	// All substitutions are test-owned; production cleanup must leave them intact.
	t.Cleanup(func() {
		_ = s.close()
		if err := os.RemoveAll(s.path); err != nil {
			t.Error(err)
		}
	})
	return s
}
func TestSharedPathsScratchOwnership(t *testing.T) {
	for _, kind := range []string{"unchanged", "replace-index", "replace-sentinel", "remove-sentinel", "content", "symlink", "hardlink", "extra", "closed-handle"} {
		t.Run(kind, func(t *testing.T) {
			s := ownedScratchFixture(t)
			if s.create("index", []byte("owned bytes"), nil) != nil || s.create("index.lock", nil, nil) != nil {
				t.Fatal("create")
			}
			index := filepath.Join(s.path, "index")
			sentinel := index + ".lock"
			protected := ""
			switch kind {
			case "replace-index", "replace-sentinel":
				protected = index
				raw := []byte("owned bytes")
				if kind == "replace-sentinel" {
					protected = sentinel
					raw = nil
				}
				if err := os.Remove(protected); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(protected, raw, 0600); err != nil {
					t.Fatal(err)
				}
			case "remove-sentinel":
				if err := os.Remove(sentinel); err != nil {
					t.Fatal(err)
				}
			case "content":
				// Restore mtime so the digest, not metadata alone, must catch this.
				old := s.files["index"]
				if err := os.WriteFile(index, []byte("other bytes"), 0600); err != nil {
					t.Fatal(err)
				}
				ts := time.Unix(old.sec, old.nsec)
				if err := os.Chtimes(index, ts, ts); err != nil {
					t.Fatal(err)
				}
				protected = index
			case "symlink":
				if err := os.Remove(sentinel); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink("index", sentinel); err != nil {
					t.Fatal(err)
				}
				protected = sentinel
			case "hardlink":
				if err := os.Link(index, filepath.Join(s.path, "extra-link")); err != nil {
					t.Fatal(err)
				}
				protected = index
			case "extra":
				protected = filepath.Join(s.path, "foreign.lock")
				if err := os.WriteFile(protected, nil, 0600); err != nil {
					t.Fatal(err)
				}
			case "closed-handle":
				if err := s.held["index"].Close(); err != nil {
					t.Fatal(err)
				}
				protected = index
			}
			if kind != "unchanged" && kind != "extra" && s.verifyIndex(index) == nil {
				t.Fatal("changed index pair admitted")
			}
			err := s.cleanup()
			if kind == "unchanged" {
				if err != nil {
					t.Fatal(err)
				}
				if _, err = os.Lstat(s.path); !os.IsNotExist(err) {
					t.Fatal("owned inventory retained", err)
				}
			} else {
				if err == nil {
					t.Fatal("uncertain inventory removed")
				}
				if protected != "" {
					if _, err = os.Lstat(protected); err != nil {
						t.Fatal("unrecognized entry deleted", err)
					}
				}
			}
			for _, f := range s.held {
				if _, err := f.Stat(); err == nil {
					t.Fatal("held descriptor leaked")
				}
			}
		})
	}
}

// This qualifies the pinned Git/sentinel semantics with exact production argv
// and environment, independently of runOwned's unqualified process lifecycle.
// It deliberately does not claim connected collector acceptance.
func TestSharedPathsNativeIndexSentinel(t *testing.T) {
	for _, kind := range []string{"stat-only", "committed-cancel", "staged-cancel", "changed", "racy"} {
		t.Run(kind, func(t *testing.T) {
			root, base := fixtureRepo(t)
			if version := fixtureGit(t, root, "--version"); version != "git version 2.50.1 (Apple Git-155)" {
				t.Fatalf("unqualified Git build: /usr/bin/git --version=%.128q (at most 128 runes)", version)
			}
			file := filepath.Join(root, "alpha")
			write := func(raw string) {
				t.Helper()
				if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "stat-only":
				write("base\n")
				ts := time.Now().Add(-10 * time.Second)
				if err := os.Chtimes(file, ts, ts); err != nil {
					t.Fatal(err)
				}
			case "committed-cancel":
				write("new!\n")
				fixtureGit(t, root, "add", "alpha")
				fixtureGit(t, root, "commit", "-qm", "fixture change")
				write("base\n")
			case "staged-cancel":
				write("new!\n")
				fixtureGit(t, root, "add", "alpha")
				write("base\n")
			case "changed":
				write("new!\n")
			case "racy":
				info, err := os.Stat(file)
				if err != nil {
					t.Fatal(err)
				}
				// Put source index mtime before the cached worktree mtime, then change
				// equal-size content and restore the exact cached worktree timestamp.
				ts := info.ModTime().Add(-time.Second)
				if err = os.Chtimes(filepath.Join(root, ".git", "index"), ts, ts); err != nil {
					t.Fatal(err)
				}
				write("new!\n")
				if err = os.Chtimes(file, info.ModTime(), info.ModTime()); err != nil {
					t.Fatal(err)
				}
			}
			before := fixtureInventory(t, root)
			a := newAcquisition(budget{end: time.Now().Add(20 * time.Second), now: time.Now})
			r, err := a.associate(root)
			if err != nil {
				t.Fatal(err)
			}
			raw, err := a.read(filepath.Join(r.admin, "index"), maxIndex)
			if err != nil {
				t.Fatal(err)
			}
			meta := a.observations[filepath.Join(r.admin, "index")].meta
			s := ownedScratchFixture(t)
			if s.create("empty", nil, nil) != nil || s.mkdir("hooks") != nil || s.mkdir("parser") != nil || s.create("index", raw, &meta) != nil || s.create("index.lock", nil, nil) != nil {
				t.Fatal("prepare scratch")
			}
			index := filepath.Join(s.path, "index")
			args := []string{"diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", base, "--"}
			var first []byte
			for i := 0; i < 2; i++ {
				if s.verifyIndex(index) != nil {
					t.Fatal("before identity")
				}
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				cmd := exec.CommandContext(ctx, "/usr/bin/git", gitArgs(s, &r, args...)...)
				cmd.Dir = s.path
				cmd.Env = protectedEnv(s, index)
				out, err := cmd.Output()
				cancel()
				if err != nil {
					t.Fatal("native semantic command", err)
				}
				if s.verifyIndex(index) != nil {
					t.Fatal("index or sentinel changed")
				}
				if i == 0 {
					first = out
				} else if !bytes.Equal(first, out) {
					t.Fatal("repeated diff changed")
				}
				paths, err := rawPaths(out, nil)
				if err != nil {
					t.Fatal(err)
				}
				want := map[string]struct{}{}
				if kind == "changed" || kind == "racy" {
					want["alpha"] = struct{}{}
				}
				if !reflect.DeepEqual(paths, want) {
					t.Fatalf("paths=%v want=%v", paths, want)
				}
			}
			if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
				t.Fatal("protected repository changed")
			}
			if err = s.cleanup(); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestSharedPathsScratchNeverDeletesReplacement(t *testing.T) {
	s := ownedScratchFixture(t)
	if s.create("index", []byte("same bytes"), nil) != nil {
		t.Fatal("create")
	}
	p := filepath.Join(s.path, "index")
	if err := os.Remove(p); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("same bytes"), 0600); err != nil {
		t.Fatal(err)
	}
	err := s.cleanup()
	if _, e := os.Lstat(p); e != nil {
		t.Fatal("cleanup deleted same-UID replacement", e)
	}
	if err == nil {
		t.Fatal("cleanup accepted substituted inventory")
	}
}

// This intentionally omits the sentinel only in a test-owned scratch copy.
// It must demonstrate publication; otherwise the sentinel positive is weak.
func TestSharedPathsNativeSentinelPublicationControl(t *testing.T) {
	root, base := fixtureRepo(t)
	if version := fixtureGit(t, root, "--version"); version != "git version 2.50.1 (Apple Git-155)" {
		t.Fatalf("unqualified Git build: /usr/bin/git --version=%.128q (at most 128 runes)", version)
	}
	file := filepath.Join(root, "alpha")
	ts := time.Now().Add(-10 * time.Second)
	if err := os.Chtimes(file, ts, ts); err != nil {
		t.Fatal(err)
	}
	before := fixtureInventory(t, root)
	a := newAcquisition(budget{end: time.Now().Add(20 * time.Second), now: time.Now})
	r, err := a.associate(root)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := a.read(filepath.Join(r.admin, "index"), maxIndex)
	if err != nil {
		t.Fatal(err)
	}
	meta := a.observations[filepath.Join(r.admin, "index")].meta
	s := ownedScratchFixture(t)
	if s.create("empty", nil, nil) != nil || s.mkdir("hooks") != nil || s.mkdir("parser") != nil || s.create("index", raw, &meta) != nil {
		t.Fatal("prepare")
	}
	index := filepath.Join(s.path, "index")
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	args := []string{"diff", "--raw", "-z", "--no-abbrev", "--no-ext-diff", "--no-textconv", "--no-renames", "--ignore-submodules=all", base, "--"}
	cmd := exec.CommandContext(ctx, "/usr/bin/git", gitArgs(s, &r, args...)...)
	cmd.Dir = s.path
	cmd.Env = protectedEnv(s, index)
	out, err := cmd.Output()
	if err != nil || len(out) != 0 {
		t.Fatal("stat-only control", err, string(out))
	}
	if s.verifyOwned("index") == nil {
		t.Fatal("omitting sentinel did not cause publication")
	}
	if !reflect.DeepEqual(before, fixtureInventory(t, root)) {
		t.Fatal("original changed")
	}
	if err = s.cleanup(); err == nil {
		t.Fatal("unrecognized Git publication removed")
	}
	if _, err = os.Lstat(index); err != nil {
		t.Fatal("published replacement deleted", err)
	}
}
