package accounts

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func installedClaude(t *testing.T) (home, versions, launcher string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix launcher layout")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home = filepath.Join(root, "home")
	versions = filepath.Join(home, ".local", "share", "claude", "versions")
	launcher = filepath.Join(home, ".local", "bin", "claude")
	for _, d := range []string{versions, filepath.Dir(launcher)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return home, versions, launcher
}

func point(t *testing.T, launcher, target string) {
	t.Helper()
	if err := os.WriteFile(target, []byte("fictional"), 0o700); err != nil {
		t.Fatal(err)
	}
	next := launcher + ".next"
	if err := os.Symlink(target, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, launcher); err != nil {
		t.Fatal(err)
	}
}

func TestProgramPathFollowsTheClaudeLauncher(t *testing.T) {
	home, versions, launcher := installedClaude(t)
	current := filepath.Join(versions, "2.1.341")
	point(t, launcher, current)
	pruned := filepath.Join(versions, "2.1.326")
	older := filepath.Join(versions, "2.1.334")
	if err := os.WriteFile(older, []byte("fictional"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		e    Entry
		want string
	}{
		"launcher":                                        {Entry{Provider: "claude-code", CLI: launcher}, current},
		"pruned version in the installed layout":          {Entry{Provider: "claude-code", CLI: pruned}, current},
		"current version in the installed layout":         {Entry{Provider: "claude-code", CLI: current}, current},
		"an older version that still exists stays pinned": {Entry{Provider: "claude-code", CLI: older}, older},
		"other provider":                                  {Entry{Provider: "codex", CLI: launcher}, launcher},
		"elsewhere":                                       {Entry{Provider: "claude-code", CLI: filepath.Join(home, "versions", "2.1.326")}, filepath.Join(home, "versions", "2.1.326")},
	} {
		if got := ProgramPath(tc.e); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if ProgramMissing(Entry{Provider: "claude-code", CLI: pruned}) {
		t.Error("a pruned version reported missing while the launcher names a build")
	}
	other := filepath.Join(home, "other")
	if err := os.Mkdir(other, 0o700); err != nil {
		t.Fatal(err)
	}
	point(t, launcher, filepath.Join(other, "claude-elsewhere"))
	if got := ProgramPath(Entry{Provider: "claude-code", CLI: pruned}); got != pruned {
		t.Errorf("a launcher outside the versions directory adopted for a versioned selection: %q", got)
	}
	if !ProgramMissing(Entry{Provider: "claude-code", CLI: pruned}) {
		t.Error("pruned version not reported missing")
	}
	if err := os.Remove(filepath.Join(other, "claude-elsewhere")); err != nil {
		t.Fatal(err)
	}
	if !ProgramMissing(Entry{Provider: "claude-code", CLI: launcher}) {
		t.Error("a launcher to nothing not reported missing")
	}
}

func TestClaudeLauncherTargetIsNarrow(t *testing.T) {
	home, versions, launcher := installedClaude(t)
	current := filepath.Join(versions, "2.1.341")
	point(t, launcher, current)
	beta := filepath.Join(filepath.Dir(launcher), "claude-beta")
	if err := os.Symlink(current, beta); err != nil {
		t.Fatal(err)
	}
	linked := filepath.Join(home, "linked-bin")
	if err := os.Symlink(filepath.Dir(launcher), linked); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{current, beta, filepath.Join(linked, "claude"), filepath.Join(home, "absent", "claude")} {
		if got, ok := ClaudeLauncherTarget(path); ok {
			t.Errorf("%s treated as a launcher: %q", path, got)
		}
	}
}

func TestProgramPathClaudeBundle(t *testing.T) {
	_, versions, launcher := installedClaude(t)
	path := filepath.Join(versions, "bundles", "2.1.354@example", "claude.app", "Contents", "MacOS", "claude")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(versions, "2.1.354")
	point(t, current, path)
	if err := os.Symlink(current, launcher); err != nil {
		t.Fatal(err)
	}
	for _, cli := range []string{launcher, current, filepath.Join(versions, "2.1.326")} {
		if got := ProgramPath(Entry{CLI: cli, Provider: "claude-code"}); got != path {
			t.Fatalf("wrong program %q", got)
		}
	}
}

func TestClaudeProgramVersion(t *testing.T) {
	bundles := filepath.Join("example", "versions", "bundles")
	program := filepath.Join("claude.app", "Contents", "MacOS", "claude")
	for path, want := range map[string]string{
		filepath.Join("example", "versions", "2.1.341"):                                        "2.1.341",
		filepath.Join(bundles, "2.1.354@example.1a2b", program):                                "2.1.354",
		filepath.Join(bundles, "2.1.354", program):                                             "2.1.354",
		filepath.Join(bundles, "2.1@example", program):                                         "",
		filepath.Join(bundles, "example", program):                                             "",
		filepath.Join(bundles, "2.1.354@example", "other.app", "Contents", "MacOS", "claude"):  "",
		filepath.Join(bundles, "2.1.354@example", "claude.app", "Contents", "other", "claude"): "",
		filepath.Join("example", "bin", "claude"):                                              "",
		"": "",
	} {
		if got := ClaudeProgramVersion(path); got != want {
			t.Errorf("%q: %q, want %q", path, got, want)
		}
	}
}

func TestClaudeBundleElsewhereIsNotFollowed(t *testing.T) {
	home, versions, launcher := installedClaude(t)
	path := filepath.Join(home, "elsewhere", "2.1.354@example", "claude.app", "Contents", "MacOS", "claude")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	point(t, launcher, path)
	gone := filepath.Join(versions, "2.1.326")
	if got := ProgramPath(Entry{CLI: gone, Provider: "claude-code"}); got != gone {
		t.Fatalf("followed %q", got)
	}
}

func claudeBundleAt(t *testing.T, versions, folder string) string {
	t.Helper()
	path := filepath.Join(versions, "bundles", folder, "claude.app", "Contents", "MacOS", "claude")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestARecordedClaudeBundleFollowsTheLauncherOnceItIsGone(t *testing.T) {
	_, versions, launcher := installedClaude(t)
	recorded := claudeBundleAt(t, versions, "2.1.354@example")
	point(t, launcher, recorded)
	e := Entry{Provider: "claude-code", CLI: recorded}
	next := claudeBundleAt(t, versions, "2.1.360@example")
	point(t, launcher, next)
	if got := ProgramPath(e); got != recorded {
		t.Fatalf("an installed version was replaced by %q", got)
	}
	if err := os.RemoveAll(filepath.Join(versions, "bundles", "2.1.354@example")); err != nil {
		t.Fatal(err)
	}
	if got := ProgramPath(e); got != next || ProgramMissing(e) {
		t.Fatalf("followed %q, missing %v", got, ProgramMissing(e))
	}
	single := filepath.Join(versions, "2.1.361")
	point(t, launcher, single)
	if got := ProgramPath(e); got != single {
		t.Fatalf("a single file in the same folder: followed %q", got)
	}
	if err := os.Remove(launcher); err != nil {
		t.Fatal(err)
	}
	if got := ProgramPath(e); got != recorded || !ProgramMissing(e) {
		t.Fatalf("without a launcher: followed %q", got)
	}
}

func TestARecordedClaudeBundleFollowsOnlyItsOwnInstall(t *testing.T) {
	home, versions, launcher := installedClaude(t)
	current := claudeBundleAt(t, versions, "2.1.360@example")
	point(t, launcher, current)
	other := filepath.Join(home, "other", ".local", "share", "claude", "versions")
	inner := filepath.Join("2.1.354@example", "claude.app", "Contents", "MacOS", "claude")
	for name, path := range map[string]string{
		"outside the standard layout": filepath.Join(home, "opt", "claude", "versions", "bundles", inner),
		"no bundles folder":           filepath.Join(versions, "other", inner),
		"deeper in the folder":        filepath.Join(versions, "bundles", "old", inner),
		"another program":             filepath.Join(versions, "bundles", "2.1.354@example", "claude.app", "Contents", "MacOS", "other"),
		"an install with no launcher": filepath.Join(other, "bundles", inner),
	} {
		e := Entry{Provider: "claude-code", CLI: path}
		if got := ProgramPath(e); got != path || !ProgramMissing(e) {
			t.Errorf("%s: followed %q", name, got)
		}
	}
	elsewhere := claudeBundleAt(t, other, "2.1.360@example")
	point(t, launcher, elsewhere)
	gone := Entry{Provider: "claude-code", CLI: filepath.Join(versions, "bundles", inner)}
	if got := ProgramPath(gone); got != gone.CLI || !ProgramMissing(gone) {
		t.Errorf("a launcher into another install: followed %q", got)
	}
}
