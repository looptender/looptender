//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/testexec"
)

func (c claudeInstall) updateBundle(t *testing.T, version, body string) (link, program string) {
	t.Helper()
	parent := filepath.Join(c.versions, "bundles", version+"@example")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range claudeBundleDirs {
		if err := os.Mkdir(filepath.Join(parent, name), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range claudeBundleFiles[1:] {
		if err := os.WriteFile(filepath.Join(parent, name), []byte("example "+name), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	program = filepath.Join(parent, claudeBundleProgram)
	testexec.Script(t, program, body)
	link = filepath.Join(c.versions, version)
	if err := os.Symlink(program, link); err != nil {
		t.Fatal(err)
	}
	next := c.launcher + ".next"
	if err := os.Symlink(link, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, c.launcher); err != nil {
		t.Fatal(err)
	}
	return link, program
}

func (c claudeInstall) removeBundle(t *testing.T, version string) {
	t.Helper()
	if err := errors.Join(os.Remove(filepath.Join(c.versions, version)), os.RemoveAll(filepath.Join(c.versions, "bundles", version+"@example"))); err != nil {
		t.Fatal(err)
	}
}

func TestAnAccountAddedThroughAVersionedPathFollowsTheLauncher(t *testing.T) {
	for _, kind := range []string{"bundle", "single file"} {
		t.Run(kind, func(t *testing.T) {
			c := newClaudeInstall(t)
			var added string
			if kind == "bundle" {
				added, _ = c.updateBundle(t, "2.1.354", "#!/bin/sh\n")
			} else {
				added = c.update(t, "2.1.354", "#!/bin/sh\n")
			}
			dir := filepath.Join(c.root, "catalog")
			var out, errs bytes.Buffer
			if code := accountsCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"add", "--directory", dir, "--provider", "claude-code", "--label", "Example", "--cli", added, "--workdir", c.root}, nil); code != exitOK {
				t.Fatalf("add: %d %s", code, errs.String())
			}
			before, err := accounts.Load(dir)
			if err != nil || len(before.Entries) != 1 {
				t.Fatalf("catalog: %+v %v", before.Entries, err)
			}
			e := before.Entries[0]
			installed := accounts.ProgramPath(e)
			pinned, err := accountQuotaCapture(dir, e.ID, os.Environ())
			if err != nil {
				t.Fatal(err)
			}
			_, next := c.updateBundle(t, "2.1.360", "#!/bin/sh\nexit 0\n")
			if got := accounts.ProgramPath(e); got != installed {
				t.Fatalf("an installed version was replaced by %q", got)
			}
			if kind == "bundle" {
				c.removeBundle(t, "2.1.354")
			} else if err := os.Remove(added); err != nil {
				t.Fatal(err)
			}
			if got := accounts.ProgramPath(e); got != next || accounts.ProgramMissing(e) {
				t.Fatalf("followed %q", got)
			}
			after, err := accountQuotaCapture(dir, e.ID, os.Environ())
			if err != nil || after.Bound != pinned.Bound || pinned.same(after) {
				t.Fatalf("the new build was not followed as a changed program under the same binding: %v", err)
			}
			saved, err := accounts.Load(dir)
			if err != nil || saved.Entries[0].CLI != e.CLI || saved.Entries[0].Revision != e.Revision {
				t.Fatalf("the record was rewritten: %+v %v", saved.Entries, err)
			}
		})
	}
}

func TestAFollowedClaudeBundleRunsOnlyAfterItsSignatureCheck(t *testing.T) {
	c := newClaudeInstall(t)
	_, recorded := c.updateBundle(t, "2.1.354", "#!/bin/sh\n")
	marker := filepath.Join(c.root, "ran")
	c.updateBundle(t, "2.1.360", "#!/bin/sh\nprintf '%s' \"$0\" > '"+marker+"'\n")
	c.removeBundle(t, "2.1.354")
	t.Setenv("TMPDIR", t.TempDir())
	var checked []string
	signed := false
	accountClaudeSignature = func(_ context.Context, image string) error {
		checked = append(checked, image)
		if signed {
			return nil
		}
		return errors.New("unverified_cli")
	}
	t.Cleanup(func() { accountClaudeSignature = accountClaudeCodesign })
	read := func() error {
		_, err := accountClaudeQuotaRead(context.Background(), recorded, nil, c.root)
		return err
	}
	if err := read(); err == nil || err.Error() != "unverified_cli" || len(checked) != 1 {
		t.Fatalf("unsigned build: %v after checking %q", err, checked)
	}
	if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("an unsigned build ran")
	}
	signed, checked = true, nil
	if err := read(); err == nil {
		t.Fatal("a stand-in answered as Claude Code")
	}
	ran, err := os.ReadFile(marker)
	if err != nil || len(checked) != 2 || string(ran) != checked[1] || !strings.HasPrefix(checked[1], accountClaudeImageRoot()+"/") {
		t.Fatalf("ran %q after checking %q: %v", ran, checked, err)
	}
	if err := os.Chmod(filepath.Dir(c.launcher), 0o777); err != nil {
		t.Fatal(err)
	}
	checked = nil
	if err := read(); err == nil || err.Error() != "unverified_cli" || len(checked) != 0 {
		t.Fatalf("a launcher folder others can write to: %v after checking %q", err, checked)
	}
}
