package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/userdir"
)

func TestInitCorrectedName(t *testing.T) {
	for in, want := range map[string]string{
		"Example Loop":           "example-loop",
		"Docs_Fix":               "docs-fix",
		"  -Example!-  ":         "example",
		"!!!":                    "",
		"":                       "",
		strings.Repeat("A", 70):  strings.Repeat("a", 64),
		"already-valid-example1": "already-valid-example1",
	} {
		got := initCorrectedName(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if got != "" && !initNameValid(got) {
			t.Errorf("%q: the suggestion %q is itself refused", in, got)
		}
	}
}

func TestInitShortOffersTheCorrectedNameAsTheDefault(t *testing.T) {
	onTerminal(t, true)
	f := newSetupFixture(t)
	code, out, errOut := f.typed(t, f.shortArgs(), "Example Loop", "", "Fictional task.", "claude", "", "example-loop")
	if code != exitOK {
		t.Fatalf("%d %s %s", code, out, errOut)
	}
	if !strings.Contains(out, "; try example-loop\n") || !strings.Contains(out, "Loop name [example-loop]: ") {
		t.Fatalf("no corrected name offered:\n%s", out)
	}
	cfg, err := config.Load(filepath.Join(f.destination, config.FileName))
	if err != nil || cfg.Loop.Name != "example-loop" {
		t.Fatalf("%v %+v", err, cfg)
	}
}

func TestInitRefusesABadNameFromAScriptWithTheSuggestion(t *testing.T) {
	f := newSetupFixture(t)
	for name, run := range map[string]func() (int, string, string){
		"piped": func() (int, string, string) { return f.run(t, f.shortArgs(), lines("Example Loop")) },
		"flag": func() (int, string, string) {
			return f.run(t, append(f.args(), "--name", "Example Loop"), "")
		},
	} {
		code, _, errOut := run()
		if code != exitUsage || !strings.Contains(errOut, "name must be 1-64") || !strings.Contains(errOut, "; try example-loop") {
			t.Errorf("%s: %d %s", name, code, errOut)
		}
		wroteNothing(t, f)
	}
}

func TestInitDoesNotSuggestANameThatIsTaken(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("AppData", filepath.Join(home, "AppData"))
	if err := initNewNameProblem("Example Loop"); err == nil || !strings.Contains(err.Error(), "; try example-loop") {
		t.Fatalf("free: %v", err)
	}
	dir, err := userdir.Config("loops", "example-loop")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := initNewNameProblem("Example Loop"); err == nil || strings.Contains(err.Error(), "try") {
		t.Fatalf("taken: %v", err)
	}
}
