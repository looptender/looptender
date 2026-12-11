package decide

import "testing"

func TestLaneProgress(t *testing.T) {
	for name, c := range map[string]struct {
		prev, cur map[string]string
		want      LaneEvidence
	}{
		"no baseline":                {nil, map[string]string{"a": "active"}, LaneEvidence{}},
		"unchanged":                  {map[string]string{"a": "active"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"empty roster stays empty":   {map[string]string{}, map[string]string{}, LaneEvidence{}},
		"lane started":               {map[string]string{}, map[string]string{"a": "active"}, LaneEvidence{Started: 1}},
		"lane started and finished":  {map[string]string{}, map[string]string{"a": "idle"}, LaneEvidence{Started: 1}},
		"new lane already in error":  {map[string]string{}, map[string]string{"a": "error"}, LaneEvidence{}},
		"turn finished":              {map[string]string{"a": "active"}, map[string]string{"a": "idle"}, LaneEvidence{Finished: 1}},
		"turn failed":                {map[string]string{"a": "active"}, map[string]string{"a": "error"}, LaneEvidence{}},
		"error retried":              {map[string]string{"a": "error"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"idle lane woken":            {map[string]string{"a": "idle"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"stopped by a person":        {map[string]string{"a": "stopping"}, map[string]string{"a": "idle"}, LaneEvidence{}},
		"lane archived":              {map[string]string{"a": "idle"}, map[string]string{}, LaneEvidence{}},
		"several at once":            {map[string]string{"a": "active", "b": "active"}, map[string]string{"a": "idle", "b": "idle", "c": "pending"}, LaneEvidence{Started: 1, Finished: 2}},
		"pending to idle not a turn": {map[string]string{"a": "pending"}, map[string]string{"a": "idle"}, LaneEvidence{}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := LaneProgress(c.prev, c.cur); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestLaneEvidenceKind(t *testing.T) {
	for _, c := range []struct {
		e    LaneEvidence
		want string
	}{
		{LaneEvidence{}, ""},
		{LaneEvidence{Started: 2}, LaneStarted},
		{LaneEvidence{Finished: 1}, LaneFinished},
		{LaneEvidence{Started: 1, Finished: 1}, LaneFinished},
	} {
		if got := c.e.Kind(); got != c.want || c.e.Counted() != (c.want != "") {
			t.Fatalf("%+v: kind %q counted %t", c.e, got, c.e.Counted())
		}
	}
}

func TestLaneRoster(t *testing.T) {
	if _, ok := LaneRoster(nil); ok {
		t.Fatal("nil roster verified")
	}
	if _, ok := LaneRoster(&DirectChildren{States: map[string]ChildState{"thr_lane1": {Execution: "idle"}}}); ok {
		t.Fatal("incomplete roster verified")
	}
	r, ok := LaneRoster(&DirectChildren{Complete: true, States: map[string]ChildState{"thr_lane1": {Execution: "active"}}})
	if !ok || len(r) != 1 {
		t.Fatalf("roster %v %t", r, ok)
	}
	for k, v := range r {
		if k == "thr_lane1" || v != "active" {
			t.Fatalf("roster kept the raw id or lost the state: %v", r)
		}
	}
}
