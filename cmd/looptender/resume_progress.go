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

func onlyPersonRenewsProgress(goos string) string {
	where := "from an ordinary terminal outside BB or in Looptender Studio"
	if goos == "windows" {
		where = "and on Windows only from the paired Telegram chat"
	}
	return "only a person's Resume renews it, " + where
}

func progressNotRenewed(goos string) string {
	return "the time without Git progress was not renewed: " + onlyPersonRenewsProgress(goos)
}

func progressStartsOver(limit string) string {
	return "the time without Git progress starts over: a fresh limit of " + limit
}

func resumeLimitsText(goos, freshLimit string, person bool) string {
	switch {
	case freshLimit == "":
		return "Loop-wide limits are unchanged."
	case person:
		return "If a person uses this ticket, " + progressStartsOver(freshLimit) + ". Other loop-wide limits are unchanged."
	}
	return "This resume does not renew the time without Git progress, which has reached its limit: " + onlyPersonRenewsProgress(goos) + ". Loop-wide limits are unchanged."
}

type progressRenewalWords struct {
	need, effect, status, review string
}

func progressRenewal(goos, timeout string) progressRenewalWords {
	fresh, needed := "a fresh limit of "+timeout, "a fresh limit of "+timeout
	if timeout == "" {
		fresh, needed = "a fresh limit", "a fresh time limit"
	}
	held := "a check holds the loop for a person and sends nothing. It stays held until a person resumes it. "
	reached := "The time limit without Git progress was reached. "
	if goos == "windows" {
		return progressRenewalWords{
			need:   "See why, then resume from the paired Telegram chat, which continues it with " + needed + ", or mark it finished. No other resume on Windows renews the limit: without Telegram, raise loop.limits.no_progress_timeout before you resume.",
			effect: held + "On Windows, only Resume from the paired Telegram chat then continues it with " + fresh + ".",
			status: "once a check holds the loop for this limit, only Resume from the paired Telegram chat continues it with " + fresh + " on Windows",
			review: reached + "This resume does not renew it: on Windows, only Resume from the paired Telegram chat continues with " + fresh + ".",
		}
	}
	return progressRenewalWords{
		need:   "See why, then resume, which continues it with " + needed + ", or mark it finished.",
		effect: held + "Resume then continues it with " + fresh + ".",
		status: "once a check holds the loop for this limit, a person's Resume continues it with " + fresh,
		review: reached + "Resume continues with " + fresh + ".",
	}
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
	return progressStartsOver(limit), nil
}

func progressLimitToRenew(cfg *config.Config, f control.File) string {
	if _, due := progressAwaitsRenewal(cfg, f); !due {
		return ""
	}
	return dockLimitDuration(cfg.Loop.Limits.NoProgressTimeout.String())
}

func progressRenewalLine(goos string, cfg *config.Config, f control.File) string {
	limit := progressLimitToRenew(cfg, f)
	if limit == "" {
		return ""
	}
	return progressRenewal(goos, limit).review
}
