package main

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/ciwait"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
)

var lanesWaitPoll = 5 * time.Second

const (
	lanesWaitDefaultTimeout = 30 * time.Minute
	lanesWaitMaxTimeout     = 24 * time.Hour
)

type lanesWaitVerdict int

const (
	lanesWaitContinue lanesWaitVerdict = iota
	lanesWaitFinished
	lanesWaitNothing
	lanesWaitStopped
	lanesWaitNoSuchLane
)

type lanesWaitFacts struct {
	Lanes     []nativelane.Lane
	Named     []string
	EndedAt   map[string]bool
	Requested map[string]bool
	Stopped   bool
}

func lanesWaitEnded(l nativelane.Lane) bool { return l.State != nativelane.Running }

func lanesWaitDecide(f lanesWaitFacts) (lanesWaitVerdict, []nativelane.Lane, string) {
	byID := map[string]nativelane.Lane{}
	running := 0
	for _, l := range f.Lanes {
		byID[l.ID] = l
		if !lanesWaitEnded(l) {
			running++
		}
	}
	var ended []nativelane.Lane
	if len(f.Named) > 0 {
		for _, id := range f.Named {
			l, ok := byID[id]
			switch {
			case ok && lanesWaitEnded(l):
				ended = append(ended, l)
			case !ok && !f.Requested[id]:
				return lanesWaitNoSuchLane, nil, id
			}
		}
	} else {
		for _, l := range f.Lanes {
			if lanesWaitEnded(l) && !f.EndedAt[l.ID] {
				ended = append(ended, l)
			}
		}
	}
	switch {
	case len(ended) > 0:
		sort.Slice(ended, func(i, j int) bool { return ended[i].ID < ended[j].ID })
		return lanesWaitFinished, ended, ""
	case f.Stopped:
		return lanesWaitStopped, nil, ""
	case len(f.Named) == 0 && running == 0 && len(f.Requested) == 0:
		return lanesWaitNothing, nil, ""
	}
	return lanesWaitContinue, nil, ""
}

func lanesWaitRead(stateDir, loop string, named []string, endedAt map[string]bool) (lanesWaitFacts, error) {
	f, _, err := nativelane.Load(stateDir)
	if err != nil {
		return lanesWaitFacts{}, err
	}
	facts := lanesWaitFacts{Lanes: f.Lanes, Named: named, EndedAt: endedAt, Requested: map[string]bool{}}
	if pending, _, err := nativelane.PendingRequests(stateDir, loop); err == nil {
		for _, r := range pending {
			facts.Requested[r.ID] = true
		}
	}
	if ctl, err := control.Load(stateDir); err == nil {
		facts.Stopped = ctl.Stop
	}
	return facts, nil
}

func lanesWaitCommand(e env, args []string) int {
	fs, path := lanesNativeFlags("wait")
	timeout := fs.Duration("timeout", lanesWaitDefaultTimeout, "how long to wait before exit 124 (at most 24h)")
	cfg, code := lanesNativeParse(e, "wait", fs, path, args)
	if code >= 0 {
		return code
	}
	if *timeout <= 0 || *timeout > lanesWaitMaxTimeout {
		e.errf("lanes wait: --timeout must be above zero and at most %s", lanesWaitMaxTimeout)
		return exitUsage
	}
	named := fs.Args()
	stateDir, loop := cfg.Loop.StateDir, cfg.Loop.Name
	first, err := lanesWaitRead(stateDir, loop, named, nil)
	if err != nil {
		e.errf("lanes wait: %v", err)
		return exitFailed
	}
	endedAt := map[string]bool{}
	for _, l := range first.Lanes {
		if lanesWaitEnded(l) {
			endedAt[l.ID] = true
		}
	}
	deadline := time.NewTimer(*timeout)
	defer deadline.Stop()
	poll := time.NewTicker(lanesWaitPoll)
	defer poll.Stop()
	for {
		facts, err := lanesWaitRead(stateDir, loop, named, endedAt)
		if err != nil {
			e.errf("lanes wait: %v", err)
			return exitFailed
		}
		switch verdict, ended, id := lanesWaitDecide(facts); verdict {
		case lanesWaitFinished:
			for _, l := range ended {
				fmt.Fprintln(e.stdout, nativelane.NoticeLine(l, cfg.Path(), cfg.Loop.StateDir))
			}
			return exitOK
		case lanesWaitNoSuchLane:
			e.errf("lanes wait: no lane %q in %s", id, loop)
			return exitFailed
		case lanesWaitStopped:
			e.errf("lanes wait: %s is stopped, so its lanes are not checked and none will be recorded as finished until a person resumes it", loop)
			return exitFailed
		case lanesWaitNothing:
			fmt.Fprintf(e.stdout, "no lane of %s is running or requested; nothing to wait for\n", loop)
			return exitSkipped
		}
		select {
		case <-e.ctx.Done():
			e.errf("lanes wait: interrupted")
			return exitFailed
		case <-deadline.C:
			what := "no lane finished"
			if len(named) > 0 {
				what = "none of " + strings.Join(named, ", ") + " finished"
			}
			e.errf("lanes wait: %s within %s; run it again to keep waiting", what, *timeout)
			return ciwait.ExitTimeout
		case <-poll.C:
		}
	}
}
