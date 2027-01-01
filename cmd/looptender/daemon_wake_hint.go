package main

import (
	"fmt"
	"os"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/wakehint"
)

var (
	daemonWakeHintPolicy wakehint.Policy
	daemonWakeHintWarn   = func(format string, args ...any) {
		fmt.Fprintf(os.Stderr, format+"\n", args...)
	}
)

type daemonWakeHintPoller struct {
	stateDir string
	policy   wakehint.Policy
	warn     func(string, ...any)
	warned   bool
}

func newDaemonWakeHintPoller(stateDir string, warn func(string, ...any)) *daemonWakeHintPoller {
	return &daemonWakeHintPoller{
		stateDir: stateDir,
		policy:   daemonWakeHintPolicy,
		warn:     warn,
	}
}

func (p *daemonWakeHintPoller) check(now time.Time) bool {
	if p == nil || p.stateDir == "" {
		return false
	}
	ctl, err := control.Load(p.stateDir)
	if err != nil || !ctl.Enabled || ctl.Stop || ctl.Paused || ctl.Completed || ctl.AwaitingUser || ctl.SupersededBy != "" {
		return false
	}
	if state.EarlyChecksOff(p.stateDir) {
		return false
	}
	consumed, _, err := wakehint.ConsumePending(p.stateDir, p.policy, now)
	if err != nil {
		if !p.warned && p.warn != nil {
			p.warned = true
			p.warn("warning: wake-hint unavailable; falling back to scheduled interval: %v", err)
		}
		return false
	}
	p.warned = false
	return consumed
}
