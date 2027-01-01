package supervise

import (
	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func (t *tick) recordFormatChanges(a adapter.Adapter, agent config.Agent, target string) {
	reader, ok := a.(adapter.UnrecognizedShapeReader)
	if t.opts.DryRun || !ok {
		return
	}
	var changed []state.UnrecognizedShapeObservation
	for _, s := range adapter.FormatShapes(reader.UnrecognizedShapes()) {
		changed = append(changed, state.UnrecognizedShapeObservation{Source: s.Source, Kind: s.Kind, Key: s.Key})
	}
	if len(changed) == 0 {
		return
	}
	rec, err := state.LoadFormatChanges(t.loop.StateDir)
	if err != nil {
		t.warn("the record of changes in an app's format could not be read, so this one is not recorded: %v", err)
		return
	}
	turn := settledTurnID(a)
	if turn != "" {
		turn = errorTurnKey(target + "\x00" + turn)
	}
	due := rec.Due(agent.Adapter, changed, t.now)
	if rec.Judged(turn) || turn == "" && !due {
		return
	}
	rec.Judge(turn)
	if due {
		rec.Record(agent.Adapter, "", changed, t.now)
	}
	if err := state.SaveFormatChanges(t.loop.StateDir, rec); err != nil {
		t.warn("a change in an app's format could not be recorded: %v", err)
		return
	}
	if !due || !rec.SetVersion(agent.Adapter, t.appVersion(agent), changed, t.now) {
		return
	}
	if err := state.SaveFormatChanges(t.loop.StateDir, rec); err != nil {
		t.warn("the app's version could not be recorded with a change in its format: %v", err)
	}
}
