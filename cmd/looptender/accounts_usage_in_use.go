package main

import (
	"context"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

const (
	accountUsageInUseCadence = 5 * time.Minute
	accountUsageInUseJitter  = time.Minute
	accountUsageInUseReview  = time.Minute
)

var accountUsageInUseSource = accountUsageAccountsInUse

func accountUsageAccountsInUse(dir string, now time.Time) map[string]bool {
	out := accountUsageLoopAccounts(dir, now)
	for id := range routerServedRecently(routerLiveNow(context.Background(), now), now) {
		if out == nil {
			out = map[string]bool{}
		}
		out[id] = true
	}
	return out
}

type accountUsageInUseCache struct {
	mu  sync.Mutex
	dir string
	at  time.Time
	ids map[string]bool
}

var accountUsageInUseNow accountUsageInUseCache

func accountUsageInUse(dir string, at time.Time) map[string]bool {
	c := &accountUsageInUseNow
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.dir == dir && !c.at.IsZero() && !at.Before(c.at) && at.Sub(c.at) < accountUsageInUseReview {
		return c.ids
	}
	c.dir, c.at, c.ids = dir, at, accountUsageInUseSource(dir, at)
	return c.ids
}

func accountUsageLoopAccounts(dir string, now time.Time) map[string]bool {
	catalog, err := accounts.Load(dir)
	if err != nil {
		return nil
	}
	regDir, err := registryDirectory("")
	if err != nil {
		return nil
	}
	reg, err := registry.Load(regDir)
	if err != nil {
		return nil
	}
	logins, _ := accounts.LoadLogins(dir)
	var loops []accountuse.LoopObservation
	for _, entry := range reg.Entries {
		ctl, err := control.Load(entry.StateDir)
		if err != nil || !ctl.Supervising() {
			continue
		}
		cfg, ok := clientConfig(entry)
		if !ok {
			continue
		}
		st, _ := state.Load(entry.StateDir)
		loops = append(loops, loopObservationForConfig(cfg, st.ActiveTarget, catalog))
	}
	if len(loops) == 0 {
		return nil
	}
	out := map[string]bool{}
	for _, a := range accountuse.SummarizeAll(catalog, accountuse.QuotaCache{Logins: logins}, loops, now).Accounts {
		if len(a.Loops) == 0 {
			continue
		}
		for _, ref := range a.Entries {
			if id, ok := catalog.ByHandle(ref.Handle); ok {
				out[id] = true
			}
		}
	}
	return out
}

func accountUsageDueAt(p accounts.UsagePoll, inUse bool) time.Time {
	if inUse && p.Failures == 0 && p.AttemptAt != nil {
		if soon := p.AttemptAt.Add(usageInUseDelay(p.ID, *p.AttemptAt)); soon.Before(p.NextAt) {
			return soon
		}
	}
	return p.NextAt
}

func usageInUseDelay(id string, at time.Time) time.Duration {
	return accountUsageInUseCadence + usageDefaultJitter(id, at)%(accountUsageInUseJitter+time.Second)
}
