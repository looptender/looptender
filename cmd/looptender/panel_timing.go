package main

import (
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
)

const (
	panelTimingOff     = "timing_off"
	panelTimingOn      = "timing_on"
	panelTimingReserve = "set_timing_reserve"
)

type panelTimingReview struct {
	entry   registry.Entry
	who     config.TimingChanger
	sw      *timingSwitchReview
	reserve *timingReserveReview
}

func (c *panelChanges) timingWho(session string) config.TimingChanger {
	switch {
	case c.caller != "":
		return config.TimingChanger{By: "thread " + c.caller, Caller: "bb_thread", Via: "panel"}
	case c.supervised:
		return config.TimingChanger{By: "supervised session", Caller: "supervised_session", Via: "panel"}
	case c.menuOrigin:
		return config.TimingChanger{By: "menu opened for an agent", Caller: "unverified_session", Via: "panel"}
	case c.personOpened(session):
		return config.TimingChanger{By: "person", Caller: "person", Via: "panel"}
	}
	return config.TimingChanger{By: "panel session", Caller: "unverified_session", Via: "panel"}
}

var panelTimingCallerWords = map[string]string{"person": "you", "bb_thread": "the BB thread that started this panel", "supervised_session": "the supervised session that started this panel", "unverified_session": "a panel session not shown to be a person's"}
