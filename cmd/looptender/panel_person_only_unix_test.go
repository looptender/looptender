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

// withPeer fixes what the socket's peer check reports. A test process runs
// under whatever started it (locally a BB thread), so the real check is
// covered separately by TestPanelPeerSeesAgentProcess and TestPeerChainAgent.
func withPeer(t *testing.T, agent bool) {
	t.Helper()
	old := panelPeerAgent
	panelPeerAgent = func(net.Conn) bool { return agent }
	t.Cleanup(func() { panelPeerAgent = old })
}

// forgedSession opens a second session on w's person-started panel the way
// an agent would: its client declares itself a person on the socket, but the
// system's view of the connecting process is an agent's.
func forgedSession(t *testing.T, w panelChangeWorld) panelChangeWorld {
	t.Helper()
	withPeer(t, true)
	page, cookie := panelSession(t, w.dir, w.rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil || served.Form == "" {
		t.Fatalf("forged session not served: %v", err)
	}
	f := w
	f.page, f.cookie, f.form = page, cookie, served.Form
	return f
}

// postRaw sends one change request under rest as the page does and returns
// the status and body.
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

// The review's probe: an agent that declares itself a person on the socket
// of a person-started panel gets a session, but every action that grants or
// restores authority, or changes builds, routes, accounts or allowances, is
// refused for it, while the person's own session reaches each one.
func TestPanelForgedOpenerCannotTakePersonActions(t *testing.T) {
	person := newPanelChangeWorld(t, true)
	e := person.entry(t, "docs-site-refresh")
	key := dockKey(e.ID)
	forged := forgedSession(t, person)
	const id = "a0123456789abcdef"
	gated := []struct{ name, rest, body string }{
		{"resume", "api/v1/loops/" + key + "/prepare", `{"action":"resume"}`},
		{"resume confirm", "api/v1/loops/" + key + "/confirm", `{"action":"resume"}`},
		{"archive", "api/v1/loops/" + key + "/prepare", `{"action":"archive"}`},
		{"unarchive", "api/v1/loops/" + key + "/prepare", `{"action":"unarchive"}`},
		{"replace build", "api/v1/loops/" + key + "/prepare", `{"action":"` + buildReplaceAction + `"}`},
		{"undo build", "api/v1/loops/" + key + "/prepare", `{"action":"` + buildUndoAction + `"}`},
		{"approve handoff", panelHandoffRequestPrefix + "hreq_0123456789abcdef0123456789abcdef/prepare", `{"action":"approve"}`},
		{"approve handoff confirm", panelHandoffRequestPrefix + "hreq_0123456789abcdef0123456789abcdef/confirm", `{"action":"approve"}`},
		{"routes", panelRoutesPrefix + "prepare", `{}`},
		{"send allowance", panelSendAllowancePrefix + key + "/prepare", `{"action":"set_send_allowance","allowance":5}`},
		{"account selection", panelAccountSelectionPrefix + id + "/prepare", `{"action":"` + panelAccountSelectionAction + `"}`},
		{"account sign-in", panelAccountConnectPrefix + id + "/prepare", `{}`},
		{"account quota", panelAccountQuotaPrefix + id + "/prepare", `{"action":"` + panelAccountQuotaAction + `"}`},
		{"account usage updates", panelAccountUsagePrefix + id + "/prepare", `{"action":"` + panelAccountUsageEnable + `"}`},
		{"account check", panelAccountCheckPrefix + id + "/run", `{"action":"` + panelAccountCheckAction + `"}`},
		{"account remove", panelAccountRemovePrefix + id + "/prepare", `{"action":"` + panelAccountRemoveAction + `"}`},
		{"account order", panelAccountOrderPrefix, `{"action":"` + panelAccountOrderAction + `","ids":["` + id + `"]}`},
	}
	before := controlOf(t, e)
	for _, g := range gated {
		if code, body := forged.postRaw(t, g.rest, g.body); !personOnlyRefused(code, body) {
			t.Errorf("%s: forged opener got %d %q", g.name, code, body)
		}
		// The person's own session is not refused by this rule; whatever it
		// gets is the endpoint's own answer.
		if code, body := person.postRaw(t, g.rest, g.body); personOnlyRefused(code, body) {
			t.Errorf("%s: the person's session was refused as an agent's", g.name)
		}
	}
	if after := controlOf(t, e); after.Paused != before.Paused || after.Stop != before.Stop {
		t.Fatalf("a refused request changed the loop: %+v", after)
	}
}

// Pause and stop lessen activity, and rejecting a handoff request only
// removes it, so an agent's session keeps them; the person still resumes.
func TestPanelForgedOpenerKeepsPauseStopAndReject(t *testing.T) {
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
	if code, body := agent.postRaw(t, panelHandoffRequestPrefix+"hreq_0123456789abcdef0123456789abcdef/prepare", `{"action":"reject"}`); personOnlyRefused(code, body) {
		t.Fatalf("reject refused for an agent session: %d %q", code, body)
	}
	_, p := person.post(t, key, "prepare", person.form, `{"action":"resume"}`, nil)
	if p.Preview == nil {
		t.Fatalf("person could not prepare resume: %+v", p)
	}
	if _, done := person.post(t, key, "confirm", p.Preview.Form, `{"action":"resume"}`, nil); done.Result == nil || done.Result.Outcome != "done" || controlOf(t, e).Paused {
		t.Fatalf("person resume: %+v %+v", done, controlOf(t, e))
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

// fakeProcs stands in for the system's process table. A nil env reads as
// an empty environment; hidden makes the environment unreadable, as the
// kernel does for a process that changed user without exec.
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
	// A same-user chain with no marker, longer than the walk's limit.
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
		"empty marker counts":  {fakeProcs{30: proc{1, me, []string{"LOOPTENDER_SUPERVISED_LOOP="}, false, false}}, true},
		"legacy marker counts": {fakeProcs{30: proc{1, me, []string{"KEEPGOING_SUPERVISED_LOOP=/x"}, false, false}}, true},
		"unreadable is agent":  {fakeProcs{30: proc{20, me, nil, false, false}, 20: proc{0, 0, nil, true, false}}, true},
		// macOS Terminal: -zsh under login, which runs as root.
		"another user's process ends the chain": {fakeProcs{30: proc{20, me, []string{"TERM=x"}, false, false}, 20: proc{10, root, []string{"BB_THREAD_ID=thr_example"}, false, false}, 10: proc{1, root, nil, false, false}}, false},
		// Linux SSH: shell under the user's sshd session process, whose
		// environment the kernel hides, under the root sshd monitor.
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

// A connection whose peer the system cannot name counts as an agent's.
func TestPanelPeerUnknownIsAgent(t *testing.T) {
	a, b := net.Pipe()
	defer a.Close()
	defer b.Close()
	if !systemPanelPeerAgent(a) {
		t.Fatal("a connection with no peer process counted as a person's")
	}
}
