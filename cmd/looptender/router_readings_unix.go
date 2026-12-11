//go:build unix

package main

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/channel"
)

const routerReadingsTimeout = 500 * time.Millisecond

func routerLiveFromChannel(ctx context.Context) routerLive {
	dir, err := resolveRouterDir("")
	if err != nil {
		return routerLive{}
	}
	if st, err := readRouterState(dir); err != nil || !st.Enabled {
		return routerLive{}
	}
	ctx, cancel := context.WithTimeout(ctx, routerReadingsTimeout)
	defer cancel()
	st, err := channel.NewClient(dir).Status(ctx)
	if err != nil {
		return routerLive{}
	}
	return routerLiveOf(st)
}

func routerLiveOf(st channel.Status) routerLive {
	out := routerLive{readings: map[string]accounts.RouterReading{}, served: map[string]time.Time{}}
	for _, s := range st.Subscriptions {
		if !s.ServedAt.IsZero() {
			out.served[s.ID] = s.ServedAt
		}
		if s.ReadAt.IsZero() || len(s.Windows) == 0 {
			continue
		}
		r := accounts.RouterReading{ReadAt: s.ReadAt}
		for _, w := range s.Windows {
			r.Windows = append(r.Windows, accounts.RouterWindow{Name: w.Name, UsedPercent: w.UsedPercent, ResetsAt: w.ResetsAt, At: w.At})
		}
		out.readings[s.ID] = r
	}
	return out
}
