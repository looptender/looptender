package testhome_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/testhome"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	module       = "github.com/looptender/looptender/"
	childEnv     = "TESTHOME_CHILD"
	unguardedEnv = "TESTHOME_UNGUARDED"
	marker       = "fictional device accounts"
)

func TestMain(m *testing.M) {
	if os.Getenv(unguardedEnv) != "" {
		os.Exit(m.Run())
	}
	testhome.Main(m)
}

func TestTheGuardKeepsATestOffTheDevice(t *testing.T) {
	device := t.TempDir()
	places := []string{"HOME=" + device, "USERPROFILE=" + device, "APPDATA=" + device, "LOCALAPPDATA=" + device, "XDG_CONFIG_HOME=", "XDG_STATE_HOME="}
	for _, place := range places {
		name, value, _ := strings.Cut(place, "=")
		t.Setenv(name, value)
	}
	accounts, err := userdir.Config("accounts", "accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(accounts), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(accounts, []byte(marker), 0o600); err != nil {
		t.Fatal(err)
	}
	programs := t.TempDir()
	if err := os.WriteFile(filepath.Join(programs, "claude"), []byte("#!/bin/sh\necho fictional device program\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	child := func(action string, extra ...string) (string, error) {
		c := exec.Command(os.Args[0], "-test.run=^TestChild$", "-test.v")
		for _, kv := range os.Environ() {
			if !strings.HasPrefix(kv, "LOOPTENDER_TEST_ISOLATED_HOME=") && !strings.HasPrefix(kv, "PATH=") {
				c.Env = append(c.Env, kv)
			}
		}
		c.Env = append(c.Env, "PATH="+programs+string(os.PathListSeparator)+os.Getenv("PATH"), childEnv+"="+action)
		c.Env = append(c.Env, extra...)
		out, err := c.CombinedOutput()
		return string(out), err
	}
	unchanged := func(when string) {
		t.Helper()
		b, err := os.ReadFile(accounts)
		entries, dirErr := os.ReadDir(filepath.Dir(accounts))
		if err != nil || dirErr != nil || string(b) != marker || len(entries) != 1 {
			t.Fatalf("%s changed the device folder: %q %v %v", when, b, err, entries)
		}
	}

	if out, err := child("read", unguardedEnv+"=1"); err != nil || !strings.Contains(out, "read: "+marker) {
		t.Fatalf("control: without the guard the read does not reach the device: %v\n%s", err, out)
	}
	if out, err := child("read"); err != nil || !strings.Contains(out, "read: nothing") {
		t.Fatalf("a read reached the device: %v\n%s", err, out)
	}
	if out, err := child("device"); err != nil || !strings.Contains(out, "read: "+marker) {
		t.Fatalf("an opt-in test did not get the device back: %v\n%s", err, out)
	}
	refusal := "home-a-test-must-replace-before-writing"
	if runtime.GOOS == "windows" {
		refusal = "FAIL: a test wrote to the default home folder instead of a folder of its own:\n~/looptender/accounts/accounts.json"
	}
	if out, err := child("write"); err == nil || !strings.Contains(out, refusal) {
		t.Fatalf("a write to the default folder passed or did not say why: %v\n%s", err, out)
	}
	unchanged("a guarded write")
	if runtime.GOOS == "windows" {
		return
	}
	if out, err := child("run", unguardedEnv+"=1"); err != nil || !strings.Contains(out, "fictional device program") {
		t.Fatalf("control: without the guard the program is not the device's: %v\n%s", err, out)
	}
	if out, err := child("run"); err == nil || strings.Contains(out, "fictional device program") || !strings.Contains(out, "FAIL: a test ran an agent CLI found on PATH instead of a stand-in:\nclaude --version") {
		t.Fatalf("a run of a provider program passed or did not say why: %v\n%s", err, out)
	}
}

func TestChild(t *testing.T) {
	action := os.Getenv(childEnv)
	if action == "" {
		t.Skip("run by TestTheGuardKeepsATestOffTheDevice")
	}
	if action == "device" {
		testhome.UseDevice(t)
	}
	if action == "run" {
		out, _ := exec.Command("claude", "--version").CombinedOutput()
		t.Logf("ran: %s", out)
		return
	}
	path, err := userdir.Config("accounts", "accounts.json")
	if err != nil {
		t.Fatal(err)
	}
	if action == "write" {
		err := os.MkdirAll(filepath.Dir(path), 0o700)
		if err == nil {
			err = os.WriteFile(path, []byte("written by a test"), 0o600)
		}
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		b, err = []byte("nothing"), nil
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("read: %s", b)
}

func TestEveryPackageThatResolvesDeviceFoldersIsGuarded(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("the Go toolchain is not available")
	}
	list := exec.Command("go", "list", "-test", "-f", `{{.ImportPath}} {{join .Deps " "}}`, "./...")
	list.Dir = filepath.Join("..", "..")
	out, err := list.Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	checked := 0
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 0 || !strings.HasSuffix(fields[0], ".test") {
			continue
		}
		deps := map[string]bool{}
		for _, d := range fields[1:] {
			deps[d] = true
		}
		if !deps[module+"internal/userdir"] && !deps[module+"internal/accounts"] {
			continue
		}
		checked++
		if !deps[module+"internal/testhome"] {
			t.Errorf("%s can reach the device's own folders; give it a TestMain that calls testhome.Main", strings.TrimSuffix(strings.TrimPrefix(fields[0], module), ".test"))
		}
	}
	if checked < 40 {
		t.Fatalf("only %d packages were checked; the list is not the module's", checked)
	}
}
