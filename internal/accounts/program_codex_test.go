package accounts

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

type codexInstall struct {
	home, standalone, launcher string
}

func installedCodex(t *testing.T) codexInstall {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Unix launcher layout")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := codexInstall{home: root, standalone: filepath.Join(root, ".codex", "packages", "standalone"), launcher: filepath.Join(root, ".local", "bin", "codex")}
	for _, d := range []string{filepath.Join(c.standalone, "releases"), filepath.Dir(c.launcher)} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(filepath.Join(c.standalone, "current", "bin", "codex"), c.launcher); err != nil {
		t.Fatal(err)
	}
	return c
}

func (c codexInstall) release(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("fictional"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func (c codexInstall) update(t *testing.T, release string) string {
	t.Helper()
	dir := filepath.Join(c.standalone, "releases", release)
	path := c.release(t, dir)
	c.point(t, dir)
	return path
}

func (c codexInstall) point(t *testing.T, dir string) {
	t.Helper()
	next := filepath.Join(c.standalone, "current.next")
	if err := os.Symlink(dir, next); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(next, filepath.Join(c.standalone, "current")); err != nil {
		t.Fatal(err)
	}
}

func TestProgramPathFollowsTheStandaloneCodex(t *testing.T) {
	c := installedCodex(t)
	older := c.update(t, "0.173.0-aarch64-apple-darwin")
	current := c.update(t, "0.177.4-aarch64-apple-darwin")
	pruned := filepath.Join(c.standalone, "releases", "0.163.0-aarch64-apple-darwin", "bin", "codex")
	elsewhere := filepath.Join(c.home, "opt", "releases", "0.163.0", "bin", "codex")
	helper := filepath.Join(filepath.Dir(pruned), "codex-exec-server")
	for name, tc := range map[string]struct {
		e    Entry
		want string
	}{
		"launcher":                               {Entry{Provider: "codex", CLI: c.launcher}, current},
		"removed release":                        {Entry{Provider: "codex", CLI: pruned}, current},
		"current release":                        {Entry{Provider: "codex", CLI: current}, current},
		"an older release still installed":       {Entry{Provider: "codex", CLI: older}, older},
		"a removed program outside the layout":   {Entry{Provider: "codex", CLI: elsewhere}, elsewhere},
		"another program of a removed release":   {Entry{Provider: "codex", CLI: helper}, helper},
		"another provider on a removed release":  {Entry{Provider: "claude-code", CLI: pruned}, pruned},
		"another provider on the codex launcher": {Entry{Provider: "antigravity", CLI: c.launcher}, c.launcher},
	} {
		if got := ProgramPath(tc.e); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if ProgramMissing(Entry{Provider: "codex", CLI: pruned}) {
		t.Error("a removed release reported missing while another is current")
	}
}

func TestProgramPathDoesNotFollowCodexOutOfItsLayout(t *testing.T) {
	for name, move := range map[string]func(*testing.T, codexInstall){
		"current names another folder": func(t *testing.T, c codexInstall) {
			dir := filepath.Join(c.home, "elsewhere", "0.177.4")
			c.release(t, dir)
			c.point(t, dir)
		},
		"current names another standalone install": func(t *testing.T, c codexInstall) {
			dir := filepath.Join(c.home, "other", "packages", "standalone", "releases", "0.177.4")
			c.release(t, dir)
			c.point(t, dir)
		},
		"current is a folder": func(t *testing.T, c codexInstall) {
			c.release(t, filepath.Join(c.standalone, "current"))
		},
		"current names a removed release": func(t *testing.T, c codexInstall) {
			c.point(t, filepath.Join(c.standalone, "releases", "0.177.4"))
		},
		"no current": func(*testing.T, codexInstall) {},
	} {
		t.Run(name, func(t *testing.T) {
			c := installedCodex(t)
			pruned := filepath.Join(c.standalone, "releases", "0.163.0-x86_64-unknown-linux-musl", "bin", "codex")
			move(t, c)
			e := Entry{Provider: "codex", CLI: pruned}
			if got := ProgramPath(e); got != pruned || !ProgramMissing(e) {
				t.Fatalf("followed to %q", got)
			}
		})
	}
}

func TestCodexLauncherTargetIsNarrow(t *testing.T) {
	c := installedCodex(t)
	current := c.update(t, "0.177.4-aarch64-apple-darwin")
	if got, ok := CodexLauncherTarget(c.launcher); !ok || got != current {
		t.Fatalf("launcher target %q %v", got, ok)
	}
	bin := filepath.Dir(c.launcher)
	link := func(path, target string) string {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return path
	}
	lookalike := filepath.Join(c.home, "other", "packages", "standalone")
	c.release(t, filepath.Join(lookalike, "releases", "0.177.4"))
	link(filepath.Join(lookalike, "current"), filepath.Join(lookalike, "releases", "0.177.4"))
	packaged := c.release(t, filepath.Join(c.home, "node_modules", "example-codex"))
	for name, path := range map[string]string{
		"a release itself":          current,
		"another name":              link(filepath.Join(bin, "codex-beta"), current),
		"through a linked bin":      filepath.Join(link(filepath.Join(c.home, "linked-bin"), bin), "codex"),
		"through current":           filepath.Join(c.standalone, "current", "bin", "codex"),
		"straight to a release":     link(filepath.Join(c.home, "own-bin", "codex"), current),
		"another link to a release": link(filepath.Join(c.home, "stable-bin", "codex"), filepath.Join(link(filepath.Join(c.standalone, "stable"), filepath.Dir(filepath.Dir(current))), "bin", "codex")),
		"another install":           link(filepath.Join(c.home, "other-bin", "codex"), filepath.Join(lookalike, "current", "bin", "codex")),
		"a package manager's":       link(filepath.Join(c.home, "npm", "bin", "codex"), packaged),
		"a link that is missing":    filepath.Join(c.home, "absent", "codex"),
	} {
		if got, ok := CodexLauncherTarget(path); ok {
			t.Errorf("%s treated as the launcher: %q", name, got)
		}
	}
}

func TestCodexLauncherMayBeARelativeLink(t *testing.T) {
	c := installedCodex(t)
	current := c.update(t, "0.177.4-aarch64-apple-darwin")
	if err := os.Remove(c.launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("../../.codex/packages/standalone/current/bin/codex", c.launcher); err != nil {
		t.Fatal(err)
	}
	if got, ok := CodexLauncherTarget(c.launcher); !ok || got != current {
		t.Fatalf("launcher target %q %v", got, ok)
	}
}

func TestCodexLauncherThatLeftTheInstallNeedsANewSelection(t *testing.T) {
	c := installedCodex(t)
	c.update(t, "0.177.4-aarch64-apple-darwin")
	e := Entry{Provider: "codex", CLI: c.launcher}
	if ProgramMissing(e) {
		t.Fatal("a followed launcher reported missing")
	}
	packaged := c.release(t, filepath.Join(c.home, "node_modules", "example-codex"))
	if err := os.Remove(c.launcher); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(packaged, c.launcher); err != nil {
		t.Fatal(err)
	}
	if !ProgramMissing(e) {
		t.Fatal("a launcher that left the install was not reported")
	}
	if ProgramMissing(Entry{Provider: "codex", CLI: packaged}) {
		t.Fatal("a program recorded by its own path was reported")
	}
}

func brewedCodex(t *testing.T) (prefix string, upgrade func(string) string) {
	t.Helper()
	c := installedCodex(t)
	prefix = filepath.Join(c.home, "homebrew")
	useHomebrew(t, prefix)
	link := filepath.Join(prefix, "bin", "codex")
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	return prefix, func(version string) string {
		t.Helper()
		path := c.release(t, filepath.Join(prefix, "Caskroom", "codex", version))
		_ = os.Remove(link)
		if err := os.Symlink(path, link); err != nil {
			t.Fatal(err)
		}
		return path
	}
}

func useHomebrew(t *testing.T, prefixes ...string) {
	t.Helper()
	old := HomebrewPrefixes
	HomebrewPrefixes = prefixes
	t.Cleanup(func() { HomebrewPrefixes = old })
}

func TestProgramPathFollowsTheHomebrewCodex(t *testing.T) {
	prefix, upgrade := brewedCodex(t)
	link := filepath.Join(prefix, "bin", "codex")
	older := upgrade("0.173.0")
	current := upgrade("0.180.0")
	gone := filepath.Join(prefix, "Caskroom", "codex", "0.163.0", "bin", "codex")
	otherCask := filepath.Join(prefix, "Caskroom", "example", "0.163.0", "bin", "codex")
	otherFile := filepath.Join(prefix, "Caskroom", "codex", "0.163.0", "codex-aarch64-apple-darwin")
	for name, tc := range map[string]struct{ cli, want string }{
		"link":                         {link, current},
		"removed version":              {gone, current},
		"older version still there":    {older, older},
		"another cask":                 {otherCask, otherCask},
		"another file of that version": {otherFile, otherFile},
	} {
		if got := ProgramPath(Entry{Provider: "codex", CLI: tc.cli}); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if got := CodexReleaseVersion(current); got != "0.180.0" {
		t.Errorf("version %q", got)
	}
	if ProgramMissing(Entry{Provider: "codex", CLI: gone}) {
		t.Error("a removed version reported missing while another is linked")
	}
	own := filepath.Join(filepath.Dir(prefix), "own-bin", "codex")
	if err := os.MkdirAll(filepath.Dir(own), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"a person's link to a version": current, "a person's link to the link": link} {
		if err := os.Symlink(to, own); err != nil {
			t.Fatal(err)
		}
		if got, ok := CodexLauncherTarget(own); ok || got != "" {
			t.Errorf("%s treated as the launcher: %q", name, got)
		}
		if err := os.Remove(own); err != nil {
			t.Fatal(err)
		}
	}
	useHomebrew(t, filepath.Join(prefix, "elsewhere"))
	if got := ProgramPath(Entry{Provider: "codex", CLI: gone}); got != gone {
		t.Errorf("followed outside Homebrew's prefixes: %q", got)
	}
	if got, ok := CodexLauncherTarget(link); ok {
		t.Errorf("a link outside Homebrew's prefixes treated as the launcher: %q", got)
	}
}

func TestHomebrewCodexIsFollowedOnlyThroughItsOwnLink(t *testing.T) {
	prefix, upgrade := brewedCodex(t)
	upgrade("0.180.0")
	link := filepath.Join(prefix, "bin", "codex")
	gone := Entry{Provider: "codex", CLI: filepath.Join(prefix, "Caskroom", "codex", "0.163.0", "bin", "codex")}
	other := filepath.Join(filepath.Dir(prefix), "second")
	useHomebrew(t, prefix, other)
	c := codexInstall{}
	second := c.release(t, filepath.Join(other, "Caskroom", "codex", "0.180.0"))
	packaged := c.release(t, filepath.Join(prefix, "lib", "node_modules", "example-codex"))
	alias := filepath.Join(prefix, "Caskroom", "codex", "alias")
	if err := os.Symlink(filepath.Join(prefix, "Caskroom", "codex", "0.180.0"), alias); err != nil {
		t.Fatal(err)
	}
	for name, to := range map[string]string{"through another link": filepath.Join(alias, "bin", "codex"), "another prefix": second, "npm in the same prefix": packaged, "a missing version": filepath.Join(prefix, "Caskroom", "codex", "0.181.0", "bin", "codex")} {
		if err := os.Remove(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, link); err != nil {
			t.Fatal(err)
		}
		if got := ProgramPath(gone); got != gone.CLI || !ProgramMissing(gone) {
			t.Errorf("%s: followed to %q", name, got)
		}
		if !ProgramMissing(Entry{Provider: "codex", CLI: link}) {
			t.Errorf("%s: the recorded link was not reported", name)
		}
	}
}

func TestCodexReleaseVersion(t *testing.T) {
	for release, want := range map[string]string{
		"0.177.4-aarch64-apple-darwin":         "0.177.4",
		"0.177.4-x86_64-unknown-linux-musl":    "0.177.4",
		"0.178.0-alpha.3-aarch64-apple-darwin": "0.178.0-alpha.3",
		"0.177.4":                              "0.177.4",
		"current":                              "",
		"0.177":                                "",
		"example-0.177.4-aarch64-apple-darwin": "",
	} {
		path := filepath.Join(string(filepath.Separator)+"example", "packages", "standalone", "releases", release, "bin", "codex")
		if got := CodexReleaseVersion(path); got != want {
			t.Errorf("%s: %q, want %q", release, got, want)
		}
	}
}

func TestCodexProgramMissingStatusNamesTheLauncher(t *testing.T) {
	s := cardStatus(Card{Provider: "codex", ProgramMissing: true})
	if s.State != StatusProgramMissing || !strings.Contains(s.Text, "Codex") || !strings.Contains(s.ActionText, "accounts update") {
		t.Fatalf("status = %+v", s)
	}
}
