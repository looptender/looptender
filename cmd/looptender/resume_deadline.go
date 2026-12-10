package main

import (
	"errors"
	"time"

	"github.com/looptender/looptender/internal/config"
)

const resumeDeadlineMessage = "Deadline reached. Review loop.limits.deadline in this loop's configuration before resuming. Resume cannot change the deadline."

func resumeDeadlineRefusal(cfg *config.Config, now time.Time) error {
	if cfg.Loop.Limits.DeadlineReached(now) {
		return errors.New(resumeDeadlineMessage)
	}
	return nil
}
