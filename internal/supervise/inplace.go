package supervise

import (
	"errors"
	"fmt"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func (t *tick) inPlaceMove(to config.Agent) bool {
	own := t.loop.Agent
	if to.Adapter != "bb" || to.BB == nil || to.BB.Thread == "" || own.Adapter != "bb" || own.BB == nil || to.BB.Thread != own.BB.Thread {
		return false
	}
	if to.BB.SwitchInPlace || t.fb == nil {
		return to.BB.SwitchInPlace
	}
	for _, c := range t.fb.Candidates {
		if c.SwitchesInPlace() && c.BB.Thread == to.BB.Thread {
			return true
		}
	}
	return false
}

func setsModel(a config.Agent) bool {
	return a.Adapter == "bb" && a.BB != nil && (a.BB.Model != "" || a.BB.Reasoning != "")
}

func (t *tick) unsentBrief(from, to config.Agent, switched, onRoute bool, err error) decide.UnsentHold {
	if errors.Is(err, adapter.ErrSendUnconfirmed) {
		return decide.UnsentUnknown
	}
	if to.Adapter != "bb" || to.BB == nil || to.BB.Thread == "" {
		return decide.UnsentNoHold
	}
	own := t.loop.Agent
	return decide.HoldUnsentBrief(decide.UnsentBrief{
		SameThread: from.Adapter == "bb" && from.BB != nil && from.BB.Thread == to.BB.Thread,
		OwnThread:  own.Adapter == "bb" && own.BB != nil && own.BB.Thread == to.BB.Thread,
		Switched:   switched,
		OnRoute:    onRoute,
	})
}

func (t *tick) switchInPlace(a adapter.Adapter, to config.Agent) decide.InPlaceVerdict {
	s, ok := a.(adapter.InPlaceSwitcher)
	if !ok {
		return decide.InPlaceUnreadable
	}
	return s.SwitchInPlace(t.ctx, decide.InPlaceWant{Provider: to.Provider, Model: to.BB.Model, Reasoning: to.BB.Reasoning})
}

func (t *tick) inPlaceHoldReason() string {
	remedy := fmt.Sprintf("Nothing is retried. Check the thread in BB: to continue on %s, run `looptender retarget %s` and then `looptender resume`; to stay on %s, set the thread's model back in BB and run `looptender resume`",
		t.inPlaceHold, t.inPlaceHold, t.st.Target())
	switch t.inPlaceUnsent {
	case decide.UnsentUnknown:
		return fmt.Sprintf("The brief to %s may have started there: its agent was launched and the start could not be confirmed. Nothing is retried and no other route is tried. "+
			"Check %s's target directory: to continue on %s, run `looptender retarget %s` and then `looptender resume`; otherwise stop that turn and run `looptender resume`, and the loop stays on %s",
			t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target())
	case decide.UnsentSwitched:
		return fmt.Sprintf("looptender switched the thread of %s to its model and reasoning level, and the brief to %s could not be sent, so that thread now runs %s's model while the loop stays on %s. ",
			t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target()) + remedy
	case decide.UnsentAlreadyOn:
		return fmt.Sprintf("The thread of %s was already on its model and reasoning level, and the brief to %s could not be sent, so that thread runs %s's model while the loop stays on %s. ",
			t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target()) + remedy
	}
	return fmt.Sprintf("looptender asked BB to switch this loop's thread to the model and reasoning level of %s in place, and the thread's execution options did not confirm it. Nothing was sent and nothing is retried. "+
		"Check the thread's model in BB: if it is on %s's model, run `looptender retarget %s` and then `looptender resume`; otherwise run `looptender resume`, and the loop stays on %s",
		t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target())
}
