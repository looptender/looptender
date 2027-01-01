package gitexec

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/pathlinks"
)

func scoped(entries ...string) string { return strings.Join(entries, "\x00") + "\x00" }

func TestFiltersKeepAPersonsOwnDefinition(t *testing.T) {
	listing := scoped("global", "filter.example.clean\nexample-clean", "global", "filter.example.required\ntrue", "local", "filter.example.clean\nother-clean",
		"local", "filter.a.b.smudge\nexample-smudge", "command", "filter.given.clean\nexample", "global", "core.eol\nlf", "global", "filter.short")
	personal, err := Filters(listing, true)
	if err != nil || len(personal) != 2 {
		t.Fatalf("filters %+v, %v", personal, err)
	}
	if f := personal[0]; f.Name != "example" || !f.Personal || !slices.Contains(f.Pin(), "filter.example.clean=example-clean") || !slices.Contains(f.Pin(), "filter.example.required=true") {
		t.Fatalf("the person's filter %+v pinned as %v", f, f.Pin())
	}
	if f := personal[1]; f.Name != "a.b" || f.Personal || !slices.Contains(f.Off(), "filter.a.b.process=") || !slices.Contains(f.Off(), "filter.a.b.required=false") {
		t.Fatalf("the repository's filter %+v", f)
	}
	if slices.ContainsFunc(personal[0].Pin(), func(arg string) bool { return strings.Contains(arg, ".process") }) {
		t.Fatalf("an empty process would turn the filter off: %v", personal[0].Pin())
	}
	replaced, err := Filters(listing+scoped("local", "filter.example.process\nother-process"), true)
	if err != nil || replaced[0].Refused(Places{}, "clean", "process") == nil {
		t.Fatalf("a filter the repository replaces: %+v, %v", replaced, err)
	}
	if every, err := Filters(listing, false); err != nil || every[0].Settings["clean"] != "other-clean" {
		t.Fatalf("filters %+v, %v", every, err)
	}
	if got, err := Filters(scoped("local", "filter.a=b.clean\nexample"), true); err == nil {
		t.Fatalf("a name that cannot be set gave %+v", got)
	}
}

func TestAFilterRunsOnlyWhenItStandsAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix programs")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{root}, parts...)...) }
	for _, file := range []string{at("bin", "example-clean"), at("bin", "git-lfs"), at("bin", "python3.12"), at("repo", "tools", "clean"), at("repo", "clean"), at("agent", "example-agent"), at("shims", "example-shim")} {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte("#!/bin/sh\ncat\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{at("bin", "example-link"): at("repo", "tools", "clean"), at("bin", "example-python"): at("bin", "python3.12"),
		at("agent", "out"): at("bin"), at("bin", "in"): at("agent"), at("repo", "out"): at("bin"), at("alias"): at("repo")} {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
	}
	agent := at("agent")
	places := Places{
		Folders: []string{at("repo")},
		Writable: func(path string) (string, bool) {
			return at("agent"), slices.ContainsFunc(pathlinks.Locations(path), func(at string) bool { return inside(agent, at) })
		},
		InTree: func(words []string) bool { return slices.Contains(words, "in-tree.cfg") },
	}
	path := at("bin") + ":/usr/bin:/bin"
	for _, tc := range []struct {
		command, path string
		runs          bool
	}{
		{"example-clean", path, true},
		{"example-clean --width=4 -q name", path, true},
		{at("bin", "example-clean") + " %f", path, true},
		{"'" + at("bin", "example-clean") + "' \"two words\"", path, true},
		{"git-lfs clean -- %f", path, true},
		{"git-lfs filter-process", path, true},
		{"example-clean clean", path, false},
		{"example-clean tools/clean", path, false},
		{"example-clean ./new.cfg", path, false},
		{"example-clean a/../../new.cfg", path, false},
		{"example-clean --config=clean", path, false},
		{"example-clean -c" + at("repo", "new.cfg"), path, false},
		{"example-clean " + at("agent", "new.cfg"), path, false},
		{"example-clean in-tree.cfg", path, false},
		{"example-clean | cat", path, false},
		{"example-clean $HOME", path, false},
		{"EXAMPLE=1 example-clean", path, false},
		{"example-link", path, false},
		{"example-python", path, false},
		{"example-missing", path, false},
		{"tools/clean", path, false},
		{at("repo", "tools", "clean"), path, false},
		{at("agent", "example-agent"), path, false},
		{at("shims", "example-shim"), path, false},
		{at("agent", "out", "example-clean"), path, false},
		{at("bin", "in", "example-agent"), path, false},
		{at("repo", "out", "example-clean"), path, false},
		{at("alias", "out", "example-clean"), path, false},
		{"example-clean", at("agent", "out") + ":" + path, false},
		{"example-clean " + at("agent", "out", "new.cfg"), path, false},
		{"example-clean " + at("bin", "in", "new.cfg"), path, false},
		{"example-clean --rules=" + at("alias", "out", "new.cfg"), path, false},
		{"example-clean " + at("bin", "new.cfg"), path, true},
		{"example-clean", "." + ":" + path, false},
		{"example-clean", at("agent") + ":" + path, false},
		{"make clean-filter", path, false},
		{"python3 -m helper", path, false},
		{"/usr/bin/env example-clean", path, false},
		{"node filter.js", path, false},
		{"bash -c cat", path, false},
	} {
		t.Setenv("PATH", tc.path)
		f := Filter{Name: "example", Personal: true, Settings: map[string]string{"clean": tc.command}}
		refused := f.Refused(places, "clean", "process")
		if (refused == nil) != tc.runs {
			t.Errorf("%q with PATH %q: %v", tc.command, tc.path, refused)
		}
		if refused != nil && !strings.Contains(refused.Fix, "filter.example.clean") {
			t.Errorf("%q: the fix does not name the setting: %v", tc.command, refused)
		}
	}
}

func TestTheFixNamesWhatToChange(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses Unix programs")
	}
	repo, writable := t.TempDir(), t.TempDir()
	places := Places{
		Folders:  []string{repo},
		Writable: func(path string) (string, bool) { return writable, inside(writable, path) },
		Note:     func(folder string) string { return ", an example note about " + filepath.Base(folder) },
	}
	for command, argument := range map[string]bool{
		"/bin/cat " + filepath.Join(writable, "example.rules"): true,
		"/bin/cat " + filepath.Join(repo, "example.rules"):     true,
		"sh -c cat":                          false,
		filepath.Join(repo, "example-clean"): false,
	} {
		f := Filter{Name: "example", Personal: true, Settings: map[string]string{"clean": command}}
		refused := f.Refused(places, "clean")
		if refused == nil {
			t.Errorf("%q was not refused", command)
			continue
		}
		if got := strings.Contains(refused.Fix, "change the argument in filter.example.clean"); got != argument {
			t.Errorf("%q: fix %q", command, refused.Fix)
		}
		if noted := strings.Contains(refused.Reason, "an example note"); noted != strings.Contains(command, writable) {
			t.Errorf("%q: reason %q", command, refused.Reason)
		}
	}
}

func TestRunnersAreKnownByNameAndVersion(t *testing.T) {
	for name, want := range map[string]bool{"sh": true, "/usr/bin/Python3.12": true, "python3": true, "node-22": true, "make": true, "cmd.exe": true, "git-lfs": false, "tr": false, "sed": false, "md5": false, "clang-format-18": false} {
		if isRunner(name) != want {
			t.Errorf("%s: %t", name, !want)
		}
	}
}

func TestAWorktreesOwnSettingsMayOnlyMakeItSparse(t *testing.T) {
	on := scoped("local", "extensions.worktreeconfig\ntrue")
	for _, tc := range []struct {
		listing, own string
		err          error
		allowed      bool
	}{
		{on, "core.sparsecheckout\ntrue\x00core.sparsecheckoutcone\ntrue\x00index.sparse\nfalse\x00", nil, true},
		{on, "", os.ErrNotExist, true},
		{on, "", os.ErrPermission, false},
		{on, "core.sparsecheckout\ntrue\x00filter.example.clean\nexample\x00", nil, false},
		{on, "include.path\nexample\x00", nil, false},
		{scoped("local", "extensions.worktreeconfig"), "core.editor\nexample\x00", nil, false},
		{scoped("local", "extensions.worktreeconfig\nfalse"), "filter.example.clean\nexample\x00", nil, true},
		{"", "filter.example.clean\nexample\x00", nil, true},
	} {
		if err := OwnSettings(tc.listing, func() (string, error) { return tc.own, tc.err }); (err == nil) != tc.allowed {
			t.Errorf("%q with %q: %v", tc.listing, tc.own, err)
		}
	}
}
