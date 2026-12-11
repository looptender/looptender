package main

import (
	"context"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	bbadapter "github.com/looptender/looptender/internal/adapter/bb"
	"github.com/looptender/looptender/internal/config"
)

const (
	defaultLoginCacheFor = 2 * time.Minute
	defaultLoginBudget   = 20 * time.Second
)

type bbThreadRef struct {
	CLI    string
	Thread string
}

var bbDefaultLogins = defaultLoginsFromBB

var defaultLoginCache struct {
	sync.Mutex
	at      time.Time
	cli     string
	machine error
	probe   *bbadapter.DefaultLoginProbe
	threads map[string]time.Time
	failed  map[string]bool
}

func defaultLoginsFromBB(refs []bbThreadRef, now time.Time) map[string]time.Time {
	out := map[string]time.Time{}
	if len(refs) == 0 {
		return out
	}
	c := &defaultLoginCache
	c.Lock()
	defer c.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), defaultLoginBudget)
	defer cancel()
	cli := refs[0].CLI
	if c.probe == nil || c.cli != cli || now.Sub(c.at) > defaultLoginCacheFor || c.at.After(now) {
		c.at, c.cli = now, cli
		c.probe = bbadapter.NewDefaultLoginProbe(cli)
		c.machine = c.probe.Machine(ctx)
		c.threads, c.failed = map[string]time.Time{}, map[string]bool{}
	}
	if c.machine != nil {
		return out
	}
	for _, r := range refs {
		if r.CLI != cli || r.Thread == "" || c.failed[r.Thread] {
			continue
		}
		if at, ok := c.threads[r.Thread]; ok {
			out[r.Thread] = at
			continue
		}
		if c.probe.Thread(ctx, r.Thread) != nil {
			c.failed[r.Thread] = true
			continue
		}
		c.threads[r.Thread] = c.at
		out[r.Thread] = c.at
	}
	return out
}

func bbThreadNeedingDefaultLogin(cfg *config.Config, activeTarget string, lo accountuse.LoopObservation) (bbThreadRef, bool) {
	active := activeAgentForLoop(cfg, activeTarget)
	if active.BB == nil || active.BB.Thread == "" || lo.StatedAccountID != "" || lo.ObservedMatchID != "" || lo.ObservedErr != nil {
		return bbThreadRef{}, false
	}
	if _, ok := lo.Observed.For(lo.ActiveProvider); ok {
		return bbThreadRef{}, false
	}
	cli := active.BB.CLI
	if cli == "" {
		cli = config.DefaultBBCLI
	}
	return bbThreadRef{CLI: cli, Thread: active.BB.Thread}, true
}

func applyDefaultLogins(obs []accountuse.LoopObservation, refs map[int]bbThreadRef, now time.Time) {
	if len(refs) == 0 {
		return
	}
	list := make([]bbThreadRef, 0, len(refs))
	for _, r := range refs {
		list = append(list, r)
	}
	found := bbDefaultLogins(list, now)
	for i, r := range refs {
		if at, ok := found[r.Thread]; ok {
			at := at
			obs[i].DefaultLoginAt = &at
		}
	}
}
