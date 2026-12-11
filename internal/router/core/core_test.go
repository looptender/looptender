package core_test

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/core"
	"github.com/looptender/looptender/internal/router/front"
)

var t0 = time.Date(2030, 1, 7, 12, 0, 0, 0, time.UTC)

type logins struct {
	fail  map[string]bool
	asked []string
	now   *time.Time
}

func (l *logins) Login(_ context.Context, sub string) (core.Login, error) {
	l.asked = append(l.asked, sub)
	if l.fail[sub] {
		return core.Login{}, errors.New("unavailable")
	}
	return core.Login{Authorization: "Bearer made-up-" + sub, Account: "account-of-" + sub, Expires: l.now.Add(30 * time.Second)}, nil
}

type expired struct{ asked int }

func (e *expired) Login(context.Context, string) (core.Login, error) {
	e.asked++
	return core.Login{Authorization: "Bearer made-up", Account: "made-up", Expires: t0.Add(-time.Second)}, nil
}

func newRouter(l *logins) (*core.Router, *time.Time) {
	now := t0
	l.now = &now
	return core.New(core.Config{
		Order:  []string{"main", "spare", "third"},
		Home:   map[string]string{"client-main": "main", "client-spare": "spare"},
		Logins: l,
		Now:    func() time.Time { return now },
	}), &now
}

func decide(t *testing.T, r *core.Router, a front.Ask) front.Decision {
	t.Helper()
	d, err := r.Decide(context.Background(), a)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func limitHeaders(now time.Time, weekly string) map[string]string {
	return map[string]string{
		"anthropic-ratelimit-unified-7d-utilization": weekly,
		"anthropic-ratelimit-unified-7d-reset":       strconv.FormatInt(now.Add(72*time.Hour).Unix(), 10),
	}
}

func TestDecide(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, _ := newRouter(l)
	ask := front.Ask{Client: "client-main", Conversation: "c1", Model: "model-large"}

	if d := decide(t, r, ask); !d.Own || !d.Expires.Equal(t0.Add(time.Minute)) || len(l.asked) != 0 {
		t.Fatalf("%+v, logins asked %v", d, l.asked)
	}
	if d := decide(t, r, front.Ask{Client: "client-unknown", Conversation: "c9"}); !d.Own || !d.Expires.IsZero() {
		t.Fatalf("unknown client: %+v", d)
	}
	retry := ask
	retry.Retry, retry.ExcludeOwn = true, true
	d := decide(t, r, retry)
	if d.Own || d.Subscription != "spare" || d.Authorization != "Bearer made-up-spare" || d.Account != "account-of-spare" || !d.Expires.Equal(t0.Add(30*time.Second)) {
		t.Fatalf("after the own login's limit: %+v", d)
	}
	l.fail["spare"] = true
	if d := decide(t, r, retry); d.Subscription != "third" {
		t.Fatalf("with the spare's login unavailable: %+v", d)
	}
	l.fail["third"] = true
	if d := decide(t, r, retry); !d.Own {
		t.Fatalf("with no login to be had: %+v", d)
	}
	if c := r.Counts(); c.LoginUnavailable != 3 || c.Routed != 2 {
		t.Fatalf("counts %+v", c)
	}
	stale := &expired{}
	r2 := core.New(core.Config{Order: []string{"main", "spare"}, Home: map[string]string{"client-main": "main"}, Logins: stale, Now: func() time.Time { return t0 }})
	if d := decide(t, r2, retry); !d.Own || stale.asked != 1 {
		t.Fatalf("with an expired login: %+v, asked %d", d, stale.asked)
	}
	r3 := core.New(core.Config{Order: []string{"main", "spare"}, Home: map[string]string{"client-main": "main"}})
	if d := decide(t, r3, retry); !d.Own {
		t.Fatalf("with no source of logins: %+v", d)
	}
}

func TestReport(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, now := newRouter(l)
	ask := front.Ask{Client: "client-main", Conversation: "c1", Model: "model-large"}

	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 500})
	if d := decide(t, r, ask); !d.Own {
		t.Fatalf("after a server error: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200, Limits: limitHeaders(*now, "0.40")})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 429, RetryAfter: "600"})
	if d := decide(t, r, ask); d.Subscription != "spare" {
		t.Fatalf("after a limit at home: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 200, Limits: limitHeaders(*now, "0.10")})
	*now = now.Add(10*time.Minute + 30*time.Second)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 200})
	*now = now.Add(30 * time.Second)
	if d := decide(t, r, ask); d.Subscription != "spare" {
		t.Fatalf("mid-turn after the home's hold ended: %+v", d)
	}
	quiet := ask
	quiet.Conversation = "c-quiet"
	r.Report(front.Outcome{Client: "client-main", Conversation: "c-quiet", Subscription: "spare", Status: 200})
	*now = now.Add(10 * time.Minute)
	if d := decide(t, r, quiet); !d.Own {
		t.Fatalf("a quiet conversation did not return home: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 403})
	if d := decide(t, r, ask); d.Subscription == "spare" {
		t.Fatalf("after the spare was refused: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c2", Subscription: "third", Status: 401})
	retry := front.Ask{Client: "client-main", Conversation: "c2", Retry: true, ExcludeOwn: true}
	if d := decide(t, r, retry); !d.Own {
		t.Fatalf("with every other subscription out: %+v", d)
	}
	if d := decide(t, r, front.Ask{Client: "client-spare", Conversation: "c3"}); d.Subscription != "main" && !d.Own {
		t.Fatalf("%+v", d)
	}
	for _, e := range []string{front.StreamCut, front.UpstreamTimeout, front.Unreachable, front.RetryExhausted} {
		r.Report(front.Outcome{Client: "client-main", Event: e})
	}
	if c := r.Counts(); c.StreamCuts != 1 || c.Timeouts != 1 || c.Unreachable != 1 || c.RetriesExhausted != 1 {
		t.Fatalf("counts %+v", c)
	}
	r.Report(front.Outcome{Client: "client-unknown", Status: 429})
}

func TestReadingNearFullSendsNewConversationsElsewhere(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, now := newRouter(l)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200, Limits: limitHeaders(*now, "0.95")})
	r.Report(front.Outcome{Client: "client-spare", Conversation: "s1", Status: 200, Limits: limitHeaders(*now, "0.10")})
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c2"}); d.Subscription != "spare" {
		t.Fatalf("a new conversation with the home at 95%%: %+v", d)
	}
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c1"}); !d.Own {
		t.Fatalf("the conversation already at home: %+v", d)
	}
	r2, now2 := newRouter(l)
	r2.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200, Limits: map[string]string{"anthropic-ratelimit-unified-7d-utilization": "95"}})
	if d := decide(t, r2, front.Ask{Client: "client-main", Conversation: "c2"}); !d.Own {
		t.Fatalf("an unreadable figure was taken as a reading at %v: %+v", *now2, d)
	}
}

func TestHomeForResolvesClientsAddedLater(t *testing.T) {
	now := t0
	l := &logins{now: &now}
	homes := map[string]string{}
	r := core.New(core.Config{
		Order:   []string{"main", "spare"},
		HomeFor: func(c string) (string, bool) { h, ok := homes[c]; return h, ok },
		Logins:  l,
		Now:     func() time.Time { return now },
	})
	ask := front.Ask{Client: "client-late", Conversation: "c1", Model: "m"}
	if d := decide(t, r, ask); !d.Own || !d.Expires.IsZero() {
		t.Fatalf("unknown client decision = %+v, want plain own", d)
	}
	homes["client-late"] = "main"
	r.Report(front.Outcome{Client: "client-late", Conversation: "c1", Model: "m", Status: 429})
	d := decide(t, r, ask)
	if d.Own || d.Subscription != "spare" {
		t.Fatalf("after a 429 on the home subscription decision = %+v, want spare", d)
	}
}

func TestSetOrderKeepsStateOfKeptSubscriptions(t *testing.T) {
	l := &logins{}
	r, now := newRouter(l)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Model: "m", Status: 429})
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c1", Model: "m"}); d.Subscription != "spare" {
		t.Fatalf("before: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Model: "m", Subscription: "spare", Status: 200})
	r.SetOrder([]string{"main", "third", "fourth", "third"})
	if got := r.Order(); len(got) != 3 || got[0] != "main" || got[1] != "third" || got[2] != "fourth" {
		t.Fatalf("Order() = %v", got)
	}
	d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c1", Model: "m"})
	if d.Subscription != "third" {
		t.Fatalf("after removing the pinned spare and with main still held: %+v at %v", d, *now)
	}
}

func TestReadingsGiveEachSubscriptionsLatestWindowsAndLastServed(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, now := newRouter(l)
	if got := r.Readings(); len(got) != 0 {
		t.Fatalf("readings before any answer: %+v", got)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200, Limits: limitHeaders(*now, "0.40")})
	first := *now
	*now = now.Add(time.Minute)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 500, Limits: limitHeaders(*now, "0.42")})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c2", Subscription: "spare", Status: 429})
	got := r.Readings()
	main, ok := got["main"]
	if !ok || len(main.Windows) != 1 || main.Windows[0].Name != "seven_day" || main.Windows[0].UsedPercent != 42 || !main.ReadAt.Equal(*now) || !main.ServedAt.Equal(first) {
		t.Fatalf("main %+v", main)
	}
	if _, ok := got["spare"]; ok {
		t.Fatalf("a refused subscription was reported as served or read: %+v", got["spare"])
	}
	if _, ok := got["third"]; ok {
		t.Fatal("a subscription nothing was sent to has a reading")
	}
	main.Windows[0].UsedPercent = 1
	if r.Readings()["main"].Windows[0].UsedPercent != 42 {
		t.Fatal("readings share the router's state")
	}
}

func TestServingIsTheLastSubscriptionThatAnswered(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, now := newRouter(l)
	if id, at := r.Serving(); id != "" || !at.IsZero() {
		t.Fatalf("before any answer: %q %s", id, at)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200})
	if id, at := r.Serving(); id != "main" || !at.Equal(*now) {
		t.Fatalf("an answer on the session's own login: %q %s", id, at)
	}
	*now = now.Add(time.Minute)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 429})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 500})
	if id, _ := r.Serving(); id != "main" {
		t.Fatalf("a limit or an error changed what is serving: %q", id)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 200})
	if id, at := r.Serving(); id != "spare" || !at.Equal(*now) {
		t.Fatalf("after a move: %q %s", id, at)
	}
	r.Report(front.Outcome{Client: "client-unknown", Conversation: "c9", Status: 200})
	if id, _ := r.Serving(); id != "spare" {
		t.Fatalf("an unknown client changed what is serving: %q", id)
	}
}

func TestNextUsableFollowsTheLoginsTheRouterCanUse(t *testing.T) {
	r, _ := newRouter(&logins{})
	type login struct{ ok, known bool }
	for _, c := range []struct {
		name      string
		exclude   []string
		logins    map[string]login
		want      string
		wantKnown bool
	}{
		{"usable", []string{"main"}, map[string]login{"spare": {true, true}}, "spare", true},
		{"held is passed over, as Decide does", []string{"main"}, map[string]login{"spare": {false, true}, "third": {true, true}}, "third", true},
		{"not read yet is unknown", []string{"main"}, map[string]login{"spare": {false, false}}, "spare", false},
		{"passed over, then not read yet", []string{"main"}, map[string]login{"spare": {false, true}, "third": {false, false}}, "third", false},
		{"every login held", []string{"main"}, map[string]login{"spare": {false, true}, "third": {false, true}}, "", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			d, known := r.NextUsable(c.exclude, func(id string) (bool, bool) {
				l := c.logins[id]
				return l.ok, l.known
			})
			if d.Subscription != c.want || known != c.wantKnown {
				t.Fatalf("got %q known=%v, want %q known=%v", d.Subscription, known, c.want, c.wantKnown)
			}
		})
	}
	if _, known := r.NextUsable([]string{"main"}, nil); known {
		t.Fatal("no login reader must read as unknown")
	}
}
