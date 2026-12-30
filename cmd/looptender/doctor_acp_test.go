package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/probe"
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

func stubDoctorACPCapabilities(t *testing.T, caps probe.ACPCapabilities, err error) *[][]string {
	t.Helper()
	var calls [][]string
	previous := doctorACPCapabilities
	doctorACPCapabilities = func(_ context.Context, command []string, env map[string]string, workdir string) (probe.ACPCapabilities, error) {
		call := append([]string{workdir}, command...)
		for k, v := range env {
			call = append(call, k+"="+v)
		}
		calls = append(calls, call)
		return caps, err
	}
	t.Cleanup(func() { doctorACPCapabilities = previous })
	return &calls
}

func TestDoctorACPReportsAdvertisedCapabilities(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		caps                      probe.ACPCapabilities
		sessions, quota           string
		sessionsSays, handshakeIs string
		code                      int
	}{
		"resume and quota": {probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: true, AgentName: "example-acp-agent", AgentVersion: "1.2.3"}, "ok", "ok", "session/resume", "from example-acp-agent 1.2.3", 0},
		"load only":        {probe.ACPCapabilities{ProtocolVersion: 1, LoadSession: true}, "ok", "warning", "session/load", "protocol version 1.", 0},
		"both":             {probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, LoadSession: true, Quota: true}, "ok", "ok", "session/resume", "No session was opened and no prompt was sent", 0},
		"neither":          {probe.ACPCapabilities{ProtocolVersion: 1, Quota: true}, "error", "ok", "neither session/resume nor loadSession", "protocol version 1.", 1},
	} {
		t.Run(name, func(t *testing.T) {
			secret := "example-secret-token-value-do-not-leak-24680"
			project := t.TempDir()
			f := acpDoctorFixture(t, []string{self, "--stdio"}, project, map[string]string{"EXAMPLE_TOKEN": secret})
			calls := stubDoctorACPCapabilities(t, tc.caps, nil)
			code, report, raw := f.run(t, successfulDoctorRun)
			if (code != 0) != (tc.code != 0) {
				t.Fatalf("doctor exited %d, want %d: %s", code, tc.code, raw)
			}
			if len(*calls) != 1 || (*calls)[0][0] != project || !filepath.IsAbs((*calls)[0][1]) || (*calls)[0][2] != "--stdio" || (*calls)[0][3] != "EXAMPLE_TOKEN="+secret {
				t.Fatalf("handshake calls = %v", *calls)
			}
			if strings.Contains(raw, secret) {
				t.Fatalf("doctor leaked an environment value: %s", raw)
			}
			if c := doctorCheckByID(t, report, "agent.primary.cli"); c.Status != "ok" || strings.Contains(c.Message, "not run") {
				t.Fatalf("agent.primary.cli = %+v", c)
			}
			if c := doctorCheckByID(t, report, "agent.primary.handshake"); c.Status != "ok" || !strings.Contains(c.Message, tc.handshakeIs) {
				t.Fatalf("agent.primary.handshake = %+v", c)
			}
			if c := doctorCheckByID(t, report, "agent.primary.sessions"); c.Status != tc.sessions || !strings.Contains(c.Message, tc.sessionsSays) {
				t.Fatalf("agent.primary.sessions = %+v", c)
			}
			if c := doctorCheckByID(t, report, "agent.primary.quota"); c.Status != tc.quota {
				t.Fatalf("agent.primary.quota = %+v", c)
			}
		})
	}
}

func TestDoctorACPReportsAFailedHandshake(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		caps probe.ACPCapabilities
		err  error
		says string
	}{
		"not runnable":      {probe.ACPCapabilities{}, probe.ErrACPNotRunnable, "could not be started"},
		"timed out":         {probe.ACPCapabilities{}, probe.ErrACPTimedOut, "did not answer initialize within"},
		"sign-in needed":    {probe.ACPCapabilities{}, probe.ErrACPAuthRequired, "authentication required"},
		"malformed":         {probe.ACPCapabilities{}, probe.ErrACPHandshake, "missing or malformed"},
		"another version":   {probe.ACPCapabilities{ProtocolVersion: 2, LoadSession: true, AgentName: "example-acp-agent"}, nil, "protocol version 2, from example-acp-agent"},
		"unexpected error":  {probe.ACPCapabilities{ProtocolVersion: 1, Resume: true}, os.ErrInvalid, "missing or malformed"},
		"wrapped sentinel":  {probe.ACPCapabilities{}, errors.Join(probe.ErrACPTimedOut, os.ErrDeadlineExceeded), "did not answer initialize within"},
		"zero capabilities": {probe.ACPCapabilities{}, nil, "protocol version 0"},
	} {
		t.Run(name, func(t *testing.T) {
			f := acpDoctorFixture(t, []string{self, "--stdio"}, t.TempDir(), nil)
			stubDoctorACPCapabilities(t, tc.caps, tc.err)
			code, report, raw := f.run(t, successfulDoctorRun)
			if code == 0 {
				t.Fatalf("doctor exited 0 after a failed handshake: %s", raw)
			}
			if c := doctorCheckByID(t, report, "agent.primary.handshake"); c.Status != "error" || !strings.Contains(c.Message, tc.says) || c.Fix == "" {
				t.Fatalf("agent.primary.handshake = %+v", c)
			}
			for _, c := range report.Checks {
				if c.ID == "agent.primary.sessions" || c.ID == "agent.primary.quota" {
					t.Fatalf("a failed handshake still reported %+v", c)
				}
			}
		})
	}
}

func TestDoctorACPDoesNotStartTheAgentUnlessAPersonRunsItOnline(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		command []string
		args    []string
		marker  string
		says    string
	}{
		"offline":           {[]string{self, "--stdio"}, []string{"--offline"}, "", "--offline"},
		"BB thread":         {[]string{self, "--stdio"}, nil, "BB_THREAD_ID", "only for a person"},
		"supervised loop":   {[]string{self, "--stdio"}, nil, control.SupervisedLoopVar, "only for a person"},
		"legacy supervised": {[]string{self, "--stdio"}, nil, "KEEPGOING_SUPERVISED_LOOP", "only for a person"},
		"missing agent":     {[]string{"missing-example-acp-agent"}, nil, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.marker != "" {
				t.Setenv(tc.marker, "example-marker")
			}
			f := acpDoctorFixture(t, tc.command, t.TempDir(), nil)
			calls := stubDoctorACPCapabilities(t, probe.ACPCapabilities{ProtocolVersion: 1, Resume: true}, nil)
			_, report, raw := f.run(t, successfulDoctorRun, tc.args...)
			if len(*calls) != 0 {
				t.Fatalf("doctor started the ACP agent: %v", *calls)
			}
			found := false
			for _, c := range report.Checks {
				if c.ID == "agent.primary.handshake" {
					found = true
					if c.Status != "unavailable" || !strings.Contains(c.Message, tc.says) {
						t.Fatalf("agent.primary.handshake = %+v", c)
					}
				}
				if c.ID == "agent.primary.sessions" || c.ID == "agent.primary.quota" {
					t.Fatalf("doctor reported %+v without a handshake: %s", c, raw)
				}
			}
			if found != (tc.says != "") {
				t.Fatalf("handshake check present=%t: %s", found, raw)
			}
		})
	}
}

func TestDoctorACPSaysWhatAMissingQuotaCapabilityMeansForFallbacks(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	const first, second = "agent.primary.fallback_use", "agent.example-second.fallback_use"
	for name, tc := range map[string]struct {
		firstQuota, secondQuota bool
		secondGroup             string
		present, absent         []string
	}{
		"neither has quota":                    {false, false, "example-second", []string{first, second}, nil},
		"only the first route lacks quota":     {false, true, "example-second", []string{first}, []string{second}},
		"only the candidate lacks quota":       {true, false, "example-second", []string{second}, []string{first}},
		"both have quota":                      {true, true, "example-second", nil, []string{first, second}},
		"no candidate":                         {false, false, "", nil, []string{first}},
		"candidate in the first route's group": {false, true, "example-first", nil, []string{first, second}},
	} {
		t.Run(name, func(t *testing.T) {
			project := t.TempDir()
			f := acpDoctorFixture(t, []string{self, "--stdio"}, project, nil)
			f.loop["group"] = "example-first"
			if tc.secondGroup != "" {
				fallbacks := filepath.Join(f.root, "fallbacks.yaml")
				putProgram(t, fallbacks, "version: 1\ncandidates:\n  - id: example-second\n    provider: example\n    group: "+tc.secondGroup+"\n    adapter: acp\n    acp: {command: ["+self+", --second], workdir: "+project+"}\n")
				f.loop["fallbacks"] = fallbacks
			}
			f.save(t)
			previous := doctorACPCapabilities
			doctorACPCapabilities = func(_ context.Context, command []string, _ map[string]string, _ string) (probe.ACPCapabilities, error) {
				quota := tc.firstQuota
				if command[len(command)-1] == "--second" {
					quota = tc.secondQuota
				}
				return probe.ACPCapabilities{ProtocolVersion: 1, Resume: true, Quota: quota}, nil
			}
			t.Cleanup(func() { doctorACPCapabilities = previous })
			code, report, raw := f.run(t, successfulDoctorRun)
			if code != 0 {
				t.Fatalf("doctor exited %d: %s", code, raw)
			}
			for _, id := range tc.absent {
				for _, c := range report.Checks {
					if c.ID == id {
						t.Fatalf("%s reported without cause: %+v", id, c)
					}
				}
			}
			for _, id := range tc.present {
				c := doctorCheckByID(t, report, id)
				want := "never chosen automatically"
				if id == first {
					want = "1 enabled fallback candidate"
				}
				if c.Status != "warning" || !strings.Contains(c.Message, want) || !strings.Contains(c.Fix, "agentCapabilities.quota") {
					t.Fatalf("%s = %+v", id, c)
				}
				for i, c := range report.Checks {
					if c.ID == id && report.Checks[i-1].ID != strings.TrimSuffix(id, "fallback_use")+"quota" {
						t.Fatalf("%s follows %s, not the quota finding", id, report.Checks[i-1].ID)
					}
				}
			}
		})
	}
}
