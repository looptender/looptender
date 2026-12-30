//go:build darwin || linux

package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
)

var (
	routerFrontIdleWait  = 30 * time.Second
	routerFrontIdlePause = time.Second
)

const routerRestartLimit = 30 * time.Second

const (
	programNotRunning = "not_running"
	programInstalled  = "installed"
	programDifferent  = "different"
	programUnknown    = "unknown"
)

func linuxProcessProgram(pid int) string {
	return "/proc/" + strconv.Itoa(pid) + "/exe"
}

func routerMainPID(ctx context.Context, h routerServiceHost, label string) (int, bool) {
	out, code, err := h.query(ctx, "show", "--property=MainPID", label)
	if err != nil || code != 0 {
		return 0, false
	}
	value, found := strings.CutPrefix(strings.TrimSpace(string(out)), "MainPID=")
	pid, err := strconv.Atoi(value)
	return pid, found && err == nil && pid >= 0
}

func routerRunningProgram(ctx context.Context, h routerServiceHost, rec routerServiceRecord, label string) string {
	if h.program == nil || h.query == nil {
		return programInstalled
	}
	installed, state := serviceBinaryDigest(ctx, rec.Executable)
	if state != "available" {
		return programUnknown
	}
	for range 3 {
		pid, known := routerMainPID(ctx, h, label)
		if !known {
			return programUnknown
		}
		if pid == 0 {
			return programNotRunning
		}
		running, state := serviceBinaryDigest(ctx, h.program(pid))
		if again, known := routerMainPID(ctx, h, label); !known || again != pid {
			continue
		}
		switch {
		case state != "available":
			return programUnknown
		case running == installed:
			return programInstalled
		}
		return programDifferent
	}
	return programUnknown
}

func routerSystemctlLimit(args []string) time.Duration {
	if len(args) > 0 && args[0] == "restart" {
		return routerRestartLimit
	}
	return systemctlLimit
}

func routerFrontIdle(e env, rec routerServiceRecord) (idle bool, open int64) {
	target, ok := routerServiceFront(rec)
	if !ok {
		return false, 0
	}
	absent, told := true, false
	for start := time.Now(); ; {
		verdict, health, err := queryFront(e.ctx, target, ownFrontLimit)
		if verdict == frontAnswers {
			if open = health.Open; open == 0 {
				return true, 0
			}
		}
		absent = absent && (errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.ECONNRESET))
		if e.ctx.Err() != nil {
			return false, open
		}
		if time.Since(start) >= routerFrontIdleWait {
			return absent, open
		}
		if !told {
			told = true
			e.errf("router service: waiting up to %s to restart the front when no request is open through it", routerFrontIdleWait)
		}
		select {
		case <-e.ctx.Done():
		case <-time.After(routerFrontIdlePause):
		}
	}
}

func routerRestartCommand(rec routerServiceRecord, labels ...string) string {
	command := "`systemctl --user restart " + strings.Join(labels, " ") + "`"
	if slices.Contains(labels, rec.FrontLabel) {
		return command + ", which cuts requests open through the front; their sessions have to send them again"
	}
	return command
}

func routerProgramUnread(rec routerServiceRecord, label string) string {
	name := "router"
	if label == rec.FrontLabel {
		name = "front"
	}
	return " Whether the running " + name + " is the installed version could not be checked, so it was left running. To start it again, run " + routerRestartCommand(rec, label) + "."
}

func routerFrontLeft(rec routerServiceRecord, open int64) string {
	why := "it did not say whether requests are open"
	if open > 0 {
		why = "requests are still open through it (" + strconv.FormatInt(open, 10) + " when it last answered)"
	}
	return " The front still runs the version it was started with, because " + why + ". It keeps working. To replace it, run `" + routerServiceInstallCommand(rec) +
		"` again when no session is working. If a request never ends, run " + routerRestartCommand(rec, rec.FrontLabel) + "."
}

func routerRestartUnconfirmed(rec routerServiceRecord, labels []string) string {
	return fmt.Sprintf("installed, but systemd did not confirm the restart of %s within %s. Nothing was stopped or put back, and the front's port stays held: until it is back, sessions wait or use their own login. Look with `looptender router service status`; if the router does not answer in a minute, run %s",
		strings.Join(labels, " and "), routerRestartLimit, routerRestartCommand(rec, labels...))
}
