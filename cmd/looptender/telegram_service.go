package main

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	telegramServiceLabel = "dev.looptender.telegram-poll"
	telegramServiceUnit  = "looptender-telegram-poll.service"
)

var (
	telegramServiceRun = func(argv []string) ([]byte, error) {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return exec.CommandContext(ctx, argv[0], argv[1:]...).CombinedOutput()
	}
	telegramServiceGOOS  = runtime.GOOS
	telegramServiceSleep = telegramSleepContext
	telegramServiceUID   = os.Getuid
)

const (
	telegramBootstrapAttempts = 5
	telegramBootstrapWait     = time.Second
)

func telegramPollerRunning(dir string) (bool, error) {
	return lock.Held(dir, telegramPollLock)
}

type telegramServicePlan struct {
	Kind       string
	File       string
	Body       []byte
	Install    [][]string
	Remove     [][]string
	Target     string
	Background string
}

func telegramLaunchdPrint(target string) (int, error) {
	_, err := telegramServiceRun([]string{"launchctl", "print", target})
	var exit interface{ ExitCode() int }
	if errors.As(err, &exit) {
		return exit.ExitCode(), nil
	}
	return 0, err
}

func telegramUnloadBackground(ctx context.Context, target string) bool {
	if launchdTargetState(telegramLaunchdPrint, target) != serviceLoaded {
		return true
	}
	_, _ = telegramServiceRun([]string{"launchctl", "bootout", target})
	for try := 1; launchdTargetState(telegramLaunchdPrint, target) != serviceAbsent; try++ {
		if try >= telegramBootstrapAttempts || telegramServiceSleep(ctx, telegramBootstrapWait) != nil {
			return false
		}
	}
	return true
}

func telegramReplaceable(path string) bool {
	st, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return true
	}
	if err != nil || !st.Mode().IsRegular() {
		return false
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	args := launchdProgramArguments(body)
	return bytes.Contains(body, []byte("<string>"+telegramServiceLabel+"</string>")) && len(args) >= 3 && args[1] == "telegram" && args[2] == "poll"
}

func telegramServiceFlags(args []string) string {
	flags := ""
	for i := 0; i+1 < len(args); i++ {
		if args[i] == "--dir" || args[i] == "--registry" {
			flags += " " + args[i] + " " + shellQuote(args[i+1])
			i++
		}
	}
	return flags
}

func telegramServiceState() (state, command string) {
	home, err := os.UserHomeDir()
	if err != nil || telegramServiceGOOS != "darwin" {
		return serviceUnknown, ""
	}
	plan, err := telegramServiceFor(telegramServiceGOOS, home, telegramServiceUID(), "looptender", nil)
	if err != nil {
		return serviceUnknown, ""
	}
	body, err := os.ReadFile(plan.File)
	if err != nil {
		return serviceUnknown, ""
	}
	return launchdServiceState(telegramLaunchdPrint, telegramServiceUID(), telegramServiceLabel),
		"looptender telegram service install" + telegramServiceFlags(launchdProgramArguments(body))
}

func telegramServiceFor(goos, home string, uid int, exe string, extra []string) (telegramServicePlan, error) {
	args := append([]string{exe, "telegram", "poll"}, extra...)
	switch goos {
	case "darwin":
		file := filepath.Join(home, "Library", "LaunchAgents", telegramServiceLabel+".plist")
		target := launchdLoginDomain(uid) + "/" + telegramServiceLabel
		background := launchdBackgroundDomain(uid) + "/" + telegramServiceLabel
		esc := func(v string) string {
			var b strings.Builder
			_ = xml.EscapeText(&b, []byte(v))
			return b.String()
		}
		var a strings.Builder
		for _, s := range args {
			a.WriteString("<string>" + esc(s) + "</string>")
		}
		body := []byte(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0"><dict>
<key>Label</key><string>` + telegramServiceLabel + `</string>
<key>ProgramArguments</key><array>` + a.String() + `</array>
<key>RunAtLoad</key><true/>
<key>KeepAlive</key><true/>
<key>ThrottleInterval</key><integer>60</integer>
<key>StandardOutPath</key><string>/dev/null</string>
<key>StandardErrorPath</key><string>/dev/null</string>
</dict></plist>
`)
		return telegramServicePlan{Kind: "launchd", File: file, Body: body, Target: target, Background: background,
			Install: [][]string{{"launchctl", "bootstrap", launchdLoginDomain(uid), file}},
			Remove:  [][]string{{"launchctl", "bootout", target}, {"launchctl", "bootout", background}}}, nil
	case "linux":
		file := filepath.Join(home, ".config", "systemd", "user", telegramServiceUnit)
		q := make([]string, len(args))
		for i, s := range args {
			q[i] = systemdQuote(s)
		}
		body := []byte("[Unit]\nDescription=looptender Telegram poller (Resume, Pause and Stop from the phone)\n\n[Service]\nType=exec\nExecStart=" + strings.Join(q, " ") +
			"\nEnvironment=\"BB_THREAD_ID=\"\nUnsetEnvironment=" + telegram.TokenEnv + " " + telegram.APIURLEnv + "\nRestart=always\nRestartSec=30s\nStandardOutput=null\nStandardError=null\n\n[Install]\nWantedBy=default.target\n")
		return telegramServicePlan{Kind: "systemd", File: file, Body: body, Target: telegramServiceUnit,
			Install: [][]string{{"systemctl", "--user", "daemon-reload"}, {"systemctl", "--user", "enable", "--now", telegramServiceUnit}},
			Remove:  [][]string{{"systemctl", "--user", "disable", "--now", telegramServiceUnit}, {"systemctl", "--user", "daemon-reload"}}}, nil
	}
	return telegramServicePlan{}, errors.New("a Telegram poller service is not available on this platform; run looptender telegram poll in a terminal")
}

func telegramServiceCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf("usage: looptender telegram service install|status|uninstall [--dir DIR] [--registry DIR] [--dry-run]")
		return exitUsage
	}
	sub := args[0]
	fs := flag.NewFlagSet("telegram service "+sub, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "private state directory for Telegram pairing (default: user state dir)")
	regFlag := fs.String("registry", "", "private loop registry directory (default: user registry dir)")
	dryRun := fs.Bool("dry-run", false, "install/uninstall: print what would be written and run, and change nothing")
	if err := fs.Parse(args[1:]); err != nil || fs.NArg() != 0 {
		return exitUsage
	}
	dir, err := resolveTelegramDir(*dirFlag)
	if err != nil {
		e.errf("telegram service: %v", err)
		return exitFailed
	}
	home, err := os.UserHomeDir()
	if err != nil {
		e.errf("telegram service: no home directory")
		return exitFailed
	}
	exe, err := launchExecutable()
	if err != nil {
		e.errf("telegram service: cannot locate the looptender executable")
		return exitFailed
	}
	var extra []string
	if *dirFlag != "" {
		extra = append(extra, "--dir", dir)
	}
	if *regFlag != "" {
		r, err := filepath.Abs(*regFlag)
		if err != nil {
			return exitUsage
		}
		extra = append(extra, "--registry", r)
	}
	plan, err := telegramServiceFor(telegramServiceGOOS, home, telegramServiceUID(), exe, extra)
	if err != nil {
		e.errf("telegram service: %v", err)
		return exitFailed
	}
	switch sub {
	case "install":
		if os.Getenv("BB_THREAD_ID") != "" || os.Getenv(control.SupervisedLoopVar) != "" {
			e.errf("telegram service install refused, nothing changed: run it yourself in Terminal, not from a BB thread or a supervised session")
			return exitFailed
		}
		if _, paired, err := telegram.LoadPairing(dir); err != nil || !paired {
			e.errf("telegram service install refused, nothing changed: Telegram is not paired; run looptender telegram setup first")
			return exitFailed
		}
		if *dryRun {
			fmt.Fprintf(e.stdout, "Would write %s:\n%s\nWould run:\n", plan.File, plan.Body)
			for _, c := range plan.Install {
				fmt.Fprintf(e.stdout, "  %s\n", strings.Join(c, " "))
			}
			return exitOK
		}
		write := writeServiceFile
		if plan.Kind == "launchd" {
			if !telegramReplaceable(plan.File) {
				e.errf("telegram service install refused, nothing changed: %s exists and is not a Telegram poller property list this command wrote; look at it and move it away first", plan.File)
				return exitFailed
			}
			write = func(path string, b []byte) error { return snapshot.WriteFileAtomic(path, b, 0o600, false) }
			if launchdTargetState(telegramLaunchdPrint, launchdLoginDomain(telegramServiceUID())) == serviceAbsent {
				e.errf("telegram service install refused, nothing changed: this user is not logged in at the Mac's own screen, and the service runs in that login session; log in there, then run it again")
				return exitFailed
			}
			if !telegramUnloadBackground(e.ctx, plan.Background) {
				e.errf("telegram service install stopped, no file changed: the copy an earlier install loaded (%s) is still loaded, and a second one must not start beside it. Run the same command again in a minute", plan.Background)
				return exitFailed
			}
		}
		if err := os.MkdirAll(filepath.Dir(plan.File), 0o700); err != nil {
			e.errf("telegram service install: %v", err)
			return exitFailed
		}
		if err := write(plan.File, plan.Body); err != nil {
			e.errf("telegram service install: the service file could not be written: %v", err)
			return exitFailed
		}
		attempts := 1
		if plan.Kind == "launchd" {
			_, _ = telegramServiceRun([]string{"launchctl", "bootout", plan.Target})
			attempts = telegramBootstrapAttempts
		}
		for _, c := range plan.Install {
			out, err := telegramServiceRun(c)
			for try := 1; err != nil && try < attempts; try++ {
				if telegramServiceSleep(e.ctx, telegramBootstrapWait) != nil {
					break
				}
				out, err = telegramServiceRun(c)
			}
			if err != nil {
				e.errf("telegram service install: %s failed: %s", strings.Join(c, " "), strings.TrimSpace(string(out)))
				if plan.Kind == "launchd" {
					flags := ""
					for _, a := range extra {
						flags += " " + shellQuote(a)
					}
					if telegramRemoveOwnServiceFile(plan.File, plan.Body) {
						e.errf("No Telegram poller is running now. Bring it back with: looptender telegram service install%s", flags)
					} else {
						e.errf("No Telegram poller is running now, and the service file this install wrote could not be removed. Bring it back with: looptender telegram service uninstall && looptender telegram service install%s", flags)
					}
				}
				return exitFailed
			}
		}
		fmt.Fprintf(e.stdout, "Installed the Telegram poller (%s, %s). Incoming /status, /help and phone buttons require the poller to stay running and connected; send /status to verify a reply.\n", plan.Kind, plan.Target)
		if plan.Kind == "systemd" && !lingerOn() {
			fmt.Fprintln(e.stdout, "Lingering is off for this user, so the poller stops when you log out: `loginctl enable-linger` keeps it running.")
		}
		return exitOK
	case "uninstall":
		if *dryRun {
			fmt.Fprintln(e.stdout, "Would run:")
			for _, c := range plan.Remove {
				fmt.Fprintf(e.stdout, "  %s\n", strings.Join(c, " "))
			}
			fmt.Fprintf(e.stdout, "Would remove %s\n", plan.File)
			return exitOK
		}
		for _, c := range plan.Remove {
			_, _ = telegramServiceRun(c)
		}
		if err := os.Remove(plan.File); err != nil && !errors.Is(err, os.ErrNotExist) {
			e.errf("telegram service uninstall: %v", err)
			return exitFailed
		}
		fmt.Fprintln(e.stdout, "Removed the Telegram poller service. Pairing and token are unchanged (looptender telegram disconnect removes them).")
		return exitOK
	case "status":
		_, statErr := os.Stat(plan.File)
		state, command := telegramServiceState()
		switch {
		case statErr == nil && state == serviceLoaded:
			fmt.Fprintf(e.stdout, "Service: installed and loaded (%s)\n", plan.File)
		case statErr == nil && state == serviceLoadedUntilRestart:
			fmt.Fprintf(e.stdout, "Service: installed and loaded by an earlier version, but not expected to load again after a restart (%s). Install it again, yourself, in Terminal: %s\n", plan.File, command)
		case statErr == nil && state == serviceAbsent:
			fmt.Fprintf(e.stdout, "Service: installed but not loaded, for example after a restart (%s). Load it yourself, in Terminal: %s\n", plan.File, command)
		case statErr == nil:
			fmt.Fprintf(e.stdout, "Service: installed (%s; service file present, manager health unverified)\n", plan.File)
		case errors.Is(statErr, os.ErrNotExist):
			fmt.Fprintf(e.stdout, "Service: not installed (%s)\n", plan.File)
		default:
			fmt.Fprintln(e.stdout, "Service: unknown (service file could not be inspected)")
		}
		printTelegramPollerGuidance(e.stdout, dir, false)
		if running, err := telegramPollerRunning(dir); err == nil && !running {
			if last := readPollerExit(dir); last != "" {
				fmt.Fprintf(e.stdout, "Last exit: %s\n", last)
			}
		}
		return exitOK
	}
	e.errf("usage: looptender telegram service install|status|uninstall [--dir DIR] [--registry DIR] [--dry-run]")
	return exitUsage
}

func readPollerExit(dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, telegramPollerLastErrorFile))
	if err != nil {
		return ""
	}
	line := strings.TrimSpace(strings.SplitN(string(b), "\n", 2)[0])
	if len(line) > 200 {
		line = line[:200]
	}
	return line
}

var telegramRemoveOwnServiceFile = func(path string, body []byte) bool {
	got, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(got, body) {
		return false
	}
	return os.Remove(path) == nil
}
