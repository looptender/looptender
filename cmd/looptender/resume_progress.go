package main

import (
	"errors"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

var errProgressRenewal = errors.New("the no-progress time limit could not be renewed")

func progressNotRenewed(goos string) string {
	where := "from an ordinary terminal outside BB or in Looptender Studio"
	if goos == "windows" {
		where = "and on Windows only from the paired Telegram chat"
	}
	return "the time without Git progress was not renewed: only a person's Resume renews it, " + where
}

func clientResumeByPerson(origin, caller string) func() bool {
	return func() bool {
		switch origin {
		case "telegram":
			return true
		case panelChangeOrigin, remoteOrigin:
			return caller == "" && enrollByPerson()
		case "":
			return caller == "" && replyByPerson()
		}
		return false
	}
}

func progressAwaitsRenewal(cfg *config.Config, f control.File) (*state.Progress, bool) {
	timeout := cfg.Loop.Limits.NoProgressTimeout.Duration
	if timeout <= 0 {
		return nil, false
	}
	p, err := state.LoadProgress(cfg.Loop.StateDir)
	if err != nil || p == nil {
		return nil, false
	}
	held := f.AwaitingUser && f.AwaitingOrigin == nil && p.Reached(p.ObservedAt, timeout)
	unstarted := (f.Stop || f.Completed) && p.RenewalUnused()
	return p, held || unstarted
}

func renewProgressLimit(cfg *config.Config, f control.File, person func() bool, at time.Time) (string, error) {
	p, due := progressAwaitsRenewal(cfg, f)
	if !due || at.Before(p.ObservedAt) {
		return "", nil
	}
	limit := dockLimitDuration(cfg.Loop.Limits.NoProgressTimeout.String())
	if !person() {
		return progressNotRenewed(runtime.GOOS), nil
	}
	if err := state.RenewProgress(cfg.Loop.StateDir, *p, at); err != nil {
		return "", errProgressRenewal
	}
	return "the time without Git progress starts over: a fresh limit of " + limit, nil
}

func progressRenewalLine(cfg *config.Config, f control.File) string {
	if _, due := progressAwaitsRenewal(cfg, f); !due {
		return ""
	}
	return "The time limit without Git progress was reached. Resume continues with a fresh limit of " + dockLimitDuration(cfg.Loop.Limits.NoProgressTimeout.String()) + "."
}
