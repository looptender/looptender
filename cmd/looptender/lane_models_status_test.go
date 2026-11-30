package main

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/state"
)

func TestDescribeLaneModels(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	lane := func(provider, model, effort string) state.LaneModel {
		return state.LaneModel{Provider: provider, Model: model, Effort: effort, ReadAt: at}
	}
	for _, c := range []struct {
		name string
		file *state.LaneModels
		err  error
		want string // the status line, "" for none
		rows []laneModelCount
		none int
	}{
		{"no record: nothing shown", nil, nil, "", nil, 0},
		{"a record that cannot be read", nil, errors.New("example"),
			"lanes by model: unavailable; the record (lane-models.json) cannot be read or is not this build's; remove it and the next checks read the lanes again\n", nil, 0},
		{"no direct lane", &state.LaneModels{CheckedAt: at, Lanes: []state.LaneModel{}}, nil, "lanes by model: no direct lane at the check of 2026-11-16T12:00:00Z\n", []laneModelCount{}, 0},
		{"counted by provider, model and effort, largest first", &state.LaneModels{CheckedAt: at, Lanes: []state.LaneModel{
			lane("example-provider", "example-model-small", "low"),
			lane("example-provider", "example-model-large", "medium"),
			lane("example-provider", "example-model-large", "medium"),
			lane("example-provider", "example-model-large", "high"),
			lane("other-provider", "", ""),
			lane("", "", ""),
			lane("example-provider", "example-model-small", ""),
		}}, nil,
			"lanes by model: 7 direct lane(s) on record at the check of 2026-11-16T12:00:00Z: " +
				"2 on example-provider, model example-model-large, effort medium; " +
				"1 on not reported, model and effort not reported; " +
				"1 on example-provider, model example-model-large, effort high; " +
				"1 on example-provider, model example-model-small, effort not reported; " +
				"1 on example-provider, model example-model-small, effort low; " +
				"1 on other-provider, model and effort not reported " +
				"(from each lane's first turn request, as BB reported it; a later change of model or effort is not seen)\n",
			[]laneModelCount{
				{"example-provider", "example-model-large", "medium", 2},
				{"", "", "", 1},
				{"example-provider", "example-model-large", "high", 1},
				{"example-provider", "example-model-small", "", 1},
				{"example-provider", "example-model-small", "low", 1},
				{"other-provider", "", "", 1},
			}, 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := describeLaneModels(c.file, c.err)
			var b strings.Builder
			printLaneModels(&b, s)
			if b.String() != c.want {
				t.Fatalf("line %q", b.String())
			}
			switch {
			case c.want == "":
				if s != nil {
					t.Fatalf("status %+v", s)
				}
			case c.err != nil:
				if s.Availability != "unavailable" || s.Reason != "record_unreadable" || s.Lanes != nil || s.NotReported != nil || s.ByModel != nil || s.CheckedAt != nil {
					t.Fatalf("status %+v", s)
				}
			default:
				if s.Availability != "recorded" || *s.Lanes != len(c.file.Lanes) || *s.NotReported != c.none || len(s.ByModel) != len(c.rows) {
					t.Fatalf("status %+v", s)
				}
				for i, r := range c.rows {
					if s.ByModel[i] != r {
						t.Fatalf("row %d: %+v, want %+v", i, s.ByModel[i], r)
					}
				}
			}
		})
	}
}
