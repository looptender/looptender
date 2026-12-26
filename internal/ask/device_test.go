package ask

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"
)

type waitingEngine struct{ started chan struct{} }

func (waitingEngine) Provider() string { return "claude-code" }

func (w waitingEngine) Run(ctx context.Context, _ EngineTurn) EngineResult {
	w.started <- struct{}{}
	<-ctx.Done()
	return EngineResult{Outcome: Stopped}
}

type controllableReader struct{ fixtureReader }

func (controllableReader) Snapshot(context.Context) (json.RawMessage, error) {
	return json.RawMessage(`{"loops":[{"key":"k1","name":"example docs","can":["pause"]}]}`), nil
}

func beside(f *fixture, e Engine) *Service {
	return NewService(f.dir, Engines{"claude-code": e}, fixtureReader{}, f.svc.accounts, "/example/looptender", func() time.Time { return f.now })
}

func TestTwoStudiosAnswerOneQuestionAtATime(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(`{"parts":[{"t":"example"}]}`)})
	first := waitingEngine{started: make(chan struct{}, 1)}
	other := beside(f, first)
	conv, _, err := other.Ask("a fictional question", "", "")
	if err != nil {
		t.Fatal(err)
	}
	<-first.started
	if _, _, err := f.svc.Ask("another fictional question", "", ""); !errors.Is(err, ErrBusy) {
		t.Fatalf("a second Studio asked at the same time: %v", err)
	}
	other.Close()
	c, err := f.svc.Conversation(conv)
	if err != nil || c.Exchanges[0].Outcome != Stopped {
		t.Fatalf("closing left %+v, %v", c.Exchanges, err)
	}
	if _, _, err := other.Ask("a late question", "", ""); !errors.Is(err, ErrClosed) {
		t.Fatalf("a closed Ask started a turn: %v", err)
	}
	if ex := f.ask(t, "another fictional question", "", ""); ex.Outcome != Answered {
		t.Fatalf("exchange = %+v", ex)
	}
	if st := beside(f, first).Status(); st.Today != 2 {
		t.Fatalf("two Studios counted %d questions, want 2", st.Today)
	}
}

func TestTwoStudiosShareTheDailyCap(t *testing.T) {
	f := newFixture(t, []Route{haiku}, stubTurn{result: answered(`{"parts":[{"t":"example"}]}`)})
	cfg, err := LoadConfig(f.dir)
	if err != nil {
		t.Fatal(err)
	}
	cfg.Caps.PerDay = 1
	if err := SaveConfig(f.dir, cfg, f.now); err != nil {
		t.Fatal(err)
	}
	other := beside(f, f.engine)
	f.ask(t, "a fictional question", "", "")
	if _, _, err := other.Ask("another fictional question", "", ""); !errors.Is(err, ErrDailyCap) {
		t.Fatalf("a second Studio passed the daily cap: %v", err)
	}
}

func TestReadOnlyStudioGetsNoProposal(t *testing.T) {
	const text = `{"parts":[{"t":"example"}],"prepare":{"kind":"loop","action":"pause","key":"k1"}}`
	for _, readOnly := range []bool{false, true} {
		f := newFixture(t, []Route{haiku}, stubTurn{result: answered(text)})
		f.svc.reader = controllableReader{}
		if readOnly {
			f.svc.WithoutProposals()
		}
		ex := f.ask(t, "pause the example loop", "", "")
		if ex.Outcome != Answered || (ex.Answer.Prepare == nil) != readOnly {
			t.Errorf("read-only %v: %+v", readOnly, ex.Answer)
		}
	}
}
