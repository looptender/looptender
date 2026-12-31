package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) recordFormatChanges(a adapter.Adapter, agent config.Agent) {
	reader, ok := a.(adapter.UnrecognizedShapeReader)
	if t.opts.DryRun || !ok {
		return
	}
	var changed []state.UnrecognizedShapeObservation
	for _, s := range reader.UnrecognizedShapes() {
		if s.Kind == adapter.ShapeField || s.Kind == adapter.ShapeEventType {
			changed = append(changed, state.UnrecognizedShapeObservation{Source: s.Source, Kind: s.Kind, Key: s.Key})
		}
	}
	if len(changed) == 0 {
		return
	}
	rec, err := state.LoadFormatChanges(t.loop.StateDir)
	if err != nil {
		t.warn("the record of changes in an app's format could not be read, so this one is not recorded: %v", err)
		return
	}
	if !rec.Due(agent.Adapter, changed, t.now) {
		return
	}
	rec.Record(agent.Adapter, t.appVersion(agent), changed, t.now)
	if err := state.SaveFormatChanges(t.loop.StateDir, rec); err != nil {
		t.warn("a change in an app's format could not be recorded: %v", err)
	}
}
