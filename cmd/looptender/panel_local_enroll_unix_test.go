//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func postEnrollPanel(t *testing.T, w panelChangeWorld, key, digest, step, form, action string) (*http.Response, panelChangeReply) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, w.page+panelLocalEnrollPrefix+key+"/"+digest+"/"+step, strings.NewReader(`{"action":"`+action+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", w.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelFormHeader, form)
	req.AddCookie(w.cookie)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply panelChangeReply
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	return resp, reply
}

// withPeer fixes what the socket's peer check reports. A test process runs
// under whatever started it (locally a BB thread), so the real check is
// covered separately by TestPanelPeerSeesAgentProcess and TestPeerChainAgent.
func withPeer(t *testing.T, agent bool) {
	t.Helper()
	old := panelPeerAgent
	panelPeerAgent = func(net.Conn) bool { return agent }
	t.Cleanup(func() { panelPeerAgent = old })
}

// enrollPanel registers the fictional coordinator and starts a panel the
// way a person does: outside BB, no supervisor marker, opened by a process
// the peer check shows is a person's.
func enrollPanel(t *testing.T, c localCoordinator) (panelChangeWorld, string) {
	t.Helper()
	withPeer(t, false)
	return enrollPanelAs(t, c, true)
}

func enrollPanelAs(t *testing.T, c localCoordinator, wantApprovals bool) (panelChangeWorld, string) {
	t.Helper()
	regDir := filepath.Join(t.TempDir(), "registry")
	e, err := registry.Add(regDir, "example-coordinator", c.cfg, c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	panelDir := filepath.Join(panelShortDir(t), "panel")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "local enrollment fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if served.LocalEnrollApprovals != wantApprovals {
		t.Fatalf("local enrollment approvals offered=%v, want %v", served.LocalEnrollApprovals, wantApprovals)
	}
	return panelChangeWorld{dir: panelDir, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}, dockKey(e.ID)
}

func TestPanelLocalEnrollGrantIsAPersonClick(t *testing.T) {
	c := unenrolledCoordinator(t)
	withPresence(t, noPresence{}) // every build today: no presence check
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	w, key := enrollPanel(t, c)

	// Without the presence check nothing grants: not the command line, not
	// the dock (R1, fail closed).
	if code, _, _ := c.run(t, "local", "enroll", "--approve", digest); code == exitOK {
		t.Fatal("command line granted without a presence check")
	}
	if _, r := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve"); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "not installed") {
		t.Fatalf("dock prepared a grant without a presence check: %+v", r.Result)
	}
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("claim written without a presence check")
	}
	withPresence(t, fakePresence{available: true, ok: true})

	// The dock lists the request without paths or incarnations.
	_, dockBody := dockRequest(t, http.MethodGet, w.page+dockAPIPath, withCookie(w.cookie))
	var report dockReport
	if err := json.Unmarshal([]byte(dockBody), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.LocalEnrollRequests) != 1 || report.LocalEnrollRequests[0].Digest != digest || !report.LocalEnrollRequests[0].Grants || strings.Contains(dockBody, c.runtime) {
		t.Fatalf("dock projection: %+v", report.LocalEnrollRequests)
	}

	// A prepare without the session's prepare value is refused.
	if resp, _ := postEnrollPanel(t, w, key, digest, "prepare", "forged", "approve"); resp.StatusCode != http.StatusForbidden {
		t.Fatal("prepare with a forged value", resp.StatusCode)
	}
	before := c.control(t)
	// A foreign token: one prepared for another action does not confirm this one.
	_, rej := postEnrollPanel(t, w, key, digest, "prepare", w.form, "reject")
	if rej.Preview == nil {
		t.Fatalf("prepare reject: %+v", rej.Result)
	}
	if _, r := postEnrollPanel(t, w, key, digest, "confirm", rej.Preview.Form, "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("foreign token confirmed: %+v", r.Result)
	}
	// A guessed token is refused.
	if _, r := postEnrollPanel(t, w, key, digest, "confirm", strings.Repeat("a", 64), "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("guessed token confirmed: %+v", r.Result)
	}
	if string(c.control(t)) != string(before) {
		t.Fatal("refused confirmations changed control")
	}

	_, prep := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("prepare approve: %+v", prep.Result)
	}
	_, conf := postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "Incarnation") {
		t.Fatalf("confirm approve: %+v", conf.Result)
	}
	o := c.owner(t)
	if o.Generation != 1 || !strings.Contains(conf.Result.Text, o.Incarnation) {
		t.Fatalf("enrolled claim %+v", o)
	}
	// A stale (spent) token cannot be replayed.
	adv := c.file(t, "--advance")
	if _, r := postEnrollPanel(t, w, key, adv, "confirm", prep.Preview.Form, "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("spent token reused: %+v", r.Result)
	}
	if c.owner(t).Generation != 1 {
		t.Fatal("spent token advanced the claim")
	}
}

func TestPanelLocalEnrollAsksPresenceWhereAvailable(t *testing.T) {
	c := unenrolledCoordinator(t)
	asked := 0
	withPresence(t, fakePresence{available: true, ok: false, asked: &asked})
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	w, key := enrollPanel(t, c)
	before := c.control(t)
	_, prep := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep.Result)
	}
	_, conf := postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "refused" || asked != 1 || string(c.control(t)) != string(before) {
		t.Fatalf("denied presence check granted: %+v asked=%d", conf.Result, asked)
	}
	// The check is asked again at confirm: one that is gone by then refuses.
	withPresence(t, fakePresence{available: true, ok: true, asked: &asked})
	_, prep = postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	withPresence(t, noPresence{})
	_, conf = postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "refused" || !strings.Contains(conf.Result.Text, "not installed") || string(c.control(t)) != string(before) {
		t.Fatalf("grant confirmed after the presence check went away: %+v", conf.Result)
	}
	withPresence(t, fakePresence{available: true, ok: true, asked: &asked})
	_, prep = postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	_, conf = postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || asked != 2 {
		t.Fatalf("confirmed presence check: %+v asked=%d", conf.Result, asked)
	}
	// Withdrawal in the dock asks nothing.
	withPresence(t, fakePresence{available: true, ok: false, asked: &asked})
	wd := c.file(t, "--withdraw")
	_, prep = postEnrollPanel(t, w, key, wd, "prepare", w.form, "approve")
	_, conf = postEnrollPanel(t, w, key, wd, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || asked != 2 {
		t.Fatalf("dock withdrawal: %+v asked=%d", conf.Result, asked)
	}
}

func TestPanelLocalEnrollRefusedFromBB(t *testing.T) {
	c := unenrolledCoordinator(t)
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	regDir := filepath.Join(t.TempDir(), "registry")
	e, err := registry.Add(regDir, "example-coordinator", c.cfg, c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	panelDir := filepath.Join(panelShortDir(t), "panel")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "local enrollment BB fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if served.LocalEnrollApprovals {
		t.Fatal("BB-started panel offers local enrollment approvals")
	}
	w := panelChangeWorld{page: page, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}
	if _, r := postEnrollPanel(t, w, dockKey(e.ID), digest, "prepare", w.form, "approve"); r.Preview != nil {
		t.Fatal("BB-started panel prepared a grant")
	}
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("claim written")
	}

}

// R2: a person-started panel still refuses the grant to a session whose
// opener the system shows is an agent, whatever the client declared.
func TestPanelLocalEnrollRefusesAgentPeer(t *testing.T) {
	c := unenrolledCoordinator(t)
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	withPeer(t, true)
	w, key := enrollPanelAs(t, c, false)
	if _, r := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve"); r.Preview != nil {
		t.Fatal("agent-opened session prepared a grant")
	}
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("claim written")
	}
}

// The real peer check: a child process carrying a BB thread identity
// connects to a socket; the system's view of the peer marks it an agent,
// though the child sends nothing about itself.
func TestPanelPeerSeesAgentProcess(t *testing.T) {
	if os.Getenv("LOOPTENDER_PEER_HELPER") != "" {
		c, err := net.Dial("unix", os.Getenv("LOOPTENDER_PEER_HELPER"))
		if err == nil {
			var b [1]byte
			_, _ = c.Read(b[:])
			c.Close()
		}
		return
	}
	sock := filepath.Join(panelShortDir(t), "peer.sock")
	l, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	cmd := exec.Command(os.Args[0], "-test.run=^TestPanelPeerSeesAgentProcess$")
	cmd.Env = append(os.Environ(), "LOOPTENDER_PEER_HELPER="+sock, "BB_THREAD_ID=thr_example_agent")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Wait() }()
	_ = l.(*net.UnixListener).SetDeadline(time.Now().Add(20 * time.Second))
	conn, err := l.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	pid, ok := peerPID(conn)
	if !ok || pid != cmd.Process.Pid {
		t.Fatalf("peer pid %d ok=%v, want %d", pid, ok, cmd.Process.Pid)
	}
	if !panelPeerAgent(conn) {
		t.Fatal("a peer process with BB_THREAD_ID was not seen as an agent")
	}
	env, err := (systemPeerProcess{}).environ(pid)
	if err != nil || !containsEnv(env, "BB_THREAD_ID=thr_example_agent") {
		t.Fatalf("peer environment unreadable or wrong: %v", err)
	}
	ppid, uid, err := (systemPeerProcess{}).parent(pid)
	if err != nil || ppid != os.Getpid() || uid != os.Getuid() {
		t.Fatalf("peer parent %d uid %d: %v", ppid, uid, err)
	}
}

func containsEnv(env []string, kv string) bool {
	for _, e := range env {
		if e == kv {
			return true
		}
	}
	return false
}

type fakeProcs map[int]struct {
	ppid, uid int
	env       []string
	broken    bool
}

func (f fakeProcs) parent(pid int) (int, int, error) {
	p, ok := f[pid]
	if !ok || p.broken {
		return 0, 0, errNoPresence
	}
	return p.ppid, p.uid, nil
}

// environ fails for a process with no environment recorded: unreadable.
func (f fakeProcs) environ(pid int) ([]string, error) {
	if f[pid].env == nil {
		return nil, errNoPresence
	}
	return f[pid].env, nil
}

func TestPeerChainAgent(t *testing.T) {
	const me, root = 501, 0
	type proc = struct {
		ppid, uid int
		env       []string
		broken    bool
	}
	cases := map[string]struct {
		procs fakeProcs
		agent bool
	}{
		"person terminal": {fakeProcs{30: proc{20, me, []string{"PATH=/bin"}, false}, 20: proc{10, me, []string{"TERM=x"}, false}, 10: proc{1, root, nil, false}}, false},
		"agent unset its own variable, parent still carries it": {fakeProcs{30: proc{20, me, []string{"PATH=/bin"}, false}, 20: proc{10, me, []string{"BB_THREAD_ID=thr_example"}, false}, 10: proc{1, root, nil, false}}, true},
		"empty marker counts":             {fakeProcs{30: proc{1, me, []string{"LOOPTENDER_SUPERVISED_LOOP="}, false}}, true},
		"legacy marker counts":            {fakeProcs{30: proc{1, me, []string{"KEEPGOING_SUPERVISED_LOOP=/x"}, false}}, true},
		"unreadable parent is agent":      {fakeProcs{30: proc{20, me, []string{"PATH=/bin"}, false}, 20: proc{0, 0, nil, true}}, true},
		"unreadable environment is agent": {fakeProcs{30: proc{20, me, nil, false}, 20: proc{1, me, []string{"PATH=/bin"}, false}}, true},
	}
	for name, tc := range cases {
		if got := peerChainAgent(tc.procs, 30, me); got != tc.agent {
			t.Errorf("%s: agent=%v, want %v", name, got, tc.agent)
		}
	}
}

// N5, N7, N8, N9: the confirmation value is bound to its session, its loop
// and request, used once, and expires. Each refusal must be the binding's
// own review_again, not a later check.
func TestPanelLocalEnrollConfirmationBindings(t *testing.T) {
	asPerson(t)
	now := time.Date(2026, 1, 2, 3, 0, 0, 0, time.UTC)
	c := &panelChanges{registry: t.TempDir(), forms: map[string]panelForm{}, now: func() time.Time { return now }, personSession: func(string) bool { return true }}
	digestA, digestB := strings.Repeat("a", 64), strings.Repeat("b", 64)
	prepared := func(value string) {
		c.keep(value, panelForm{session: "session-a", key: "lexample/" + digestA, action: "reject", expires: now.Add(panelHoldFormTTL), enroll: &panelEnrollReview{digest: digestA}})
	}
	reviewAgain := func(name string, r panelChangeReply, want string) {
		t.Helper()
		if r.Result == nil || r.Result.Outcome != "review_again" || !strings.Contains(r.Result.Text, want) {
			t.Fatalf("%s: %+v", name, r.Result)
		}
	}
	prepared("v1")
	reviewAgain("N5 other session", c.confirmLocalEnroll("session-b", "lexample", digestA, "reject", "v1"), "not this page's")
	prepared("v2")
	reviewAgain("N7 other request", c.confirmLocalEnroll("session-a", "lexample", digestB, "reject", "v2"), "not this page's")
	prepared("v3")
	reviewAgain("N7 other loop", c.confirmLocalEnroll("session-a", "lother", digestA, "reject", "v3"), "not this page's")
	prepared("v4")
	reviewAgain("N8 first use, wrong action", c.confirmLocalEnroll("session-a", "lexample", digestA, "approve", "v4"), "not this page's")
	reviewAgain("N8 second use", c.confirmLocalEnroll("session-a", "lexample", digestA, "reject", "v4"), "not this page's")
	prepared("v5")
	now = now.Add(panelHoldFormTTL + time.Second)
	reviewAgain("N9 expired", c.confirmLocalEnroll("session-a", "lexample", digestA, "reject", "v5"), "expired")
}
