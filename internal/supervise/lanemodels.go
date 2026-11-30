package supervise

import (
	"context"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/state"
)

const (
	// laneModelReads is the most lanes one check reads, so a loop with many
	// lanes fills its record over several checks and no check is held up.
	laneModelReads = 4
	// laneModelTimeout bounds each read.
	laneModelTimeout = 3 * time.Second
	// laneModelRetry is how long a lane whose model was not reported is left
	// before it is read again: its first turn request may not have been
	// written when it was first seen.
	laneModelRetry = time.Hour
)

// laneModelsDue says which of the direct lanes (hashed key to ID) a check
// reads now, given the record (nil when there is none): those with no entry,
// then those whose model was not reported and were last read at least
// laneModelRetry ago, in key order within each group, at most limit. A clock
// set back never makes a recorded lane due. It is a pure function.
func laneModelsDue(direct map[string]string, rec map[string]state.LaneModel, now time.Time, limit int) []string {
	var unseen, retry []string
	for key := range direct {
		l, ok := rec[key]
		switch {
		case !ok:
			unseen = append(unseen, key)
		case !l.Reported() && now.Sub(l.ReadAt) >= laneModelRetry:
			retry = append(retry, key)
		}
	}
	sort.Strings(unseen)
	sort.Strings(retry)
	due := append(unseen, retry...)
	if len(due) > limit {
		due = due[:limit]
	}
	return due
}

// readLaneModels keeps state.LaneModelsName: what each direct lane of the
// observed target was started with. It is off unless the target has
// bb.children.record_models set: without it no lane's log is read and no
// record is kept or changed. It runs after the decision and the
// action, so it can change neither, within what is left of the check's time,
// and reads nothing in a dry run. Only a complete, verified listing is used:
// entries of lanes no longer listed are dropped then, and never on an
// incomplete one. A record that cannot be read is left as it is. A lane
// whose read fails or runs out of time is recorded as not reported, so it is
// counted and waits laneModelRetry like any lane with no model. When the
// check has too little time left, no lane is read and the rest wait for a
// later check. Nothing here is read by a decision.
func (t *tick) readLaneModels(a adapter.Adapter, target string, obs decide.Observation) {
	r, ok := a.(adapter.LaneModelReader)
	dc := obs.DirectChildren
	if _, agent := t.resolve(target); !agent.BB.RecordLaneModels() {
		return
	}
	if !ok || t.opts.DryRun || dc == nil || !dc.Complete || obs.ChildrenUnverified || t.st.Target() != target || len(dc.States) > state.MaxLaneModels {
		return
	}
	file, err := state.LoadLaneModels(t.loop.StateDir)
	if err != nil {
		return
	}
	direct := make(map[string]string, len(dc.States))
	for id := range dc.States {
		direct[decide.ChildHashes([]string{id})[0]] = id
	}
	rec := map[string]state.LaneModel{}
	changed := false
	if file != nil {
		for _, l := range file.Lanes {
			if _, listed := direct[l.Key]; listed {
				rec[l.Key] = l
			} else {
				changed = true // the lane is no longer a direct lane
			}
		}
	}
	for _, key := range laneModelsDue(direct, rec, t.now, laneModelReads) {
		limit := min(laneModelTimeout, t.left()-minReportTime)
		if limit < minContextTime {
			break
		}
		ctx, cancel := context.WithTimeout(t.ctx, limit)
		got, err := r.ReadLaneModel(ctx, direct[key])
		cancel()
		if err != nil {
			// Not reported, with its read time: it is counted, and read
			// again only after laneModelRetry, not at every check.
			got.Model, got.Effort = "", ""
		}
		rec[key] = state.LaneModel{Key: key, Provider: got.Provider, Model: got.Model, Effort: got.Effort, ReadAt: t.now}
		changed = true
	}
	if !changed {
		return
	}
	lanes := make([]state.LaneModel, 0, len(rec))
	for _, l := range rec {
		lanes = append(lanes, l)
	}
	if err := state.SaveLaneModels(t.loop.StateDir, t.now, lanes); err != nil {
		t.warn("the record of lane models could not be saved: %v", err)
	}
}
