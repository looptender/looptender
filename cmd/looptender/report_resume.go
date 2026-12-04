package main

import (
	"fmt"
	"runtime"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/report"
)

func resumeReport(e env, cfg *config.Config) int {
	return changeReport(e, cfg, false)
}

func changeReport(e env, cfg *config.Config, flush bool) int {
	action := "report resume"
	if flush {
		action = "report flush"
	}
	if cfg.Loop.Report == nil || cfg.Loop.Report.Format != "sessionpipe" {
		e.errf("%s requires Sessionpipe reporting", action)
		return exitUsage
	}
	if flush && cfg.Loop.Report.Delivery != "pending" {
		e.errf("report flush requires Sessionpipe pending delivery")
		return exitUsage
	}
	if cfg.Loop.Report.Delivery == "pending" && runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		e.errf("%v", report.ErrSessionpipePlatform)
		return exitFailed
	}
	l, err := lock.Acquire(cfg.Loop.StateDir)
	if err != nil {
		e.errf("%s: a check is running or state is unavailable; nothing changed", action)
		return exitSkipped
	}
	defer l.Release()
	if err := checkOwnership(cfg.Loop.StateDir, nil); err != nil {
		return ownershipError(e, err)
	}
	if err := checkTransferSources(cfg, false); err != nil {
		e.errf("%s: transfer fence refused; nothing changed", action)
		return exitSkipped
	}
	if flush {
		err = report.FlushSessionpipe(e.ctx, *cfg.Loop.Report, cfg.Loop.StateDir)
	} else if cfg.Loop.Report.Delivery == "pending" {
		err = report.ResumeSessionpipePending(cfg.Loop.StateDir)
	} else {
		err = report.ResumeSessionpipe(cfg.Loop.StateDir)
	}
	if err != nil {
		e.errf("%v", err)
		return exitFailed
	}
	if flush {
		fmt.Fprintln(e.stdout, "Sessionpipe flush settled or no pending batch; receiver acceptance is not application receipt; loop holds unchanged")
		return exitOK
	}
	fmt.Fprintln(e.stdout, "Sessionpipe report pause cleared; no report sent or replayed; loop holds unchanged")
	return exitOK
}
