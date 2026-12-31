//go:build unix

package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/router/pointer"
)

func routerOffFixture(t *testing.T) (routerDir, settingsFile string) {
	t.Helper()
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	base := t.TempDir()
	routerDir = filepath.Join(base, "router")
	settingsDir := filepath.Join(base, "claude")
	for _, dir := range []string{routerDir, settingsDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	settingsFile = filepath.Join(settingsDir, "settings.json")
	if err := os.WriteFile(settingsFile, []byte("{\"theme\":\"light\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	makeFrontCertificate(t, routerDir)
	if code, _, stderr := runRouterCLI(t, "on", "--dir", routerDir, "--allow-unstarted", "--front-url", "https://127.0.0.1:43123", "--settings", settingsFile); code != exitOK {
		t.Fatalf("router on failed: %d %s", code, stderr)
	}
	return routerDir, settingsFile
}

func TestRouterOffSaysWhichChangedFileItLeft(t *testing.T) {
	routerDir, settingsFile := routerOffFixture(t)
	edited := []byte("{\"env\":{\"ANTHROPIC_BASE_URL\":\"http://127.0.0.1:59999\"}}\n")
	if err := os.WriteFile(settingsFile, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runRouterCLI(t, "off", "--dir", routerDir)
	if code != exitOK {
		t.Fatalf("router off failed: %d %s", code, stderr)
	}
	abs, _ := filepath.Abs(settingsFile)
	for _, want := range []string{"router: off", "left as it is", abs} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
	if got, _ := os.ReadFile(settingsFile); string(got) != string(edited) {
		t.Fatalf("the changed file was rewritten: %s", got)
	}
}

func TestRouterOffSaysNothingMoreForAnUntouchedOrMissingFile(t *testing.T) {
	for name, change := range map[string]func(string) error{
		"untouched": func(string) error { return nil },
		"missing":   os.Remove,
	} {
		t.Run(name, func(t *testing.T) {
			routerDir, settingsFile := routerOffFixture(t)
			if err := change(settingsFile); err != nil {
				t.Fatal(err)
			}
			code, stdout, stderr := runRouterCLI(t, "off", "--dir", routerDir)
			if code != exitOK {
				t.Fatalf("router off failed: %d %s", code, stderr)
			}
			if !strings.Contains(stdout, "router: off") || strings.Contains(stdout, "left as it is") {
				t.Fatalf("output:\n%s", stdout)
			}
		})
	}
}

func TestRouterOffSaysWhichEditedCodexProfileItLeft(t *testing.T) {
	routerDir, _ := routerOffFixture(t)
	codexHome := filepath.Join(t.TempDir(), "codex")
	if err := os.MkdirAll(codexHome, 0o700); err != nil {
		t.Fatal(err)
	}
	profile := filepath.Join(codexHome, pointer.CodexProfileFile)
	ps, err := readPointerState(routerDir)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := ps.Clients.Issue("example-codex-client")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := pointer.PointFile(profile, pointer.Pointer{BaseURL: "https://127.0.0.1:43123", Secret: secret, Codex: true})
	if err != nil {
		t.Fatal(err)
	}
	ps.Entries[profile] = pointerEntry{Path: profile, Record: rec, ClientID: "example-codex-client"}
	if err := writePrivateJSON(filepath.Join(routerDir, pointerStateFileName), ps); err != nil {
		t.Fatal(err)
	}
	written, err := os.ReadFile(profile)
	if err != nil {
		t.Fatal(err)
	}
	edited := append(written, []byte("model = \"example-model\"\n")...)
	if err := os.WriteFile(profile, edited, 0o600); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runRouterCLI(t, "off", "--dir", routerDir)
	if code != exitOK {
		t.Fatalf("router off failed: %d %s", code, stderr)
	}
	for _, want := range []string{"router: off", "left as it is", profile} {
		if !strings.Contains(stdout, want) {
			t.Errorf("output lacks %q:\n%s", want, stdout)
		}
	}
	if got, _ := os.ReadFile(profile); string(got) != string(edited) {
		t.Fatalf("the edited profile was rewritten: %s", got)
	}
}
