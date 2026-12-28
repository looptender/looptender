package main

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestInitPathIsSafeToPaste(t *testing.T) {
	sh := initShell{home: "/home/example"}
	for in, want := range map[string]string{
		"/home/example/.config/looptender/loops/docs-fix/looptender.yaml": "~/.config/looptender/loops/docs-fix/looptender.yaml",
		"/home/example/Example Folder/looptender.yaml":                    `~/Example\ Folder/looptender.yaml`,
		"/home/example-two/looptender.yaml":                               "/home/example-two/looptender.yaml",
		"/srv/example/looptender.yaml":                                    "/srv/example/looptender.yaml",
		"/srv/$example/looptender.yaml":                                   commandQuote("/srv/$example/looptender.yaml"),
		"/srv/exam'ple/looptender.yaml":                                   commandQuote("/srv/exam'ple/looptender.yaml"),
	} {
		if got := sh.path(in); got != want {
			t.Errorf("%s: got %s, want %s", in, got, want)
		}
	}
	if got := (initShell{windows: true}).path("/srv/example"); got != commandQuote("/srv/example") {
		t.Errorf("windows: %s", got)
	}
}

func TestInitNamesTheProgramOnPathOnlyWhenItIsThisOne(t *testing.T) {
	dir := t.TempDir()
	self, other := filepath.Join(dir, "self"), filepath.Join(dir, "other")
	for _, p := range []string{self, other} {
		if err := os.WriteFile(p, []byte(filepath.Base(p)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	found := func(p string, err error) func(string) (string, error) {
		return func(string) (string, error) { return p, err }
	}
	for name, tc := range map[string]struct {
		look  func(string) (string, error)
		short bool
	}{
		"this program":      {found(self, nil), true},
		"another program":   {found(other, nil), false},
		"not on PATH":       {found("", errors.New("not found")), false},
		"missing":           {found(filepath.Join(dir, "gone"), nil), false},
		"a relative result": {found("self", nil), false},
	} {
		got := initShell{windows: runtime.GOOS == "windows", executable: self, lookPath: tc.look}.program()
		if (got == "looptender") != tc.short {
			t.Errorf("%s: %s", name, got)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	link := filepath.Join(dir, "looptender")
	if err := os.Symlink(self, link); err != nil {
		t.Fatal(err)
	}
	if got := (initShell{executable: self, lookPath: found(link, nil)}).program(); got != "looptender" {
		t.Errorf("a link to this program: %s", got)
	}
}

func TestInitPrintsEachCommandAloneOnItsLine(t *testing.T) {
	f := newSetupFixture(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	var out strings.Builder
	look := func(name string) (string, error) {
		if name == "looptender" {
			return self, nil
		}
		return f.lookPath(name)
	}
	if code := setupLoop(env{t.Context(), &out, os.Stderr}, f.args(), strings.NewReader(""), look); code != exitOK {
		t.Fatalf("%d %s", code, out.String())
	}
	cfg := currentShell(look).path(filepath.Join(f.destination, config.FileName))
	for _, words := range []string{"doctor", "start --foreground"} {
		if want := "\n\n  looptender " + words + " -c " + cfg + "\n\n"; !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in:\n%s", want, out.String())
		}
	}
}
