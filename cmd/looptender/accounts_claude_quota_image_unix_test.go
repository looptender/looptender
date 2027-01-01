//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testexec"
)

func claudeImageFixture(t *testing.T) (source string, checks *[]string) {
	t.Helper()
	t.Setenv("TMPDIR", t.TempDir())
	previous := accountClaudeImages
	accountClaudeImages = &accountClaudeImageCache{}
	t.Cleanup(func() { accountClaudeImages = previous })
	source = filepath.Join(t.TempDir(), "claude-fictional")
	testexec.Script(t, source, "#!/bin/sh\nprintf first\n")
	var seen []string
	accountClaudeSignature = func(_ context.Context, image string) error {
		seen = append(seen, image)
		return nil
	}
	t.Cleanup(func() { accountClaudeSignature = accountClaudeCodesign })
	return source, &seen
}

func TestClaudeReadKeepsOneVerifiedCopy(t *testing.T) {
	source, checks := claudeImageFixture(t)
	ctx := context.Background()
	first, err := accountClaudeImages.admitted(ctx, source)
	if err != nil || len(*checks) != 1 || (*checks)[0] != first {
		t.Fatalf("first read: %q %v %q", first, err, *checks)
	}
	if !strings.HasPrefix(first, accountClaudeImageRoot()+string(filepath.Separator)) {
		t.Fatalf("copy outside the private directory: %q", first)
	}
	info, err := os.Stat(first)
	if err != nil || info.Mode().Perm() != 0500 {
		t.Fatalf("copy mode: %v %v", info, err)
	}
	for _, dir := range []string{filepath.Dir(first), accountClaudeImageRoot()} {
		if info, err := os.Stat(dir); err != nil || info.Mode().Perm() != 0700 {
			t.Fatalf("directory mode %s: %v %v", dir, info, err)
		}
	}
	before, _ := os.Stat(first)
	again, err := accountClaudeImages.admitted(ctx, source)
	if err != nil || again != first || len(*checks) != 1 {
		t.Fatalf("unchanged program verified again: %q %v %d", again, err, len(*checks))
	}
	accountClaudeImages = &accountClaudeImageCache{}
	other, err := accountClaudeImages.admitted(ctx, source)
	after, _ := os.Stat(first)
	if err != nil || other != first || len(*checks) != 2 || !os.SameFile(before, after) {
		t.Fatalf("another process must verify the kept copy itself, without copying it again: %q %v %d", other, err, len(*checks))
	}
	testexec.Script(t, source, "#!/bin/sh\nprintf second\n")
	updated, err := accountClaudeImages.admitted(ctx, source)
	if err != nil || updated == first || len(*checks) != 3 {
		t.Fatalf("an updated program was not verified: %q %v %d", updated, err, len(*checks))
	}
}

func TestClaudeReadRefusesAChangedCopy(t *testing.T) {
	source, checks := claudeImageFixture(t)
	ctx := context.Background()
	image, err := accountClaudeImages.admitted(ctx, source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(image, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(image, []byte("#!/bin/sh\nprintf substituted\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(image, 0500); err != nil {
		t.Fatal(err)
	}
	if got, err := accountClaudeImages.admitted(ctx, source); err == nil || err.Error() != "unverified_cli" || got != "" {
		t.Fatalf("a changed copy was admitted: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Dir(image)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a changed copy was kept")
	}
	if len(*checks) != 1 {
		t.Fatalf("a changed copy reached the signature check: %d", len(*checks))
	}
	again, err := accountClaudeImages.admitted(ctx, source)
	if err != nil || again != image || len(*checks) != 2 {
		t.Fatalf("a fresh copy was not made and verified: %q %v %d", again, err, len(*checks))
	}
	raw, err := os.ReadFile(again)
	if err != nil || !strings.Contains(string(raw), "printf first") {
		t.Fatalf("fresh copy content: %q %v", raw, err)
	}
}

func TestClaudeReadNeverKeepsAnUnsignedCopy(t *testing.T) {
	source, _ := claudeImageFixture(t)
	calls := 0
	accountClaudeSignature = func(context.Context, string) error {
		calls++
		return errors.New("unverified_cli")
	}
	for i := 0; i < 2; i++ {
		if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" {
			t.Fatalf("an unsigned program was admitted: %q", got)
		}
	}
	if calls != 2 {
		t.Fatalf("a refusal was remembered as a pass or skipped: %d checks", calls)
	}
	entries, err := os.ReadDir(accountClaudeImageRoot())
	if err != nil || len(entries) != 0 {
		t.Fatalf("an unsigned copy was kept: %v %v", entries, err)
	}
}

func TestClaudeReadRefusesAnUnsafeDirectory(t *testing.T) {
	source, checks := claudeImageFixture(t)
	if err := os.Mkdir(accountClaudeImageRoot(), 0755); err != nil {
		t.Fatal(err)
	}
	if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" || len(*checks) != 0 {
		t.Fatalf("a shared directory was used: %q %v", got, err)
	}
	if err := os.Remove(accountClaudeImageRoot()); err != nil {
		t.Fatal(err)
	}
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, accountClaudeImageRoot()); err != nil {
		t.Fatal(err)
	}
	if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" {
		t.Fatalf("a linked directory was used: %q %v", got, err)
	}
	link := filepath.Join(t.TempDir(), "claude-link")
	if err := os.Symlink(source, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(accountClaudeImageRoot()); err != nil {
		t.Fatal(err)
	}
	if got, err := accountClaudeImages.admitted(context.Background(), link); err == nil || got != "" {
		t.Fatalf("a final symlink was followed: %q %v", got, err)
	}
}

func TestClaudeReadPrunesUnusedCopies(t *testing.T) {
	source, _ := claudeImageFixture(t)
	root := accountClaudeImageRoot()
	if err := os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for _, name := range []string{"stale-build", accountClaudeImageStaging + "stale", "recent-build"} {
		path := filepath.Join(root, name)
		if err := os.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		if name != "recent-build" {
			if err := os.Chtimes(path, old, old); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, err := accountClaudeImages.admitted(context.Background(), source); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if len(names) != 2 || !strings.Contains(strings.Join(names, " "), "recent-build") {
		t.Fatalf("kept %v", names)
	}
}

func TestClaudeReadRefusesACopySwappedBeforeOrAfterLaunch(t *testing.T) {
	source, checks := claudeImageFixture(t)
	ctx := context.Background()
	image, unchanged, used, err := accountClaudeImages.verified(ctx, source)
	if err != nil || unchanged() != nil {
		t.Fatalf("verified copy: %v", err)
	}
	used()
	other := filepath.Join(filepath.Dir(image), "other")
	if err := os.WriteFile(other, []byte("#!/bin/sh\nprintf first\n"), 0500); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, image); err != nil {
		t.Fatal(err)
	}
	if err := unchanged(); err == nil || err.Error() != "unverified_cli" {
		t.Fatalf("a copy replaced after the check was accepted: %v", err)
	}
	if _, _, _, err := accountClaudeImages.verified(ctx, source); err == nil || len(*checks) != 1 {
		t.Fatalf("a replaced copy was trusted: %v %d", err, len(*checks))
	}
	if _, _, _, err := accountClaudeImages.verified(ctx, source); err != nil || len(*checks) != 2 {
		t.Fatalf("a fresh copy was not made and checked: %v %d", err, len(*checks))
	}

	dir := t.TempDir()
	log := filepath.Join(dir, "received")
	script := filepath.Join(dir, "claude-fixture")
	testexec.Script(t, script, "#!/bin/sh\nwhile IFS= read -r line; do printf '%s\\n' \"$line\" >> '"+log+"'; done\n")
	calls := 0
	raw, err := accountClaudeQuotaProcessChecked(ctx, script, nil, dir, func() error {
		calls++
		if calls == 2 {
			return errors.New("unverified_cli")
		}
		return nil
	})
	if raw != nil || err == nil || err.Error() != "unverified_cli" || calls != 2 {
		t.Fatalf("a launch whose program changed was used: %q %v %d", raw, err, calls)
	}
	if got, _ := os.ReadFile(log); len(got) != 0 {
		t.Fatalf("the launched program received a request: %q", got)
	}
}

func TestClaudeReadRefusesASwapDuringTheSignatureCheck(t *testing.T) {
	source, _ := claudeImageFixture(t)
	accountClaudeSignature = func(_ context.Context, image string) error {
		aside := image + ".aside"
		if err := os.Rename(image, aside); err != nil {
			return err
		}
		return os.Rename(aside, image)
	}
	if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" {
		t.Fatalf("a copy moved during its signature check was admitted: %q", got)
	}
}

func TestClaudeReadRefusesAHardLinkAfterTrust(t *testing.T) {
	source, checks := claudeImageFixture(t)
	image, err := accountClaudeImages.admitted(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Link(image, filepath.Join(t.TempDir(), "linked")); err != nil {
		t.Skip("hard links unavailable here")
	}
	if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" || len(*checks) != 1 {
		t.Fatalf("a hard-linked copy was used: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Dir(image)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a hard-linked copy was kept")
	}
}

func TestClaudeReadRefusesAKeptCopyWithTheWrongMode(t *testing.T) {
	source, checks := claudeImageFixture(t)
	image, err := accountClaudeImages.admitted(context.Background(), source)
	if err != nil {
		t.Fatal(err)
	}
	accountClaudeImages = &accountClaudeImageCache{}
	if err := os.Chmod(image, 0700); err != nil {
		t.Fatal(err)
	}
	if got, err := accountClaudeImages.admitted(context.Background(), source); err == nil || got != "" || len(*checks) != 1 {
		t.Fatalf("a writable kept copy was used: %q %v", got, err)
	}
	if _, err := os.Stat(filepath.Dir(image)); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("a writable kept copy was kept")
	}
}

func TestClaudeCopyDirectoryAvoidsTheSharedTemporaryDirectory(t *testing.T) {
	home := t.TempDir()
	t.Setenv("TMPDIR", "")
	t.Setenv("HOME", home)
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	root := accountClaudeImageRoot()
	if !strings.HasPrefix(root, home+string(filepath.Separator)) {
		t.Fatalf("without TMPDIR the copies go to %q, not the user's cache", root)
	}
	if err := accountClaudePrivateRoot(root); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("root %v %v", info, err)
	}
	private := t.TempDir()
	t.Setenv("TMPDIR", private)
	if got := accountClaudeImageRoot(); filepath.Dir(got) != private {
		t.Fatalf("with TMPDIR the copies go to %q", got)
	}
}

const fixtureProgram = "claude.app/Contents/MacOS/claude"

var fixtureFiles = []string{fixtureProgram, "claude.app/Contents/Info.plist", "claude.app/Contents/CodeResources", "claude.app/Contents/_CodeSignature/CodeResources"}

func claudeBundleFixture(t *testing.T) (string, *[]string) {
	t.Helper()
	_, checks := claudeImageFixture(t)
	parent := t.TempDir()
	for _, name := range []string{"claude.app", "claude.app/Contents", "claude.app/Contents/MacOS", "claude.app/Contents/_CodeSignature"} {
		if err := os.Mkdir(filepath.Join(parent, name), 0755); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range fixtureFiles {
		if err := os.WriteFile(filepath.Join(parent, name), []byte("example "+name), 0644); err != nil {
			t.Fatal(err)
		}
	}
	return parent, checks
}

func TestClaudeReadAppBundle(t *testing.T) {
	for _, kind := range []string{"unchanged", "changed", "link", "missing", "shared", "extra", "oversize", "during verification"} {
		t.Run(kind, func(t *testing.T) {
			parent, checks := claudeBundleFixture(t)
			src := filepath.Join(parent, fixtureProgram)
			plist := filepath.Join(parent, "claude.app/Contents/Info.plist")
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			switch kind {
			case "link":
				must(os.Remove(plist))
				must(os.Symlink(filepath.Join(t.TempDir(), "outside"), plist))
			case "missing":
				must(os.Remove(plist))
			case "shared":
				must(os.Chmod(filepath.Dir(src), 0777))
			case "extra":
				must(os.WriteFile(filepath.Join(filepath.Dir(src), "other"), []byte("example"), 0600))
			case "oversize":
				must(os.Truncate(src, accountClaudeImageMaxBytes))
			case "during verification":
				accountClaudeSignature = func(_ context.Context, path string) error {
					if strings.HasSuffix(path, ".app") {
						must(os.Remove(filepath.Join(path, "Contents/Info.plist")))
					}
					return nil
				}
			}
			image, unchanged, used, err := accountClaudeImages.verified(context.Background(), src)
			if kind != "unchanged" && kind != "changed" {
				if err == nil || image != "" || len(*checks) != 0 {
					t.Fatalf("unexpected copy %q %v", image, err)
				}
				return
			}
			must(err)
			defer used()
			must(unchanged())
			dir, ok := strings.CutSuffix(image, "/"+fixtureProgram)
			if !ok || image == src || len(*checks) != 2 || (*checks)[0] != filepath.Join(dir, "claude.app") || (*checks)[1] != image {
				t.Fatalf("unexpected checks %v", *checks)
			}
			for _, name := range fixtureFiles {
				raw, err := os.ReadFile(filepath.Join(dir, name))
				must(err)
				if string(raw) != "example "+name {
					t.Fatal(name)
				}
			}
			if kind == "changed" {
				must(os.Remove(filepath.Join(dir, "claude.app/Contents/CodeResources")))
				if unchanged() == nil {
					t.Fatal("changed resources accepted")
				}
				if _, err := accountClaudeImages.admitted(context.Background(), src); err == nil {
					t.Fatal("changed cache accepted")
				}
				return
			}
			again, err := accountClaudeImages.admitted(context.Background(), src)
			if err != nil || again != image || len(*checks) != 2 {
				t.Fatal("copy not reused", err)
			}
		})
	}
}
