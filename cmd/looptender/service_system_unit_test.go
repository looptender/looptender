package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestServicePrintSystemUnitValidAndQuoting(t *testing.T) {
	dir := t.TempDir()
	var out, errs bytes.Buffer
	code := serviceCommand(env{context.Background(), &out, &errs}, []string{
		"print-system-unit",
		"-c", "/etc/looptender/loop.yaml",
		"--user", "looprunner",
	}, serviceHost{})
	if code != exitOK {
		t.Fatalf("exit=%d stderr=%q", code, errs.String())
	}
	unit := out.String()
	wantLines := []string{
		"[Unit]",
		"Description=looptender loop supervisor",
		"After=network-online.target",
		"Wants=network-online.target",
		"[Service]",
		"Type=exec",
		"User=looprunner",
		"Group=looprunner",
		"WorkingDirectory=/etc/looptender",
		`ExecStart="/usr/local/bin/looptender" "daemon" "-c" "/etc/looptender/loop.yaml"`,
		`Environment="BB_THREAD_ID="`,
		"UMask=0077",
		"NoNewPrivileges=yes",
		"Restart=on-failure",
		"RestartSec=30s",
		"TimeoutStopSec=10s",
		"KillMode=process",
		"OOMPolicy=continue",
		"StandardOutput=null",
		"StandardError=journal",
		"[Install]",
		"WantedBy=multi-user.target",
	}
	for _, want := range wantLines {
		if !strings.Contains(unit, want+"\n") {
			t.Errorf("missing line %q in:\n%s", want, unit)
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 0 {
		t.Fatalf("expected zero writes in %s, got %v err=%v", dir, entries, err)
	}

	out.Reset()
	errs.Reset()
	code = serviceCommand(env{context.Background(), &out, &errs}, []string{
		"print-system-unit",
		"-c", `/etc/loop %h "quoted" \dir/task %u.yaml`,
		"--user", "alice_1",
		"--group", "svc-ops",
		"--binary", `/opt/bin %h/looptender "v1" \bin`,
		"--workdir", `/var/lib/loop %h/work`,
	}, serviceHost{})
	if code != exitOK {
		t.Fatalf("quoted exit=%d stderr=%q", code, errs.String())
	}
	q := out.String()
	for _, want := range []string{
		"User=alice_1\n",
		"Group=svc-ops\n",
		"WorkingDirectory=/var/lib/loop %%h/work\n",
		`ExecStart="/opt/bin %%h/looptender \"v1\" \\bin" "daemon" "-c" "/etc/loop %%h \"quoted\" \\dir/task %%u.yaml"`,
	} {
		if !strings.Contains(q, want) {
			t.Errorf("missing escaped %q in:\n%s", want, q)
		}
	}
}

func TestServicePrintSystemUnitValidationAndHelp(t *testing.T) {
	cases := []struct {
		name string
		args []string
		want int
	}{
		{"help", []string{"print-system-unit", "--help"}, exitOK},
		{"short-help", []string{"print-system-unit", "-h"}, exitOK},
		{"missing-user", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml"}, exitUsage},
		{"root-user", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml", "--user", "root"}, exitUsage},
		{"root-group", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml", "--user", "alice", "--group", "root"}, exitUsage},
		{"bad-user-uppercase", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml", "--user", "Alice"}, exitUsage},
		{"bad-user-newline", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml", "--user", "alice\nExecStart=/bin/sh"}, exitUsage},
		{"bad-group-chars", []string{"print-system-unit", "-c", "/etc/looptender/loop.yaml", "--user", "alice", "--group", "ops;id"}, exitUsage},
		{"config-newline", []string{"print-system-unit", "-c", "/etc/loop.yaml\nExecStart=/bin/sh", "--user", "alice"}, exitUsage},
		{"config-cr", []string{"print-system-unit", "-c", "/etc/loop\r.yaml", "--user", "alice"}, exitUsage},
		{"config-nul", []string{"print-system-unit", "-c", "/etc/loop\x00.yaml", "--user", "alice"}, exitUsage},
		{"binary-relative", []string{"print-system-unit", "-c", "/etc/loop.yaml", "--user", "alice", "--binary", "bin/looptender"}, exitUsage},
		{"binary-newline", []string{"print-system-unit", "-c", "/etc/loop.yaml", "--user", "alice", "--binary", "/usr/bin/lt\nUser=root"}, exitUsage},
		{"workdir-relative", []string{"print-system-unit", "-c", "/etc/loop.yaml", "--user", "alice", "--workdir", "relative/dir"}, exitUsage},
		{"workdir-newline", []string{"print-system-unit", "-c", "/etc/loop.yaml", "--user", "alice", "--workdir", "/var/lib\nUser=root"}, exitUsage},
		{"positional-arg", []string{"print-system-unit", "-c", "/etc/loop.yaml", "--user", "alice", "extra"}, exitUsage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var out, errs bytes.Buffer
			got := serviceCommand(env{context.Background(), &out, &errs}, tc.args, serviceHost{})
			if got != tc.want {
				t.Fatalf("got exit %d, want %d; stdout=%q stderr=%q", got, tc.want, out.String(), errs.String())
			}
			if out.Len() != 0 {
				t.Fatalf("expected empty stdout, got %q", out.String())
			}
		})
	}
}

func TestServiceBootStartLingerProbe(t *testing.T) {
	dir := t.TempDir()
	origDir := linuxLingerDir
	origQuery := loginctlLingerQuery
	t.Cleanup(func() {
		linuxLingerDir = origDir
		loginctlLingerQuery = origQuery
	})
	linuxLingerDir = dir

	queried := 0
	loginctlLingerQuery = func(ctx context.Context, username string) string {
		queried++
		return "no"
	}

	if err := os.WriteFile(filepath.Join(dir, "alice"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := defaultProbeLinuxLinger(context.Background(), "alice"); got != "yes" {
		t.Fatalf("linger file present: got %q, want yes", got)
	}
	if queried != 0 {
		t.Fatalf("expected no loginctl call when linger file exists, got %d", queried)
	}

	if got := defaultProbeLinuxLinger(context.Background(), "bob"); got != "no" {
		t.Fatalf("linger file absent + loginctl no: got %q, want no", got)
	}
	if queried != 1 {
		t.Fatalf("expected 1 loginctl call, got %d", queried)
	}

	loginctlLingerQuery = func(ctx context.Context, username string) string {
		queried++
		return "yes"
	}
	if got := defaultProbeLinuxLinger(context.Background(), "bob"); got != "yes" {
		t.Fatalf("loginctl yes: got %q, want yes", got)
	}

	loginctlLingerQuery = func(ctx context.Context, username string) string {
		queried++
		return "unknown"
	}
	if got := defaultProbeLinuxLinger(context.Background(), "bob"); got != "unknown" {
		t.Fatalf("loginctl unknown: got %q, want unknown", got)
	}

	beforeInvalid := queried
	for _, bad := range []string{"", "../alice", "alice;id", "Alice"} {
		if got := defaultProbeLinuxLinger(context.Background(), bad); got != "unknown" {
			t.Fatalf("invalid user %q: got %q, want unknown", bad, got)
		}
	}
	if queried != beforeInvalid {
		t.Fatalf("invalid usernames must not call loginctl")
	}
}

func makeFakeLinuxServiceEnv(t *testing.T, unitFileState string) (string, string, serviceHost, servicePlan, *[][]string) {
	t.Helper()
	root := t.TempDir()
	stateDir := filepath.Join(root, "state")
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cfgPath := filepath.Join(root, "looptender.yaml")
	cfgYAML := fmt.Sprintf("version: 1\nloop:\n  name: boot-test\n  state_dir: %q\n  adapter: process\n  provider: custom\n  process:\n    status_command: [\"/bin/true\"]\n    resume_command: [\"/bin/true\"]\n  prompt: \"Continue the fictional loop.\"\n  network:\n    check: \"off\"\n", stateDir)
	if err := os.WriteFile(cfgPath, []byte(cfgYAML), 0o600); err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	exe := filepath.Join(root, "bin", "looptender")
	if err := os.MkdirAll(filepath.Dir(exe), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exe, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	var calls [][]string
	var plan servicePlan
	h := serviceHost{
		platform:   "linux",
		home:       home,
		executable: exe,
		searchPath: "/usr/bin:/bin",
		uid:        1000,
	}
	canonState, err := canonicalFuturePath(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	canonCfg, err := filepath.EvalSymlinks(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	plan, err = newServicePlan(h, canonState, canonCfg)
	if err != nil {
		t.Fatal(err)
	}
	rec, err := json.MarshalIndent(plan, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := writeServiceFile(filepath.Join(canonState, h.recordName()), rec); err != nil {
		t.Fatal(err)
	}
	def, err := serviceDefinition(plan)
	if err != nil {
		t.Fatal(err)
	}
	if err := writeServiceFile(plan.Definition, def); err != nil {
		t.Fatal(err)
	}
	h.query = func(ctx context.Context, args ...string) ([]byte, int, error) {
		calls = append(calls, append([]string(nil), args...))
		if len(args) == 0 || args[0] != "show" {
			return nil, 1, fmt.Errorf("unexpected systemctl call: %v", args)
		}
		if len(args) >= 3 && strings.Contains(args[2], "MainPID") {
			return []byte(fmt.Sprintf("Id=%s\nLoadState=loaded\nActiveState=active\nFragmentPath=%s\nDropInPaths=\nMainPID=0\nInvocationID=\n", plan.Label, plan.Definition)), 0, nil
		}
		if len(args) >= 3 && strings.Contains(args[2], "ExecMainCode") {
			return []byte(fmt.Sprintf("Id=%s\nLoadState=loaded\nActiveState=active\nFragmentPath=%s\nDropInPaths=\nResult=success\nExecMainCode=0\nExecMainStatus=0\n", plan.Label, plan.Definition)), 0, nil
		}
		return []byte(fmt.Sprintf("Id=%s\nLoadState=loaded\nActiveState=active\nUnitFileState=%s\nFragmentPath=%s\nDropInPaths=\n", plan.Label, unitFileState, plan.Definition)), 0, nil
	}
	h.run = func(ctx context.Context, args ...string) (int, error) {
		calls = append(calls, append([]string(nil), args...))
		return 1, fmt.Errorf("unexpected mutating call: %v", args)
	}
	return canonCfg, canonState, h, plan, &calls
}

func TestServiceBootStartStatusDetection(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/services.md: background services are not supported on Windows")
	}
	origUser := currentLinuxUsername
	origProbe := probeLinuxLinger
	t.Cleanup(func() {
		currentLinuxUsername = origUser
		probeLinuxLinger = origProbe
	})
	currentLinuxUsername = func() string { return "alice" }

	cases := []struct {
		name          string
		unitFileState string
		linger        string
		wantBootStart string
		wantFixSub    string
		wantTextSub   string
	}{
		{
			name:          "enabled-linger-yes",
			unitFileState: "enabled",
			linger:        "yes",
			wantBootStart: "ok",
			wantTextSub:   "boot start: ok;",
		},
		{
			name:          "enabled-linger-no",
			unitFileState: "enabled",
			linger:        "no",
			wantBootStart: "no",
			wantFixSub:    "sudo loginctl enable-linger alice",
			wantTextSub:   "will not start at boot",
		},
		{
			name:          "disabled-linger-yes",
			unitFileState: "disabled",
			linger:        "yes",
			wantBootStart: "no",
			wantFixSub:    "systemctl --user enable ",
			wantTextSub:   "disabled",
		},
		{
			name:          "disabled-linger-no",
			unitFileState: "disabled",
			linger:        "no",
			wantBootStart: "no",
			wantFixSub:    "sudo loginctl enable-linger alice",
			wantTextSub:   "will not start at boot",
		},
		{
			name:          "enabled-linger-unknown",
			unitFileState: "enabled",
			linger:        "unknown",
			wantBootStart: "unknown",
			wantFixSub:    "sudo loginctl enable-linger alice",
			wantTextSub:   "boot-time start is not verified",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath, _, h, plan, calls := makeFakeLinuxServiceEnv(t, tc.unitFileState)
			probeLinuxLinger = func(ctx context.Context, username string) string {
				if username != "alice" {
					t.Errorf("probe username = %q, want alice", username)
				}
				return tc.linger
			}

			var out, errs bytes.Buffer
			code := serviceCommand(env{context.Background(), &out, &errs}, []string{"status", "-c", cfgPath, "--json"}, h)
			if code != exitOK {
				t.Fatalf("status --json exit=%d stderr=%q", code, errs.String())
			}
			var r serviceReport
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatalf("unmarshal: %v output=%s", err, out.String())
			}
			if r.BootStart != tc.wantBootStart {
				t.Fatalf("bootStart=%q want %q", r.BootStart, tc.wantBootStart)
			}
			if tc.wantFixSub != "" && !strings.Contains(r.BootStartFix, tc.wantFixSub) {
				t.Fatalf("bootStartFix=%q missing %q", r.BootStartFix, tc.wantFixSub)
			}
			if tc.wantBootStart == "no" && tc.unitFileState == "enabled" && !strings.Contains(r.BootStartFix, "looptender service print-system-unit") {
				t.Fatalf("bootStartFix=%q missing print-system-unit hint", r.BootStartFix)
			}
			if tc.unitFileState == "disabled" && !strings.Contains(r.BootStartFix, "systemctl --user enable "+plan.Label) {
				t.Fatalf("bootStartFix=%q missing unit enable command for %s", r.BootStartFix, plan.Label)
			}

			out.Reset()
			errs.Reset()
			code = serviceCommand(env{context.Background(), &out, &errs}, []string{"status", "-c", cfgPath}, h)
			if code != exitOK {
				t.Fatalf("status text exit=%d stderr=%q", code, errs.String())
			}
			if !strings.Contains(out.String(), tc.wantTextSub) {
				t.Fatalf("text output missing %q:\n%s", tc.wantTextSub, out.String())
			}
			if tc.wantFixSub != "" && !strings.Contains(out.String(), tc.wantFixSub) {
				t.Fatalf("text output missing fix %q:\n%s", tc.wantFixSub, out.String())
			}

			for _, c := range *calls {
				if len(c) == 0 || c[0] != "show" {
					t.Fatalf("status performed non-read-only manager call: %v", c)
				}
			}
		})
	}
}

func TestDoctorServiceBootStart(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/services.md: background services are not supported on Windows")
	}
	origHost := doctorServiceHostFn
	origUser := currentLinuxUsername
	origProbe := probeLinuxLinger
	t.Cleanup(func() {
		doctorServiceHostFn = origHost
		currentLinuxUsername = origUser
		probeLinuxLinger = origProbe
	})
	currentLinuxUsername = func() string { return "alice" }

	cases := []struct {
		name          string
		unitFileState string
		linger        string
		wantStatus    string
		wantFixSub    string
	}{
		{"ok", "enabled", "yes", "ok", ""},
		{"linger-off", "enabled", "no", "warning", "sudo loginctl enable-linger alice"},
		{"unit-disabled", "disabled", "yes", "warning", "systemctl --user enable "},
		{"linger-unknown", "enabled", "unknown", "unavailable", "sudo loginctl enable-linger alice"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfgPath, _, h, _, _ := makeFakeLinuxServiceEnv(t, tc.unitFileState)
			doctorServiceHostFn = func() serviceHost { return h }
			probeLinuxLinger = func(ctx context.Context, username string) string { return tc.linger }

			var out, errs bytes.Buffer
			code := doctor(env{context.Background(), &out, &errs}, []string{"-c", cfgPath, "--json"}, doctorExec)
			if code != exitOK {
				t.Fatalf("doctor exit=%d stderr=%q", code, errs.String())
			}
			var r doctorReport
			if err := json.Unmarshal(out.Bytes(), &r); err != nil {
				t.Fatalf("unmarshal: %v", err)
			}
			var found *doctorCheck
			for i := range r.Checks {
				if r.Checks[i].ID == "service.boot_start" {
					found = &r.Checks[i]
					break
				}
			}
			if found == nil {
				t.Fatalf("missing service.boot_start check in doctor report")
			}
			if found.Status != tc.wantStatus {
				t.Fatalf("status=%q want %q (msg=%q)", found.Status, tc.wantStatus, found.Message)
			}
			if tc.wantFixSub != "" && !strings.Contains(found.Fix, tc.wantFixSub) {
				t.Fatalf("fix=%q missing %q", found.Fix, tc.wantFixSub)
			}
		})
	}

	t.Run("offline-skips", func(t *testing.T) {
		cfgPath, _, h, _, _ := makeFakeLinuxServiceEnv(t, "enabled")
		doctorServiceHostFn = func() serviceHost { return h }
		probeLinuxLinger = func(ctx context.Context, username string) string { return "no" }

		var out, errs bytes.Buffer
		_ = doctor(env{context.Background(), &out, &errs}, []string{"-c", cfgPath, "--offline", "--json"}, doctorExec)
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, c := range r.Checks {
			if c.ID == "service.boot_start" {
				t.Fatalf("offline mode must not run service.boot_start")
			}
		}
	})

	t.Run("non-linux-skips", func(t *testing.T) {
		cfgPath, _, h, _, _ := makeFakeLinuxServiceEnv(t, "enabled")
		h.platform = "darwin"
		doctorServiceHostFn = func() serviceHost { return h }

		var out, errs bytes.Buffer
		_ = doctor(env{context.Background(), &out, &errs}, []string{"-c", cfgPath, "--json"}, doctorExec)
		var r doctorReport
		if err := json.Unmarshal(out.Bytes(), &r); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		for _, c := range r.Checks {
			if c.ID == "service.boot_start" {
				t.Fatalf("non-linux host must not emit service.boot_start")
			}
		}
	})
}
