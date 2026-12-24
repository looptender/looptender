//go:build darwin || linux

package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func withPeer(t *testing.T, agent bool) {
	t.Helper()
	old := panelPeerAgent
	panelPeerAgent = func(net.Conn) bool { return agent }
	t.Cleanup(func() { panelPeerAgent = old })
}

func forgedSession(t *testing.T, w panelChangeWorld) panelChangeWorld {
	t.Helper()
	withPeer(t, true)
	page, cookie := panelSession(t, w.dir, w.rec)
	_, body := dockRequest(t, http.MethodGet, page+studioAPIPrefix, withCookie(cookie))
	var served studioInfo
	if err := json.Unmarshal([]byte(body), &served); err != nil || served.Form == "" {
		t.Fatalf("forged session not served: %v", err)
	}
	f := w
	f.page, f.cookie, f.form = page, cookie, served.Form
	return f
}

func (w panelChangeWorld) postRaw(t *testing.T, rest, body string) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, w.page+rest, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", w.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelFormHeader, w.form)
	req.AddCookie(w.cookie)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw)
}

func personOnlyRefused(code int, body string) bool {
	return code == http.StatusForbidden && strings.Contains(body, "not opened by a person")
}

func TestPanelForgedOpenerCannotTakePersonActions(t *testing.T) {
	person := newPanelChangeWorld(t, true)
	e := person.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	forged := forgedSession(t, person)
	const id = "0123456789ab"
	studioRefused := func(code int, body string) bool {
		return (code == http.StatusForbidden || strings.Contains(body, `"outcome":"refused"`)) && strings.Contains(body, "opened from a supervised or BB thread environment")
	}
	gated := []struct{ name, rest, body string }{
		{"resume", studioLoopsPrefix + key + "/prepare", `{"action":"resume"}`},
		{"resume confirm", studioLoopsPrefix + key + "/confirm", `{"action":"resume"}`},
		{"archive", studioLoopsPrefix + key + "/prepare", `{"action":"archive"}`},
		{"unarchive", studioLoopsPrefix + key + "/prepare", `{"action":"unarchive"}`},
		{"approve handoff", studioApprovalsPrefix + "prepare", `{"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"approve"}`},
		{"approve handoff confirm", studioApprovalsPrefix + "confirm", `{"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"approve"}`},
		{"reject handoff", studioApprovalsPrefix + "prepare", `{"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"reject"}`},
		{"routes", studioRoutesPrefix + "prepare", `{"action":"follow_standard","loop":"` + key + `"}`},
		{"send allowance", studioRoutesPrefix + "prepare", `{"action":"set_send_allowance","loop":"` + key + `","allowance":5}`},
		{"timing", studioRoutesPrefix + "prepare", `{"action":"timing_off"}`},
		{"account selection", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountReview + `","account":"` + id + `"}`},
		{"account sign-in", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountConnect + `","provider":"codex","label":"Example"}`},
		{"account quota", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountRefreshQuota + `","account":"` + id + `"}`},
		{"account quota refresh", studioAccountsPrefix + "refresh", `{"account":"` + id + `"}`},
		{"account usage updates", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountKeepUpdated + `","account":"` + id + `"}`},
		{"account check", studioAccountsPrefix + "check", `{"account":"` + id + `"}`},
		{"account remove", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountRemove + `","account":"` + id + `"}`},
		{"account order", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountOrder + `","ids":["` + id + `"]}`},
	}
	before := controlOf(t, e)
	for _, g := range gated {
		if code, body := forged.postRaw(t, g.rest, g.body); !personOnlyRefused(code, body) && !studioRefused(code, body) {
			t.Errorf("%s: forged opener got %d %q", g.name, code, body)
		}
		if code, body := person.postRaw(t, g.rest, g.body); personOnlyRefused(code, body) || studioRefused(code, body) {
			t.Errorf("%s: the person's session was refused as an agent's", g.name)
		}
	}
	if after := controlOf(t, e); after.Paused != before.Paused || after.Stop != before.Stop {
		t.Fatalf("a refused request changed the loop: %+v", after)
	}
}

func TestPanelForgedOpenerKeepsPauseAndStop(t *testing.T) {
	person := newPanelChangeWorld(t, true)
	e := person.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	agent := forgedSession(t, person)
	for _, action := range []string{"pause", "stop"} {
		body := `{"action":"` + action + `"}`
		_, p := agent.post(t, key, "prepare", agent.form, body, nil)
		if p.Preview == nil {
			t.Fatalf("%s: agent session could not prepare: %+v", action, p)
		}
		if _, done := agent.post(t, key, "confirm", p.Preview.Form, body, nil); done.Result == nil || done.Result.Outcome != "done" {
			t.Fatalf("%s: agent session could not confirm: %+v", action, done)
		}
	}
	if c := controlOf(t, e); !c.Paused || !c.Stop {
		t.Fatalf("pause and stop not saved: %+v", c)
	}
	_, p := person.post(t, key, "prepare", person.form, `{"action":"resume"}`, nil)
	if p.Preview == nil {
		t.Fatalf("person could not prepare resume: %+v", p)
	}
	if _, done := person.post(t, key, "confirm", p.Preview.Form, `{"action":"resume"}`, nil); done.Result == nil || done.Result.Outcome != "done" || controlOf(t, e).Paused {
		t.Fatalf("person resume: %+v %+v", done, controlOf(t, e))
	}
}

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
	if !systemPanelPeerAgent(conn) {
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
	hidden    bool
}

func (f fakeProcs) parent(pid int) (int, int, error) {
	p, ok := f[pid]
	if !ok || p.broken {
		return 0, 0, errors.New("process unavailable")
	}
	return p.ppid, p.uid, nil
}

func (f fakeProcs) environ(pid int) ([]string, error) {
	if f[pid].hidden {
		return nil, errors.New("permission denied")
	}
	return f[pid].env, nil
}

func TestPeerChainAgent(t *testing.T) {
	const me, root = 501, 0
	type proc = struct {
		ppid, uid int
		env       []string
		broken    bool
		hidden    bool
	}
	loop := fakeProcs{}
	for pid := 2; pid < 2+peerAncestorLimit+2; pid++ {
		loop[pid] = proc{ppid: pid + 1, uid: me, env: []string{"PATH=/bin"}}
	}
	cases := map[string]struct {
		procs fakeProcs
		agent bool
	}{
		"person terminal": {fakeProcs{30: proc{20, me, []string{"PATH=/bin"}, false, false}, 20: proc{10, me, []string{"TERM=x"}, false, false}, 10: proc{1, root, nil, false, false}}, false},
		"agent unset its own variable, parent still carries it": {fakeProcs{30: proc{20, me, []string{"PATH=/bin"}, false, false}, 20: proc{10, me, []string{"BB_THREAD_ID=thr_example"}, false, false}, 10: proc{1, root, nil, false, false}}, true},
		"empty marker counts":                         {fakeProcs{30: proc{1, me, []string{"LOOPTENDER_SUPERVISED_LOOP="}, false, false}}, true},
		"legacy marker counts":                        {fakeProcs{30: proc{1, me, []string{"KEEPGOING_SUPERVISED_LOOP=/x"}, false, false}}, true},
		"unreadable is agent":                         {fakeProcs{30: proc{20, me, nil, false, false}, 20: proc{0, 0, nil, true, false}}, true},
		"another user's process ends the chain":       {fakeProcs{30: proc{20, me, []string{"TERM=x"}, false, false}, 20: proc{10, root, []string{"BB_THREAD_ID=thr_example"}, false, false}, 10: proc{1, root, nil, false, false}}, false},
		"ssh session under root sshd":                 {fakeProcs{30: proc{20, me, []string{"TERM=x"}, false, false}, 20: proc{10, me, nil, false, true}, 10: proc{1, root, nil, false, false}}, false},
		"unreadable environment started by this user": {fakeProcs{30: proc{20, me, []string{"TERM=x"}, false, false}, 20: proc{10, me, nil, false, true}, 10: proc{1, me, []string{"TERM=x"}, false, false}}, true},
		"unreadable environment, parent unreadable":   {fakeProcs{30: proc{20, me, nil, false, true}, 20: proc{0, 0, nil, true, false}}, true},
		"chain longer than the limit":                 {loop, true},
	}
	for name, tc := range cases {
		start := 30
		if name == "chain longer than the limit" {
			start = 2
		}
		if got := peerChainAgent(tc.procs, start, me); got != tc.agent {
			t.Errorf("%s: agent=%v, want %v", name, got, tc.agent)
		}
	}
}

func TestPanelPeerUnknownIsAgent(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !systemPanelPeerAgent(a) {
		t.Fatal("a connection with no peer process counted as a person's")
	}
}
