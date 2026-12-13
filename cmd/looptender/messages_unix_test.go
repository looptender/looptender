//go:build darwin || linux

package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/loopmsg"
)

type messagesFixture struct {
	f       *fixture
	peerCfg string
	dir     string
	home    string
}

func newMessagesFixture(t *testing.T) *messagesFixture {
	t.Helper()
	f := newFixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv(control.SupervisedLoopVar, "")
	os.Unsetenv(control.SupervisedLoopVar)
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
	os.Unsetenv("KEEPGOING_SUPERVISED_LOOP")
	os.Unsetenv("BB_THREAD_ID")
	raw, err := os.ReadFile(f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	peer := strings.NewReplacer("name: example-loop", "name: example-peer", "state_dir: state", "state_dir: state-peer", "thread: thr_primary", "thread: thr_peer").Replace(string(raw))
	peerCfg := filepath.Join(f.dir, "peer.yaml")
	write(t, peerCfg, peer, 0o600)
	for _, cfg := range []string{f.cfg, peerCfg} {
		for _, args := range [][]string{{"enable", "-c", cfg}, {"registry", "add", "-c", cfg}} {
			var errb bytes.Buffer
			if code := run(context.Background(), args, &bytes.Buffer{}, &errb); code != exitOK {
				t.Fatalf("%v: %s", args, errb.String())
			}
		}
	}
	dir, err := loopmsg.Dir()
	if err != nil || !strings.HasPrefix(dir, home) {
		t.Fatalf("messages directory %q outside the test home: %v", dir, err)
	}
	stubMessagesChain(t, false)
	return &messagesFixture{f: f, peerCfg: peerCfg, dir: dir, home: home}
}

func stubMessagesChain(t *testing.T, agent bool) {
	t.Helper()
	me, pid := os.Getuid(), os.Getpid()
	parentEnv := []string{"TERM=xterm"}
	if agent {
		parentEnv = []string{"BB_THREAD_ID=thr_example_agent"}
	}
	procs := fakeProcs{}
	type proc = struct {
		ppid, uid int
		env       []string
		broken    bool
		hidden    bool
	}
	procs[pid] = proc{pid + 1, me, []string{"PATH=/bin"}, false, false}
	procs[pid+1] = proc{pid + 2, me, parentEnv, false, false}
	procs[pid+2] = proc{1, 0, nil, false, false}
	old := messagesChain
	messagesChain = procs
	t.Cleanup(func() { messagesChain = old })
}

func (m *messagesFixture) run(stdin string, args ...string) (int, string, string) {
	old := messagesStdin
	messagesStdin = strings.NewReader(stdin)
	defer func() { messagesStdin = old }()
	var out, errb bytes.Buffer
	code := run(context.Background(), append([]string{"messages"}, args...), &out, &errb)
	return code, out.String(), errb.String()
}

func TestMessagesRoundTripBetweenTwoLoops(t *testing.T) {
	m := newMessagesFixture(t)
	if code, _, errs := m.run("a fictional report", "send", "-c", m.f.cfg, "--to", "example-peer"); code != exitFailed || !strings.Contains(errs, "not stored") || !strings.Contains(errs, "messages allow") {
		t.Fatalf("send without a pair: %d %s", code, errs)
	}
	if code, out, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer"); code != exitOK || !strings.Contains(out, "allowed example-loop -> example-peer") {
		t.Fatalf("allow: %d %s %s", code, out, errs)
	}
	code, out, errs := m.run("a fictional report\n", "send", "-c", m.f.cfg, "--to", "example-peer", "--json")
	if code != exitOK || !strings.Contains(out, `"outcome":"queued"`) {
		t.Fatalf("send: %d %s %s", code, out, errs)
	}
	if code, out, _ := m.run("", "list", "-c", m.peerCfg); code != exitOK || !strings.Contains(out, "from example-loop  report  queued") || strings.Contains(out, "fictional report") {
		t.Fatalf("list: %d %s", code, out)
	}
	peerState := filepath.Join(m.f.dir, "state-peer")
	box, err := loopmsg.List(m.dir, loopmsg.KeyOf(peerState))
	if err != nil || len(box.Messages) != 1 {
		t.Fatalf("box: %+v %v", box, err)
	}
	if line := messagesStatusLine(peerState); line != "messages: 1 queued, 0 carried and not yet read" {
		t.Fatalf("status line %q", line)
	}
	if err := loopmsg.MarkDelivered(m.dir, box.Recipient, []string{box.Messages[0].ID}, messagesNow()); err != nil {
		t.Fatal(err)
	}
	code, out, errs = m.run("", "read", "-c", m.peerCfg, "--from", "example-loop")
	if code != exitOK || !strings.Contains(out, "from loop example-loop (another agent, not a person, not an approval)") || !strings.Contains(out, "> a fictional report\n") || !strings.Contains(out, "removed from the mailbox") {
		t.Fatalf("read: %d %s %s", code, out, errs)
	}
	if line := messagesStatusLine(peerState); line != "" {
		t.Fatalf("status line after reading %q", line)
	}
	if err := loopmsg.SaveCarryProblem(peerState, loopmsg.CarryProblem{At: messagesNow(), Problem: loopmsg.ProblemUnwritable}); err != nil {
		t.Fatal(err)
	}
	if line := messagesStatusLine(peerState); !strings.Contains(line, "the mailbox could not be written, so nothing was carried") {
		t.Fatalf("status line with a problem %q", line)
	}
	if code, _, errs := m.run("a reply", "send", "-c", m.peerCfg, "--to", "example-loop", "--kind", "reply", "--reply-to", box.Messages[0].ID); code != exitFailed || !strings.Contains(errs, "messages allow") {
		t.Fatalf("reply needs its own pair: %d %s", code, errs)
	}
	if code, out, _ := m.run("", "withdraw", "--from", "example-loop", "--to", "example-peer"); code != exitOK || !strings.Contains(out, "withdrawn") {
		t.Fatalf("withdraw: %d %s", code, out)
	}
}

func TestMessagesAllowIsAPersonsAction(t *testing.T) {
	m := newMessagesFixture(t)
	cases := []struct {
		name  string
		setup func(t *testing.T)
	}{
		{"BB thread", func(t *testing.T) { t.Setenv("BB_THREAD_ID", "thr_example_agent") }},
		{"supervised session", func(t *testing.T) { t.Setenv(control.SupervisedLoopVar, "/example/state") }},
		{"legacy supervisor variable", func(t *testing.T) { t.Setenv("KEEPGOING_SUPERVISED_LOOP", "/example/state") }},
		{"agent among parents", func(t *testing.T) { stubMessagesChain(t, true) }},
	}
	for _, c := range cases {
		name, setup := c.name, c.setup
		t.Run(name, func(t *testing.T) {
			setup(t)
			code, _, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer")
			if code != exitFailed || !strings.Contains(errs, "a person's action") {
				t.Fatalf("%d %s", code, errs)
			}
			if p, err := loopmsg.LoadPairs(m.dir); err != nil || len(p.Pairs) != 0 {
				t.Fatalf("pair written: %+v %v", p, err)
			}
		})
	}
	t.Setenv(control.SupervisedLoopVar, "/example/state")
	if code, _, errs := m.run("", "withdraw", "--from", "example-loop", "--to", "example-peer"); code != exitOK {
		t.Fatalf("withdraw is open to anyone: %d %s", code, errs)
	}
}

func TestMessagesHeldSenderAndForeignSessionAreRefused(t *testing.T) {
	m := newMessagesFixture(t)
	if code, _, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer"); code != exitOK {
		t.Fatal(errs)
	}
	state := filepath.Join(m.f.dir, "state")
	for name, hold := range map[string]func(*control.File){
		"paused":   func(c *control.File) { c.Paused = true },
		"stopped":  func(c *control.File) { c.Stop = true },
		"awaiting": func(c *control.File) { c.AwaitingUser = true },
	} {
		if _, err := control.Update(state, hold); err != nil {
			t.Fatal(err)
		}
		code, _, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer")
		if code != exitFailed || !strings.Contains(errs, "cannot send while") || !strings.Contains(errs, "not stored") {
			t.Fatalf("%s: %d %s", name, code, errs)
		}
		if _, err := control.Update(state, func(c *control.File) { c.Paused, c.Stop, c.AwaitingUser = false, false, false }); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv(control.SupervisedLoopVar, filepath.Join(m.f.dir, "state-peer"))
	if code, _, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer"); code != exitFailed || !strings.Contains(errs, "another loop's supervisor marker") {
		t.Fatalf("foreign session: %d %s", code, errs)
	}
	t.Setenv(control.SupervisedLoopVar, "")
	os.Unsetenv(control.SupervisedLoopVar)
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", filepath.Join(m.f.dir, "state-peer"))
	if code, _, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer"); code != exitFailed || !strings.Contains(errs, "another loop's supervisor marker") {
		t.Fatalf("foreign session under the legacy variable: %d %s", code, errs)
	}
	t.Setenv("KEEPGOING_SUPERVISED_LOOP", "")
	os.Unsetenv("KEEPGOING_SUPERVISED_LOOP")
	t.Setenv(control.SupervisedLoopVar, state)
	if code, _, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer"); code != exitOK {
		t.Fatalf("the loop's own session: %d %s", code, errs)
	}
	if code, _, errs := m.run("report", "read", "-c", m.peerCfg, "--from", "example-loop"); code != exitFailed || !strings.Contains(errs, "another loop's supervisor marker") {
		t.Fatalf("reading another loop's messages: %d %s", code, errs)
	}
}

func TestMessagesSandboxRefusalIsAClearError(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	m := newMessagesFixture(t)
	if code, _, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer"); code != exitOK {
		t.Fatal(errs)
	}
	if err := os.Chmod(m.dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(m.dir, 0o700) })
	code, out, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer")
	if code != exitFailed || out != "" || !strings.Contains(errs, "the message was not stored") || !strings.Contains(errs, "permission denied") || !strings.Contains(errs, "writable root") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

func TestMessagesSendToAHeldLoopSaysSo(t *testing.T) {
	m := newMessagesFixture(t)
	if code, _, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer"); code != exitOK {
		t.Fatal(errs)
	}
	if _, err := control.Update(filepath.Join(m.f.dir, "state-peer"), func(c *control.File) { c.Paused = true }); err != nil {
		t.Fatal(err)
	}
	code, out, errs := m.run("report", "send", "-c", m.f.cfg, "--to", "example-peer")
	if code != exitOK || !strings.Contains(out, "but it is paused, so it receives nothing") || strings.Contains(out, "rides that loop's next wake") {
		t.Fatalf("%d %q %q", code, out, errs)
	}
}

func TestMessagesAtTheUnreadCapTheSenderLearnsAndStatusSaysSo(t *testing.T) {
	m := newMessagesFixture(t)
	if code, _, errs := m.run("", "allow", "--from", "example-loop", "--to", "example-peer"); code != exitOK {
		t.Fatalf("allow: %s", errs)
	}
	if code, _, errs := m.run("first", "send", "-c", m.f.cfg, "--to", "example-peer"); code != exitOK {
		t.Fatalf("send: %s", errs)
	}
	peerState := filepath.Join(m.f.dir, "state-peer")
	box, err := loopmsg.List(m.dir, loopmsg.KeyOf(peerState))
	if err != nil || len(box.Messages) != 1 {
		t.Fatalf("box: %v", err)
	}
	from, to := box.Messages[0].From, box.Messages[0].To
	now := messagesNow()
	if err := loopmsg.MarkDelivered(m.dir, to.Key, []string{box.Messages[0].ID}, now); err != nil {
		t.Fatal(err)
	}
	for n := 1; n < loopmsg.MaxUnread; n++ {
		at := now.Add(time.Duration(n/loopmsg.MaxPerDay)*24*time.Hour + time.Duration(n)*time.Minute)
		msg, err := loopmsg.Send(m.dir, loopmsg.SendRequest{From: from, To: to, Kind: loopmsg.KindReport, Body: "report"}, at)
		if err != nil {
			t.Fatal(err)
		}
		if err := loopmsg.MarkDelivered(m.dir, to.Key, []string{msg.ID}, at); err != nil {
			t.Fatal(err)
		}
	}
	code, _, errs := m.run("one too many", "send", "-c", m.f.cfg, "--to", "example-peer")
	if code != exitFailed || !strings.Contains(errs, "not stored") || !strings.Contains(errs, "carried messages it has not read") {
		t.Fatalf("send at the cap: %d %s", code, errs)
	}
	if line := messagesStatusLine(peerState); !strings.Contains(line, "64 carried and not yet read (at the cap of 64") {
		t.Fatalf("status line %q", line)
	}
}
