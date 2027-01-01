package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

func (h serviceHost) backend() string {
	if h.platform == "linux" {
		return "systemd"
	}
	return "launchd"
}
func (h serviceHost) recordName() string { return "service-" + h.backend() + ".json" }
func (h serviceHost) definitionDir() string {
	if h.platform == "linux" {
		base := h.configHome
		if base == "" {
			base = filepath.Join(h.home, ".config")
		}
		return filepath.Join(base, "systemd", "user")
	}
	return filepath.Join(h.home, "Library", "LaunchAgents")
}
func (h serviceHost) definitionSuffix() string {
	if h.platform == "linux" {
		return ""
	}
	return ".plist"
}
func serviceDefinition(p servicePlan) ([]byte, error) {
	if p.Backend == "systemd" {
		return systemdDefinition(p), nil
	}
	return launchdDefinition(p)
}

func systemdQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, `%`, `%%`).Replace(s) + `"`
}

const systemdKeepAfterMemoryKill = "OOMPolicy=continue\n"

func systemdDefinition(p servicePlan) []byte {
	args := serviceArguments(p)
	args[0] = ":" + args[0]
	for i := range args {
		args[i] = systemdQuote(args[i])
	}
	return []byte("[Unit]\nDescription=keepgoing loop supervisor\n\n[Service]\nType=exec\nExecStart=" + strings.Join(args, " ") + "\nWorkingDirectory=" + strings.ReplaceAll(filepath.Dir(p.Config)+"/", "%", "%%") + "\nEnvironment=" + systemdQuote("PATH="+p.SearchPath) + " \"BB_THREAD_ID=\"\nRestart=on-failure\nRestartSec=30s\nTimeoutStopSec=10s\nKillMode=process\n" + systemdKeepAfterMemoryKill + "StandardOutput=null\nStandardError=null\n\n[Install]\nWantedBy=default.target\n")
}

func earlierServiceDefinition(p servicePlan, actual []byte) bool {
	return p.Backend == "systemd" && bytes.Equal(actual, bytes.Replace(systemdDefinition(p), []byte("\n"+systemdKeepAfterMemoryKill), []byte("\n"), 1))
}

func managedServiceDefinition(p servicePlan, actual []byte) bool {
	current, err := serviceDefinition(p)
	return err == nil && (bytes.Equal(actual, current) || earlierServiceDefinition(p, actual))
}

const systemctlLimit = 10 * time.Second

func systemctlQuery(ctx context.Context, args ...string) ([]byte, int, error) {
	return systemctlWithin(ctx, systemctlLimit, args...)
}

func systemctlWithin(ctx context.Context, limit time.Duration, args ...string) ([]byte, int, error) {
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	out, err := doctorExec(ctx, "/usr/bin/systemctl", append([]string{"--user", "--no-pager", "--no-ask-password"}, args...), nil, "")
	if ctx.Err() != nil {
		return nil, -1, errors.New("systemctl timed out or cancelled")
	}
	if err == nil {
		return out, 0, nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return out, exit.ExitCode(), nil
	}
	return nil, -1, errors.New("systemctl unavailable or output exceeded limit")
}

type systemdState struct{ registration, active, unitFile string }

func inspectSystemd(ctx context.Context, h serviceHost, p servicePlan) systemdState {
	unknown := systemdState{registration: "unknown"}
	out, code, err := h.query(ctx, "show", "--all", "--property=Id,LoadState,ActiveState,UnitFileState,FragmentPath,DropInPaths", p.Label)
	if err != nil || code != 0 || len(out) > 65536 {
		return unknown
	}
	props := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(string(out), "\n"), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			return unknown
		}
		if _, dup := props[k]; dup {
			return unknown
		}
		switch k {
		case "Id", "LoadState", "ActiveState", "UnitFileState", "FragmentPath", "DropInPaths":
		default:
			return unknown
		}
		props[k] = v
	}
	if len(props) != 6 || props["Id"] != p.Label || props["DropInPaths"] != "" {
		return unknown
	}
	if props["LoadState"] == "not-found" && props["ActiveState"] == "inactive" && props["FragmentPath"] == "" && props["UnitFileState"] == "" {
		return systemdState{registration: "absent", active: "inactive"}
	}
	if code != 0 || props["LoadState"] != "loaded" {
		return unknown
	}
	expected, e1 := canonicalFuturePath(p.Definition)
	actual, e2 := canonicalFuturePath(props["FragmentPath"])
	if !filepath.IsAbs(props["FragmentPath"]) || e1 != nil || e2 != nil || actual != expected {
		return unknown
	}
	switch props["ActiveState"] {
	case "active", "inactive", "failed", "activating", "deactivating", "reloading":
	default:
		return unknown
	}
	switch props["UnitFileState"] {
	case "enabled", "disabled":
	case "":
		if _, present, err := readServiceFile(p.Definition); err != nil || present || props["ActiveState"] != "inactive" {
			return unknown
		}
	default:
		return unknown
	}
	return systemdState{"loaded", props["ActiveState"], props["UnitFileState"]}
}

func inspectSystemdBootStart(ctx context.Context, p servicePlan, ss systemdState) systemdBootStart {
	username := currentLinuxUsername()
	linger := "unknown"
	if ss.registration == "loaded" {
		linger = probeLinuxLinger(ctx, username)
	}
	return assessSystemdBootStart(ss.registration, ss.unitFile, p.Label, p.Config, username, linger)
}

func systemdFilesMatch(h serviceHost, p servicePlan) bool {
	current, exists, err := readServicePlan(h, p.StateDir)
	if err != nil || !exists || current != p {
		return false
	}
	b, present, err := readServiceFile(p.Definition)
	return err == nil && present && bytes.Equal(b, systemdDefinition(p))
}

func activateSystemdService(e env, h serviceHost, p servicePlan, r serviceReport, asJSON bool) int {
	fail := func() int {
		e.errf("service: installation incomplete; files retained; inspect service status/remove")
		return exitFailed
	}
	if err := serviceManager(e.ctx, h, "daemon-reload"); err != nil {
		e.errf("service: %v", err)
		return fail()
	}
	if s := inspectSystemd(e.ctx, h, p); s.registration != "loaded" || s.active != "inactive" || s.unitFile != "disabled" {
		return fail()
	}
	for _, args := range [][]string{{"enable", p.Label}, {"start", p.Label}} {
		if !systemdFilesMatch(h, p) || inspectSystemd(e.ctx, h, p).registration != "loaded" {
			return fail()
		}
		if err := serviceManager(e.ctx, h, args...); err != nil {
			e.errf("service: %v", err)
			return fail()
		}
	}
	s := inspectSystemd(e.ctx, h, p)
	r.Registration, r.ActiveState, r.UnitFileState = s.registration, s.active, s.unitFile
	r.Recorded, r.DefinitionPresent = true, true
	if s.registration != "loaded" || s.active != "active" || s.unitFile != "enabled" {
		return fail()
	}
	r.Message = "User unit installed, enabled, and started. Loop controls and ownership are unchanged; use enable explicitly if disabled. Manager state does not establish a healthy loop or provider."
	return printService(e, r, asJSON, exitOK)
}

func systemdMemoryKillPolicy(ctx context.Context, h serviceHost, p servicePlan) string {
	out, code, err := h.query(ctx, "show", "--property=OOMPolicy", p.Label)
	if err != nil || code != 0 {
		return ""
	}
	value, _ := strings.CutPrefix(strings.TrimSpace(string(out)), "OOMPolicy=")
	return value
}

func updateSystemdService(e env, h serviceHost, p servicePlan, definition []byte, r serviceReport, asJSON bool) int {
	s := inspectSystemd(e.ctx, h, p)
	if s.registration != "loaded" {
		e.errf("service: the unit was written by an earlier version, but its registration could not be verified; nothing changed; inspect service status")
		return exitFailed
	}
	if b, present, err := readServiceFile(p.Definition); err != nil || !present || !earlierServiceDefinition(p, b) {
		e.errf("service: definition changed during the update; nothing changed")
		return exitFailed
	}
	if err := snapshot.WriteFileAtomic(p.Definition, definition, 0o600, true); err != nil {
		e.errf("service: cannot write the updated definition; the earlier one is unchanged")
		return exitFailed
	}
	if err := serviceManager(e.ctx, h, "daemon-reload"); err != nil {
		e.errf("service: %v; the unit file is updated but systemd has not read it; run systemctl --user daemon-reload", err)
		return exitFailed
	}
	s = inspectSystemd(e.ctx, h, p)
	r.Registration, r.ActiveState, r.UnitFileState = s.registration, s.active, s.unitFile
	if s.registration != "loaded" {
		e.errf("service: the unit file is updated, but its registration could not be verified afterwards; inspect service status")
		return exitFailed
	}
	if systemdMemoryKillPolicy(e.ctx, h, p) != "continue" {
		e.errf("service: the unit file is updated, but systemd does not report OOMPolicy=continue for it; systemd 243 or later is needed")
		return exitFailed
	}
	r.Message = "User unit updated in place and reloaded; systemd reports OOMPolicy=continue. The service was not restarted, and its recorded paths, loop controls and ownership are unchanged."
	return printService(e, r, asJSON, exitOK)
}

func removeSystemdService(e env, h serviceHost, p servicePlan, r serviceReport, asJSON bool) int {
	fail := func() int {
		e.errf("service: removal incomplete; recovery record retained; inspect service status/remove")
		return exitFailed
	}
	s := inspectSystemd(e.ctx, h, p)
	if s.registration == "unknown" {
		return fail()
	}
	_, present, err := readServiceFile(p.Definition)
	if err != nil {
		return fail()
	}
	if (s.registration == "loaded" && s.unitFile != "") || present {
		if err := serviceManager(e.ctx, h, "disable", p.Label); err != nil {
			e.errf("service: %v", err)
			return fail()
		}
	}
	s = inspectSystemd(e.ctx, h, p)
	if s.registration == "unknown" {
		return fail()
	}
	if s.registration == "loaded" {
		if s.unitFile != "disabled" && s.unitFile != "" {
			return fail()
		}
		if err := serviceManager(e.ctx, h, "stop", p.Label); err != nil {
			e.errf("service: %v", err)
			return fail()
		}
		s = inspectSystemd(e.ctx, h, p)
	}
	if s.registration != "absent" && (s.registration != "loaded" || s.active != "inactive" || (s.unitFile != "disabled" && s.unitFile != "")) {
		return fail()
	}
	link := filepath.Join(filepath.Dir(p.Definition), "default.target.wants", p.Label)
	if _, err := os.Lstat(link); !errors.Is(err, os.ErrNotExist) {
		return fail()
	}
	daemonLock, err := waitServiceDaemonExit(e.ctx, p.StateDir)
	if err != nil {
		e.errf("service: daemon exit not verified")
		return fail()
	}
	defer daemonLock.Release()
	current, exists, err := readServicePlan(h, p.StateDir)
	if err != nil || !exists || current != p {
		return fail()
	}
	b, present, err := readServiceFile(p.Definition)
	if err != nil || (present && !managedServiceDefinition(p, b)) {
		return fail()
	}
	if present {
		if err := os.Remove(p.Definition); err != nil {
			return fail()
		}
	}
	if err := serviceManager(e.ctx, h, "daemon-reload"); err != nil {
		e.errf("service: %v", err)
		return fail()
	}
	if inspectSystemd(e.ctx, h, p).registration != "absent" {
		return fail()
	}
	if err := removeServiceFiles(h, p.StateDir, p); err != nil {
		return fail()
	}
	r.Recorded, r.DefinitionPresent, r.Registration = false, false, "absent"
	r.ActiveState, r.UnitFileState = "inactive", ""
	r.Message = "Managed user unit disabled, stopped, and removed; manager reloaded and absence verified. Loop controls unchanged; no agent stop command sent. Other schedulers unchanged."
	return printService(e, r, asJSON, exitOK)
}
