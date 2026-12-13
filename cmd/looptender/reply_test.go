package main

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
)

func TestReplyRefusal(t *testing.T) {
	bb := &config.Config{Loop: config.Loop{Agent: config.Agent{Adapter: "bb"}}}
	observed := &config.Config{Loop: config.Loop{Agent: config.Agent{Adapter: config.SessionpipeAdapter}}}
	primary := reply.Binding{Target: state.Primary}
	for _, tc := range []struct {
		name   string
		cfg    *config.Config
		facts  replyLoopFacts
		resume bool
		say    string
	}{
		{"running loop", bb, replyLoopFacts{binding: primary, ctl: control.File{Enabled: true}}, false, ""},
		{"held loop takes a reply", bb, replyLoopFacts{binding: primary, ctl: control.File{AwaitingUser: true}}, false, ""},
		{"paused loop takes a reply", bb, replyLoopFacts{binding: primary, ctl: control.File{Paused: true}}, false, ""},
		{"archived", bb, replyLoopFacts{binding: primary, archived: true}, false, "archived"},
		{"observed session", observed, replyLoopFacts{binding: primary}, false, "observes"},
		{"observed loop on a fallback", observed, replyLoopFacts{binding: reply.Binding{Target: "codex-main"}}, false, ""},
		{"completed", bb, replyLoopFacts{binding: primary, ctl: control.File{Completed: true}}, false, "completed"},
		{"resume a held loop", bb, replyLoopFacts{binding: primary, ctl: control.File{AwaitingUser: true}}, true, ""},
		{"resume does not lift a pause", bb, replyLoopFacts{binding: primary, ctl: control.File{AwaitingUser: true, Paused: true}}, true, "pause"},
		{"resume does not lift a stop", bb, replyLoopFacts{binding: primary, ctl: control.File{AwaitingUser: true, Stop: true}}, true, "stop"},
		{"resume does not reopen completion", bb, replyLoopFacts{binding: primary, ctl: control.File{Completed: true}}, true, "completed"},
		{"nothing to resume", bb, replyLoopFacts{binding: primary}, true, "not waiting"},
	} {
		got := replyRefusal(tc.cfg, tc.facts, tc.resume)
		if (got == "") != (tc.say == "") || !strings.Contains(got, tc.say) {
			t.Errorf("%s: %q", tc.name, got)
		}
	}
}

func TestDaemonWaitEndsWhenAReplyArrives(t *testing.T) {
	cfg := &config.Config{Loop: config.Loop{StateDir: t.TempDir()}}
	cfg.Loop.Daemon.Interval.Duration = time.Hour
	cfg.Loop.Daemon.ControlPoll.Duration = time.Millisecond
	if err := control.Save(cfg.Loop.StateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	sig := waitSignature(cfg.Loop.StateDir)
	if sig != controlSignature(cfg.Loop.StateDir) {
		t.Fatal("no reply record changed the signature")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	calls := 0
	poll := func(context.Context) bool {
		calls++
		if calls == 2 {
			r, err := reply.New("an answer", reply.SurfaceTerminal, reply.Binding{Target: state.Primary}, time.Now())
			if err != nil {
				t.Error(err)
			}
			reply.Update(cfg.Loop.StateDir, func(f *reply.File) (bool, error) {
				f.Replies = append(f.Replies, r)
				return true, nil
			})
		}
		return false
	}
	if next := waitForNextWithPoll(ctx, cfg, sig, nil, poll); !next || ctx.Err() != nil || calls != 2 {
		t.Fatalf("a new reply did not bring the check forward: next=%t calls=%d", next, calls)
	}
}

func TestReadReplyTextTrimsOneLineEnding(t *testing.T) {
	for in, want := range map[string]string{
		"words\n":      "words",
		"words\r\n":    "words",
		"two\nlines\n": "two\nlines",
		"words\n\n":    "words\n",
		"no line end":  "no line end",
	} {
		got, err := readReplyText(strings.NewReader(in))
		if err != nil || got != want {
			t.Errorf("%q: %q %v", in, got, err)
		}
	}
}

func TestBuildBackupsLeaveOutReplies(t *testing.T) {
	if !buildSkipState(reply.FileName) || buildSkipState("control.json") {
		t.Fatal("a person's reply text would be copied into a build backup")
	}
}
