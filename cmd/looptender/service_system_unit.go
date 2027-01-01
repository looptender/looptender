package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

var linuxAccountNamePattern = regexp.MustCompile(`^[a-z_][a-z0-9_-]{0,31}$`)

var (
	linuxLingerDir       = "/var/lib/systemd/linger"
	currentLinuxUsername = defaultLinuxUsername
	probeLinuxLinger     = defaultProbeLinuxLinger
	loginctlLingerQuery  = defaultLoginctlLingerQuery
	doctorServiceHostFn  = localServiceHost
)

func validLinuxAccountName(name string) bool {
	return name != "" && name != "root" && linuxAccountNamePattern.MatchString(name)
}

func cleanSystemUnitPath(raw string, allowRelative bool) (string, error) {
	if raw == "" {
		return "", errors.New("path must not be empty")
	}
	if !utf8.ValidString(raw) || containsServiceControl(raw) {
		return "", errors.New("path must not contain control characters or invalid UTF-8")
	}
	if strings.HasPrefix(raw, "/") {
		cleaned := path.Clean(raw)
		if !utf8.ValidString(cleaned) || containsServiceControl(cleaned) {
			return "", errors.New("path must not contain control characters")
		}
		return cleaned, nil
	}
	if !allowRelative {
		return "", errors.New("must be an absolute path")
	}
	abs, err := filepath.Abs(raw)
	if err != nil {
		return "", err
	}
	abs = filepath.Clean(abs)
	if !utf8.ValidString(abs) || containsServiceControl(abs) {
		return "", errors.New("path must not contain control characters")
	}
	return abs, nil
}

func systemUnitDir(p string) string {
	if strings.HasPrefix(p, "/") {
		return path.Dir(p)
	}
	return filepath.Dir(p)
}

func renderSystemdSystemUnit(username, group, binaryPath, configPath, workdir string) string {
	escapedWorkdir := strings.ReplaceAll(workdir, "%", "%%")
	execStart := systemdQuote(binaryPath) + ` "daemon" "-c" ` + systemdQuote(configPath)
	return "[Unit]\n" +
		"Description=looptender loop supervisor\n" +
		"After=network-online.target\n" +
		"Wants=network-online.target\n" +
		"\n" +
		"[Service]\n" +
		"Type=exec\n" +
		"User=" + username + "\n" +
		"Group=" + group + "\n" +
		"WorkingDirectory=" + escapedWorkdir + "\n" +
		"ExecStart=" + execStart + "\n" +
		"Environment=\"BB_THREAD_ID=\"\n" +
		"UMask=0077\n" +
		"NoNewPrivileges=yes\n" +
		"Restart=on-failure\n" +
		"RestartSec=30s\n" +
		"TimeoutStopSec=10s\n" +
		"KillMode=process\n" +
		systemdKeepAfterMemoryKill +
		"StandardOutput=null\n" +
		"StandardError=journal\n" +
		"\n" +
		"[Install]\n" +
		"WantedBy=multi-user.target\n"
}

func servicePrintSystemUnitCommand(e env, args []string) int {
	fs := flag.NewFlagSet("service print-system-unit", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	cfgPath := fs.String("c", "", configFlagHelp("path to loop config file"))
	userFlag := fs.String("user", "", "unprivileged Linux username to run the supervisor (required; root is refused)")
	groupFlag := fs.String("group", "", "unprivileged Linux group (defaults to --user; root is refused)")
	binaryFlag := fs.String("binary", "/usr/local/bin/looptender", "absolute path to the looptender binary on the target system")
	workdirFlag := fs.String("workdir", "", "working directory for the supervisor (defaults to the config directory)")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 {
		e.errf("service print-system-unit: no positional arguments")
		return exitUsage
	}
	username := *userFlag
	if username == "" {
		e.errf("service print-system-unit: --user is required")
		return exitUsage
	}
	if username == "root" {
		e.errf("service print-system-unit: refusing root user; specify an unprivileged Linux user")
		return exitUsage
	}
	if !validLinuxAccountName(username) {
		e.errf("service print-system-unit: invalid --user; must match ^[a-z_][a-z0-9_-]{0,31}$")
		return exitUsage
	}
	group := *groupFlag
	if group == "" {
		group = username
	}
	if group == "root" {
		e.errf("service print-system-unit: refusing root group; specify an unprivileged Linux group")
		return exitUsage
	}
	if !validLinuxAccountName(group) {
		e.errf("service print-system-unit: invalid --group; must match ^[a-z_][a-z0-9_-]{0,31}$")
		return exitUsage
	}
	if !configDefault(e, "service print-system-unit", fs, cfgPath) {
		return exitUsage
	}
	absConfig, err := cleanSystemUnitPath(*cfgPath, true)
	if err != nil {
		e.errf("service print-system-unit: invalid -c: %v", err)
		return exitUsage
	}
	binaryPath, err := cleanSystemUnitPath(*binaryFlag, false)
	if err != nil {
		e.errf("service print-system-unit: invalid --binary: %v", err)
		return exitUsage
	}
	workdir := systemUnitDir(absConfig)
	if *workdirFlag != "" {
		workdir, err = cleanSystemUnitPath(*workdirFlag, false)
		if err != nil {
			e.errf("service print-system-unit: invalid --workdir: %v", err)
			return exitUsage
		}
	}
	unit := renderSystemdSystemUnit(username, group, binaryPath, absConfig, workdir)
	_, _ = io.WriteString(e.stdout, unit)
	return exitOK
}

func defaultLinuxUsername() string {
	if u, err := user.Current(); err == nil && linuxAccountNamePattern.MatchString(u.Username) {
		return u.Username
	}
	if name := os.Getenv("USER"); linuxAccountNamePattern.MatchString(name) {
		return name
	}
	return ""
}

func defaultProbeLinuxLinger(ctx context.Context, username string) string {
	if !linuxAccountNamePattern.MatchString(username) {
		return "unknown"
	}
	if info, err := os.Lstat(filepath.Join(linuxLingerDir, username)); err == nil && info.Mode().IsRegular() {
		return "yes"
	}
	state := loginctlLingerQuery(ctx, username)
	if state == "yes" || state == "no" {
		return state
	}
	return "unknown"
}

func defaultLoginctlLingerQuery(ctx context.Context, username string) string {
	if !linuxAccountNamePattern.MatchString(username) {
		return "unknown"
	}
	qctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	bin := "/usr/bin/loginctl"
	if _, err := os.Stat(bin); err != nil {
		found, err := exec.LookPath("loginctl")
		if err != nil {
			return "unknown"
		}
		bin = found
	}
	out, err := doctorExec(qctx, bin, []string{"show-user", username, "--property=Linger", "--value"}, nil, "")
	if err != nil {
		return "unknown"
	}
	switch strings.TrimSpace(string(out)) {
	case "yes":
		return "yes"
	case "no":
		return "no"
	default:
		return "unknown"
	}
}

type systemdBootStart struct {
	Status  string
	Message string
	Fix     string
}

func assessSystemdBootStart(registration, unitFileState, label, configPath, username, linger string) systemdBootStart {
	userDisplay := username
	if !linuxAccountNamePattern.MatchString(userDisplay) {
		userDisplay = "<user>"
	}
	lingerCmd := "sudo loginctl enable-linger " + userDisplay
	sysUnitUser := userDisplay
	if sysUnitUser == "root" {
		sysUnitUser = "<user>"
	}
	cfgArg := "<config>"
	if configPath != "" {
		cfgArg = shellQuote(configPath)
	}
	sysUnitCmd := fmt.Sprintf("looptender service print-system-unit --user %s -c %s", sysUnitUser, cfgArg)
	enableCmd := "systemctl --user enable " + label

	if registration != "loaded" {
		if registration == "absent" {
			return systemdBootStart{
				Status:  "no",
				Message: "The systemd user unit is not registered, so it will not start at boot.",
				Fix:     "Reinstall the user service or install a system unit printed by: " + sysUnitCmd,
			}
		}
		return systemdBootStart{
			Status:  "unknown",
			Message: "Systemd user unit registration is unknown; boot-time start is not verified.",
		}
	}

	switch unitFileState {
	case "disabled":
		switch linger {
		case "no":
			return systemdBootStart{
				Status:  "no",
				Message: "The systemd user unit is disabled and login lingering is off for " + userDisplay + ", so it will not start at boot without a login session.",
				Fix:     enableCmd + " && " + lingerCmd + " (or install a system unit printed by: " + sysUnitCmd + ")",
			}
		case "yes":
			return systemdBootStart{
				Status:  "no",
				Message: "The systemd user unit is disabled, so it will not start at boot.",
				Fix:     enableCmd,
			}
		default:
			return systemdBootStart{
				Status:  "no",
				Message: "The systemd user unit is disabled and login lingering status is unknown, so it will not start at boot.",
				Fix:     enableCmd + " (and verify lingering with " + lingerCmd + ")",
			}
		}
	case "enabled":
		switch linger {
		case "yes":
			return systemdBootStart{
				Status:  "ok",
				Message: "The systemd user unit is enabled and login lingering is on for " + userDisplay + ", so systemd can start it at boot without a login session.",
			}
		case "no":
			return systemdBootStart{
				Status:  "no",
				Message: "The systemd user unit is enabled, but login lingering is off for " + userDisplay + ", so it will not start at boot without a login session.",
				Fix:     lingerCmd + " (or install a system unit printed by: " + sysUnitCmd + ")",
			}
		default:
			return systemdBootStart{
				Status:  "unknown",
				Message: "The systemd user unit is enabled, but login lingering status for " + userDisplay + " could not be determined; boot-time start is not verified.",
				Fix:     lingerCmd + " (or install a system unit printed by: " + sysUnitCmd + ")",
			}
		}
	default:
		return systemdBootStart{
			Status:  "unknown",
			Message: "The systemd user unit enablement state is unknown; boot-time start is not verified.",
		}
	}
}

func doctorServiceBootStart(ctx context.Context, r *doctorReport, stateDir string, offline bool) {
	if offline {
		return
	}
	h := doctorServiceHostFn()
	if h.platform != "linux" {
		return
	}
	dir, err := canonicalFuturePath(stateDir)
	if err != nil {
		return
	}
	p, exists, err := readServicePlan(h, dir)
	if !exists {
		return
	}
	if err != nil {
		r.add("service.boot_start", "unavailable", "Systemd user service record could not be validated, so boot-time start was not checked.", "Run looptender service status to inspect the recorded service.")
		return
	}
	ss := inspectSystemd(ctx, h, p)
	bs := inspectSystemdBootStart(ctx, p, ss)
	status := "unavailable"
	switch bs.Status {
	case "ok":
		status = "ok"
	case "no":
		status = "warning"
	}
	r.add("service.boot_start", status, bs.Message, bs.Fix)
	if b, present, err := readServiceFile(p.Definition); err == nil && present && earlierServiceDefinition(p, b) {
		r.add("service.memory_policy", "warning", serviceMemoryKillWarning, "Run: "+serviceUpdateCommand(p))
	}
}
