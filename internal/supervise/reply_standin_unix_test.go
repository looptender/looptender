//go:build unix

package supervise

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/factory"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/testexec"
)

const replyClaudeOK = `{"type":"result","subtype":"success","is_error":false,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":null,"terminal_reason":"completed","result":"done"}`

const replyCodexOK = `{"type":"thread.started","thread_id":"00000000-0000-4000-8000-0000000000c1"}
{"type":"turn.started"}
{"type":"item.completed","item":{"id":"item_0","type":"agent_message","text":"done"}}
{"type":"turn.completed","usage":{"input_tokens":10,"output_tokens":2}}`

type replyStandIn struct {
	w    *world
	gate string
	got  string
}

func newReplyStandIn(t *testing.T, kind string) *replyStandIn {
	t.Helper()
	w := newWorld(t, true, false)
	bin, work := t.TempDir(), t.TempDir()
	s := &replyStandIn{w: w, gate: filepath.Join(bin, "gate"), got: filepath.Join(bin, "stdin.log")}
	out := replyClaudeOK
	if kind == "codex" {
		out = replyCodexOK
	}
	cli := filepath.Join(bin, kind)
	testexec.Script(t, cli, "#!/bin/sh\nwhile [ -e \""+s.gate+"\" ]; do sleep 0.05; done\ncat >> \""+s.got+"\"\nprintf '\\n<<end of send>>\\n' >> \""+s.got+"\"\ncat <<'OUT'\n"+out+"\nOUT\n")
	switch kind {
	case "claude":
		w.cfg.Loop.Agent = config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &config.Claude{CLI: cli, Workdir: work}}
	case "codex":
		w.cfg.Loop.Agent = config.Agent{Adapter: "codex", Provider: "codex", Codex: &config.Codex{CLI: cli, Workdir: work, SkipGitRepoCheck: true}}
	}
	return s
}

func (s *replyStandIn) tick(t *testing.T, at time.Time) Result {
	t.Helper()
	o := s.w.opts(at)
	o.NewAdapter = factory.New
	res, err := Tick(context.Background(), s.w.cfg, o)
	if err != nil {
		t.Fatalf("tick at %v: %v", at, err)
	}
	return res
}

func (s *replyStandIn) waitIdle(t *testing.T) {
	t.Helper()
	a, err := factory.New(s.w.cfg.Loop.Agent, s.w.dir, state.Primary)
	if err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(20 * time.Second); time.Now().Before(deadline); time.Sleep(25 * time.Millisecond) {
		if obs, err := a.Observe(context.Background()); err == nil && obs.State == decide.Idle {
			return
		}
	}
	t.Fatal("stand-in turn did not finish")
}

func (s *replyStandIn) sends() []string {
	b, _ := os.ReadFile(s.got)
	parts := strings.Split(string(b), "\n<<end of send>>\n")
	return parts[:len(parts)-1]
}

func TestReplyReachesHeadlessStandInsOnce(t *testing.T) {
	for _, kind := range []string{"claude", "codex"} {
		t.Run(kind, func(t *testing.T) {
			s := newReplyStandIn(t, kind)
			if err := os.WriteFile(s.gate, nil, 0o600); err != nil {
				t.Fatal(err)
			}
			if res := s.tick(t, t0); res.Action != "wake" {
				t.Fatalf("first turn: %+v", res)
			}
			r := queueReply(t, s.w.dir, replyWords, primaryBinding, t0.Add(time.Minute))
			if res := s.tick(t, t0.Add(2*time.Minute)); res.Action != "none" || res.State != "active" {
				t.Fatalf("while the turn runs: %+v", res)
			}
			if got := replyStatusOf(t, s.w.dir, r.ID); got.Status != reply.Pending {
				t.Fatalf("sent into a running turn: %+v", got)
			}
			os.Remove(s.gate)
			s.waitIdle(t)
			if res := s.tick(t, t0.Add(3*time.Minute)); res.Reason != decide.ReplyWakeReason {
				t.Fatalf("reply turn: %+v", res)
			}
			s.waitIdle(t)
			s.tick(t, t0.Add(3*time.Hour))
			s.waitIdle(t)
			sends := s.sends()
			if len(sends) != 3 {
				t.Fatalf("sends %q", sends)
			}
			if strings.Contains(sends[0], replyWords) || strings.Contains(sends[2], replyWords) {
				t.Fatalf("reply outside its one turn: %q", sends)
			}
			if !strings.HasPrefix(sends[1], "A person replied to this loop from a terminal") || !strings.Contains(sends[1], "\n| "+replyWords+"\n----- end reply_") || !strings.HasSuffix(sends[1], " -----\n\nkeep going") {
				t.Fatalf("reply turn: %q", sends[1])
			}
			if got := replyStatusOf(t, s.w.dir, r.ID); got.Status != reply.Sent || got.Text != "" {
				t.Fatalf("after delivery: %+v", got)
			}
			assertNoReplyTextOutsideStore(t, s.w.dir, s.w.sessions)
		})
	}
}

func TestReplyReachesAProcessStandIn(t *testing.T) {
	w := newWorld(t, true, false)
	bin := t.TempDir()
	got := filepath.Join(bin, "stdin.log")
	status, resume := filepath.Join(bin, "status.sh"), filepath.Join(bin, "resume.sh")
	testexec.Script(t, status, "#!/bin/sh\necho '{\"state\":\"idle\"}'\n")
	testexec.Script(t, resume, "#!/bin/sh\ncat >> \""+got+"\"\nprintf '\\n<<end of send>>\\n' >> \""+got+"\"\n")
	w.cfg.Loop.Agent = config.Agent{Adapter: "process", Process: &config.Process{StatusCommand: []string{status}, ResumeCommand: []string{resume}}}
	queueReply(t, w.dir, replyWords, primaryBinding, t0)
	for _, at := range []time.Duration{0, 2 * time.Hour} {
		o := w.opts(t0.Add(at))
		o.NewAdapter = factory.New
		if _, err := Tick(context.Background(), w.cfg, o); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(got)
	if strings.Count(string(b), replyWords) != 1 || !strings.HasPrefix(string(b), "A person replied") {
		t.Fatalf("%q", b)
	}
}

func TestReplyReachesTheAntigravityStandInOnce(t *testing.T) {
	w := newAGYSuperviseWorld(t, false)
	w.setMode(t, "ok")
	at := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	if res, err := w.tick(t, at); err != nil || res.Action != "wake" {
		t.Fatalf("first: %+v %v", res, err)
	}
	w.waitNotRunning(t)
	r := queueReply(t, w.dir, replyWords, primaryBinding, at.Add(time.Minute))
	if res, err := w.tick(t, at.Add(2*time.Minute)); err != nil || res.Reason != decide.ReplyWakeReason {
		t.Fatalf("reply: %+v %v", res, err)
	}
	w.waitNotRunning(t)
	if _, err := w.tick(t, at.Add(3*time.Hour)); err != nil {
		t.Fatal(err)
	}
	w.waitNotRunning(t)
	b, _ := os.ReadFile(filepath.Join(w.fixtureDir, "prompts.jsonl"))
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) != 3 || strings.Count(string(b), "staging database") != 1 || !strings.Contains(lines[1], "staging database") {
		t.Fatalf("prompts %s", b)
	}
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Sent {
		t.Fatalf("%+v", got)
	}
}
