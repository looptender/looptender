package main

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/state"
)

type laneModelsStatus struct {
	Availability string           `json:"availability"`
	Reason       string           `json:"reason,omitempty"`
	CheckedAt    *time.Time       `json:"checkedAt,omitempty"`
	Lanes        *int             `json:"lanes,omitempty"`
	NotReported  *int             `json:"notReported,omitempty"`
	ByModel      []laneModelCount `json:"byModel,omitempty"`
	Source       string           `json:"source,omitempty"`
}

type laneModelCount struct {
	Provider string `json:"provider"`
	Model    string `json:"model"`
	Effort   string `json:"effort"`
	Lanes    int    `json:"lanes"`
}

const laneModelsSource = "each lane's first turn request, as BB reported it; a later change of model or effort is not seen"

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
