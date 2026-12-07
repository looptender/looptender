package control

import (
	"errors"
	"fmt"
)

const SupervisedLoopVar = "LOOPTENDER_SUPERVISED_LOOP"

type HoldClearer struct {
	Caller       string
	TargetThread string
	Supervised   bool
}

var ErrSupervisedSession = errors.New("the supervised session cannot clear its own loop's hold")

func CheckHoldClearer(h HoldClearer) error {
	switch {
	case h.Supervised:
		return fmt.Errorf("%w: this process was started by the loop's supervisor (%s names this loop); a person resumes it from an ordinary terminal, with keepgoing resume or the looptender panel started there (keepgoing panel --allow-changes)", ErrSupervisedSession, SupervisedLoopVar)
	case h.Caller != "" && h.Caller == h.TargetThread:
		return fmt.Errorf("%w: BB thread %s is the loop's current target; a person resumes it from an ordinary terminal, with keepgoing resume or the looptender panel started there (keepgoing panel --allow-changes)", ErrSupervisedSession, h.Caller)
	}
	return nil
}
