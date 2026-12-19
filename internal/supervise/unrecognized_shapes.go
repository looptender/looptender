package supervise

import (
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) recordUnrecognizedShapes(a adapter.Adapter, target string, obs decide.Observation, stopRequested bool) {
	if t.opts.DryRun || stopRequested || t.st.Target() != target {
		return
	}
	if obs.State != decide.Idle && obs.State != decide.Error {
		return
	}
	reader, ok := a.(adapter.UnrecognizedShapeReader)
	if !ok {
		return
	}
	raw := reader.UnrecognizedShapes()
	if len(raw) == 0 {
		return
	}
	var turnID string
	switch {
	case settledTurnID(a) != "":
		turnID = "turn:" + settledTurnID(a)
	case !obs.TurnCompletedAt.IsZero():
		turnID = "completed:" + obs.TurnCompletedAt.UTC().Format(time.RFC3339Nano)
	case t.st.LastState == string(decide.Active) || t.st.LastState == "":
		turnID = "settled:" + t.now.UTC().Format(time.RFC3339Nano)
	default:
		return
	}
	shapes := make([]state.UnrecognizedShapeObservation, len(raw))
	for i, s := range raw {
		shapes[i] = state.UnrecognizedShapeObservation{
			Source: s.Source,
			Kind:   s.Kind,
			Key:    s.Key,
		}
	}
	if err := state.RecordUnrecognizedShapes(t.loop.StateDir, t.now, target, turnID, shapes); err != nil {
		t.warn("unrecognized shapes could not be recorded: %v", err)
	}
}
