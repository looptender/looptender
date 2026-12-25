//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/session"
)

const (
	rollbackBinaryEnv   = "ROLLBACK_RELEASE_BINARY"
	rollbackTagEnv      = "ROLLBACK_RELEASE_TAG"
	rollbackRequiredEnv = "ROLLBACK_RELEASE_REQUIRED"
)

const previousReleaseTag = "v0.5.0"

type previousReleaseOutcome struct {
	command string
	code    int
	says    []string
}

var previousReleaseOutcomes = []previousReleaseOutcome{
	{"tick", 1, []string{"control.json", "cannot unmarshal array"}},
	{"daemon", 1, []string{"ownership: control state unavailable"}},
	{"pause", 0, []string{"restrictive freeze persisted"}},
	{"stop", 1, []string{"control.json", "cannot unmarshal array"}},
	{"enable", 1, []string{"ownership: control state unavailable"}},
	{"resume", 1, []string{"ownership: control state unavailable"}},
	{"validate", 1, []string{"ownership: control state unavailable"}},
}

type rollbackRelease struct {
	binary string
	env    []string
}

func requireRollbackRelease(t *testing.T) string {
	t.Helper()
	binary := os.Getenv(rollbackBinaryEnv)
	required := os.Getenv(rollbackRequiredEnv) != ""
	if binary == "" {
		if required {
			t.Fatalf("%s is required and not set", rollbackBinaryEnv)
		}
		t.Skipf("set %s to the previous release's binary", rollbackBinaryEnv)
	}
	if !filepath.IsAbs(binary) {
		t.Fatalf("%s must be an absolute path", rollbackBinaryEnv)
	}
	info, err := os.Stat(binary)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0o222 != 0 {
		t.Fatalf("%s must be a read-only regular file: %v", rollbackBinaryEnv, err)
	}
	if required {
		requireNoNetwork(t)
	}
	return binary
}

func requireNoNetwork(t *testing.T) {
	t.Helper()
	ifaces, err := net.Interfaces()
	if err != nil {
		t.Fatal(err)
	}
	for _, iface := range ifaces {
		if iface.Flags&net.FlagUp != 0 && iface.Flags&net.FlagLoopback == 0 {
			t.Fatalf("the previous release must run without a network, and interface %s is up", iface.Name)
		}
	}
}

func newRollbackFixture(t *testing.T, binary string) (*fixture, rollbackRelease) {
	t.Helper()
	root := t.TempDir()
	homes := map[string]string{}
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "TMPDIR"} {
		path := filepath.Join(root, strings.ToLower(key))
		if err := os.MkdirAll(path, 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv(key, path)
		homes[key] = path
	}
	f := newFixture(t)
	env := []string{
		"PATH=" + filepath.Join(f.dir, "bin") + ":/usr/bin:/bin",
		registryDirEnv + "=" + filepath.Join(f.dir, "registry"),
		session.DirEnv + "=" + filepath.Join(f.dir, "sessions"),
		"FAKE_BB=" + f.bbDir,
		"KEEPGOING_WEBHOOK_URL=" + os.Getenv("KEEPGOING_WEBHOOK_URL"),
		"KEEPGOING_WEBHOOK_SECRET=" + os.Getenv("KEEPGOING_WEBHOOK_SECRET"),
	}
	for key, path := range homes {
		env = append(env, key+"="+path)
	}
	for _, dir := range []string{homes["XDG_CONFIG_HOME"], filepath.Join(homes["HOME"], "Library", "Application Support")} {
		if err := os.MkdirAll(filepath.Join(dir, "looptender"), 0o700); err != nil {
			t.Fatal(err)
		}
		write(t, filepath.Join(dir, "looptender", "admission.yaml"), "load:\n  defer_at: off\n", 0o600)
	}
	release := rollbackRelease{binary: binary, env: env}
	code, out := release.runExactly(t, f, "admission", "check", "--json")
	expectRelease(t, "the check that a busy runner does not defer this test's wakes", code, exitOK, out, `"deferAt":"off"`)
	return f, release
}

func (r rollbackRelease) run(t *testing.T, f *fixture, args ...string) (int, string) {
	t.Helper()
	if len(args) > 0 && args[0] != "version" {
		args = append(args, "-c", f.cfg)
	}
	return r.runExactly(t, f, args...)
}

func (r rollbackRelease) runExactly(t *testing.T, f *fixture, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, r.binary, args...)
	cmd.Env = r.env
	cmd.Dir = f.dir
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("previous release %v did not exit within 20s; output:\n%s", args, out.String())
	}
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode(), out.String()
		}
		t.Fatalf("previous release %v could not run: %v", args, err)
	}
	return 0, out.String()
}

func TestPreviousReleaseRefusesFrozenControlAndPausesItSafely(t *testing.T) {
	binary := requireRollbackRelease(t)
	f, release := newRollbackFixture(t, binary)
	if tag := os.Getenv(rollbackTagEnv); tag != "" && tag != previousReleaseTag {
		t.Fatalf("%s pins %s, but this test's expected outcomes are for %s; review them against the new release and update previousReleaseTag", rollbackTagEnv, tag, previousReleaseTag)
	}
	if code, out := release.run(t, f, "version"); code != 0 || strings.TrimSpace(out) != previousReleaseTag {
		t.Fatalf("previous release reports %q (exit %d), want %s", strings.TrimSpace(out), code, previousReleaseTag)
	}

	dir := filepath.Join(f.dir, "state")
	path := filepath.Join(dir, control.FileName)
	if err := control.Save(dir, control.File{Enabled: true, Ownership: &control.Ownership{ThreadID: "thr_primary", Generation: 2}}); err != nil {
		t.Fatal(err)
	}
	healthy, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if code, out := release.run(t, f, "validate"); code != 0 {
		t.Fatalf("previous release refused a healthy control before the freeze (exit %d):\n%s", code, out)
	}

	damaged := append(append([]byte{}, healthy...), '{')
	if err := os.WriteFile(path, damaged, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.run("pause"); code != 0 {
		t.Fatalf("current build did not freeze the damaged control (exit %d): %s %s", code, out, errs)
	}
	frozen, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	calls := f.read("calls")

	for _, want := range previousReleaseOutcomes {
		code, out := release.run(t, f, want.command)
		got, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(got, frozen) {
			t.Fatalf("previous release %s changed the frozen control: %v\n%s", want.command, err, got)
		}
		if f.read("calls") != calls {
			t.Fatalf("previous release %s ran the stand-in agent on a frozen control", want.command)
		}
		if code != want.code {
			t.Fatalf("previous release %s exited %d on the frozen control, want %d\n%s", want.command, code, want.code, out)
		}
		for _, phrase := range want.says {
			if !strings.Contains(out, phrase) {
				t.Fatalf("previous release %s exited %d without saying %q, so it did not refuse because of the frozen control\n%s", want.command, code, phrase, out)
			}
		}
		t.Logf("%s: exit %d, file unchanged, no agent run: %s", want.command, code, strings.TrimSpace(out))
	}

	var envelope []struct {
		Raw []byte `json:"raw"`
	}
	if err := json.Unmarshal(frozen, &envelope); err != nil || len(envelope) == 0 || !bytes.Equal(envelope[0].Raw, damaged) {
		t.Fatalf("current build's pause did not write the freeze envelope with the damaged bytes: %v\n%s", err, frozen)
	}

	if err := os.WriteFile(path, healthy, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out := release.run(t, f, "validate"); code != 0 {
		t.Fatalf("previous release still refuses after the healthy control is restored (exit %d), so its refusals were not about the freeze:\n%s", code, out)
	}
}
