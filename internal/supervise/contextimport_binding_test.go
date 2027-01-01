package supervise

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/health"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/probe"
	"github.com/looptender/looptender/internal/prompt"
)

func carried(sent []string) int {
	n := 0
	for _, s := range sent {
		if strings.Contains(s, strings.TrimSpace(prompt.ContextImportLine)) {
			n++
		}
	}
	return n
}

func TestTheImportLineIsMarkedBeforeTheSendSoItGoesOnce(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	held, err := lock.AcquireNamed(w.dir, lock.Control)
	if err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0)
	held.Release()
	if carried(p.sent) != 0 {
		t.Fatalf("control: the line went out while the control record was held: %q", p.sent)
	}
	if r, _ := control.LoadContextImport(w.dir); r == nil || r.State != control.ContextImportRequested {
		t.Fatalf("control: %+v", r)
	}
	var again *lock.Lock
	p.obs = decide.Observation{State: decide.Idle}
	p.onSend = func() {
		if again == nil {
			again, _ = lock.AcquireNamed(w.dir, lock.Control)
		}
	}
	runTick(t, w, t0.Add(2*time.Hour))
	if again != nil {
		again.Release()
	}
	p.onSend = nil
	p.obs = decide.Observation{State: decide.Idle}
	runTick(t, w, t0.Add(4*time.Hour))
	if n := carried(p.sent); n != 1 {
		t.Fatalf("carried %d times: %q", n, p.sent)
	}
	r, _ := control.LoadContextImport(w.dir)
	if r == nil || r.State != control.ContextImportDelivered || r.WokenAt == nil {
		t.Fatalf("the following wake was not recorded: %+v", r)
	}
}

func TestAFailedSendDoesNotCarryTheLineAgain(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	p.sendErr = errors.New("uncertain delivery")
	if _, err := Tick(context.Background(), w.cfg, w.opts(t0)); err == nil || len(p.sent) != 1 || carried(p.sent) != 1 {
		t.Fatalf("control: the first wake did not try to carry the line: %v %q", err, p.sent)
	}
	if r, _ := control.LoadContextImport(w.dir); r == nil || r.State != control.ContextImportDelivered {
		t.Fatalf("an attempted send left the request open: %+v", r)
	}
	p.sendErr, p.obs = nil, decide.Observation{State: decide.Idle}
	for i := 1; i <= 3; i++ {
		_, _ = Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*2*time.Hour)))
	}
	if len(p.sent) < 2 {
		t.Fatalf("control: no later wake was sent: %q", p.sent)
	}
	if carried(p.sent[1:]) != 0 {
		t.Fatalf("the line was carried again after an unknown outcome: %q", p.sent)
	}
}

func TestTheImportLineDoesNotFollowAHandoff(t *testing.T) {
	w := newWorld(t, true, true)
	p := w.primary(limited)
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	reg := &health.Registry{Candidates: map[string]*health.Entry{}}
	for _, id := range []string{"same-account", "claude-other", "codex-main"} {
		reg.Record(id, probe.Result{At: t0.Add(-time.Hour), Tier: probe.Scheduled, OK: true})
	}
	if err := reg.Save(w.dir); err != nil {
		t.Fatal(err)
	}
	w.probeOK = map[string]bool{"codex-main": true}
	runTick(t, w, t0)
	c := w.adapters["codex-main"]
	c.obs = decide.Observation{State: decide.Idle}
	for i := 1; i < 4; i++ {
		runTick(t, w, t0.Add(time.Duration(i)*2*time.Hour))
	}
	if len(c.sent) == 0 {
		t.Fatal("control: the loop never woke the fallback conversation")
	}
	if n := carried(c.sent) + carried(p.sent); n != 0 {
		t.Fatalf("the line reached another conversation %d times", n)
	}
	r, _ := control.LoadContextImport(w.dir)
	if r == nil || r.State != control.ContextImportNotSent || r.NotSentReason != control.ContextImportConversationChanged || r.ConversationDigest != "" || r.Harness != "" {
		t.Fatalf("record: %+v", r)
	}
}

func TestTheImportLineIsBoundToTheConversation(t *testing.T) {
	for _, c := range []struct {
		name         string
		conversation string
		want         control.ContextImportState
	}{
		{"same conversation", prompt.ConversationHash("thr_primary"), control.ContextImportDelivered},
		{"conversation reset", prompt.ConversationHash("thr_replaced"), control.ContextImportNotSent},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := newWorld(t, true, false)
			p := w.primary(decide.Observation{State: decide.Idle})
			r := importRequest()
			r.Conversation = c.conversation
			if err := control.SaveContextImport(w.dir, r); err != nil {
				t.Fatal(err)
			}
			runTick(t, w, t0)
			got, _ := control.LoadContextImport(w.dir)
			if got == nil || got.State != c.want || (carried(p.sent) == 1) != (c.want == control.ContextImportDelivered) {
				t.Fatalf("%+v %q", got, p.sent)
			}
		})
	}
}

func TestTheImportWaitsWhileTheTargetCannotSayItsConversation(t *testing.T) {
	w := newWorld(t, true, false)
	w.cfg.Loop.BB = nil
	p := w.primary(decide.Observation{State: decide.Idle})
	req := importRequest()
	req.Conversation = prompt.ConversationHash("example-session-1")
	if err := control.SaveContextImport(w.dir, req); err != nil {
		t.Fatal(err)
	}
	runTick(t, w, t0)
	if len(p.sent) != 1 || carried(p.sent) != 0 {
		t.Fatalf("carried while the conversation was unknown: %q", p.sent)
	}
	if r, _ := control.LoadContextImport(w.dir); r == nil || r.State != control.ContextImportRequested {
		t.Fatalf("the request did not survive: %+v", r)
	}
	p.convKey, p.convKnown = "example-session-1", true
	runTick(t, w, t0.Add(2*time.Hour))
	if carried(p.sent) != 1 {
		t.Fatalf("not carried once the conversation was known: %q", p.sent)
	}
}
