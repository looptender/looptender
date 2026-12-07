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
	laneModelReads   = 4
	laneModelTimeout = 3 * time.Second
	laneModelRetry   = time.Hour
)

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
				changed = true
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
