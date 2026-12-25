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
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 429, Limit: true, RetryAfter: "600"})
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
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 403, ErrorType: "permission_error"})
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
	r.Report(front.Outcome{Client: "client-unknown", Status: 429, Limit: true})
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
	r.Report(front.Outcome{Client: "client-late", Conversation: "c1", Model: "m", Status: 429, Limit: true})
	d := decide(t, r, ask)
	if d.Own || d.Subscription != "spare" {
		t.Fatalf("after a 429 on the home subscription decision = %+v, want spare", d)
	}
}

func TestSetOrderKeepsStateOfKeptSubscriptions(t *testing.T) {
	l := &logins{}
	r, now := newRouter(l)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Model: "m", Status: 429, Limit: true})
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

func TestProvidersAreNeverMixed(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	now := t0
	l.now = &now
	kind := map[string]string{"main": "claude-code", "spare": "claude-code", "work": "codex", "side": "codex"}
	r := core.New(core.Config{
		Order:    []string{"main", "work", "spare", "side"},
		Home:     map[string]string{"client-main": "main", "client-work": "work"},
		Provider: func(s string) string { return kind[s] },
		Logins:   l,
		Now:      func() time.Time { return now },
	})
	codex := front.Ask{Client: "client-work", Provider: "codex", Conversation: "c1", Model: "model-small", Retry: true, ExcludeOwn: true}
	if d := decide(t, r, codex); d.Subscription != "side" {
		t.Fatalf("a Codex session at its limit went to %+v", d)
	}
	claude := front.Ask{Client: "client-main", Provider: "claude-code", Conversation: "c2", Retry: true, ExcludeOwn: true}
	if d := decide(t, r, claude); d.Subscription != "spare" {
		t.Fatalf("a Claude Code session at its limit went to %+v", d)
	}
	if d := decide(t, r, front.Ask{Client: "client-main", Provider: "codex", Conversation: "c3", Retry: true, ExcludeOwn: true}); !d.Own {
		t.Fatalf("a Claude Code client asking on the Codex path was routed: %+v", d)
	}
	if d := decide(t, r, front.Ask{Client: "client-work", Conversation: "c4", Retry: true, ExcludeOwn: true}); d.Subscription != "side" {
		t.Fatalf("an ask that names no provider left the home's provider: %+v", d)
	}
	if len(l.asked) != 3 || l.asked[0] != "side" || l.asked[1] != "spare" || l.asked[2] != "side" {
		t.Fatalf("logins read %v", l.asked)
	}

	reset := strconv.FormatInt(now.Add(3*time.Hour).Unix(), 10)
	full := map[string]string{"x-codex-primary-used-percent": "100", "x-codex-primary-window-minutes": "300", "x-codex-primary-reset-at": reset}
	r.Report(front.Outcome{Client: "client-main", Provider: "codex", Status: 429, Limit: true, Limits: full})
	if d := decide(t, r, front.Ask{Client: "client-main", Provider: "claude-code", Conversation: "c5"}); !d.Own {
		t.Fatalf("a Codex answer seen on a Claude Code client changed its home: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-work", Provider: "codex", Status: 429, Event: front.NotALimit})
	if d := decide(t, r, front.Ask{Client: "client-work", Provider: "codex", Conversation: "c6"}); !d.Own {
		t.Fatalf("a 429 that is not a usage limit moved a new conversation: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-work", Provider: "codex", Status: 429, Limit: true, Limits: full})
	if d := decide(t, r, front.Ask{Client: "client-work", Provider: "codex", Conversation: "c7"}); d.Subscription != "side" {
		t.Fatalf("a Codex usage limit with its windows did not move a new conversation: %+v", d)
	}
}

func TestStandingsNameWhyASubscriptionIsNotOffered(t *testing.T) {
	l := &logins{fail: map[string]bool{}}
	r, now := newRouter(l)
	standing := func(id string) core.Standing {
		for _, s := range r.Standings() {
			if s.ID == id {
				return s
			}
		}
		t.Fatalf("no standing for %s", id)
		return core.Standing{}
	}
	for _, id := range []string{"main", "spare", "third"} {
		if s := standing(id); s.Off != "" || s.Served.Count != 0 || s.Refused != nil {
			t.Fatalf("a fresh router shows %+v", s)
		}
	}

	ask := front.Ask{Client: "client-main", Conversation: "c1", Retry: true, ExcludeOwn: true}
	if d := decide(t, r, ask); d.Subscription != "spare" {
		t.Fatalf("decided %+v", d)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 200, Limits: limitHeaders(*now, "0.2")})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 200, Event: front.StreamCut})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 200})
	if s := standing("spare"); s.Served.Count != 1 || !s.Served.Last.Equal(*now) || s.Off != "" {
		t.Fatalf("served on spare: %+v", s)
	}
	if s := standing("main"); s.Served.Count != 0 {
		t.Fatalf("a request on the session's own login counted as routed: %+v", s)
	}

	*now = now.Add(time.Minute)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c2", Subscription: "spare", Status: 401, ErrorType: "invalid_token"})
	s := standing("spare")
	if s.Off != "auth_refused" || s.Refused == nil || s.Refused.Status != 401 || s.Refused.ErrorType != "invalid_token" || !s.Refused.At.Equal(*now) {
		t.Fatalf("a refused borrow shows %+v", s)
	}
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c3", Retry: true, ExcludeOwn: true}); d.Subscription != "third" {
		t.Fatalf("a subscription shown as refused was still offered: %+v", d)
	}

	reset := now.Add(3 * time.Hour)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c3", Subscription: "third", Status: 429, Limit: true, ErrorType: "usage_limit_reached", Limits: map[string]string{
		"anthropic-ratelimit-unified-5h-utilization": "1.0",
		"anthropic-ratelimit-unified-5h-reset":       strconv.FormatInt(reset.Unix(), 10),
	}})
	if s := standing("third"); s.Off != "limit" || !s.Until.Equal(reset) || s.Refused == nil || s.Refused.Status != 429 {
		t.Fatalf("a borrow at its limit shows %+v", s)
	}

	if n := r.Clear("third"); n != 0 {
		t.Fatalf("clearing a subscription held only by its limit cleared %d", n)
	}
	if n := r.Clear(""); n != 1 {
		t.Fatalf("cleared %d", n)
	}
	if s := standing("spare"); s.Off != "" || s.Refused == nil || s.Refused.Status != 401 {
		t.Fatalf("after clearing: %+v", s)
	}
	if s := standing("third"); s.Off != "limit" {
		t.Fatalf("clearing lifted a usage limit: %+v", s)
	}
	r.Report(front.Outcome{Client: "client-main", Conversation: "c4", Subscription: "spare", Status: 403, ErrorType: "permission_error"})
	if n := r.Clear(""); n != 0 {
		t.Fatalf("clearing lifted a restriction: %d", n)
	}
	if s := standing("spare"); s.Off != "restricted" || s.Refused.Status != 403 {
		t.Fatalf("a restriction after clearing: %+v", s)
	}

	r.SetOrder([]string{"main", "third"})
	r.SetOrder([]string{"main", "spare", "third"})
	if s := standing("spare"); s.Served.Count != 0 || s.Refused != nil {
		t.Fatalf("a subscription removed from the order kept its record: %+v", s)
	}
}

func TestOwnRefusalNeverMovesTheSession(t *testing.T) {
	reset := strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10)
	limit := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "1.0", "anthropic-ratelimit-unified-5h-reset": reset}
	for _, c := range []struct {
		name      string
		own       front.Outcome
		off       string
		homeMoves bool
		lent      bool
	}{
		{"own 401", front.Outcome{Status: 401, ErrorType: "invalid_token"}, "", false, true},
		{"own 403", front.Outcome{Status: 403, ErrorType: "account_restricted"}, "restricted", false, false},
		{"own 403 without the provider's error", front.Outcome{Status: 403}, "", false, true},
		{"lender's 403 without the provider's error", front.Outcome{Status: 403, Subscription: "main"}, "", false, true},
		{"lender's 403 with the provider's error", front.Outcome{Status: 403, Subscription: "main", ErrorType: "permission_error"}, "restricted", false, false},
		{"own 429 not a limit", front.Outcome{Status: 429, Event: front.NotALimit}, "", false, true},
		{"own 429 cut mid-body", front.Outcome{Status: 429, Event: front.StreamCut}, "", false, true},
		{"own limit", front.Outcome{Status: 429, Limit: true, Limits: limit}, "limit", true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			l := &logins{fail: map[string]bool{}}
			r, _ := newRouter(l)
			o := c.own
			o.Client, o.Conversation = "client-main", "c1"
			r.Report(o)
			var main core.Standing
			for _, s := range r.Standings() {
				if s.ID == "main" {
					main = s
				}
			}
			if main.Off != c.off || (main.Refused != nil) != (c.own.Subscription != "") {
				t.Fatalf("home after an own answer: %+v", main)
			}
			if next := decide(t, r, front.Ask{Client: "client-main", Conversation: "c2"}); next.Own == c.homeMoves {
				t.Fatalf("the session's next request: want moved %v, got %+v", c.homeMoves, next)
			}
			lent := decide(t, r, front.Ask{Client: "client-spare", Conversation: "c4", Retry: true, ExcludeOwn: true})
			if c.lent != (lent.Subscription == "main") {
				t.Fatalf("lending the home to another session: want %v, got %+v", c.lent, lent)
			}
		})
	}

	l := &logins{fail: map[string]bool{}}
	r, _ := newRouter(l)
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 403, ErrorType: "permission_error"})
	r.Report(front.Outcome{Client: "client-main", Conversation: "c1", Status: 429, Limit: true, Limits: limit})
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c1", Retry: true, ExcludeOwn: true}); !d.Own {
		t.Fatalf("a restricted session at its limit was moved to another subscription: %+v", d)
	}

	r, _ = newRouter(l)
	r.Report(front.Outcome{Client: "client-spare", Conversation: "c1", Subscription: "main", Status: 401})
	if d := decide(t, r, front.Ask{Client: "client-main", Conversation: "c2"}); !d.Own {
		t.Fatalf("a home refused when lent moved its own session: %+v", d)
	}
	if d := decide(t, r, front.Ask{Client: "client-spare", Conversation: "c3", Retry: true, ExcludeOwn: true}); d.Subscription == "main" {
		t.Fatalf("a login refused when lent was lent again: %+v", d)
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
			d, known := r.NextUsable("", c.exclude, func(id string) (bool, bool) {
				l := c.logins[id]
				return l.ok, l.known
			})
			if d.Subscription != c.want || known != c.wantKnown {
				t.Fatalf("got %q known=%v, want %q known=%v", d.Subscription, known, c.want, c.wantKnown)
			}
		})
	}
	if _, known := r.NextUsable("", []string{"main"}, nil); known {
		t.Fatal("no login reader must read as unknown")
	}
}

func TestNextUsableStaysWithinTheProvider(t *testing.T) {
	now := t0
	kind := map[string]string{"main": "claude-code", "spare": "claude-code", "work": "codex", "side": "codex"}
	r := core.New(core.Config{
		Order:    []string{"main", "work", "side", "spare"},
		Provider: func(s string) string { return kind[s] },
		Logins:   &logins{},
		Now:      func() time.Time { return now },
	})
	usable := func(string) (bool, bool) { return true, true }
	if d, known := r.NextUsable("claude-code", []string{"main"}, usable); d.Subscription != "spare" || !known {
		t.Fatalf("Claude Code next went to %q known=%v", d.Subscription, known)
	}
	if d, known := r.NextUsable("codex", []string{"work"}, usable); d.Subscription != "side" || !known {
		t.Fatalf("Codex next went to %q known=%v", d.Subscription, known)
	}
	held := func(id string) (bool, bool) { return id != "spare", true }
	if d, known := r.NextUsable("claude-code", []string{"main"}, held); d.Subscription != "" || !known {
		t.Fatalf("with the only other Claude Code login held, next went to %q known=%v", d.Subscription, known)
	}
}

func TestRestrictionOutlivesARestartAndOnlyALiftEndsIt(t *testing.T) {
	reset := strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10)
	full := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "1.0", "anthropic-ratelimit-unified-5h-reset": reset}
	empty := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "0.0", "anthropic-ratelimit-unified-5h-reset": reset}
	l := &logins{fail: map[string]bool{}}
	before, _ := newRouter(l)
	before.Report(front.Outcome{Client: "client-main", Conversation: "c1", Subscription: "spare", Status: 403, ErrorType: "permission_error"})
	held := before.Restrictions()
	if at, ok := held["spare"]; !ok || !at.Equal(t0) || len(held) != 1 {
		t.Fatalf("a restriction was recorded as %+v", held)
	}

	now := t0.Add(time.Hour)
	l.now = &now
	r := core.New(core.Config{
		Order:      []string{"main", "spare", "third"},
		Home:       map[string]string{"client-main": "main", "client-spare": "spare", "client-third": "third"},
		Logins:     l,
		Now:        func() time.Time { return now },
		Restricted: held,
	})
	standing := func(id string) core.Standing {
		for _, s := range r.Standings() {
			if s.ID == id {
				return s
			}
		}
		t.Fatalf("no standing for %s", id)
		return core.Standing{}
	}
	stillHeld := func(after string) {
		t.Helper()
		if s := standing("spare"); s.Off != "restricted" || !s.Restricted.Equal(t0) {
			t.Fatalf("after %s the restriction shows %+v", after, s)
		}
		for i := range 6 {
			c := "x" + strconv.Itoa(i)
			if d := decide(t, r, front.Ask{Client: "client-third", Conversation: c, Retry: true, ExcludeOwn: true}); d.Subscription == "spare" {
				t.Fatalf("after %s a restricted subscription was lent: %+v", after, d)
			}
			if d := decide(t, r, front.Ask{Client: "client-third", Conversation: c}); d.Subscription == "spare" {
				t.Fatalf("after %s a restricted subscription took a new conversation: %+v", after, d)
			}
		}
		if d := decide(t, r, front.Ask{Client: "client-spare", Conversation: "own", Retry: true, ExcludeOwn: true}); !d.Own || d.Subscription != "" {
			t.Fatalf("after %s a restricted subscription's own session was moved: %+v", after, d)
		}
	}
	stillHeld("a restart")

	r.Report(front.Outcome{Client: "client-spare", Conversation: "own", Status: 429, Limit: true, Limits: full})
	stillHeld("its own limit")
	r.Report(front.Outcome{Client: "client-spare", Conversation: "own", Status: 200, Limits: empty})
	stillHeld("a successful request and a usage reset")
	r.Report(front.Outcome{Client: "client-main", Conversation: "c2", Subscription: "spare", Status: 401, ErrorType: "invalid_token"})
	stillHeld("a refused login")
	if n := r.Clear(""); n != 0 {
		t.Fatalf("a login retry cleared %d", n)
	}
	if n := r.Clear("spare"); n != 0 {
		t.Fatalf("a login retry of the subscription cleared %d", n)
	}
	stillHeld("a login retry")
	r.Report(front.Outcome{Client: "client-main", Conversation: "c3", Subscription: "spare", Status: 403, ErrorType: "permission_error"})
	stillHeld("a second restriction")
	r.SetOrder([]string{"main", "third"})
	r.SetOrder([]string{"main", "spare", "third"})
	stillHeld("leaving and rejoining the set")

	if r.Lift("third") {
		t.Fatal("lifting a subscription with no restriction said it lifted one")
	}
	if !r.Lift("spare") {
		t.Fatal("the lift did not lift the restriction")
	}
	if s := standing("spare"); s.Off != "" || !s.Restricted.IsZero() || len(r.Restrictions()) != 0 {
		t.Fatalf("after the lift: %+v %+v", s, r.Restrictions())
	}
}

func TestOnlyATypedForbiddenRecordsARestriction(t *testing.T) {
	reset := strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10)
	limit := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "1.0", "anthropic-ratelimit-unified-5h-reset": reset}
	for _, c := range []struct {
		name string
		o    front.Outcome
		want bool
	}{
		{"a usage limit", front.Outcome{Status: 429, Limit: true, Limits: limit, ErrorType: "rate_limit_error"}, false},
		{"a lent usage limit", front.Outcome{Subscription: "spare", Status: 429, Limit: true, Limits: limit, ErrorType: "rate_limit_error"}, false},
		{"a 429 that is not a limit", front.Outcome{Status: 429, Event: front.NotALimit}, false},
		{"an unclassified server error", front.Outcome{Status: 500}, false},
		{"an unclassified lent error", front.Outcome{Subscription: "spare", Status: 529, ErrorType: "overloaded_error"}, false},
		{"a 403 with no error type", front.Outcome{Status: 403}, false},
		{"a lent 403 with no error type", front.Outcome{Subscription: "spare", Status: 403}, false},
		{"a refused login", front.Outcome{Subscription: "spare", Status: 401, ErrorType: "authentication_error"}, false},
		{"an answer cut mid-stream", front.Outcome{Status: 200, Event: front.StreamCut}, false},
		{"a timeout", front.Outcome{Event: front.UpstreamTimeout}, false},
		{"a typed 403", front.Outcome{Status: 403, ErrorType: "permission_error"}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r, _ := newRouter(&logins{fail: map[string]bool{}})
			o := c.o
			o.Client, o.Conversation = "client-main", "c1"
			r.Report(o)
			if got := len(r.Restrictions()) > 0; got != c.want {
				t.Fatalf("restriction recorded: %v, want %v (%+v)", got, c.want, r.Restrictions())
			}
		})
	}
}

func TestASavedRestrictionKeepsItsOwnSessionsHomeOutsideTheSet(t *testing.T) {
	reset := strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10)
	limit := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "1.0", "anthropic-ratelimit-unified-5h-reset": reset}
	for _, c := range []struct {
		name       string
		restricted map[string]time.Time
		live       bool
		retry      bool
	}{
		{"saved, a new conversation", map[string]time.Time{"spare": t0}, false, false},
		{"saved, at its limit", map[string]time.Time{"spare": t0}, false, true},
		{"seen live, a new conversation", nil, true, false},
		{"seen live, at its limit", nil, true, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			now := t0
			l := &logins{fail: map[string]bool{}, now: &now}
			r := core.New(core.Config{
				Order:      []string{"main", "third"},
				Home:       map[string]string{"client-spare": "spare"},
				Logins:     l,
				Now:        func() time.Time { return now },
				Restricted: c.restricted,
			})
			if c.live {
				r.Report(front.Outcome{Client: "client-spare", Conversation: "c0", Subscription: "spare", Status: 403, ErrorType: "permission_error"})
			}
			if c.retry {
				r.Report(front.Outcome{Client: "client-spare", Conversation: "c1", Status: 429, Limit: true, Limits: limit})
			}
			if d := decide(t, r, front.Ask{Client: "client-spare", Conversation: "c1", Retry: c.retry, ExcludeOwn: c.retry}); !d.Own || d.Subscription != "" {
				t.Fatalf("a restricted home outside the set had its session moved: %+v", d)
			}
		})
	}
}

func TestAStatedDefaultLoginIsNeverChargedToTheMarkedAccount(t *testing.T) {
	reset := strconv.FormatInt(t0.Add(3*time.Hour).Unix(), 10)
	full := map[string]string{"anthropic-ratelimit-unified-5h-utilization": "1.0", "anthropic-ratelimit-unified-5h-reset": reset}
	limitOf := func(client string) front.Outcome {
		return front.Outcome{Client: client, Conversation: "c1", Status: 429, Limit: true, RetryAfter: "600", Limits: full}
	}
	type check struct {
		markedOff     string
		mainSession   string
		defaultNext   string
		defaultRetry  string
		lendsMarked   bool
		held          bool
		defaultWindow bool
	}
	cases := []struct {
		name  string
		steps []front.Outcome
		check check
	}{
		{
			name:  "the default login's own limit never limits the marked account",
			steps: []front.Outcome{limitOf("client-default")},
			check: check{mainSession: "own", defaultNext: "moved", defaultRetry: "moved", lendsMarked: true, defaultWindow: true},
		},
		{
			name:  "a restriction on the default login holds it unattributed",
			steps: []front.Outcome{{Client: "client-default", Conversation: "c1", Status: 403, ErrorType: "account_restricted"}},
			check: check{mainSession: "own", defaultNext: "own", defaultRetry: "own", lendsMarked: true, held: true},
		},
		{
			name:  "a restriction then a limit on the default login never moves it",
			steps: []front.Outcome{{Client: "client-default", Conversation: "c1", Status: 403, ErrorType: "account_restricted"}, limitOf("client-default")},
			check: check{mainSession: "own", defaultNext: "own", defaultRetry: "own", lendsMarked: true, held: true, defaultWindow: true},
		},
		{
			name:  "the marked account limited by its own sessions never moves the default login",
			steps: []front.Outcome{limitOf("client-main")},
			check: check{markedOff: "limit", mainSession: "moved", defaultNext: "own", defaultRetry: "moved"},
		},
		{
			name:  "the default login's readings stay its own",
			steps: []front.Outcome{{Client: "client-default", Conversation: "c1", Status: 200, Limits: full}},
			check: check{mainSession: "own", defaultNext: "own", defaultRetry: "moved", lendsMarked: true, defaultWindow: true},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := t0
			l := &logins{fail: map[string]bool{}, now: &now}
			r := core.New(core.Config{
				Order:  []string{"main", "spare", "third"},
				Home:   map[string]string{"client-main": "main", "client-spare": "spare", "client-default": "main"},
				Stated: func(client string) bool { return client == "client-default" },
				Logins: l,
				Now:    func() time.Time { return now },
			})
			for _, o := range c.steps {
				r.Report(o)
			}
			var marked core.Standing
			for _, s := range r.Standings() {
				if s.ID == "main" {
					marked = s
				}
			}
			if marked.Off != c.check.markedOff {
				t.Fatalf("marked account off = %q, want %q", marked.Off, c.check.markedOff)
			}
			if _, ok := r.Readings()["main"]; ok && c.check.markedOff == "" {
				t.Fatalf("the marked account took a reading: %+v", r.Readings()["main"])
			}
			where := func(d front.Decision) string {
				switch {
				case d.Own:
					return "own"
				case d.Subscription == "main":
					return "marked"
				default:
					return "moved"
				}
			}
			if got := where(decide(t, r, front.Ask{Client: "client-main", Conversation: "m1"})); got != c.check.mainSession {
				t.Fatalf("the marked account's own session: %s, want %s", got, c.check.mainSession)
			}
			if got := where(decide(t, r, front.Ask{Client: "client-default", Conversation: "d1"})); got != c.check.defaultNext {
				t.Fatalf("the default login's next request: %s, want %s", got, c.check.defaultNext)
			}
			if got := where(decide(t, r, front.Ask{Client: "client-default", Conversation: "d2", Retry: true, ExcludeOwn: true})); got != c.check.defaultRetry {
				t.Fatalf("the default login after its own limit: %s, want %s", got, c.check.defaultRetry)
			}
			if got := decide(t, r, front.Ask{Client: "client-spare", Conversation: "s1", Retry: true, ExcludeOwn: true}); (got.Subscription == "main") != c.check.lendsMarked {
				t.Fatalf("lending the marked account: %+v, want lent %v", got, c.check.lendsMarked)
			}
			dl := r.DefaultLogin()
			if (dl.Held != nil) != c.check.held || (len(dl.Windows) > 0) != c.check.defaultWindow {
				t.Fatalf("default login standing = %+v", dl)
			}
		})
	}
}

func TestAWrongMarkNeverSendsTheDefaultLoginToTheMarkedAccount(t *testing.T) {
	now := t0
	l := &logins{fail: map[string]bool{}, now: &now}
	r := core.New(core.Config{
		Order:  []string{"main", "spare"},
		Home:   map[string]string{"client-default": "main"},
		Stated: func(client string) bool { return client == "client-default" },
		Logins: l,
		Now:    func() time.Time { return now },
	})
	r.Report(front.Outcome{Client: "client-default", Conversation: "c1", Status: 429, Limit: true, RetryAfter: "600"})
	d := decide(t, r, front.Ask{Client: "client-default", Conversation: "c1", Retry: true, ExcludeOwn: true})
	if d.Own || d.Subscription != "spare" {
		t.Fatalf("after the default login's limit: %+v", d)
	}
	r.Report(front.Outcome{Client: "client-default", Conversation: "c1", Subscription: "spare", Status: 429, Limit: true, RetryAfter: "600"})
	if d := decide(t, r, front.Ask{Client: "client-default", Conversation: "c1", Retry: true, ExcludeOwn: true}); !d.Own {
		t.Fatalf("with the only other subscription at its limit the default login went to %+v", d)
	}
	now = now.Add(11 * time.Minute)
	if d := decide(t, r, front.Ask{Client: "client-default", Conversation: "c2"}); !d.Own {
		t.Fatalf("after its own limit ended the default login was not on its own login: %+v", d)
	}
	for _, s := range r.Standings() {
		if s.ID == "main" && (s.Off != "" || s.Refused != nil) {
			t.Fatalf("the marked account was charged: %+v", s)
		}
	}
}

func TestTheDefaultLoginsRefusalHoldOutlivesARestartAndOnlyALiftEndsIt(t *testing.T) {
	now := t0
	l := &logins{fail: map[string]bool{}, now: &now}
	cfg := core.Config{
		Order:  []string{"main", "spare"},
		Home:   map[string]string{"client-default": "main", "client-main": "main"},
		Stated: func(client string) bool { return client == "client-default" },
		Logins: l,
		Now:    func() time.Time { return now },
	}
	r := core.New(cfg)
	r.Report(front.Outcome{Client: "client-default", Conversation: "c1", Status: 403, ErrorType: "account_restricted"})
	saved := r.Restrictions()
	if _, ok := saved[core.DefaultLoginKey]; !ok || len(saved) != 1 {
		t.Fatalf("the hold was not kept for saving apart from the marked account: %+v", saved)
	}

	now = now.Add(time.Hour)
	cfg.Restricted = saved
	restarted := core.New(cfg)
	if restarted.DefaultLogin().Held == nil {
		t.Fatal("the hold did not survive the restart")
	}
	restarted.Report(front.Outcome{Client: "client-default", Conversation: "c1", Status: 429, Limit: true, RetryAfter: "600"})
	if d := decide(t, restarted, front.Ask{Client: "client-default", Conversation: "c1", Retry: true, ExcludeOwn: true}); !d.Own {
		t.Fatalf("after a restart the held default login's own-limit retry moved: %+v", d)
	}
	if d := decide(t, restarted, front.Ask{Client: "client-main", Conversation: "m1", Retry: true, ExcludeOwn: true}); d.Own || d.Subscription != "spare" {
		t.Fatalf("the hold restricted the marked account's own sessions: %+v", d)
	}
	for _, s := range restarted.Standings() {
		if s.ID == "main" && (s.Off != "" || !s.Restricted.IsZero()) {
			t.Fatalf("the marked account was charged: %+v", s)
		}
	}

	if !restarted.Lift(core.DefaultLoginKey) {
		t.Fatal("the hold could not be lifted")
	}
	if restarted.DefaultLogin().Held != nil || len(restarted.Restrictions()) != 0 {
		t.Fatalf("after the lift: %+v %+v", restarted.DefaultLogin(), restarted.Restrictions())
	}
	if d := decide(t, restarted, front.Ask{Client: "client-default", Conversation: "c2", Retry: true, ExcludeOwn: true}); d.Own || d.Subscription != "spare" {
		t.Fatalf("after the lift the default login's own-limit retry: %+v", d)
	}
}

func TestRetryResetOrder(t *testing.T) {
	for _, order := range []string{"limit-first", "success-first"} {
		for _, tc := range []struct {
			name         string
			resets       []int
			retryAfter   string
			noisy        bool
			holdUntil    int
			spareMinutes []int
			back         int
		}{
			{"short", []int{30}, "", false, 30, []int{10}, 31},
			{"noisy", []int{30}, "60", true, 3, []int{10}, 31},
			{"warm", []int{30}, "", false, 30, []int{29, 31}, 37},
			{"long", []int{90}, "60", true, 3, []int{31, 80}, 91},
			{"two windows", []int{30, 90}, "60", true, 3, []int{31, 80}, 91},
			{"full without reset", []int{0}, "", false, 3, []int{31}, 64},
			{"no headers", nil, "", false, 3, nil, 10},
			{"retry after only", nil, "1680", false, 30, []int{10}, 31},
			{"capped retry after", nil, "7200", false, 62, []int{31}, 64},
		} {
			t.Run(order+"/"+tc.name, func(t *testing.T) {
				r, now := newRouter(&logins{})
				ask := front.Ask{Client: "client-main", Conversation: "example", Provider: "codex"}
				start := front.Outcome{Client: ask.Client, Conversation: ask.Conversation, Provider: ask.Provider, Status: 200}
				if !decide(t, r, ask).Own {
					t.Fatal("expected main at start")
				}
				r.Report(start)
				*now = t0.Add(2 * time.Minute)
				retry := ask
				retry.Retry, retry.ExcludeOwn = true, true
				if d := decide(t, r, retry); d.Subscription != "spare" {
					t.Fatalf("retry chose %+v", d)
				}
				limit, success := start, start
				limit.Status, limit.Limit = 429, true
				limit.RetryAfter = tc.retryAfter
				headers := func(used string) map[string]string {
					if len(tc.resets) == 0 {
						return nil
					}
					h := map[string]string{}
					for i, minute := range tc.resets {
						prefix, duration := "x-codex-primary-", "300"
						if i == 1 {
							prefix, duration = "x-codex-secondary-", "10080"
						}
						h[prefix+"used-percent"] = used
						h[prefix+"window-minutes"] = duration
						if minute > 0 {
							h[prefix+"reset-at"] = strconv.FormatInt(t0.Add(time.Duration(minute)*time.Minute).Unix(), 10)
						}
					}
					return h
				}
				limit.Limits = headers("100")
				success.Subscription = "spare"
				if order == "limit-first" {
					r.Report(limit)
					r.Report(success)
				} else {
					r.Report(success)
					r.Report(limit)
				}
				r.SetOrder(r.Order())
				if got := r.Standings()[0]; got.Off != "limit" || !got.Until.Equal(t0.Add(time.Duration(tc.holdUntil)*time.Minute)) {
					t.Fatalf("main held as %s until %v, want limit until minute %d", got.Off, got.Until, tc.holdUntil)
				}
				if tc.noisy {
					*now = t0.Add(5 * time.Minute)
					noisy := start
					noisy.Conversation = "another"
					noisy.Limits = headers("87")
					r.Report(noisy)
				}
				for _, minute := range tc.spareMinutes {
					*now = t0.Add(time.Duration(minute) * time.Minute)
					if d := decide(t, r, ask); d.Subscription != "spare" {
						t.Fatalf("minute %d want spare, got %+v", minute, d)
					}
					r.Report(success)
				}
				*now = t0.Add(time.Duration(tc.back) * time.Minute)
				if d := decide(t, r, ask); !d.Own || d.Expires.IsZero() {
					t.Fatalf("minute %d want main, got %+v", tc.back, d)
				}
			})
		}
	}
}

func TestRetryResetAfterShortHoldExpired(t *testing.T) {
	r, now := newRouter(&logins{})
	ask := front.Ask{Client: "client-main", Conversation: "example"}
	outcome := front.Outcome{Client: ask.Client, Conversation: ask.Conversation, Status: 200}
	r.Report(outcome)
	retry := ask
	retry.Retry, retry.ExcludeOwn = true, true
	if d := decide(t, r, retry); d.Subscription != "spare" {
		t.Fatalf("retry chose %+v", d)
	}
	limit := outcome
	limit.Status, limit.Limit = 429, true
	r.Report(limit)
	*now = t0.Add(2 * time.Minute)
	outcome.Subscription = "spare"
	r.Report(outcome)
	*now = t0.Add(10 * time.Minute)
	if d := decide(t, r, ask); !d.Own || d.Expires.IsZero() {
		t.Fatalf("late success restarted the hold: %+v", d)
	}
}

func TestDefaultLoginDisagrees(t *testing.T) {
	type reading struct {
		client string
		after  time.Duration
		window string
		used   string
		reset  time.Duration
	}
	const week, day = 72 * time.Hour, 24 * time.Hour
	cases := []struct {
		name     string
		unmarked bool
		readings []reading
		asked    time.Duration
		want     bool
	}{
		{name: "agree", readings: []reading{{"client-default", 0, "7d", "0.42", week}, {"client-main", time.Minute, "7d", "0.44", week}}},
		{name: "disagree", readings: []reading{{"client-default", 0, "7d", "0.80", week}, {"client-main", time.Minute, "7d", "0.10", day}}, want: true},
		{name: "disagree, marked account read first", readings: []reading{{"client-main", 0, "7d", "0.80", week}, {"client-default", time.Minute, "7d", "0.10", day}}, want: true},
		{name: "one of two windows disagrees", readings: []reading{{"client-main", 0, "5h", "0.10", 2 * time.Hour}, {"client-main", time.Second, "7d", "0.10", week}, {"client-default", time.Minute, "7d", "0.80", week}}, want: true},
		{name: "just under the margin", readings: []reading{{"client-default", 0, "5h", "0.39", time.Hour}, {"client-main", 0, "5h", "0.10", time.Hour}}},
		{name: "at the margin and the interval", readings: []reading{{"client-default", 0, "5h", "0.75", time.Hour}, {"client-main", 2 * time.Minute, "5h", "0.25", time.Hour}}, want: true},
		{name: "stale", readings: []reading{{"client-default", 0, "7d", "0.80", week}, {"client-main", 2*time.Minute + time.Second, "7d", "0.10", week}}},
		{name: "different window", readings: []reading{{"client-default", 0, "7d", "0.80", week}, {"client-main", time.Minute, "5h", "0.10", time.Hour}}},
		{name: "reset in between", readings: []reading{{"client-default", 0, "5h", "0.80", 30 * time.Second}, {"client-main", time.Minute, "5h", "0.02", 5 * time.Hour}}, asked: time.Minute},
		{name: "reset since both readings", readings: []reading{{"client-default", 0, "5h", "0.80", time.Hour}, {"client-main", time.Minute, "5h", "0.10", 2 * time.Hour}}, asked: 90 * time.Minute},
		{name: "reset unknown", readings: []reading{{"client-default", 0, "7d", "0.80", 0}, {"client-main", time.Minute, "7d", "0.10", week}}},
		{name: "no reading of the marked account", readings: []reading{{"client-default", 0, "7d", "0.80", week}, {"client-spare", 0, "7d", "0.10", week}}},
		{name: "no reading of the default login", readings: []reading{{"client-main", 0, "7d", "0.80", week}}},
		{name: "no mark", unmarked: true, readings: []reading{{"client-default", 0, "7d", "0.80", week}, {"client-main", time.Minute, "7d", "0.10", week}}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			now := t0
			home := map[string]string{"client-default": "main", "client-main": "main", "client-spare": "spare"}
			if c.unmarked {
				delete(home, "client-default")
			}
			r := core.New(core.Config{
				Order:  []string{"main", "spare"},
				Home:   home,
				Stated: func(client string) bool { return !c.unmarked && client == "client-default" },
				Logins: &logins{now: &now},
				Now:    func() time.Time { return now },
			})
			for _, x := range c.readings {
				now = t0.Add(x.after)
				h := map[string]string{"anthropic-ratelimit-unified-" + x.window + "-utilization": x.used}
				if x.reset > 0 {
					h["anthropic-ratelimit-unified-"+x.window+"-reset"] = strconv.FormatInt(t0.Add(x.reset).Unix(), 10)
				}
				r.Report(front.Outcome{Client: x.client, Conversation: "c1", Status: 200, Limits: h})
			}
			if c.asked > 0 {
				now = t0.Add(c.asked)
			}
			if got := r.DefaultLoginDisagrees("main"); got != c.want {
				t.Fatalf("disagrees %v, want %v", got, c.want)
			}
			if d := decide(t, r, front.Ask{Client: "client-default", Conversation: "c2"}); !d.Own {
				t.Fatalf("the readings moved a session: %+v", d)
			}
			for _, s := range r.Standings() {
				if s.Off != "" {
					t.Fatalf("the readings changed what is offered: %+v", s)
				}
			}
		})
	}
}
