package netretry

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestProbeOnline(t *testing.T) {
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer up.Close()
	down := httptest.NewServer(http.NotFoundHandler())
	gone := down.URL
	down.Close()
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { <-r.Context().Done() }))
	defer slow.Close()
	ctx := context.Background()
	if !(Probe{URL: up.URL}).Online(ctx) {
		t.Fatal("an answering server counted as offline")
	}
	if (Probe{URL: gone}).Online(ctx) {
		t.Fatal("a refused connection counted as online")
	}
	start := time.Now()
	if (Probe{URL: slow.URL, Timeout: 200 * time.Millisecond}).Online(ctx) || time.Since(start) > 5*time.Second {
		t.Fatal("a server that never answers was not bounded by the timeout")
	}
	if (Probe{URL: "://not a url"}).Online(ctx) {
		t.Fatal("an unusable URL counted as online")
	}
	if runtime.GOOS != "windows" {
		if !(Probe{Command: []string{"true"}}).Online(ctx) || (Probe{Command: []string{"false"}}).Online(ctx) {
			t.Fatal("command exit status not used")
		}
		if (Probe{Command: []string{"keepgoing-no-such-command-example"}}).Online(ctx) {
			t.Fatal("a missing command counted as online")
		}
		if (Probe{URL: up.URL, Command: []string{"false"}}).Online(ctx) {
			t.Fatal("the URL was used although a command is set")
		}
	}
	t.Setenv("LOOPTENDER_NET_PROBE", "")
	t.Setenv("LOOPTENDER_NET_PROBE_URL", slow.URL)
	start = time.Now()
	if (Probe{Timeout: 200 * time.Millisecond}).Online(ctx) || time.Since(start) > 5*time.Second {
		t.Fatal("the default target ignored the probe timeout")
	}
	late := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { time.Sleep(600 * time.Millisecond) }))
	defer late.Close()
	t.Setenv("LOOPTENDER_NET_PROBE_URL", late.URL)
	if (Probe{Timeout: 100 * time.Millisecond}).Online(ctx) || !(Probe{Timeout: 5 * time.Second}).Online(ctx) {
		t.Fatal("the default target did not follow the configured timeout")
	}
	t.Setenv("LOOPTENDER_NET_PROBE_URL", up.URL)
	t.Setenv("LOOPTENDER_NET_PROBE", "")
	if !(Probe{}).Online(ctx) {
		t.Fatal("the default probe ignored LOOPTENDER_NET_PROBE_URL")
	}
}

func TestCaptivePortalReadsAsOffline(t *testing.T) {
	ctx := context.Background()
	serve := func(h http.HandlerFunc) string {
		srv := httptest.NewServer(h)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	login := serve(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("sign in")) })
	for name, tc := range map[string]struct {
		handler http.HandlerFunc
		online  bool
	}{
		"redirect to another host": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, strings.Replace(login, "127.0.0.1", "localhost", 1)+"/login", http.StatusFound)
		}, false},
		"redirect on the same name": {func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/portal", http.StatusFound) }, false},
		"temporary redirect": {func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, "/portal", http.StatusTemporaryRedirect)
		}, false},
		"511":              {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNetworkAuthenticationRequired) }, false},
		"200":              {func(http.ResponseWriter, *http.Request) {}, true},
		"204":              {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }, true},
		"403 rate limited": {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusForbidden) }, true},
		"503":              {func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }, true},
	} {
		if got := (Probe{URL: serve(tc.handler) + "/zen"}).Online(ctx); got != tc.online {
			t.Errorf("%s: online=%t, want %t", name, got, tc.online)
		}
	}
	intercepted := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer intercepted.Close()
	if (Probe{URL: intercepted.URL}).Online(ctx) {
		t.Fatal("a TLS handshake with an untrusted certificate counted as online")
	}
}

func TestCheckThatCannotRunIsInconclusive(t *testing.T) {
	ctx := context.Background()
	t.Setenv("LOOPTENDER_NET_PROBE", "")
	for name, tc := range map[string]struct {
		probe Probe
		want  Finding
	}{
		"unusable URL":    {Probe{URL: "://not a url"}, Inconclusive},
		"no scheme":       {Probe{URL: "example.com"}, Inconclusive},
		"missing command": {Probe{Command: []string{"looptender-no-such-command-example"}}, Inconclusive},
	} {
		if got := tc.probe.Check(ctx); got != tc.want {
			t.Errorf("%s: %s, want %s", name, got, tc.want)
		}
	}
	if runtime.GOOS == "windows" {
		return
	}
	for line, want := range map[string]Finding{
		"exit 0": Reached, "exit 1": CommandFailed, "exit 6": CommandFailed, "exit 126": Inconclusive,
		"looptender-no-such-command-example": Inconclusive, "kill -9 $$": Inconclusive,
	} {
		if got := (Probe{Command: []string{"/bin/sh", "-c", line}}).Check(ctx); got != want {
			t.Errorf("command %q: %s, want %s", line, got, want)
		}
		t.Setenv("LOOPTENDER_NET_PROBE", line)
		if got := (Probe{}).Check(ctx); got != want {
			t.Errorf("variable %q: %s, want %s", line, got, want)
		}
		t.Setenv("LOOPTENDER_NET_PROBE", "")
	}
	if got := (Probe{Command: []string{"sleep", "5"}, Timeout: 100 * time.Millisecond}).Check(ctx); got != CommandFailed {
		t.Errorf("a command stopped at the time limit: %s, want %s", got, CommandFailed)
	}
}

func TestEachCheckOpensItsOwnConnection(t *testing.T) {
	var opened atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			opened.Add(1)
		}
	}
	server.Start()
	defer server.Close()
	ctx := context.Background()
	for check := int32(1); check <= 3; check++ {
		if got := (Probe{URL: server.URL}).Check(ctx); got != Reached {
			t.Fatalf("check %d: %v, want reached", check, got)
		}
		if got := opened.Load(); got != check {
			t.Fatalf("after %d checks the server saw %d connections; a check that reuses a connection does not notice a route that has gone", check, got)
		}
	}
}

func TestACheckDoesNotPassOnAConnectionOpenedBeforeTheRouteWent(t *testing.T) {
	var allowed atomic.Bool
	allowed.Store(true)
	inner, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) }))
	server.Listener.Close()
	server.Listener = refusingListener{Listener: inner, allowed: &allowed}
	server.Start()
	defer server.Close()
	ctx := context.Background()
	probe := Probe{URL: server.URL, Timeout: 2 * time.Second}
	if got := probe.Check(ctx); got != Reached {
		t.Fatalf("before the cut: %v, want reached", got)
	}
	allowed.Store(false)
	if got := probe.Check(ctx); got != Unreachable {
		t.Fatalf("new connections are refused, as after a host leaves an allow list, and the check read %v; it passed on the connection it had kept", got)
	}
	allowed.Store(true)
	if got := probe.Check(ctx); got != Reached {
		t.Fatalf("after the route came back: %v, want reached", got)
	}
}

type refusingListener struct {
	net.Listener
	allowed *atomic.Bool
}

func (l refusingListener) Accept() (net.Conn, error) {
	for {
		conn, err := l.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if l.allowed.Load() {
			return conn, nil
		}
		conn.Close()
	}
}
