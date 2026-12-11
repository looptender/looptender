//go:build unix

package main

import (
	"context"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/router/channel"
)

func stubRouterLive(t *testing.T, live routerLive) *int {
	t.Helper()
	calls := 0
	routerLiveCache.mu.Lock()
	routerLiveCache.at, routerLiveCache.live = time.Time{}, routerLive{}
	routerLiveCache.mu.Unlock()
	previous := routerLiveStatus
	routerLiveStatus = func(context.Context) routerLive { calls++; return live }
	t.Cleanup(func() {
		routerLiveStatus = previous
		routerLiveCache.mu.Lock()
		routerLiveCache.at, routerLiveCache.live = time.Time{}, routerLive{}
		routerLiveCache.mu.Unlock()
	})
	return &calls
}

func TestRouterLiveTakesReadingsAndServedTimesFromStatus(t *testing.T) {
	at := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	live := routerLiveOf(channel.Status{Subscriptions: []channel.SubscriptionStatus{
		{ID: "read-and-served", ReadAt: at, ServedAt: at.Add(-time.Minute), Windows: []channel.Window{{Name: "five_hour", UsedPercent: 42, ResetsAt: at.Add(time.Hour), At: at}}},
		{ID: "served-only", ServedAt: at.Add(-20 * time.Minute)},
		{ID: "windows-without-time", Windows: []channel.Window{{Name: "five_hour", UsedPercent: 1}}},
		{ID: "nothing"},
	}})
	r, ok := live.readings["read-and-served"]
	if !ok || !r.ReadAt.Equal(at) || len(r.Windows) != 1 || r.Windows[0].UsedPercent != 42 || !r.Windows[0].At.Equal(at) || len(live.readings) != 1 {
		t.Fatalf("readings %+v", live.readings)
	}
	if len(live.served) != 2 {
		t.Fatalf("served %+v", live.served)
	}
	recent := routerServedRecently(live, at)
	if !recent["read-and-served"] || recent["served-only"] || len(recent) != 1 {
		t.Fatalf("served recently %+v", recent)
	}
	if got := routerServedRecently(routerLive{served: map[string]time.Time{"future": at.Add(time.Minute)}}, at); len(got) != 0 {
		t.Fatalf("a time after now counted: %+v", got)
	}
}

func TestRouterLiveIsAskedAtMostEveryFifteenSeconds(t *testing.T) {
	calls := stubRouterLive(t, routerLive{})
	at := time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)
	for _, d := range []time.Duration{0, 5 * time.Second, 14 * time.Second} {
		routerLiveNow(context.Background(), at.Add(d))
	}
	if *calls != 1 {
		t.Fatalf("asked %d times in 15 s", *calls)
	}
	routerLiveNow(context.Background(), at.Add(routerReadingsReuse))
	routerLiveNow(context.Background(), at.Add(-time.Second))
	if *calls != 3 {
		t.Fatalf("asked %d times", *calls)
	}
}

func TestUsageInUseIncludesAccountsTheRouterServed(t *testing.T) {
	at := time.Now().UTC()
	stubRouterLive(t, routerLive{served: map[string]time.Time{"served-now": at.Add(-2 * time.Minute), "served-long-ago": at.Add(-time.Hour)}})
	got := accountUsageAccountsInUse(t.TempDir(), at)
	if !got["served-now"] || got["served-long-ago"] || len(got) != 1 {
		t.Fatalf("in use %+v", got)
	}
}

func TestDockAccountsShowTheRouterReading(t *testing.T) {
	dir, e := signedInFixture(t, "claude-code")
	now := time.Now().UTC()
	stubRouterLive(t, routerLive{readings: map[string]accounts.RouterReading{e.ID: {ReadAt: now.Add(-time.Minute), Windows: []accounts.RouterWindow{{Name: "five_hour", UsedPercent: 37, ResetsAt: now.Add(time.Hour), At: now.Add(-time.Minute)}}}}})
	reader := &dockReader{accountsDir: dir, now: func() time.Time { return now }}
	r := reader.read(context.Background(), false)
	if r.Accounts == nil || len(r.Accounts.Cards) != 1 {
		t.Fatalf("accounts %+v", r.Accounts)
	}
	q := r.Accounts.Cards[0].Quota
	if q == nil || q.Source != accounts.RouterQuotaSource || q.Summary == nil || len(q.Summary.Rows) == 0 || *q.Summary.Rows[0].UsedPercent != 37 {
		t.Fatalf("card quota %+v", q)
	}
	list := panelQuotaSummary(r)
	if list == nil || len(list.Accounts) != 1 || list.Accounts[0].Summary.Source == accounts.RouterQuotaSource {
		t.Fatalf("the menu's list carried the router source, which the menu does not accept: %+v", list)
	}
}
