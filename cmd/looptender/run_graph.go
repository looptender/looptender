package main

import (
	"time"

	"github.com/looptender/looptender/internal/control"
	rd "github.com/looptender/looptender/internal/rundiscovery"
	"github.com/looptender/looptender/internal/rungraph"
)

func recordRunBoundary(dir, operation string, routine ...rd.RoutineRef) {
	id, err := rungraph.NewID("run_")
	if err != nil {
		return
	}
	var supplied rd.RoutineRef
	if len(routine) > 0 {
		supplied = routine[0]
	}
	now := time.Now().UTC()
	_ = rungraph.Update(dir, now, func(g *rungraph.Graph) (bool, error) {
		f, err := control.Load(dir)
		if err != nil {
			return false, nil
		}
		changed, err := g.Sync(rungraph.Boundary{Gate: rungraph.GateOf(f), Operation: operation, At: now, NewRunID: id, Routine: supplied})
		if err != nil || supplied == (rd.RoutineRef{}) {
			return changed, err
		}
		triggered, err := g.Trigger(supplied, now)
		return changed || triggered, err
	})
}

func recordRegistration(stateDir, id string) {
	now := time.Now().UTC()
	_ = rungraph.Update(stateDir, now, func(g *rungraph.Graph) (bool, error) {
		return g.Register(id, rungraph.SourceRegistered, now)
	})
}

func recordRegistrationInExistingGraph(stateDir, id string) {
	now := time.Now().UTC()
	_ = rungraph.UpdateExisting(stateDir, now, func(g *rungraph.Graph) (bool, error) {
		return g.Register(id, rungraph.SourceRegistryAdd, now)
	})
}
