package supervise

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/reply"
	"github.com/looptender/looptender/internal/state"
)

const replyWords = "Use the staging database for the migration test, not production."

func queueReply(t *testing.T, dir, text string, b reply.Binding, at time.Time) reply.Reply {
	t.Helper()
	r, err := reply.New(text, reply.SurfaceTerminal, b, at)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reply.Update(dir, func(f *reply.File) (bool, error) {
		f.Replies = append(f.Replies, r)
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	return r
}

func replyStatusOf(t *testing.T, dir, id string) reply.Reply {
	t.Helper()
	f, err := reply.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range f.Replies {
		if r.ID == id {
			return r
		}
	}
	t.Fatalf("reply %s not kept", id)
	return reply.Reply{}
}

var primaryBinding = reply.Binding{Target: state.Primary}

func assertNoReplyTextOutsideStore(t *testing.T, dirs ...string) {
	t.Helper()
	for _, root := range dirs {
		filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || d.Name() == reply.FileName {
				return nil
			}
			if b, _ := os.ReadFile(path); strings.Contains(string(b), "staging database") {
				t.Errorf("reply text found in %s", path)
			}
			return nil
		})
	}
}

func TestReplyGoesOnceWithTheStandingWake(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.Limits.MaxSends = 5
	p := w.primary(decide.Observation{State: decide.Idle})
	first := queueReply(t, w.dir, replyWords, primaryBinding, t0.Add(-2*time.Minute))
	second := queueReply(t, w.dir, "Skip the second question.", primaryBinding, t0.Add(-time.Minute))

	res := runTick(t, w, t0)
	if res.Action != "wake" || res.Reason != decide.ReplyWakeReason || len(p.sent) != 1 {
		t.Fatalf("%+v sent %d", res, len(p.sent))
	}
	msg := p.sent[0]
	if !strings.HasPrefix(msg, "A person replied to this loop from a terminal with `looptender reply` at 2026-11-09 11:58 UTC.\n") {
		t.Fatalf("frame: %q", msg)
	}
	if strings.Index(msg, replyWords) > strings.Index(msg, "Skip the second") || !strings.HasSuffix(msg, "----- end "+second.ID+" -----\n\nkeep going") || !strings.Contains(msg, "\n| "+replyWords+"\n") {
		t.Fatalf("order or standing prompt: %q", msg)
	}
	for _, id := range []string{first.ID, second.ID} {
		if r := replyStatusOf(t, w.dir, id); r.Status != reply.Sent || r.Text != "" {
			t.Fatalf("after send: %+v", r)
		}
	}
	if len(res.Replies) != 2 || res.Replies[0].Outcome != reply.Sent || res.Replies[0].Bytes != len(replyWords) {
		t.Fatalf("notes %+v", res.Replies)
	}
	if used, err := state.LoadSends(w.dir); err != nil || used != 0 {
		t.Fatalf("a reply spent the send allowance: %d %v", used, err)
	}
	st, _ := state.Load(w.dir)
	if st.LastPromptSend == nil || st.LastPromptSend.Action != "wake" || st.LastPromptSend.Bytes != len(msg) {
		t.Fatalf("provenance %+v", st.LastPromptSend)
	}
	runs, _ := os.ReadFile(filepath.Join(w.dir, state.LogName))
	if strings.Count(string(runs), `"event":"reply"`) != 2 || !strings.Contains(string(runs), first.ID) {
		t.Fatalf("runs.jsonl: %s", runs)
	}

	runTick(t, w, t0.Add(2*time.Hour))
	for _, m := range p.sent[1:] {
		if strings.Contains(m, "A person replied") {
			t.Fatalf("reply sent twice: %q", m)
		}
	}
	assertNoReplyTextOutsideStore(t, w.dir, w.sessions)
}

func TestReplyWaitsForTheRunningTurn(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Active})
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
	if res := runTick(t, w, t0); len(p.sent) != 0 || res.Action != "none" {
		t.Fatalf("sent into a running turn: %+v", res)
	}
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Pending {
		t.Fatalf("%+v", got)
	}
	p.obs = decide.Observation{State: decide.Idle}
	if res := runTick(t, w, t0.Add(time.Minute)); res.Reason != decide.ReplyWakeReason || len(p.sent) != 1 || !strings.Contains(p.sent[0], replyWords) {
		t.Fatalf("%+v %q", res, p.sent)
	}
}

func TestReplyOutcomeIsNeverRetried(t *testing.T) {
	for _, tc := range []struct {
		name string
		err  error
		want string
	}{
		{"adapter error", errors.New("bb thread tell: timed out"), reply.Unknown},
		{"not started", adapter.ErrNotStarted{Reason: "example refusal"}, reply.Failed},
		{"unsupported", adapter.ErrUnsupported{Op: "send"}, reply.Failed},
	} {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		p.sendErr = tc.err
		r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
		Tick(t.Context(), w.cfg, w.opts(t0))
		if len(p.sent) != 1 || !strings.Contains(p.sent[0], replyWords) {
			t.Fatalf("%s: not handed over once: %q", tc.name, p.sent)
		}
		got := replyStatusOf(t, w.dir, r.ID)
		if got.Status != tc.want || got.Text != replyWords {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		p.sendErr = nil
		Tick(t.Context(), w.cfg, w.opts(t0.Add(2*time.Hour)))
		for _, m := range p.sent[1:] {
			if strings.Contains(m, replyWords) {
				t.Fatalf("%s: retried", tc.name)
			}
		}
	}
}

func TestReplyForAnotherConversationIsNotSent(t *testing.T) {
	for _, b := range []reply.Binding{{Target: "codex-main"}, {Generation: 7, Target: state.Primary}} {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		r := queueReply(t, w.dir, replyWords, b, t0)
		res := runTick(t, w, t0)
		for _, m := range p.sent {
			if strings.Contains(m, replyWords) {
				t.Fatalf("%+v: delivered to the conversation it was not written for", b)
			}
		}
		if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.NotSentMoved || got.Text != replyWords {
			t.Fatalf("%+v: %+v", b, got)
		}
		if len(res.Replies) != 1 || res.Replies[0].Outcome != reply.NotSentMoved {
			t.Fatalf("notes %+v", res.Replies)
		}
	}
}

func TestStopAndPauseWinOverAReply(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*control.File)
		obs  decide.State
		stop bool
	}{
		{"paused", func(f *control.File) { f.Paused = true }, decide.Idle, false},
		{"stopped while idle", func(f *control.File) { f.Stop = true }, decide.Idle, false},
		{"stopped while running", func(f *control.File) { f.Stop = true }, decide.Active, true},
		{"held for a person", func(f *control.File) { f.AwaitingUser = true }, decide.Idle, false},
	} {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: tc.obs})
		if _, err := control.Update(w.dir, tc.set); err != nil {
			t.Fatal(err)
		}
		r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
		runTick(t, w, t0)
		if len(p.sent) != 0 || (p.stopped > 0) != tc.stop {
			t.Fatalf("%s: sent %d stopped %d", tc.name, len(p.sent), p.stopped)
		}
		if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Pending {
			t.Fatalf("%s: %+v", tc.name, got)
		}
	}
}

func TestCompletedLoopMarksRepliesNotSent(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if _, err := control.Update(w.dir, func(f *control.File) { f.Completed = true }); err != nil {
		t.Fatal(err)
	}
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
	runTick(t, w, t0)
	if got := replyStatusOf(t, w.dir, r.ID); len(p.sent) != 0 || got.Status != reply.NotSent || got.Text != replyWords {
		t.Fatalf("%+v", got)
	}
}

func TestReplyExpiresAfterSevenDaysUnsent(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0.Add(-reply.PendingFor))
	runTick(t, w, t0)
	got := replyStatusOf(t, w.dir, r.ID)
	if got.Status != reply.Expired || got.Text != "" {
		t.Fatalf("%+v", got)
	}
	for _, m := range p.sent {
		if strings.Contains(m, replyWords) {
			t.Fatal("expired reply sent")
		}
	}
}

func TestRepliesSettleWhileTheLoopIsHeld(t *testing.T) {
	for _, tc := range []struct {
		name string
		set  func(*control.File)
	}{
		{"held for a person", func(f *control.File) { f.AwaitingUser = true }},
		{"paused", func(f *control.File) { f.Paused = true }},
		{"stopped", func(f *control.File) { f.Stop = true }},
		{"disabled", func(f *control.File) { f.Enabled = false }},
	} {
		w := newWorld(t, true, false)
		p := w.primary(decide.Observation{State: decide.Idle})
		p.sendErr = errors.New("bb thread tell: timed out")
		unknown := queueReply(t, w.dir, replyWords, primaryBinding, t0)
		Tick(t.Context(), w.cfg, w.opts(t0))
		if got := replyStatusOf(t, w.dir, unknown.ID); got.Status != reply.Unknown || got.Text != replyWords {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		if _, err := control.Update(w.dir, tc.set); err != nil {
			t.Fatal(err)
		}
		waiting := queueReply(t, w.dir, replyWords, primaryBinding, t0.Add(time.Minute))
		Tick(t.Context(), w.cfg, w.opts(t0.Add(72*time.Hour)))
		if got := replyStatusOf(t, w.dir, unknown.ID); got.Status != reply.Unknown || got.Text != "" {
			t.Fatalf("%s: text kept after 72 hours: %+v", tc.name, got)
		}
		if got := replyStatusOf(t, w.dir, waiting.ID); got.Status != reply.Pending || got.Text != replyWords {
			t.Fatalf("%s: %+v", tc.name, got)
		}
		Tick(t.Context(), w.cfg, w.opts(t0.Add(30*24*time.Hour)))
		if got := replyStatusOf(t, w.dir, waiting.ID); got.Status != reply.Expired || got.Text != "" {
			t.Fatalf("%s: after 30 days: %+v", tc.name, got)
		}
		Tick(t.Context(), w.cfg, w.opts(t0.Add(61*24*time.Hour)))
		if f, err := reply.Load(w.dir); err != nil || len(f.Replies) != 0 {
			t.Fatalf("%s: old entries kept: %+v %v", tc.name, f, err)
		}
		if len(p.sent) != 1 {
			t.Fatalf("%s: sent %d", tc.name, len(p.sent))
		}
		assertNoReplyTextOutsideStore(t, w.dir, w.sessions)
	}
}

func TestReplyDoesNotRideARepromptAfterARefusal(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Error, ErrorClass: decide.ErrRefused})
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
	for i, at := range []time.Time{t0, t0.Add(time.Hour), t0.Add(3 * time.Hour)} {
		res := runTick(t, w, at)
		if res.Reason == decide.ReplyWakeReason {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	if len(p.sent) == 0 {
		t.Fatal("no re-prompt was sent, so the case was not exercised")
	}
	for _, m := range p.sent {
		if strings.Contains(m, replyWords) {
			t.Fatalf("a reply rode a re-prompt after a refusal: %q", m)
		}
	}
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Pending {
		t.Fatalf("%+v", got)
	}
	p.obs = decide.Observation{State: decide.Idle}
	runTick(t, w, t0.Add(4*time.Hour))
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Sent {
		t.Fatalf("not sent with the ordinary wake after the refusal cleared: %+v sent %q", got, p.sent)
	}
}

func TestArchivedLoopDropsReplyTextOnItsNextCheck(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if _, err := control.Update(w.dir, func(f *control.File) { f.Paused = true }); err != nil {
		t.Fatal(err)
	}
	if _, _, err := control.ArchiveLoop(w.dir, "", t0, nil); err != nil {
		t.Fatal(err)
	}
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
	runTick(t, w, t0.Add(time.Minute))
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.NotSent || got.Text != "" {
		t.Fatalf("%+v", got)
	}
	if len(p.sent) != 0 {
		t.Fatal("sent to an archived loop")
	}
	assertNoReplyTextOutsideStore(t, w.dir, w.sessions)
	b, _ := os.ReadFile(filepath.Join(w.dir, reply.FileName))
	if strings.Contains(string(b), "staging database") {
		t.Fatal("text kept")
	}
}

func TestALiveLoopWithALapsedOrUnreadableArchiveRecordKeepsItsReply(t *testing.T) {
	for _, tc := range []struct {
		name   string
		record func(t *testing.T, dir string)
	}{
		{"lapsed record", func(t *testing.T, dir string) {
			if _, err := control.Update(dir, func(f *control.File) { f.Paused = true }); err != nil {
				t.Fatal(err)
			}
			if _, _, err := control.ArchiveLoop(dir, "", t0, nil); err != nil {
				t.Fatal(err)
			}
			record, err := os.ReadFile(filepath.Join(dir, control.ArchiveFileName))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := control.UnarchiveLoop(dir, nil); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), record, 0o600); err != nil {
					t.Fatal(err)
				}
			}()
			if _, err := control.Update(dir, func(f *control.File) { f.Paused = false }); err != nil {
				t.Fatal(err)
			}
		}},
		{"unreadable record", func(t *testing.T, dir string) {
			if err := os.WriteFile(filepath.Join(dir, control.ArchiveFileName), []byte("not json"), 0o600); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			w.primary(decide.Observation{State: decide.Active})
			tc.record(t, w.dir)
			r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
			runTick(t, w, t0.Add(time.Minute))
			if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Pending || got.Text != replyWords {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestDryRunReportsButDoesNotDeliverAReply(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	r := queueReply(t, w.dir, replyWords, primaryBinding, t0)
	o := w.opts(t0)
	o.DryRun = true
	res, _ := Tick(t.Context(), w.cfg, o)
	if res.Reason != decide.ReplyWakeReason || len(p.sent) != 0 {
		t.Fatalf("%+v", res)
	}
	if got := replyStatusOf(t, w.dir, r.ID); got.Status != reply.Pending {
		t.Fatalf("%+v", got)
	}
}

func TestUnreadableReplyRecordSendsNoReply(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	os.WriteFile(filepath.Join(w.dir, reply.FileName), []byte("{"), 0o600)
	res := runTick(t, w, t0)
	if res.Reason == decide.ReplyWakeReason || !strings.Contains(strings.Join(res.Warnings, " "), "replies.json") {
		t.Fatalf("%+v", res)
	}
	for _, m := range p.sent {
		if strings.Contains(m, "A person replied") {
			t.Fatal("reply sent from an unreadable record")
		}
	}
	if b, _ := os.ReadFile(filepath.Join(w.dir, reply.FileName)); string(b) != "{" {
		t.Fatal("unreadable record rewritten")
	}
}
