package supervise

import (
	"fmt"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func inPlaceMove(from, to config.Agent) bool {
	return from.Adapter == "bb" && to.Adapter == "bb" && from.BB != nil && to.BB != nil &&
		from.BB.Thread != "" && from.BB.Thread == to.BB.Thread && (from.BB.SwitchInPlace || to.BB.SwitchInPlace)
}

func (t *tick) switchInPlace(a adapter.Adapter, to config.Agent) decide.InPlaceVerdict {
	s, ok := a.(adapter.InPlaceSwitcher)
	if !ok {
		return decide.InPlaceUnreadable
	}
	return s.SwitchInPlace(t.ctx, decide.InPlaceWant{Provider: to.Provider, Model: to.BB.Model, Reasoning: to.BB.Reasoning})
}

func (t *tick) inPlaceHoldReason() string {
	return fmt.Sprintf("looptender asked BB to switch this loop's thread to the model and reasoning level of %s in place, and the thread's execution options did not confirm it. Nothing was sent and nothing is retried. "+
		"Check the thread's model in BB: if it is on %s's model, run `looptender retarget %s` and then `looptender resume`; otherwise run `looptender resume`, and the loop stays on %s",
		t.inPlaceHold, t.inPlaceHold, t.inPlaceHold, t.st.Target())
}
