package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func acpDoctorFixture(t *testing.T, cmd []string, workdir string, envMap map[string]string) *doctorFixture {
	t.Helper()
	f := newDoctorFixture(t)
	acpCfg := map[string]any{
		"command": cmd,
		"workdir": workdir,
	}
	if len(envMap) > 0 {
		acpCfg["env"] = envMap
	}
	f.loop = map[string]any{
		"name":      "example-acp-loop",
		"state_dir": f.state,
		"prompt":    doctorPrivate,
		"adapter":   "acp",
		"acp":       acpCfg,
	}
	f.save(t)
	return f
}

func TestDoctorACPValidExecutableWorkdirAndNeverInvokesAgent(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	secretVal := "example-secret-token-value-do-not-leak-98765"
	project := t.TempDir()
	f := acpDoctorFixture(t, []string{self, "--acp", "--stdio"}, project, map[string]string{
		"EXAMPLE_TOKEN":   secretVal,
		"EXAMPLE_PROFILE": "local",
	})

	invoked := false
	failIfCalled := func(context.Context, string, []string, map[string]string, string) ([]byte, error) {
		invoked = true
		return nil, os.ErrInvalid
	}

	code, report, rawJSON := f.run(t, failIfCalled, "--offline")
	if code != 0 {
		t.Fatalf("doctor --json exited %d: %s", code, rawJSON)
	}
	if invoked {
		t.Fatal("doctor invoked the ACP executable")
	}
	if strings.Contains(rawJSON, secretVal) {
		t.Fatalf("doctor --json leaked env value: %s", rawJSON)
	}
	if c := doctorCheckByID(t, report, "agent.primary.cli"); c.Status != "ok" || !strings.Contains(c.Message, "not run") {
		t.Fatalf("agent.primary.cli = %+v", c)
	}
	if c := doctorCheckByID(t, report, "agent.primary.workdir"); c.Status != "ok" {
		t.Fatalf("agent.primary.workdir = %+v", c)
	}
	if c := doctorCheckByID(t, report, "agent.primary.account"); c.Status != "unavailable" {
		t.Fatalf("agent.primary.account = %+v", c)
	}
	if c := doctorCheckByID(t, report, "agent.primary.capabilities"); c.Status != "unavailable" || !strings.Contains(c.Message, "fixture-tested only") {
		t.Fatalf("agent.primary.capabilities = %+v", c)
	}
	if report.TargetAgent == nil || report.TargetAgent.Adapter != "acp" || report.TargetAgent.Workdir != project {
		t.Fatalf("TargetAgent = %+v", report.TargetAgent)
	}

	var out, errOut bytes.Buffer
	textCode := doctor(env{context.Background(), &out, &errOut}, []string{"-c", f.config, "--offline"}, failIfCalled)
	if textCode != 0 {
		t.Fatalf("doctor text exited %d: %s %s", textCode, out.String(), errOut.String())
	}
	if strings.Contains(out.String(), secretVal) || strings.Contains(errOut.String(), secretVal) {
		t.Fatal("doctor text leaked env value")
	}
	if !strings.Contains(out.String(), "[ok] agent.primary.cli:") || !strings.Contains(out.String(), "[ok] agent.primary.workdir:") {
		t.Fatalf("unexpected text output:\n%s", out.String())
	}
}

func TestDoctorACPMissingExecutableAndWorkdirErrors(t *testing.T) {
	t.Run("missing executable", func(t *testing.T) {
		project := t.TempDir()
		missing := filepath.Join(t.TempDir(), "does-not-exist-acp")
		f := acpDoctorFixture(t, []string{missing, "--stdio"}, project, nil)
		code, report, _ := f.run(t, successfulDoctorRun, "--offline")
		if code != exitFailed {
			t.Fatalf("expected exitFailed, got %d", code)
		}
		if c := doctorCheckByID(t, report, "agent.primary.cli"); c.Status != "error" || !strings.Contains(c.Fix, "never downloads or auto-installs") {
			t.Fatalf("agent.primary.cli = %+v", c)
		}
		if c := doctorCheckByID(t, report, "agent.primary.workdir"); c.Status != "ok" {
			t.Fatalf("agent.primary.workdir = %+v", c)
		}
	})

	t.Run("missing workdir", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		missingDir := filepath.Join(t.TempDir(), "missing-workdir")
		f := acpDoctorFixture(t, []string{self, "--stdio"}, missingDir, nil)
		code, report, _ := f.run(t, successfulDoctorRun, "--offline")
		if code != exitFailed {
			t.Fatalf("expected exitFailed, got %d", code)
		}
		if c := doctorCheckByID(t, report, "agent.primary.cli"); c.Status != "ok" {
			t.Fatalf("agent.primary.cli = %+v", c)
		}
		if c := doctorCheckByID(t, report, "agent.primary.workdir"); c.Status != "error" {
			t.Fatalf("agent.primary.workdir = %+v", c)
		}
	})

	t.Run("workdir is a file not a directory", func(t *testing.T) {
		self, err := os.Executable()
		if err != nil {
			t.Fatal(err)
		}
		filePath := filepath.Join(t.TempDir(), "not-a-dir")
		if err := os.WriteFile(filePath, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		f := acpDoctorFixture(t, []string{self, "--stdio"}, filePath, nil)
		code, report, _ := f.run(t, successfulDoctorRun, "--offline")
		if code != exitFailed {
			t.Fatalf("expected exitFailed, got %d", code)
		}
		if c := doctorCheckByID(t, report, "agent.primary.workdir"); c.Status != "error" {
			t.Fatalf("agent.primary.workdir = %+v", c)
		}
	})

	if runtime.GOOS != "windows" {
		t.Run("non-executable file on unix", func(t *testing.T) {
			project := t.TempDir()
			nonExec := filepath.Join(t.TempDir(), "example-acp-nonexec")
			if err := os.WriteFile(nonExec, []byte("#!/bin/sh\nexit 0\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			f := acpDoctorFixture(t, []string{nonExec, "--stdio"}, project, nil)
			code, report, _ := f.run(t, successfulDoctorRun, "--offline")
			if code != exitFailed {
				t.Fatalf("expected exitFailed, got %d", code)
			}
			if c := doctorCheckByID(t, report, "agent.primary.cli"); c.Status != "error" {
				t.Fatalf("agent.primary.cli = %+v", c)
			}
		})
	}
}
