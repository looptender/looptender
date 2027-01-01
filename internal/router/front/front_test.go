package front_test

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"go/parser"
	"go/token"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/front"
	"github.com/looptender/looptender/internal/router/loopcert"
	"github.com/looptender/looptender/internal/router/standin"
)

const (
	ownLogin     = "sk-ant-oat01-own-login"
	spareLogin   = "sk-ant-oat01-spare-login"
	thirdLogin   = "sk-ant-oat01-third-login"
	secret       = "client-secret-for-tests"
	convA        = "11111111-2222-4333-8444-555555555555"
	ownAccount   = "99999999-2222-4333-8444-555555555555"
	spareAccount = "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee"
)

type router struct {
	mu       sync.Mutex
	decide   func(context.Context, front.Ask) (front.Decision, error)
	asks     []front.Ask
	outcomes chan front.Outcome
}

func (r *router) Decide(ctx context.Context, a front.Ask) (front.Decision, error) {
	r.mu.Lock()
	r.asks = append(r.asks, a)
	decide := r.decide
	r.mu.Unlock()
	return decide(ctx, a)
}

func (r *router) Report(o front.Outcome) { r.outcomes <- o }

func (r *router) set(decide func(context.Context, front.Ask) (front.Decision, error)) {
	r.mu.Lock()
	r.decide = decide
	r.mu.Unlock()
}

func (r *router) asked() []front.Ask {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]front.Ask(nil), r.asks...)
}

func (r *router) outcome(t *testing.T) front.Outcome {
	t.Helper()
	select {
	case o := <-r.outcomes:
		return o
	case <-time.After(10 * time.Second):
		t.Fatal("no outcome was reported")
		return front.Outcome{}
	}
}

func (r *router) outcomesBySubscription(t *testing.T, n int) map[string]front.Outcome {
	t.Helper()
	got := map[string]front.Outcome{}
	for range n {
		o := r.outcome(t)
		if earlier, twice := got[o.Subscription]; twice {
			t.Fatalf("two outcomes for subscription %q: %+v and %+v", o.Subscription, earlier, o)
		}
		got[o.Subscription] = o
	}
	return got
}

func always(d front.Decision) func(context.Context, front.Ask) (front.Decision, error) {
	return func(context.Context, front.Ask) (front.Decision, error) { return d, nil }
}

func to(subscription, login string) front.Decision {
	return front.Decision{Subscription: subscription, Authorization: "Bearer " + login, Account: spareAccount}
}

func noRouter(context.Context, front.Ask) (front.Decision, error) {
	return front.Decision{}, front.ErrNoRouter
}

type rig struct {
	t      *testing.T
	up     *standin.Upstream
	router *router
	front  *front.Front
	addr   string
	upHost string

	mu      sync.Mutex
	bodies  []string
	headers []http.Header
}

func (g *rig) sent() ([]string, []http.Header) {
	g.mu.Lock()
	defer g.mu.Unlock()
	return append([]string(nil), g.bodies...), append([]http.Header(nil), g.headers...)
}

func start(t *testing.T, change func(*front.Config)) *rig {
	t.Helper()
	up := &standin.Upstream{}
	g := &rig{t: t, up: up}
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		g.mu.Lock()
		g.bodies, g.headers = append(g.bodies, string(b)), append(g.headers, r.Header.Clone())
		g.mu.Unlock()
		r.Body = io.NopCloser(strings.NewReader(string(b)))
		up.ServeHTTP(w, r)
	}))
	t.Cleanup(provider.Close)
	u, _ := url.Parse(provider.URL)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	rt := &router{outcomes: make(chan front.Outcome, 32), decide: always(front.Decision{Own: true})}
	cfg := front.Config{
		Upstream: u,
		Port:     ln.Addr().(*net.TCPAddr).Port,
		Client: func(s string) (string, bool) {
			return "client-one", s == secret
		},
	}
	if change != nil {
		change(&cfg)
	}
	f, err := front.New(cfg, rt)
	if err != nil {
		t.Fatal(err)
	}
	go f.Serve(ln)
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		f.Stop(ctx)
	})
	g.router, g.front, g.addr, g.upHost = rt, f, ln.Addr().String(), u.Host
	return g
}

type call struct {
	path, secret, login, conversation, host string
	body                                    string
	header                                  map[string]string
	method                                  string
}

func (g *rig) do(c call) (resp *http.Response, body string, err error) {
	g.t.Helper()
	if c.path == "" {
		c.path = "/v1/messages"
	}
	if c.method == "" {
		c.method = http.MethodPost
	}
	if c.login == "" {
		c.login = ownLogin
	}
	if c.conversation == "" {
		c.conversation = convA
	}
	payload := payloadFor(c.conversation)
	if c.body != "" {
		payload = c.body
	}
	req, _ := http.NewRequest(c.method, "http://"+g.addr+c.path, strings.NewReader(payload))
	if c.host != "" {
		req.Host = c.host
	}
	req.Header.Set("Authorization", "Bearer "+c.login)
	req.Header.Set("Content-Type", "application/json")
	if c.secret != "-" {
		if c.secret == "" {
			c.secret = secret
		}
		req.Header.Set(front.SecretHeader, c.secret)
	}
	for k, v := range c.header {
		req.Header.Set(k, v)
	}
	client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true}, Timeout: 20 * time.Second}
	resp, err = client.Do(req)
	if err != nil {
		g.t.Fatalf("the front did not answer: %v", err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp, string(b), err
}

func payloadFor(conversation string) string {
	return fmt.Sprintf(`{"model":"model-large","stream":true,"messages":[{"role":"user","content":[{"type":"text","text":"a {nested} \"prompt\" with caf\u00e9"}]}],"metadata":{"user_id":"{\"device_id\":\"%s\",\"account_uuid\":\"%s\",\"session_id\":\"%s\"}"}}`, strings.Repeat("ab", 32), ownAccount, conversation)
}

func (g *rig) ok(c call) string {
	g.t.Helper()
	resp, body, err := g.do(c)
	if err != nil || resp.StatusCode != http.StatusOK {
		g.t.Fatalf("status %d, body error %v, body %q", resp.StatusCode, err, body)
	}
	return body
}

func events(body string) int { return strings.Count(body, "event: message") }

func TestRouterAbsentGoesOnOwnLogin(t *testing.T) {
	g := start(t, nil)
	g.router.set(noRouter)
	for i := 0; i < 3; i++ {
		if n := events(g.ok(call{})); n != 3 {
			t.Fatalf("got %d events", n)
		}
	}
	if n := g.up.Served(ownLogin); n != 3 {
		t.Fatalf("own login served %d of 3", n)
	}
	if asks := g.router.asked(); len(asks) != 1 {
		t.Fatalf("asked %d times, want once and then a pause", len(asks))
	}
	if c := g.front.Counts(); c.Skipped != 3 || c.Missed != 0 {
		t.Fatalf("counts %+v", c)
	}
}

func TestSlowDecisionGoesOnOwnLogin(t *testing.T) {
	g := start(t, func(c *front.Config) { c.FirstWait, c.MaxWait = 30*time.Millisecond, 60*time.Millisecond })
	g.router.set(func(ctx context.Context, _ front.Ask) (front.Decision, error) {
		<-ctx.Done()
		return to("spare", spareLogin), nil
	})
	g.ok(call{})
	g.ok(call{})
	if g.up.Served(ownLogin) != 2 || g.up.Served(spareLogin) != 0 {
		t.Fatalf("own %d, spare %d", g.up.Served(ownLogin), g.up.Served(spareLogin))
	}
	if len(g.router.asked()) != 2 || g.front.Counts().Missed != 2 {
		t.Fatalf("asked %d, counts %+v: a slow router must still be asked", len(g.router.asked()), g.front.Counts())
	}
}

func TestRoutedRequestCarriesTheNamedLogin(t *testing.T) {
	g := start(t, nil)
	d := to("spare", spareLogin)
	d.Expires = time.Now().Add(time.Hour)
	g.router.set(always(d))
	g.ok(call{header: map[string]string{"X-Api-Key": "sk-ant-api03-left-over", "Proxy-Authorization": "Basic abc", "Connection": "X-Private", "X-Private": "1"}})
	g.ok(call{})
	if g.up.Served(spareLogin) != 2 || g.up.Served(ownLogin) != 0 {
		t.Fatalf("spare %d, own %d", g.up.Served(spareLogin), g.up.Served(ownLogin))
	}
	asks := g.router.asked()
	if len(asks) != 1 {
		t.Fatalf("asked %d times for one conversation with a reusable decision", len(asks))
	}
	if a := asks[0]; a.Client != "client-one" || a.Conversation != convA || a.Model != "model-large" || a.Retry {
		t.Fatalf("asked %+v", a)
	}
	rec := g.up.Records()[0]
	for _, h := range rec.Headers {
		switch h {
		case front.SecretHeader, "X-Api-Key", "Proxy-Authorization", "X-Private", "Connection":
			t.Fatalf("%s reached the provider", h)
		}
	}
	if rec.Host != g.upHost {
		t.Fatalf("provider saw Host %q, want its own %q", rec.Host, g.upHost)
	}
	if c := rec.Credential; c.Carrier != "authorization" || c.Scheme != "bearer" || c.Kind != "oauth_access" || c.PrefixLen != len("sk-ant-oat01-") || c.Len != len(spareLogin) {
		t.Fatalf("credential shape %+v", c)
	}
	o := g.router.outcome(t)
	if o.Subscription != "spare" || o.Status != 200 || o.Conversation != convA || o.Model != "model-large" || o.Event != "" || o.RequestBytes == 0 {
		t.Fatalf("outcome %+v", o)
	}
	g.front.Replace("client-one", convA, front.Decision{Own: true, Expires: time.Now().Add(time.Hour)})
	g.ok(call{})
	if g.up.Served(ownLogin) != 1 {
		t.Fatal("a replaced decision was not used")
	}
	g.front.Forget("client-one", convA)
	g.ok(call{})
	if len(g.router.asked()) != 2 {
		t.Fatal("a forgotten decision was not asked for again")
	}
}

func TestRouterGoneMidStream(t *testing.T) {
	g := start(t, nil)
	g.router.set(always(to("spare", spareLogin)))
	g.up.Script(spareLogin, standin.Step{Events: 6, Gap: 30 * time.Millisecond})
	done := make(chan string, 1)
	go func() { done <- g.ok(call{}) }()
	time.Sleep(60 * time.Millisecond)
	g.router.set(noRouter)
	if n := events(<-done); n != 6 {
		t.Fatalf("stream had %d of 6 events", n)
	}
}

func TestBorrowedLimitIsRetriedOnceOnOwn(t *testing.T) {
	g := start(t, nil)
	g.up.Script(spareLogin, standin.Step{Status: 429, Header: map[string]string{"Retry-After": "120", "Anthropic-Ratelimit-Unified-Status": "rejected"}, Body: `{"type":"error"}`})
	g.router.set(always(to("spare", spareLogin)))
	if n := events(g.ok(call{})); n != 3 {
		t.Fatalf("got %d events", n)
	}
	if asks := g.router.asked(); len(asks) != 1 {
		t.Fatalf("the router was asked again after a borrowed limit: %+v", asks)
	}
	if g.up.Served(ownLogin) != 1 || g.up.Served(thirdLogin) != 0 {
		t.Fatalf("own %d, third %d", g.up.Served(ownLogin), g.up.Served(thirdLogin))
	}
	first, second := g.router.outcome(t), g.router.outcome(t)
	if first.Status != 429 {
		first, second = second, first
	}
	if first.Subscription != "spare" || first.RetryAfter != "120" || first.Limits["anthropic-ratelimit-unified-status"] != "rejected" {
		t.Fatalf("first outcome %+v", first)
	}
	if second.Subscription != "" || second.Status != 200 || second.Event != "" {
		t.Fatalf("second outcome %+v", second)
	}
}

func TestOwnLimitBorrowsOnceAndNeverShowsTheLendersRefusal(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
		g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
			if a.Retry {
				return to("spare", spareLogin), nil
			}
			return front.Decision{Own: true}, nil
		})
		own := `{"error":{"type":"usage_limit_reached","message":"own"}}`
		g.up.Script(ownLogin, standin.Step{Status: 429, Header: map[string]string{"Retry-After": "9"}, Body: own})
		g.up.Script(spareLogin, standin.Step{Status: status, Body: `{"error":{"type":"made_up_refusal"}}`})
		resp, body, err := g.do(call{path: "/responses", body: codexBody, header: codexHeaders})
		if err != nil || resp.StatusCode != 429 || body != own || resp.Header.Get("Retry-After") != "9" {
			t.Fatalf("%d: the session saw %v %q, want its own limit answer", status, resp, body)
		}
		if len(g.router.asked()) != 2 || g.up.Served(ownLogin) != 1 || g.up.Served(spareLogin) != 1 {
			t.Fatalf("%d: asked %d, own %d, spare %d", status, len(g.router.asked()), g.up.Served(ownLogin), g.up.Served(spareLogin))
		}
		got := map[string]front.Outcome{}
		for range 3 {
			o := g.router.outcome(t)
			got[o.Subscription+"/"+o.Event] = o
		}
		if o, ok := got["spare/"]; status != 429 && (!ok || o.Status != status || o.ErrorType != "made_up_refusal") {
			t.Fatalf("%d: the lender's refusal was not recorded against it: %+v", status, got)
		}
		if o, ok := got["/"+front.RetryExhausted]; !ok || o.Status != 429 {
			t.Fatalf("%d: no exhausted retry on own: %+v", status, got)
		}
	}
}

func TestLimitOnOwnLoginAsksTheRouter(t *testing.T) {
	g := start(t, nil)
	g.up.Script(ownLogin, standin.Step{Status: 429, Header: unifiedRejected, Body: `{"own":"limit"}`})
	g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
		if a.Retry && a.ExcludeOwn {
			return to("spare", spareLogin), nil
		}
		return front.Decision{Own: true}, nil
	})
	g.ok(call{})
	if g.up.Served(ownLogin) != 1 || g.up.Served(spareLogin) != 1 {
		t.Fatalf("own %d, spare %d", g.up.Served(ownLogin), g.up.Served(spareLogin))
	}
}

func TestNoRoomPassesTheProvidersAnswer(t *testing.T) {
	g := start(t, nil)
	g.up.Script(ownLogin, standin.Step{Status: 429, Header: map[string]string{"Retry-After": "7", "Anthropic-Ratelimit-Unified-Status": "rejected"}, Body: `{"own":"limit"}`})
	g.up.Script(spareLogin, standin.Step{Status: 429, Header: unifiedRejected, Body: `{"spare":"limit"}`})

	resp, body, _ := g.do(call{})
	if resp.StatusCode != 429 || body != `{"own":"limit"}` || resp.Header.Get("Retry-After") != "7" || g.up.Served(ownLogin) != 1 {
		t.Fatalf("own login only: %d %q, sent %d times", resp.StatusCode, body, g.up.Served(ownLogin))
	}

	g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
		if a.Retry {
			return front.Decision{Own: true}, nil
		}
		return to("spare", spareLogin), nil
	})
	resp, body, _ = g.do(call{conversation: "22222222-2222-4333-8444-555555555555"})
	if resp.StatusCode != 429 || body != `{"own":"limit"}` {
		t.Fatalf("after the retry: %d %q", resp.StatusCode, body)
	}
	var exhausted bool
	for i := 0; i < 3; i++ {
		if o := g.router.outcome(t); o.Event == front.RetryExhausted {
			exhausted = true
		}
	}
	if !exhausted {
		t.Fatal("an exhausted retry was not reported")
	}
}

func TestRejectedLogin(t *testing.T) {
	g := start(t, nil)
	g.up.Script(spareLogin, standin.Step{Status: 401, Body: `{"spare":"rejected"}`})
	g.router.set(always(to("spare", spareLogin)))
	g.ok(call{})
	if len(g.router.asked()) != 1 || g.up.Served(ownLogin) != 1 {
		t.Fatalf("asked %d, own served %d", len(g.router.asked()), g.up.Served(ownLogin))
	}
	refused := front.Outcome{Client: "client-one", Provider: "claude-code", Conversation: convA, Model: "model-large", Subscription: "spare", Status: 401, RequestBytes: int64(len(payloadFor(convA)))}
	served := refused
	served.Subscription, served.Status = "", 200
	if got, want := g.router.outcomesBySubscription(t, 2), (map[string]front.Outcome{"spare": refused, "": served}); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes %+v, want %+v", got, want)
	}

	g.router.set(always(front.Decision{Own: true}))
	g.up.Script(ownLogin, standin.Step{Status: 401, Body: `{"own":"rejected"}`})
	resp, body, _ := g.do(call{})
	if resp.StatusCode != 401 || body != `{"own":"rejected"}` || g.up.Served(ownLogin) != 2 {
		t.Fatalf("%d %q, own served %d", resp.StatusCode, body, g.up.Served(ownLogin))
	}
}

func TestBorrowedServerErrorIsNeverSentTwice(t *testing.T) {
	for _, status := range []int{400, 500, 502, 504, 529} {
		g := start(t, nil)
		g.up.Script(spareLogin, standin.Step{Status: status, Body: `{"answer":"provider"}`})
		g.router.set(always(to("spare", spareLogin)))
		resp, body, _ := g.do(call{})
		if resp.StatusCode != status || body != `{"answer":"provider"}` || len(g.up.Records()) != 1 {
			t.Fatalf("%d: got %d %q, sent %d", status, resp.StatusCode, body, len(g.up.Records()))
		}
		if o := g.router.outcome(t); o.Status != status || o.Subscription != "spare" {
			t.Fatalf("%d: outcome %+v", status, o)
		}
	}

	g := start(t, nil)
	g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
		if a.Retry {
			return to("spare", spareLogin), nil
		}
		return front.Decision{Own: true}, nil
	})
	g.up.Script(ownLogin, standin.Step{Status: 429, Header: unifiedRejected, Body: `{"own":"limit"}`})
	g.up.Script(spareLogin, standin.Step{Status: 502, Body: `{"spare":"gateway"}`})
	if resp, body, _ := g.do(call{}); resp.StatusCode != 502 || body != `{"spare":"gateway"}` || len(g.up.Records()) != 2 {
		t.Fatalf("a lender's 502 after an own limit: %d %q, sent %d", resp.StatusCode, body, len(g.up.Records()))
	}
}

func TestBorrowedRefusalGoesOnceOnOwn(t *testing.T) {
	for _, status := range []int{401, 403, 429} {
		g := start(t, nil)
		g.up.Script(spareLogin, standin.Step{Status: status, Body: `{"answer":"provider"}`})
		g.router.set(always(to("spare", spareLogin)))
		if n := events(g.ok(call{})); n != 3 {
			t.Fatalf("%d: got %d events", status, n)
		}
		if len(g.router.asked()) != 1 || g.up.Served(spareLogin) != 1 || g.up.Served(ownLogin) != 1 {
			t.Fatalf("%d: asked %d, spare %d, own %d", status, len(g.router.asked()), g.up.Served(spareLogin), g.up.Served(ownLogin))
		}
		got := map[string]front.Outcome{}
		for range 2 {
			o := g.router.outcome(t)
			got[o.Subscription] = o
		}
		if got["spare"].Status != status || got[""].Status != 200 || got["spare"].ErrorType != "" {
			t.Fatalf("%d: outcomes %+v", status, got)
		}
	}

	for _, c := range []struct{ body, want string }{
		{`<html><body>Just a moment...</body></html>`, ""},
		{`{"type":"error","error":{"type":"permission_error"}}`, "permission_error"},
	} {
		g := start(t, nil)
		g.up.Script(spareLogin, standin.Step{Status: 403, Body: c.body})
		g.router.set(always(to("spare", spareLogin)))
		if n := events(g.ok(call{})); n != 3 || g.up.Served(ownLogin) != 1 {
			t.Fatalf("a lender's 403 was not retried on own: %d events", n)
		}
		for range 2 {
			if o := g.router.outcome(t); o.Subscription == "spare" && o.ErrorType != c.want {
				t.Fatalf("a lender's 403 reported as %+v, want error type %q", o, c.want)
			}
		}
	}

	g := start(t, nil)
	g.up.Script(spareLogin, standin.Step{Status: 403, Body: `{"answer":"spare"}`})
	g.up.Script(ownLogin, standin.Step{Status: 403, Body: `{"answer":"own"}`})
	g.router.set(always(to("spare", spareLogin)))
	if resp, body, _ := g.do(call{}); resp.StatusCode != 403 || body != `{"answer":"own"}` || len(g.up.Records()) != 2 {
		t.Fatalf("own refusal after a borrowed one: %d %q, sent %d", resp.StatusCode, body, len(g.up.Records()))
	}
}

func TestServerErrorOnOwnIsNotRetried(t *testing.T) {
	for _, status := range []int{403, 500, 529} {
		g := start(t, nil)
		g.up.Script(ownLogin, standin.Step{Status: status, Body: `{"answer":"provider"}`})
		resp, body, _ := g.do(call{})
		if resp.StatusCode != status || body != `{"answer":"provider"}` || len(g.up.Records()) != 1 {
			t.Fatalf("%d: got %d %q, sent %d", status, resp.StatusCode, body, len(g.up.Records()))
		}
		if o := g.router.outcome(t); o.Status != status || o.Subscription != "" {
			t.Fatalf("%d: outcome %+v", status, o)
		}
	}
}

func TestStreamCutByProviderIsNotACleanEnd(t *testing.T) {
	g := start(t, nil)
	g.up.Script(ownLogin, standin.Step{Events: 5, CutAfter: 2})
	resp, body, err := g.do(call{})
	if resp.StatusCode != 200 || err == nil {
		t.Fatalf("status %d, body error %v: a cut stream ended cleanly (%d events)", resp.StatusCode, err, events(body))
	}
	if o := g.router.outcome(t); o.Event != front.StreamCut || o.Status != 200 {
		t.Fatalf("outcome %+v", o)
	}
	if len(g.up.Records()) != 1 {
		t.Fatal("a request was sent again after its first byte")
	}
}

func TestProviderHangsAreBounded(t *testing.T) {
	g := start(t, func(c *front.Config) { c.HeaderWait, c.IdleWait = 80*time.Millisecond, 150*time.Millisecond })
	g.up.Script(ownLogin, standin.Step{Hang: true}, standin.Step{Events: 5, SilentAfter: 1})

	begin := time.Now()
	resp, body, _ := g.do(call{})
	if resp.StatusCode != http.StatusGatewayTimeout || !strings.Contains(body, "looptender router front") || time.Since(begin) > 5*time.Second {
		t.Fatalf("hang: %d %q after %v", resp.StatusCode, body, time.Since(begin))
	}
	if o := g.router.outcome(t); o.Event != front.UpstreamTimeout {
		t.Fatalf("outcome %+v", o)
	}

	resp, body, err := g.do(call{})
	if resp.StatusCode != 200 || err == nil || events(body) != 1 {
		t.Fatalf("silence: status %d, body error %v, %d events", resp.StatusCode, err, events(body))
	}
	if o := g.router.outcome(t); o.Event != front.UpstreamTimeout {
		t.Fatalf("outcome %+v", o)
	}
}

func TestProviderUnreachable(t *testing.T) {
	dead, _ := net.Listen("tcp4", "127.0.0.1:0")
	u, _ := url.Parse("http://" + dead.Addr().String())
	dead.Close()
	g := start(t, func(c *front.Config) { c.Upstream = u })
	resp, body, _ := g.do(call{})
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "looptender router front") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if o := g.router.outcome(t); o.Event != front.Unreachable {
		t.Fatalf("outcome %+v", o)
	}
}

func TestStopDrainsOpenStreams(t *testing.T) {
	g := start(t, nil)
	g.up.Script(ownLogin, standin.Step{Events: 5, Gap: 40 * time.Millisecond})
	done := make(chan string, 1)
	go func() { done <- g.ok(call{}) }()
	time.Sleep(60 * time.Millisecond)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	open, cut := g.front.Stop(ctx)
	if open != 1 || cut != 0 {
		t.Fatalf("open %d, cut %d", open, cut)
	}
	if n := events(<-done); n != 5 {
		t.Fatalf("drained stream had %d of 5 events", n)
	}

	g = start(t, nil)
	g.up.Script(ownLogin, standin.Step{Events: 3, Gap: 2 * time.Second})
	go g.do(call{})
	time.Sleep(100 * time.Millisecond)
	ctx, cancel = context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	if open, cut := g.front.Stop(ctx); open != 1 || cut != 1 {
		t.Fatalf("impatient stop: open %d, cut %d", open, cut)
	}
}

func TestBodyOverTheCapPassesThrough(t *testing.T) {
	g := start(t, func(c *front.Config) { c.MaxBody = 64 })
	g.router.set(always(to("spare", spareLogin)))
	g.ok(call{})
	rec := g.up.Records()
	if len(g.router.asked()) != 0 || g.up.Served(ownLogin) != 1 || rec[0].BodyBytes < 200 {
		t.Fatalf("asked %d, own served %d, body %d bytes", len(g.router.asked()), g.up.Served(ownLogin), rec[0].BodyBytes)
	}
}

func TestOnlyAKnownClientOnAMessagePathIsRouted(t *testing.T) {
	g := start(t, nil)
	g.router.set(always(to("spare", spareLogin)))
	for _, c := range []call{
		{secret: "an-old-secret"},
		{secret: "-"},
		{path: "/v1/models", method: http.MethodGet},
		{path: "/v1/something/new"},
		{path: "/api/hello"},
		{path: "/api/oauth/profile", method: http.MethodGet},
		{path: "/api/oauth/account/settings", method: http.MethodGet},
		{path: "/v1/models/a%2Fb", method: http.MethodGet},
	} {
		g.ok(c)
	}
	if got := g.up.Records()[7].Path; got != "/v1/models/a%2Fb" {
		t.Fatalf("an escaped slash reached the provider as %q", got)
	}
	if len(g.router.asked()) != 0 || g.up.Served(ownLogin) != 8 || g.up.Served(spareLogin) != 0 {
		t.Fatalf("asked %d, own %d, spare %d", len(g.router.asked()), g.up.Served(ownLogin), g.up.Served(spareLogin))
	}
	for _, rec := range g.up.Records() {
		for _, h := range rec.Headers {
			if h == front.SecretHeader {
				t.Fatal("the client secret reached the provider")
			}
		}
	}
	g.ok(call{path: "/v1/messages/count_tokens"})
	if g.up.Served(spareLogin) != 1 {
		t.Fatal("count_tokens was not routed")
	}
}

func TestGuards(t *testing.T) {
	g := start(t, nil)
	for name, c := range map[string]call{
		"another host":         {host: "example.com"},
		"another port":         {host: "127.0.0.1:1"},
		"a web page":           {header: map[string]string{"Origin": "https://example.com"}},
		"exchanging a token":   {path: "/v1/oauth/token"},
		"granting a token":     {path: "/api/oauth/authorize", method: http.MethodGet},
		"making a key":         {path: "/api/oauth/claude_cli/create_api_key"},
		"billing":              {path: "/api/billing/usage"},
		"payment":              {path: "/api/payment_methods"},
		"prepaid credit":       {path: "/api/prepaid/credits"},
		"a device grant":       {path: "/api/auth/trusted_devices"},
		"a dot segment":        {path: "/api/oauth/./token"},
		"an escaped dot":       {path: "/api/oauth/%2e/token"},
		"a doubled slash":      {path: "/api/oauth//token"},
		"health, wrong host":   {path: front.HealthPath, method: http.MethodGet, host: "example.com"},
		"not the provider API": {path: "/metrics"},
		"nor its root":         {path: "/", method: http.MethodGet},
	} {
		resp, body, _ := g.do(c)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, "looptender router front") {
			t.Fatalf("%s: %d %q", name, resp.StatusCode, body)
		}
	}
	if n := len(g.up.Records()); n != 0 {
		t.Fatalf("%d refused requests reached the provider", n)
	}
	resp, body, _ := g.do(call{path: front.HealthPath, method: http.MethodGet, host: "localhost:" + g.addr[strings.LastIndex(g.addr, ":")+1:]})
	if resp.StatusCode != 200 || !strings.Contains(body, `"front":`+strconv.Itoa(front.Protocol)) {
		t.Fatalf("health: %d %q", resp.StatusCode, body)
	}
}

func TestConflictingLengthsAreRefused(t *testing.T) {
	g := start(t, nil)
	conn, err := net.Dial("tcp4", g.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: %s\r\nContent-Length: 4\r\nContent-Length: 40\r\n\r\nabcdPOST /v1/messages HTTP/1.1\r\nHost: x\r\n\r\n", g.addr)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest || len(g.up.Records()) != 0 {
		t.Fatalf("status %d, %d requests reached the provider", resp.StatusCode, len(g.up.Records()))
	}
}

func TestConversationFromHeader(t *testing.T) {
	g := start(t, nil)
	g.ok(call{header: map[string]string{"X-Claude-Code-Session-Id": "from-the-header"}})
	if a := g.router.asked(); len(a) != 1 || a[0].Conversation != "from-the-header" {
		t.Fatalf("asked %+v", a)
	}
}

func TestNewNeedsAnUpstream(t *testing.T) {
	if _, err := front.New(front.Config{}, nil); err == nil {
		t.Fatal("a front without an upstream was accepted")
	}
	u, _ := url.Parse("ftp://example.com")
	if _, err := front.New(front.Config{Upstream: u}, nil); err == nil {
		t.Fatal("an ftp upstream was accepted")
	}
}

func TestFrontImportsOnlyTheStandardLibrary(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source files: %v", err)
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, src, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			if first, _, _ := strings.Cut(path, "/"); strings.Contains(first, ".") {
				t.Errorf("%s imports %s", name, path)
			}
			switch path {
			case "os", "log/slog", "io/ioutil", "os/exec", "unsafe":
				t.Errorf("%s imports %s: the front reads no file, writes none and logs nothing", name, path)
			}
		}
	}
}

func TestChunkedWithALengthReachesTheProviderAsOneRequest(t *testing.T) {
	g := start(t, nil)
	conn, err := net.Dial("tcp4", g.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\nConnection: close\r\nTransfer-Encoding: chunked\r\nContent-Length: 3\r\n\r\n5\r\nhello\r\n0\r\n\r\nGET /v1/smuggled HTTP/1.1\r\nHost: %s\r\n\r\n", g.addr, ownLogin, g.addr)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(io.Discard, resp.Body)
	recs := g.up.Records()
	if resp.StatusCode != 200 || len(recs) != 1 || recs[0].Path != "/v1/messages" || recs[0].BodyBytes != 5 {
		t.Fatalf("status %d, provider saw %v", resp.StatusCode, recs)
	}
	for _, h := range recs[0].Headers {
		if h == "Transfer-Encoding" {
			t.Fatal("the session's framing was forwarded")
		}
	}
}

func TestStalledBodyIsCutOff(t *testing.T) {
	g := start(t, func(c *front.Config) { c.BodyWait = 100 * time.Millisecond })
	conn, err := net.Dial("tcp4", g.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: %s\r\n%s: %s\r\nContent-Length: 100\r\n\r\n{\"model\":", g.addr, front.SecretHeader, secret)
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err == nil {
		t.Fatalf("a stalled request was answered with %d", resp.StatusCode)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) {
		t.Fatal("the front kept a stalled request open past its bound")
	}
	if len(g.up.Records()) != 0 || len(g.router.asked()) != 0 {
		t.Fatal("a stalled request reached the provider or the router")
	}
}

type dialTimeout struct{}

func (dialTimeout) Error() string   { return "i/o timeout" }
func (dialTimeout) Timeout() bool   { return true }
func (dialTimeout) Temporary() bool { return true }

type cannotConnect struct{}

func (cannotConnect) RoundTrip(*http.Request) (*http.Response, error) {
	return nil, &net.OpError{Op: "dial", Net: "tcp", Err: dialTimeout{}}
}

func TestConnectTimeoutIsNotAnAnswerTimeout(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Transport = cannotConnect{} })
	resp, body, _ := g.do(call{})
	if resp.StatusCode != http.StatusBadGateway || !strings.Contains(body, "could not be reached") {
		t.Fatalf("%d %q", resp.StatusCode, body)
	}
	if o := g.router.outcome(t); o.Event != front.Unreachable {
		t.Fatalf("outcome %+v", o)
	}
}

func TestRoutedBodyNamesTheServingAccount(t *testing.T) {
	g := start(t, nil)
	g.router.set(always(to("spare", spareLogin)))
	g.ok(call{})
	g.router.set(always(front.Decision{Own: true}))
	g.ok(call{conversation: "22222222-2222-4333-8444-555555555555"})
	bodies, _ := g.sent()
	original := payloadFor(convA)
	routed := bodies[0]
	if len(routed) != len(original) || strings.Contains(routed, ownAccount) || strings.Count(routed, spareAccount) != 1 {
		t.Fatalf("routed body: len %d (sent %d), own account present %v, serving account %d times", len(routed), len(original), strings.Contains(routed, ownAccount), strings.Count(routed, spareAccount))
	}
	if strings.Replace(routed, spareAccount, ownAccount, 1) != original {
		t.Fatal("a byte other than the account id changed")
	}
	if bodies[1] != payloadFor("22222222-2222-4333-8444-555555555555") {
		t.Fatal("a request on the session's own login was changed")
	}
	if c := g.front.Counts(); c.Unroutable != 0 {
		t.Fatalf("counts %+v", c)
	}
}

func TestRequestThatCannotBeRewrittenIsNotRouted(t *testing.T) {
	usual := payloadFor(convA)
	cases := map[string]struct {
		body     string
		decision front.Decision
	}{
		"no metadata":                                             {body: `{"model":"model-large","messages":[]}`, decision: to("spare", spareLogin)},
		"not JSON":                                                {body: `model-large, please`, decision: to("spare", spareLogin)},
		"user_id of another shape":                                {body: `{"model":"model-large","metadata":{"user_id":"user_0123_account_` + ownAccount + `_session_` + convA + `"}}`, decision: to("spare", spareLogin)},
		"the account id also in a prompt":                         {body: strings.Replace(usual, "a {nested}", ownAccount+" {nested}", 1), decision: to("spare", spareLogin)},
		"no account id from the router":                           {body: usual, decision: front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin}},
		"an account id of another length":                         {body: usual, decision: front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin, Account: "short"}},
		"an account id that is no UUID":                           {body: usual, decision: front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin, Account: strings.Repeat("z", len(spareAccount))}},
		"the account id escaped in user_id and plain in a prompt": {body: strings.Replace(strings.Replace(usual, `account_uuid\":\"9`, `account_uuid\":\"\u0039`, 1), "a {nested}", ownAccount+" {nested}", 1), decision: to("spare", spareLogin)},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			g := start(t, nil)
			g.router.set(always(c.decision))
			g.ok(call{body: c.body})
			bodies, _ := g.sent()
			if g.up.Served(spareLogin) != 0 || g.up.Served(ownLogin) != 1 || bodies[0] != c.body {
				t.Fatalf("spare %d, own %d, body changed %v", g.up.Served(spareLogin), g.up.Served(ownLogin), bodies[0] != c.body)
			}
			if n := g.front.Counts().Unroutable; n != 1 {
				t.Fatalf("counted %d", n)
			}
			if o := g.router.outcome(t); o.Subscription != "" || o.Status != 200 {
				t.Fatalf("outcome %+v", o)
			}
		})
	}
}

func TestConversationFromBody(t *testing.T) {
	g := start(t, nil)
	g.ok(call{})
	if a := g.router.asked(); len(a) != 1 || a[0].Conversation != convA || a[0].Model != "model-large" {
		t.Fatalf("asked %+v", a)
	}
}

func TestSlowUploadIsNotCut(t *testing.T) {
	g := start(t, func(c *front.Config) { c.BodyWait = 400 * time.Millisecond })
	conn, err := net.Dial("tcp4", g.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	body := payloadFor(convA)
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n%s: %s\r\nConnection: close\r\nContent-Length: %d\r\n\r\n", g.addr, ownLogin, front.SecretHeader, secret, len(body))
	began := time.Now()
	for i := 0; i < len(body); i += len(body)/8 + 1 {
		end := i + len(body)/8 + 1
		if end > len(body) {
			end = len(body)
		}
		io.WriteString(conn, body[i:end])
		time.Sleep(100 * time.Millisecond)
	}
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("after %v: %v %v", time.Since(began), resp, err)
	}
	if took := time.Since(began); took < 500*time.Millisecond {
		t.Fatalf("the upload took %v, not longer than the bound it is meant to outlast", took)
	}
	if bodies, _ := g.sent(); len(bodies) != 1 || bodies[0] != body {
		t.Fatal("the slow body did not arrive whole")
	}
}

func TestCodexProfile(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
	d := front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin, Account: spareAccount}
	g.router.set(always(d))
	body := `{"model":"model-small","input":[],"prompt_cache_key":"k","stream":true}`
	headers := map[string]string{"Chatgpt-Account-Id": ownAccount, "Session-Id": convA, "Thread-Id": "33333333-2222-4333-8444-555555555555"}
	g.ok(call{path: "/responses", body: body, header: headers})
	g.ok(call{path: "/models", method: http.MethodGet, header: headers})
	bodies, sent := g.sent()
	if bodies[0] != body || sent[0].Get("Chatgpt-Account-Id") != spareAccount || sent[0].Get("Authorization") != "Bearer "+spareLogin || sent[0].Get("Session-Id") != convA {
		t.Fatalf("routed request: body changed %v, headers %v", bodies[0] != body, sent[0])
	}
	if sent[1].Get("Chatgpt-Account-Id") != ownAccount || sent[1].Get("Authorization") != "Bearer "+ownLogin {
		t.Fatal("a path that is not routed was changed")
	}
	if a := g.router.asked(); len(a) != 1 || a[0].Conversation != convA || a[0].Model != "model-small" {
		t.Fatalf("asked %+v", a)
	}
	for _, refused := range []string{"/oauth/token", "/api_keys", "/billing/plan"} {
		if resp, _, _ := g.do(call{path: refused, header: headers}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d", refused, resp.StatusCode)
		}
	}
	g = start(t, func(c *front.Config) { c.Profile = front.Codex() })
	g.router.set(always(front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin}))
	g.ok(call{path: "/responses", body: body, header: headers})
	if _, sent := g.sent(); sent[0].Get("Authorization") != "Bearer "+ownLogin || g.front.Counts().Unroutable != 1 {
		t.Fatal("a request was routed without the serving account's id")
	}
	g = start(t, func(c *front.Config) { c.Profile = front.Codex() })
	g.router.set(always(front.Decision{Subscription: "spare", Authorization: "Bearer " + spareLogin, Account: "x\r\nX-Injected: 1"}))
	g.ok(call{path: "/responses", body: body, header: headers})
	if _, sent := g.sent(); sent[0].Get("Authorization") != "Bearer "+ownLogin || sent[0].Get("Chatgpt-Account-Id") != ownAccount || sent[0].Get("X-Injected") != "" {
		t.Fatal("a request was routed with an account id that is not one")
	}
}

func TestLimitHeadersByProfile(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
	g.up.Script(ownLogin, standin.Step{Events: 1, Header: map[string]string{"X-Codex-Primary-Used-Percent": "40", "Anthropic-Ratelimit-Unified-Status": "allowed"}})
	g.router.set(always(front.Decision{Own: true}))
	g.ok(call{path: "/responses", body: `{"model":"model-small"}`})
	if o := g.router.outcome(t); o.Limits["x-codex-primary-used-percent"] != "40" || len(o.Limits) != 1 {
		t.Fatalf("limits %v", o.Limits)
	}
}

func TestTrickledUploadIsCutByTheTotalBound(t *testing.T) {
	g := start(t, func(c *front.Config) { c.BodyWait, c.BodyTotal = 300*time.Millisecond, 600*time.Millisecond })
	conn, err := net.Dial("tcp4", g.addr)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	fmt.Fprintf(conn, "POST /v1/messages HTTP/1.1\r\nHost: %s\r\n%s: %s\r\nContent-Length: 1000\r\n\r\n", g.addr, front.SecretHeader, secret)
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			case <-time.After(100 * time.Millisecond):
				if _, err := io.WriteString(conn, "x"); err != nil {
					return
				}
			}
		}
	}()
	began := time.Now()
	conn.SetReadDeadline(time.Now().Add(10 * time.Second))
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	if err == nil {
		t.Fatalf("a trickled request was answered with %d", resp.StatusCode)
	}
	if errors.Is(err, os.ErrDeadlineExceeded) || time.Since(began) > 5*time.Second {
		t.Fatalf("the front kept a trickled upload open for %v", time.Since(began))
	}
	if bodies, _ := g.sent(); len(bodies) != 0 {
		t.Fatal("a trickled request reached the provider")
	}
}

func TestServeTLSCountsHandshakes(t *testing.T) {
	up := &standin.Upstream{}
	provider := httptest.NewServer(up)
	defer provider.Close()
	u, _ := url.Parse(provider.URL)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f, err := front.New(front.Config{Upstream: u, Port: ln.Addr().(*net.TCPAddr).Port}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert, certPEM, err := loopcert.New(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	go f.ServeTLS(ln, servingOnly(cert))
	defer f.Stop(context.Background())

	get := func(roots *x509.CertPool) error {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 10 * time.Second}
		req, _ := http.NewRequest(http.MethodPost, "https://"+ln.Addr().String()+"/v1/messages", strings.NewReader("{}"))
		req.Header.Set("Authorization", "Bearer "+ownLogin)
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		io.Copy(io.Discard, resp.Body)
		resp.Body.Close()
		if resp.StatusCode != 200 {
			return fmt.Errorf("status %d", resp.StatusCode)
		}
		return nil
	}
	trusting := x509.NewCertPool()
	if !trusting.AppendCertsFromPEM(certPEM) {
		t.Fatal("the certificate's PEM could not be read")
	}
	if err := get(trusting); err != nil {
		t.Fatalf("a client that trusts the certificate: %v", err)
	}
	if err := get(x509.NewCertPool()); err == nil {
		t.Fatal("a client that does not trust the certificate was served")
	}
	if conn, err := net.Dial("tcp4", ln.Addr().String()); err == nil {
		fmt.Fprintf(conn, "GET /v1/messages HTTP/1.1\r\nHost: %s\r\nAuthorization: Bearer %s\r\n\r\n", ln.Addr().String(), ownLogin)
		io.Copy(io.Discard, conn)
		conn.Close()
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.Counts().HandshakesFailed < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if c := f.Counts(); c.Handshakes != 1 || c.HandshakesFailed != 2 {
		t.Fatalf("counts %+v", c)
	}
	if n := len(up.Records()); n != 1 {
		t.Fatalf("%d requests reached the provider, want the one from the trusting client", n)
	}
}

type passing struct {
	net.Listener
	mu    sync.Mutex
	fails int
}

func (p *passing) Accept() (net.Conn, error) {
	p.mu.Lock()
	fail := p.fails > 0
	if fail {
		p.fails--
	}
	p.mu.Unlock()
	if fail {
		return nil, &net.OpError{Op: "accept", Net: "tcp", Err: os.NewSyscallError("accept", syscall.EMFILE)}
	}
	return p.Listener.Accept()
}

func TestTLSFrontSurvivesPassingAcceptErrorsAndSilentPeers(t *testing.T) {
	up := &standin.Upstream{}
	provider := httptest.NewServer(up)
	defer provider.Close()
	u, _ := url.Parse(provider.URL)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	f, err := front.New(front.Config{Upstream: u, Port: ln.Addr().(*net.TCPAddr).Port}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cert, certPEM, _ := loopcert.New(time.Now())
	served := make(chan error, 1)
	go func() { served <- f.ServeTLS(&passing{Listener: ln, fails: 3}, servingOnly(cert)) }()
	defer f.Stop(context.Background())
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(certPEM)
	get := func() error {
		client := &http.Client{Transport: &http.Transport{DisableKeepAlives: true, TLSClientConfig: &tls.Config{RootCAs: roots}}, Timeout: 10 * time.Second}
		resp, err := client.Get("https://" + ln.Addr().String() + front.HealthPath)
		if err != nil {
			return err
		}
		resp.Body.Close()
		return nil
	}
	if err := get(); err != nil {
		t.Fatalf("after three passing accept errors: %v", err)
	}
	select {
	case err := <-served:
		t.Fatalf("the front stopped serving: %v", err)
	default:
	}
	var silent []net.Conn
	for i := 0; i < 300; i++ {
		c, err := net.Dial("tcp4", ln.Addr().String())
		if err != nil {
			break
		}
		silent = append(silent, c)
	}
	deadline := time.Now().Add(5 * time.Second)
	for f.Counts().HandshakesFailed < 40 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := f.Counts().HandshakesFailed; n < 40 {
		t.Fatalf("with 300 silent connections only %d were turned away", n)
	}
	for _, c := range silent {
		c.Close()
	}
	deadline = time.Now().Add(5 * time.Second)
	for get() != nil {
		if time.Now().After(deadline) {
			t.Fatal("the front did not serve again after the silent connections left")
		}
		time.Sleep(20 * time.Millisecond)
	}
}

var codexHeaders = map[string]string{"Chatgpt-Account-Id": ownAccount, "Session-Id": convA, "Thread-Id": convA}

const codexBody = `{"model":"model-small","input":[],"prompt_cache_key":"k","stream":true}`

func TestCodexMount(t *testing.T) {
	g := start(t, func(c *front.Config) {
		up := *c.Upstream
		up.Path = "/backend-api/codex"
		c.Mounts = []front.Mount{{Prefix: "/codex", Profile: front.Codex(), Upstream: &up}}
	})
	g.router.set(always(to("spare", spareLogin)))
	g.ok(call{path: "/codex/responses", body: codexBody, header: codexHeaders})
	g.ok(call{path: "/codex/responses/compact", body: codexBody, header: codexHeaders})
	g.ok(call{path: "/codex/memories/trace_summarize", body: codexBody, header: codexHeaders})
	g.ok(call{path: "/codex/models", method: http.MethodGet, header: codexHeaders})
	g.ok(call{})
	recs := g.up.Records()
	want := []string{"/backend-api/codex/responses", "/backend-api/codex/responses/compact", "/backend-api/codex/memories/trace_summarize", "/backend-api/codex/models", "/v1/messages"}
	if len(recs) != len(want) {
		t.Fatalf("records %v", recs)
	}
	for i, r := range recs {
		if r.Path != want[i] {
			t.Fatalf("request %d went to %s, want %s", i, r.Path, want[i])
		}
	}
	_, sent := g.sent()
	for i, routed := range []bool{true, true, false, false} {
		if got := sent[i].Get("Authorization") == "Bearer "+spareLogin; got != routed {
			t.Fatalf("request %d routed %v, want %v", i, got, routed)
		}
		if routed && sent[i].Get("Chatgpt-Account-Id") != spareAccount {
			t.Fatalf("request %d carried another account's id", i)
		}
	}
	asks := g.router.asked()
	if len(asks) != 3 || asks[0].Provider != "codex" || asks[1].Provider != "codex" || asks[2].Provider != "claude-code" {
		t.Fatalf("asks %+v", asks)
	}
	for _, refused := range []string{"/codex", "/codex/oauth/token", "/c%6Fdex/responses", "/codexx/responses", "/codex/../v1/messages"} {
		if resp, _, _ := g.do(call{path: refused, body: codexBody, header: codexHeaders}); resp.StatusCode != http.StatusForbidden {
			t.Fatalf("%s: %d", refused, resp.StatusCode)
		}
	}
	for _, bad := range []front.Mount{{Prefix: "codex", Profile: front.Codex(), Upstream: recsURL(t)}, {Prefix: "/codex/", Profile: front.Codex(), Upstream: recsURL(t)}, {Prefix: "/codex", Upstream: recsURL(t)}, {Prefix: "/codex", Profile: front.Codex()}} {
		if _, err := front.New(front.Config{Upstream: recsURL(t), Mounts: []front.Mount{bad}}, nil); err == nil {
			t.Fatalf("mount %+v was accepted", bad)
		}
	}
}

func recsURL(t *testing.T) *url.URL {
	u, err := url.Parse("https://upstream.example.com/backend-api/codex")
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestCodexOnlyAUsageLimitMoves(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
	g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
		if a.Retry {
			return to("spare", spareLogin), nil
		}
		return front.Decision{Own: true}, nil
	})
	limit := `{"error":{"type":"usage_limit_reached","message":"made up","resets_in_seconds":600}}`
	g.up.Script(ownLogin, standin.Step{Status: 429, Header: map[string]string{"X-Codex-Primary-Used-Percent": "100", "X-Codex-Primary-Window-Minutes": "300"}, Body: limit})
	g.ok(call{path: "/responses", body: codexBody, header: codexHeaders})
	if g.up.Served(spareLogin) != 1 {
		t.Fatal("a usage limit on the own login did not move the request")
	}
	served := front.Outcome{Client: "client-one", Provider: "codex", Conversation: convA, Model: "model-small", Subscription: "spare", Status: 200, RequestBytes: int64(len(codexBody))}
	limited := served
	limited.Subscription, limited.Status, limited.Limit = "", 429, true
	limited.Limits = map[string]string{"x-codex-primary-used-percent": "100", "x-codex-primary-window-minutes": "300"}
	if got, want := g.router.outcomesBySubscription(t, 2), (map[string]front.Outcome{"": limited, "spare": served}); !reflect.DeepEqual(got, want) {
		t.Fatalf("outcomes %+v, want %+v", got, want)
	}

	other := `{"error":{"type":"rate_limit_exceeded","message":"made up"}}`
	g.up.Script(ownLogin, standin.Step{Status: 429, Body: other})
	resp, body, err := g.do(call{path: "/responses", body: codexBody, header: codexHeaders, conversation: "other"})
	if err != nil || resp.StatusCode != 429 || body != other {
		t.Fatalf("a 429 that is not a usage limit: %d %q %v", resp.StatusCode, body, err)
	}
	if o := g.router.outcome(t); o.Event != front.NotALimit || o.Status != 429 {
		t.Fatalf("outcome %+v", o)
	}
	if n := len(g.router.asked()); n != 3 {
		t.Fatalf("asked %d times; a 429 that is not a usage limit must not ask again", n)
	}

	huge := `{"error":{"type":"usage_limit_reached","message":"` + strings.Repeat("x", 70<<10) + `"}}`
	g.up.Script(ownLogin, standin.Step{Status: 429, Body: huge})
	if resp, body, _ := g.do(call{path: "/responses", body: codexBody, header: codexHeaders}); resp.StatusCode != 429 || body != huge {
		t.Fatalf("an answer too long to classify was not passed through whole: %d, %d bytes", resp.StatusCode, len(body))
	}
}

func TestCodexRoutedUnauthorizedGoesOnOwnLogin(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
	g.router.set(always(to("spare", spareLogin)))
	g.up.Script(spareLogin, standin.Step{Status: 401, Body: `{"error":{"code":"token_expired"}}`})
	g.ok(call{path: "/responses", body: codexBody, header: codexHeaders})
	_, sent := g.sent()
	if len(sent) != 2 || sent[1].Get("Authorization") != "Bearer "+ownLogin || sent[1].Get("Chatgpt-Account-Id") != ownAccount {
		t.Fatal("a 401 on another subscription's login was not sent again unchanged on the session's own")
	}
}

func TestBorrowedRefusalIsTyped(t *testing.T) {
	limit := `{"error":{"type":"usage_limit_reached","message":"made up"}}`
	var gz bytes.Buffer
	zw := gzip.NewWriter(&gz)
	zw.Write([]byte(limit))
	zw.Close()
	for _, c := range []struct {
		name, encoding, body string
	}{
		{"plain", "", limit},
		{"gzip", "gzip", gz.String()},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := start(t, func(cfg *front.Config) { cfg.Profile = front.Codex() })
			g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
				if a.Retry {
					return front.Decision{Own: true}, nil
				}
				return to("spare", spareLogin), nil
			})
			header := map[string]string{"Content-Type": "application/json"}
			if c.encoding != "" {
				header["Content-Encoding"] = c.encoding
			}
			g.up.Script(spareLogin, standin.Step{Status: 429, Header: header, Body: c.body})
			h := map[string]string{"Accept-Encoding": "zstd,gzip"}
			for k, v := range codexHeaders {
				h[k] = v
			}
			g.ok(call{path: "/responses", body: codexBody, header: h})
			if g.up.Served(ownLogin) != 1 {
				t.Fatal("a usage limit on a borrowed login did not move the request to the session's own")
			}
			refused := map[string]front.Outcome{}
			for range 2 {
				o := g.router.outcome(t)
				refused[o.Subscription] = o
			}
			if o := refused["spare"]; o.Status != 429 || o.ErrorType != "usage_limit_reached" || o.Event != "" {
				t.Fatalf("refused borrow reported as %+v", o)
			}
			if o := refused[""]; o.Status != 200 || o.ErrorType != "" {
				t.Fatalf("own answer reported as %+v", o)
			}
		})
	}

	z := start(t, func(cfg *front.Config) { cfg.Profile = front.Codex() })
	z.router.set(always(to("spare", spareLogin)))
	z.up.Script(spareLogin, standin.Step{Status: 429, Header: map[string]string{"Content-Encoding": "zstd"}, Body: "\x28\xb5\x2f\xfd made up"})
	h := map[string]string{"Accept-Encoding": "zstd,gzip"}
	for k, v := range codexHeaders {
		h[k] = v
	}
	if resp, _, err := z.do(call{path: "/responses", body: codexBody, header: h}); err != nil || resp.StatusCode != 200 || z.up.Served(ownLogin) != 1 {
		t.Fatalf("a borrowed answer the front cannot read did not go on own: %v %v", resp, err)
	}
	for range 2 {
		if o := z.router.outcome(t); o.Subscription == "spare" && (o.Event != front.NotALimit || o.ErrorType != "") {
			t.Fatalf("unreadable answer reported as %+v", o)
		}
	}

	g := start(t, func(cfg *front.Config) { cfg.Profile = front.Codex() })
	g.router.set(always(to("spare", spareLogin)))
	g.up.Script(spareLogin, standin.Step{Status: 401, Body: `{"error":{"type":"made up value with spaces"}}`})
	g.ok(call{path: "/responses", body: codexBody, header: codexHeaders})
	for range 2 {
		if o := g.router.outcome(t); o.Subscription == "spare" && (o.Status != 401 || o.ErrorType != "") {
			t.Fatalf("an error type that is not a plain word was reported: %+v", o)
		}
	}
}

var unifiedRejected = map[string]string{"Anthropic-Ratelimit-Unified-Status": "rejected"}

var unifiedAllowed = map[string]string{
	"Anthropic-Ratelimit-Unified-Status":              "allowed",
	"Anthropic-Ratelimit-Unified-5h-Status":           "allowed",
	"Anthropic-Ratelimit-Unified-5h-Utilization":      "0.12",
	"Anthropic-Ratelimit-Unified-7d-Utilization":      "0.40",
	"Anthropic-Ratelimit-Unified-Overage-Status":      "rejected",
	"Anthropic-Ratelimit-Unified-Fallback-Percentage": "0.5",
}

var windowRejected = map[string]string{
	"Anthropic-Ratelimit-Unified-5h-Status":      "rejected",
	"Anthropic-Ratelimit-Unified-5h-Utilization": "1.0",
}

func TestClaudeOverallUnifiedStatusDecides(t *testing.T) {
	for _, c := range []struct {
		name  string
		h     map[string]string
		limit bool
	}{
		{"overall rejected", map[string]string{"Anthropic-Ratelimit-Unified-Status": "rejected", "Anthropic-Ratelimit-Unified-5h-Status": "allowed"}, true},
		{"overall allowed, a window rejected", map[string]string{"Anthropic-Ratelimit-Unified-Status": "allowed", "Anthropic-Ratelimit-Unified-7d-Status": "rejected"}, false},
		{"no overall, a window rejected", windowRejected, true},
		{"no overall, only overage rejected", map[string]string{"Anthropic-Ratelimit-Unified-Overage-Status": "rejected"}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := start(t, nil)
			g.up.Script(ownLogin, standin.Step{Status: 429, Header: c.h})
			g.do(call{})
			if o := g.router.outcome(t); o.Limit != c.limit {
				t.Fatalf("reported %+v, want limit %v", o, c.limit)
			}
		})
	}
}

func TestLendersRateLimitThatIsNotAUsageLimitHoldsNothing(t *testing.T) {
	g := start(t, nil)
	g.router.set(always(to("spare", spareLogin)))
	g.up.Script(spareLogin, standin.Step{Status: 429, Header: unifiedAllowed, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`})
	g.ok(call{})
	for range 2 {
		if o := g.router.outcome(t); o.Subscription == "spare" && (o.Status != 429 || o.Event != front.NotALimit) {
			t.Fatalf("a lender's 429 with an allowed status was reported as %+v", o)
		}
	}
}

func TestOnlyAClassifiedLimitIsALimitOnEveryPath(t *testing.T) {
	for _, c := range []struct {
		name    string
		profile front.Profile
		call    call
		limit   standin.Step
		other   standin.Step
	}{
		{"claude routed", front.ClaudeCode(), call{}, standin.Step{Status: 429, Header: unifiedRejected}, standin.Step{Status: 429, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`}},
		{"claude routed, allowed", front.ClaudeCode(), call{}, standin.Step{Status: 429, Header: windowRejected}, standin.Step{Status: 429, Header: unifiedAllowed, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`}},
		{"claude pass-through", front.ClaudeCode(), call{method: http.MethodGet, path: "/v1/models"}, standin.Step{Status: 429, Header: unifiedRejected}, standin.Step{Status: 429}},
		{"claude pass-through, allowed", front.ClaudeCode(), call{method: http.MethodGet, path: "/v1/models"}, standin.Step{Status: 429, Header: windowRejected}, standin.Step{Status: 429, Header: unifiedAllowed}},
		{"codex pass-through", front.Codex(), call{method: http.MethodGet, path: "/models", header: codexHeaders}, standin.Step{Status: 429, Body: `{"error":{"type":"usage_limit_reached"}}`}, standin.Step{Status: 429, Body: `{"error":{"type":"rate_limit_exceeded"}}`}},
		{"codex other path", front.Codex(), call{path: "/memories/trace_summarize", body: codexBody, header: codexHeaders}, standin.Step{Status: 429, Body: `{"error":{"type":"usage_limit_reached"}}`}, standin.Step{Status: 429}},
	} {
		t.Run(c.name, func(t *testing.T) {
			p := c.profile
			g := start(t, func(cfg *front.Config) { cfg.Profile = p })
			g.router.set(always(front.Decision{Own: true}))
			g.up.Script(ownLogin, c.other, c.limit)
			for i, want := range []string{front.NotALimit, ""} {
				resp, _, err := g.do(c.call)
				if err != nil || resp.StatusCode != 429 {
					t.Fatalf("answer %d: %v %v", i, resp, err)
				}
				if o := g.router.outcome(t); o.Status != 429 || o.Event != want || o.Subscription != "" {
					t.Fatalf("answer %d reported as %+v, want event %q", i, o, want)
				}
			}
		})
	}

	g := start(t, nil)
	g.router.set(func(_ context.Context, a front.Ask) (front.Decision, error) {
		if a.Retry {
			return to("spare", spareLogin), nil
		}
		return front.Decision{Own: true}, nil
	})
	g.up.Script(ownLogin, standin.Step{Status: 429, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`})
	if resp, _, _ := g.do(call{}); resp.StatusCode != 429 || g.up.Served(spareLogin) != 0 {
		t.Fatalf("a 429 without the limit headers moved the request: %d, spare served %d", resp.StatusCode, g.up.Served(spareLogin))
	}
}

func TestCodexBorrowDropsTheSessionsOrganisation(t *testing.T) {
	g := start(t, func(c *front.Config) { c.Profile = front.Codex() })
	h := map[string]string{"OpenAI-Organization": "org-made-up", "OpenAI-Project": "proj-made-up"}
	for k, v := range codexHeaders {
		h[k] = v
	}
	g.router.set(always(to("spare", spareLogin)))
	g.ok(call{path: "/responses", body: codexBody, header: h})
	g.router.set(always(front.Decision{Own: true}))
	g.ok(call{path: "/responses", body: codexBody, header: h, conversation: "33333333-2222-4333-8444-555555555555"})
	_, sent := g.sent()
	if len(sent) != 2 {
		t.Fatalf("sent %d", len(sent))
	}
	if sent[0].Get("Openai-Organization") != "" || sent[0].Get("Openai-Project") != "" || sent[0].Get("Authorization") != "Bearer "+spareLogin {
		t.Fatalf("a borrowed request carried the session's organisation or project: %v", sent[0])
	}
	if sent[1].Get("Openai-Organization") != "org-made-up" || sent[1].Get("Openai-Project") != "proj-made-up" {
		t.Fatalf("the session's own request lost its organisation or project: %v", sent[1])
	}
}

func TestACutNonLimitIsNeverALimit(t *testing.T) {
	for _, c := range []struct {
		name    string
		profile front.Profile
		call    call
		header  map[string]string
		body    string
	}{
		{"codex", front.Codex(), call{path: "/responses", body: codexBody, header: codexHeaders}, nil, `{"error":{"type":"usage_limit_rea`},
		{"claude", front.ClaudeCode(), call{}, unifiedAllowed, `{"type":"error","error":{"type":"rate_limit_er`},
	} {
		t.Run(c.name, func(t *testing.T) {
			cut := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				for k, v := range c.header {
					w.Header().Set(k, v)
				}
				w.Header().Set("Content-Length", "4096")
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, c.body)
				w.(http.Flusher).Flush()
				panic(http.ErrAbortHandler)
			}))
			t.Cleanup(cut.Close)
			u, _ := url.Parse(cut.URL)
			p := c.profile
			g := start(t, func(cfg *front.Config) { cfg.Profile, cfg.Upstream = p, u })
			g.do(c.call)
			o := g.router.outcome(t)
			if o.Status != 429 || o.Limit || o.Event != front.StreamCut {
				t.Fatalf("a 429 cut mid-body was reported as %+v", o)
			}
		})
	}
}

func TestOwnForbiddenIsTypedOnlyOnTheRoutedPathWithTheProvidersError(t *testing.T) {
	for _, c := range []struct {
		name string
		call call
		body string
		want string
	}{
		{"routed, provider's error", call{}, `{"type":"error","error":{"type":"permission_error"}}`, "permission_error"},
		{"routed, edge page", call{}, `<html><body>Just a moment...</body></html>`, ""},
		{"pass-through, provider's error", call{method: http.MethodGet, path: "/api/oauth/profile"}, `{"type":"error","error":{"type":"permission_error"}}`, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			g := start(t, nil)
			g.up.Script(ownLogin, standin.Step{Status: 403, Body: c.body})
			resp, body, _ := g.do(c.call)
			if resp.StatusCode != 403 || body != c.body {
				t.Fatalf("the session saw %d %q", resp.StatusCode, body)
			}
			if o := g.router.outcome(t); o.Status != 403 || o.Subscription != "" || o.ErrorType != c.want {
				t.Fatalf("reported %+v, want error type %q", o, c.want)
			}
		})
	}
}

func servingOnly(cert tls.Certificate) func() (*tls.Certificate, error) {
	return func() (*tls.Certificate, error) { return &cert, nil }
}
