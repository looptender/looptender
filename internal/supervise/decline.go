package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/prompt"
)

func tellsTurnEnd(a adapter.Adapter) bool {
	r, ok := a.(adapter.TurnEndTeller)
	return ok && r.TellsTurnEnd()
}

func (t *tick) personResumed() time.Time {
	j, err := incident.Load(t.loop.StateDir)
	if err != nil {
		return time.Time{}
	}
	return j.LastPersonResume()
}

func (t *tick) personSteppedIn() time.Time {
	at := prompt.AwaySince(t.loop)
	if resumed := t.personResumed(); resumed.After(at) {
		return resumed
	}
	return at
}
