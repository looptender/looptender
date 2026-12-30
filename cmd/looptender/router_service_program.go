//go:build darwin || linux

package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"
)

var (
	routerFrontIdleWait  = 30 * time.Second
	routerFrontIdlePause = time.Second
)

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

func routerFrontIdle(e env, rec routerServiceRecord) (idle bool, open int64) {
	target, ok := routerServiceFront(rec)
	if !ok {
		return false, 0
	}
	silent, told := true, false
	for deadline := time.Now().Add(routerFrontIdleWait); ; {
		verdict, health := askFront(e.ctx, target, ownFrontLimit)
		if verdict == frontAnswers && health.Open == 0 {
			return true, 0
		}
		silent, open = silent && verdict == frontNotAnswering, health.Open
		if e.ctx.Err() != nil {
			return false, open
		}
		if !time.Now().Before(deadline) {
			return silent, open
		}
		if !told && open > 0 {
			told = true
			e.errf("router service: waiting up to %s for the front's open requests to finish (%d open)", routerFrontIdleWait, open)
		}
		select {
		case <-e.ctx.Done():
		case <-time.After(routerFrontIdlePause):
		}
	}
}

func routerProgramUnread(name, label string) string {
	return fmt.Sprintf(" Whether the running %s is the installed version could not be checked; `systemctl --user restart %s` starts it again.", name, label)
}

func routerFrontLeft(rec routerServiceRecord, open int64) string {
	why := "it did not say whether requests are open"
	if open > 0 {
		why = "requests are still open through it (" + strconv.FormatInt(open, 10) + ")"
	}
	return " The front still runs the version it was started with, because " + why + ". It keeps working; to replace it, run `" + routerServiceInstallCommand(rec) + "` again when no session is working."
}
