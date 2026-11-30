package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/state"
)

// laneModelsStatus is what the direct lanes of a BB loop were started with,
// from lane-models.json: counts by provider, model and effort level, each as
// BB reported it in a structured field of the lane's first turn request. It
// is evidence for a person. Nothing reads it to decide anything, and it says
// nothing about a model or effort changed after a lane started.
//
// Availability is recorded, or unavailable with Reason record_unreadable
// when the file cannot be read or is not this build's: the counts are then
// absent. The object is absent for a loop with no record: one that is not a
// BB loop, has had no direct lane, or has not been checked by a build that
// keeps the record.
type laneModelsStatus struct {
	Availability string `json:"availability"`
	Reason       string `json:"reason,omitempty"`
	// CheckedAt is the last check that reconciled the record with a
	// complete listing of direct lanes.
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	// Lanes is the number of direct lanes on record. NotReported counts
	// those whose model BB did not report; they are also the ByModel rows
	// with an empty model.
	Lanes       *int             `json:"lanes,omitempty"`
	NotReported *int             `json:"notReported,omitempty"`
	ByModel     []laneModelCount `json:"byModel,omitempty"`
	// Source names where the values come from, in fixed words.
	Source string `json:"source,omitempty"`
}

// laneModelCount is the lanes started with one provider, model and effort.
// An empty field was not reported.
type laneModelCount struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Lanes    int    `json:"lanes"`
}

const laneModelsSource = "each lane's first turn request, as BB reported it; a later change of model or effort is not seen"

// describeLaneModels turns the record into counts. Rows are ordered by
// count, largest first, then provider, model and effort.
func describeLaneModels(f *state.LaneModels, err error) *laneModelsStatus {
	if err != nil {
		return &laneModelsStatus{Availability: "unavailable", Reason: "record_unreadable"}
	}
	if f == nil {
		return nil
	}
	counts := map[laneModelCount]int{}
	notReported := 0
	for _, l := range f.Lanes {
		counts[laneModelCount{Provider: l.Provider, Model: l.Model, Effort: l.Effort}]++
		if !l.Reported() {
			notReported++
		}
	}
	rows := make([]laneModelCount, 0, len(counts))
	for k, n := range counts {
		k.Lanes = n
		rows = append(rows, k)
	}
	sort.Slice(rows, func(i, j int) bool {
		a, b := rows[i], rows[j]
		switch {
		case a.Lanes != b.Lanes:
			return a.Lanes > b.Lanes
		case a.Provider != b.Provider:
			return a.Provider < b.Provider
		case a.Model != b.Model:
			return a.Model < b.Model
		}
		return a.Effort < b.Effort
	})
	total, at := len(f.Lanes), f.CheckedAt
	return &laneModelsStatus{Availability: "recorded", CheckedAt: &at, Lanes: &total, NotReported: &notReported, ByModel: rows, Source: laneModelsSource}
}

func loadLaneModelsStatus(stateDir string) *laneModelsStatus {
	return describeLaneModels(state.LoadLaneModels(stateDir))
}

// laneModelLabel words one row: provider, model and effort, with "not
// reported" for each that is missing.
func laneModelLabel(c laneModelCount) string {
	or := func(s string) string {
		if s == "" {
			return "not reported"
		}
		return s
	}
	if c.Model == "" && c.Effort == "" {
		return or(c.Provider) + ", model and effort not reported"
	}
	return or(c.Provider) + ", " + "model " + or(c.Model) + ", effort " + or(c.Effort)
}

func printLaneModels(w io.Writer, s *laneModelsStatus) {
	switch {
	case s == nil:
	case s.Availability != "recorded":
		fmt.Fprintf(w, "lanes by model: unavailable; the record (%s) cannot be read or is not this build's; remove it and the next checks read the lanes again\n", state.LaneModelsName)
	case *s.Lanes == 0:
		fmt.Fprintf(w, "lanes by model: no direct lane at the check of %s\n", when(*s.CheckedAt))
	default:
		parts := make([]string, 0, len(s.ByModel))
		for _, c := range s.ByModel {
			parts = append(parts, fmt.Sprintf("%d on %s", c.Lanes, laneModelLabel(c)))
		}
		fmt.Fprintf(w, "lanes by model: %d direct lane(s) on record at the check of %s: %s (from %s)\n", *s.Lanes, when(*s.CheckedAt), strings.Join(parts, "; "), s.Source)
	}
}
