package supervise

import (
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

func sameThreadModel(from, to config.Agent) bool {
	return from.Adapter == "bb" && to.Adapter == "bb" && from.BB != nil && to.BB != nil && from.BB.Thread != "" &&
		from.BB.Thread == to.BB.Thread && (to.BB.Model != "" || to.BB.Reasoning != "")
}

func (t *tick) switchInPlace(a adapter.Adapter, to config.Agent) decide.InPlaceVerdict {
	s, ok := a.(adapter.InPlaceSwitcher)
	if !ok {
		return decide.InPlaceUnreadable
	}
	return s.SwitchInPlace(t.ctx, decide.InPlaceWant{Provider: to.Provider, Model: to.BB.Model, Reasoning: to.BB.Reasoning})
}

func (t *tick) inPlaceHoldReason() string {
	if t.inPlaceUnsent {
		return fmt.Sprintf("looptender switched this loop's thread to the model and reasoning level of %s, and the brief to %s could not be sent, so the thread now runs %s's model while the loop stays on %s. Nothing is retried. "+
			"Check the thread in BB: to continue on %s, run `looptender retarget %s` and then `looptender resume`; to stay on %s, set the thread's model back in BB and run `looptender resume`",
			t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target(), t.inPlaceHold, t.inPlaceHold, t.st.Target())
	}
	return fmt.Sprintf("looptender asked BB to switch this loop's thread to the model and reasoning level of %s in place, and the thread's execution options did not confirm it. Nothing was sent and nothing is retried. "+
		"Check the thread's model in BB: if it is on %s's model, run `looptender retarget %s` and then `looptender resume`; otherwise run `looptender resume`, and the loop stays on %s",
		t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target())
}
