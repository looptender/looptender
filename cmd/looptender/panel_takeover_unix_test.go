//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
)

// Every test here uses a fixture registry and a private panel directory of
// its own; none reads or changes a person's panel or live state.

func takeoverState(t *testing.T) *panelState {
	t.Helper()
	s, err := newPanelState(1, time.Hour, func() time.Time { return dockNow })
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func takeoverDir(t *testing.T) string {
	t.Helper()
	dir, err := panelDirectory(filepath.Join(panelShortDir(t), "panel"))
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func takeoverRec(authority string, mode int) panelRecord {
	return panelRecord{SchemaVersion: 1, PID: 4242, Port: 1, StartedAt: dockNow.Add(-time.Hour), IdleSeconds: 3600,
		Instance: strings.Repeat("ab", 16), Version: "v0.0.0-fixture", BuildAuthority: authority,
		Controls: mode == panelControlsMode, Changes: mode == panelFullMode}
}

// The server's own rule: only an idle panel an agent started yields, and only
// to an opener the system shows is a person's. A person's panel never yields,
// to anyone.
func TestPanelYieldRules(t *testing.T) {
	cases := []struct {
		name      string
		rec       panelRecord
		peerAgent bool
		inFlight  int64
		busy      bool
		noDir     bool
		want      string // "" for a takeover
	}{
		{name: "idle agent panel, person opener", rec: takeoverRec("agent", panelControlsMode)},
		{name: "idle agent panel with changes, person opener", rec: takeoverRec("agent", panelFullMode)},
		{name: "person panel, person opener", rec: takeoverRec("person", panelControlsMode), want: panelTakeoverPersonPanel},
		{name: "person panel, agent opener", rec: takeoverRec("person", panelFullMode), peerAgent: true, want: panelTakeoverPersonPanel},
		{name: "panel with no recorded authority", rec: takeoverRec("", panelControlsMode), want: panelTakeoverPersonPanel},
		{name: "agent panel, agent opener", rec: takeoverRec("agent", panelControlsMode), peerAgent: true, want: panelTakeoverAgentPeer},
		{name: "read-only agent panel", rec: takeoverRec("agent", panelReadOnly), want: panelTakeoverReadOnly},
		{name: "change request in flight", rec: takeoverRec("agent", panelControlsMode), inFlight: 1, want: panelTakeoverBusy},
		{name: "sign-in running", rec: takeoverRec("agent", panelFullMode), busy: true, want: panelTakeoverBusy},
		{name: "nowhere to record it", rec: takeoverRec("agent", panelControlsMode), noDir: true, want: panelTakeoverUnrecorded},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := takeoverState(t)
			s.inFlight.Store(tc.inFlight)
			dir := takeoverDir(t)
			yieldDir := dir
			if tc.noDir {
				yieldDir = ""
			}
			ok, why := panelYield(s, tc.rec, tc.peerAgent, func() bool { return tc.busy }, yieldDir)
			if tc.want != "" {
				if ok || why != tc.want {
					t.Fatalf("got %v %q, want refusal %q", ok, why, tc.want)
				}
				if s.closing.Load() {
					t.Fatal("a refused takeover left the panel refusing changes")
				}
				if _, err := os.Lstat(filepath.Join(dir, panelTakeoverName)); !os.IsNotExist(err) {
					t.Fatalf("a refused takeover was recorded: %v", err)
				}
				return
			}
			if !ok || why != "" || !s.closing.Load() {
				t.Fatalf("got %v %q closing=%v, want a takeover", ok, why, s.closing.Load())
			}
			got, found := readPanelTakeover(dir)
			mode := "controls"
			if tc.rec.Changes {
				mode = "all"
			}
			want := panelTakeoverRecord{SchemaVersion: 1, At: dockNow.UTC().Truncate(time.Second), By: "person",
				Replaced: panelTakeoverReplaced{Instance: tc.rec.Instance, StartedAt: tc.rec.StartedAt, Mode: mode, BuildAuthority: "agent", Version: "v0.0.0-fixture"}}
			if !found || !got.At.Equal(want.At) || !got.Replaced.StartedAt.Equal(want.Replaced.StartedAt) {
				t.Fatalf("record %+v %v", got, found)
			}
			got.At, got.Replaced.StartedAt, want.At, want.Replaced.StartedAt = time.Time{}, time.Time{}, time.Time{}, time.Time{}
			if got != want {
				t.Fatalf("record %+v, want %+v", got, want)
			}
			// Once accepted, a second takeover is refused rather than
			// recorded twice.
			if again, _ := panelYield(s, tc.rec, false, nil, dir); again {
				t.Fatal("a second takeover was accepted")
			}
		})
	}
}

// The ordering between a takeover and a change request: whichever comes
// second sees the other. A request counted before the takeover makes it
// refuse; a takeover accepted first leaves closing set for the request.
func TestPanelYieldSeesRequestCountedFirst(t *testing.T) {
	s := takeoverState(t)
	dir := takeoverDir(t)
	s.inFlight.Add(1)
	if ok, why := panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir); ok || why != panelTakeoverBusy {
		t.Fatalf("%v %q", ok, why)
	}
	s.inFlight.Add(-1)
	if ok, _ := panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir); !ok || !s.closing.Load() {
		t.Fatal("an idle panel did not yield")
	}
}

// A running agent-started panel in this process, taken over through its real
// socket by a person's opener: it records the takeover and stops.
func TestPanelTakeOverStopsIdleAgentPanel(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	if rec.BuildAuthority != "agent" {
		t.Fatalf("fixture panel authority %q", rec.BuildAuthority)
	}
	asPerson(t)
	withPeer(t, false)
	got, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Replaced.Instance != rec.Instance || got.Replaced.Mode != "controls" || got.By != "person" {
		t.Fatalf("%+v", got)
	}
	if panelServerHeld(dir) {
		t.Fatal("the agent's panel is still running")
	}
	info, err := os.Lstat(filepath.Join(dir, panelTakeoverName))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("takeover record: %v %v", info, err)
	}
}

// An agent's opener is refused, whatever it declares: the system's view of
// the connecting process decides, and the panel keeps running.
func TestPanelTakeOverRefusedForAgentOpener(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	asPerson(t) // the client declares a person
	withPeer(t, true)
	if _, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir); err == nil || !strings.Contains(err.Error(), "only a person's opener") {
		t.Fatalf("got %v", err)
	}
	if now, ok := panelLive(context.Background(), dir); !ok || now != rec {
		t.Fatal("a refused takeover stopped or replaced the panel")
	}
	if _, err := os.Lstat(filepath.Join(dir, panelTakeoverName)); !os.IsNotExist(err) {
		t.Fatalf("a refused takeover was recorded: %v", err)
	}
}

// A person's panel is never taken over: not by an agent, and not by a raw
// socket request that the system even shows as a person's.
func TestPanelTakeOverNeverReplacesPersonPanel(t *testing.T) {
	asPerson(t)
	dir, rec, _ := panelServeInProcessMode(t, time.Hour, false, true)
	if rec.BuildAuthority != "person" {
		t.Fatalf("fixture panel authority %q", rec.BuildAuthority)
	}
	for _, peerAgent := range []bool{true, false} {
		withPeer(t, peerAgent)
		if _, err := panelControl(context.Background(), dir, panelRequest{Op: "takeover", CallerKind: "person"}); err == nil || err.Error() != panelTakeoverPersonPanel {
			t.Fatalf("peer agent %v: %v", peerAgent, err)
		}
	}
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	if _, err := panelTakeOverAt(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, dir); err == nil {
		t.Fatal("an agent's opener was let through the client check")
	}
	if now, ok := panelLive(context.Background(), dir); !ok || now != rec {
		t.Fatal("the person's panel was stopped or replaced")
	}
}

// withoutAgentEnv is the environment of a person's terminal: no BB thread
// or supervisor marker at all, not even empty.
func withoutAgentEnv(in []string) []string {
	var out []string
	for _, kv := range in {
		name, _, _ := strings.Cut(kv, "=")
		agent := false
		for _, m := range completionMarkers {
			agent = agent || name == m
		}
		if !agent && name != "BB_THREAD_ID" && name != control.SupervisedLoopVar {
			out = append(out, kv)
		}
	}
	return out
}

// The command, end to end with the real background process and the real
// peer check. Whether the opener counts as a person depends on what runs
// this test: under an agent (a BB thread) its parents carry the marker and
// the takeover must be refused, leaving the agent's panel; elsewhere (CI) it
// must take over. Either way an agent then never takes over the person's
// panel. TestPanelTakeOverStopsIdleAgentPanel covers the takeover with the
// peer check fixed.
func TestPanelPersonOpenTakesOverIdleAgentPanel(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	proc := newPanelProcessWorld(t)
	if code, out, errs := proc.open("--no-open"); code != exitOK {
		t.Fatalf("agent open: %d %s %s", code, out, errs)
	}
	agentRec := proc.record()
	if agentRec.BuildAuthority != "agent" {
		t.Fatalf("fixture panel authority %q", agentRec.BuildAuthority)
	}
	agentEnv := proc.env
	proc.env = withoutAgentEnv(proc.env)
	underAgent := peerChainAgent(systemPeerProcess{}, os.Getpid(), os.Getuid())
	code, out, errs := proc.open("--no-open")
	if underAgent {
		if code != exitFailed || !strings.Contains(errs, "was not taken over") || !strings.Contains(errs, "only a person's opener") {
			t.Fatalf("opener under an agent: %d %s %s", code, out, errs)
		}
		if proc.record() != agentRec {
			t.Fatal("a refused takeover replaced the agent's panel")
		}
		return
	}
	if code != exitOK || !strings.Contains(out, "Took over from the panel an agent started") {
		t.Fatalf("person open: %d %s %s", code, out, errs)
	}
	personRec := proc.record()
	if personRec.BuildAuthority != "person" || personRec.Instance == agentRec.Instance {
		t.Fatalf("after takeover %+v", personRec)
	}
	if got, ok := readPanelTakeover(proc.dir); !ok || got.Replaced.Instance != agentRec.Instance {
		t.Fatalf("takeover record %+v %v", got, ok)
	}
	proc.env = agentEnv
	if code, out, errs := proc.open("--no-open"); code != exitFailed || !strings.Contains(errs, "caller authority differs") {
		t.Fatalf("agent against the person's panel: %d %s %s", code, out, errs)
	}
	if proc.record() != personRec {
		t.Fatal("an agent replaced the person's panel")
	}
}

// takeoverHandlerWorld is a person-started change handler on a fixture
// account catalog, as the account-order tests build it, with one session.
type takeoverHandlerWorld struct {
	state   *panelState
	handler *panelHandler
	changes *panelChanges
	session string
	catalog string
	ids     []string
}

func newTakeoverHandlerWorld(t *testing.T) takeoverHandlerWorld {
	t.Helper()
	asPerson(t)
	dir, ids := orderCatalog(t, 3)
	reader := &dockReader{accountsDir: dir, directory: t.TempDir(), refresh: 15 * time.Second, now: time.Now}
	c, err := newPanelChanges(context.Background(), "", reader, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.personSession = func(string) bool { return true }
	s, err := newPanelState(54321, 5*time.Minute, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	session, err := s.newSession()
	if err != nil {
		t.Fatal(err)
	}
	h := &panelHandler{state: s, guard: newDockGuard(54321), page: newDockServer(54321, s, reader), changes: c}
	return takeoverHandlerWorld{state: s, handler: h, changes: c, session: session, catalog: dir, ids: ids}
}

func (w takeoverHandlerWorld) orderRequest(body io.Reader) *http.Request {
	s := w.state
	req := httptest.NewRequest(http.MethodPost, s.base()+s.pagePath()+panelAccountOrderPrefix, body)
	req.Header.Set("Origin", s.base())
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set(panelFormHeader, w.changes.prepareValue(w.session))
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: w.session})
	return req
}

func (w takeoverHandlerWorld) orderBody() string {
	return `{"action":"account_order","ids":["` + w.ids[2] + `","` + w.ids[1] + `"]}`
}

// Once a takeover is accepted the handler itself refuses a valid change,
// and applies nothing; the same request goes through when it is not.
func TestPanelClosingRefusesChangeRequests(t *testing.T) {
	w := newTakeoverHandlerWorld(t)
	w.state.closing.Store(true)
	rr := httptest.NewRecorder()
	w.handler.ServeHTTP(rr, w.orderRequest(strings.NewReader(w.orderBody())))
	if rr.Code != http.StatusServiceUnavailable || !strings.Contains(rr.Body.String(), "taking over") {
		t.Fatalf("closing: %d %s", rr.Code, rr.Body.String())
	}
	if saved, _ := accounts.LoadOrder(w.catalog); len(saved) != 0 {
		t.Fatalf("a refused change was applied: %v", saved)
	}
	if w.state.inFlight.Load() != 0 {
		t.Fatal("a refused request stayed counted")
	}
	w.state.closing.Store(false)
	rr = httptest.NewRecorder()
	w.handler.ServeHTTP(rr, w.orderRequest(strings.NewReader(w.orderBody())))
	var reply panelChangeReply
	if rr.Code != http.StatusOK || json.Unmarshal(rr.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("control: %d %s", rr.Code, rr.Body.String())
	}
	if saved, _ := accounts.LoadOrder(w.catalog); len(saved) == 0 {
		t.Fatal("the control change was not applied")
	}
}

// A change request held in flight (its body not yet sent) makes a takeover
// over the real socket refuse, and the panel keeps running; once it has
// finished, the same takeover is accepted and the panel stops.
func TestPanelTakeoverRefusedWhileRequestInFlight(t *testing.T) {
	w := newTakeoverHandlerWorld(t)
	withPeer(t, false)
	dir := takeoverDir(t)
	l, err := net.Listen("unix", filepath.Join(dir, "t.sock"))
	if err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	served := make(chan struct{})
	go func() {
		defer close(served)
		panelControlServeWith(l, w.state, func() panelRecord { return takeoverRec("agent", panelControlsMode) }, func() { close(stopped) }, w.changes.connecting, dir)
	}()
	t.Cleanup(func() { _ = l.Close(); <-served })
	ask := func() error {
		_, err := panelControl(context.Background(), dir, panelRequest{Op: "takeover", CallerKind: "person"})
		return err
	}
	// panelControl dials panel.sock in dir.
	if err := os.Rename(filepath.Join(dir, "t.sock"), filepath.Join(dir, panelSocketName)); err != nil {
		t.Fatal(err)
	}

	body, feed := io.Pipe()
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		rr := httptest.NewRecorder()
		req := w.orderRequest(body)
		req.ContentLength = int64(len(w.orderBody())) // as a browser declares it
		w.handler.ServeHTTP(rr, req)
		done <- rr
	}()
	for deadline := time.Now().Add(5 * time.Second); w.state.inFlight.Load() == 0; time.Sleep(5 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the request never started")
		}
	}
	if err := ask(); err == nil || err.Error() != panelTakeoverBusy {
		t.Fatalf("in flight: %v", err)
	}
	select {
	case <-stopped:
		t.Fatal("the panel stopped with a request in flight")
	default:
	}
	if _, ok := readPanelTakeover(dir); ok {
		t.Fatal("a refused takeover was recorded")
	}
	_, _ = io.WriteString(feed, w.orderBody())
	_ = feed.Close()
	if rr := <-done; rr.Code != http.StatusOK {
		t.Fatalf("the request in flight was not finished: %d %s", rr.Code, rr.Body.String())
	}
	if err := ask(); err != nil {
		t.Fatalf("after the request: %v", err)
	}
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("an accepted takeover did not stop the panel")
	}
}

func TestPanelChangesConnecting(t *testing.T) {
	c := &panelChanges{}
	if c.connecting() {
		t.Fatal("no attempts: connecting")
	}
	open := &panelAccountConnectAttempt{done: make(chan struct{})}
	finished := &panelAccountConnectAttempt{done: make(chan struct{})}
	close(finished.done)
	c.connectAttempts = map[string]*panelAccountConnectAttempt{"finished": finished}
	if c.connecting() {
		t.Fatal("only a finished attempt: connecting")
	}
	c.connectAttempts["open"] = open
	if !c.connecting() {
		t.Fatal("a running attempt: not connecting")
	}
	close(open.done)
	if c.connecting() {
		t.Fatal("all attempts finished: connecting")
	}
}

// A takeover arriving between a change request being counted and closing
// being read is refused, and the request goes on; counting after the check
// would let both through.
func TestPanelTakeoverInTheBeginGap(t *testing.T) {
	s := takeoverState(t)
	dir := takeoverDir(t)
	var accepted bool
	panelBeginGap = func() {
		accepted, _ = panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir)
	}
	t.Cleanup(func() { panelBeginGap = nil })
	began := s.beginChange()
	if accepted || !began {
		t.Fatalf("takeover accepted %v, request began %v", accepted, began)
	}
	panelBeginGap = nil
	s.inFlight.Add(-1)
	if ok, _ := panelYield(s, takeoverRec("agent", panelControlsMode), false, nil, dir); !ok {
		t.Fatal("an idle panel did not yield")
	}
	if s.beginChange() {
		t.Fatal("a change began after the takeover")
	}
	if s.inFlight.Load() != 0 {
		t.Fatal("a refused change stayed counted")
	}
}
