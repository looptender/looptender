package main

import (
	"context"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

const (
	routerReadingsReuse = 15 * time.Second
	routerServedInUse   = 10 * time.Minute
)

type routerLive struct {
	readings map[string]accounts.RouterReading
	served   map[string]time.Time
}

var routerLiveStatus = routerLiveFromChannel

var routerLiveCache struct {
	mu   sync.Mutex
	at   time.Time
	live routerLive
}

func routerLiveNow(ctx context.Context, now time.Time) routerLive {
	routerLiveCache.mu.Lock()
	defer routerLiveCache.mu.Unlock()
	c := &routerLiveCache
	if !c.at.IsZero() && !now.Before(c.at) && now.Sub(c.at) < routerReadingsReuse {
		return c.live
	}
	c.at, c.live = now, routerLiveStatus(ctx)
	return c.live
}

func routerServedRecently(live routerLive, now time.Time) map[string]bool {
	out := map[string]bool{}
	for id, at := range live.served {
		if !at.After(now) && now.Sub(at) < routerServedInUse {
			out[id] = true
		}
	}
	return out
}
