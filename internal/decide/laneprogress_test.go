package decide

import (
	"fmt"
	"testing"
	"time"
)

func TestLaneProgress(t *testing.T) {
	for name, c := range map[string]struct {
		prev, cur map[string]string
		want      LaneEvidence
	}{
		"no baseline":                {nil, map[string]string{"a": "active"}, LaneEvidence{}},
		"unchanged":                  {map[string]string{"a": "active"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"empty roster stays empty":   {map[string]string{}, map[string]string{}, LaneEvidence{}},
		"lane started":               {map[string]string{}, map[string]string{"a": "active"}, LaneEvidence{Started: 1}},
		"new idle lane":              {map[string]string{}, map[string]string{"a": "idle"}, LaneEvidence{}},
		"new pending lane":           {map[string]string{}, map[string]string{"a": "pending"}, LaneEvidence{}},
		"new stopping lane":          {map[string]string{}, map[string]string{"a": "stopping"}, LaneEvidence{}},
		"new lane already in error":  {map[string]string{}, map[string]string{"a": "error"}, LaneEvidence{}},
		"turn finished":              {map[string]string{"a": "active"}, map[string]string{"a": "idle"}, LaneEvidence{Finished: 1}},
		"turn failed":                {map[string]string{"a": "active"}, map[string]string{"a": "error"}, LaneEvidence{}},
		"error retried":              {map[string]string{"a": "error"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"idle lane woken":            {map[string]string{"a": "idle"}, map[string]string{"a": "active"}, LaneEvidence{}},
		"stopped by a person":        {map[string]string{"a": "stopping"}, map[string]string{"a": "idle"}, LaneEvidence{}},
		"lane archived":              {map[string]string{"a": "idle"}, map[string]string{}, LaneEvidence{}},
		"lane unarchived":            {map[string]string{"a": LaneGone}, map[string]string{"a": "active"}, LaneEvidence{}},
		"several at once":            {map[string]string{"a": "active", "b": "active"}, map[string]string{"a": "idle", "b": "idle", "c": "active"}, LaneEvidence{Started: 1, Finished: 2}},
		"pending to idle not a turn": {map[string]string{"a": "pending"}, map[string]string{"a": "idle"}, LaneEvidence{}},
	} {
		t.Run(name, func(t *testing.T) {
			if got := LaneProgress(c.prev, c.cur); got != c.want {
				t.Fatalf("got %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestMergeRosterRemembersDepartedLanes(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	gone, ok := MergeRoster(map[string]string{"a": "idle", "b": "active"}, nil, map[string]string{"b": "idle"}, t0)
	if !ok || len(gone) != 1 || !gone["a"].Equal(t0) {
		t.Fatalf("%v %t", gone, ok)
	}
	gone, ok = MergeRoster(map[string]string{"b": "idle"}, gone, map[string]string{"a": "active", "b": "idle"}, t0.Add(time.Hour))
	if !ok || len(gone) != 0 {
		t.Fatalf("a returning lane stayed gone: %v", gone)
	}
	if e := LaneProgress(Known(map[string]string{"b": "idle"}, map[string]time.Time{"a": t0}), map[string]string{"a": "active", "b": "idle"}); e.Counted() {
		t.Fatalf("an unarchived lane counted: %+v", e)
	}
}

func TestMergeRosterPrunesTheOldestGoneLanesToFit(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	gone := map[string]time.Time{}
	for i := 0; i < MaxLaneRoster; i++ {
		gone[fmt.Sprintf("g%03d", i)] = t0.Add(time.Duration(i) * time.Minute)
	}
	cur := map[string]string{"new1": "active", "new2": "idle", "g199": "active"}
	next, ok := MergeRoster(map[string]string{"left": "idle"}, gone, cur, t0.Add(time.Hour*24))
	if !ok || len(next)+len(cur) != MaxLaneRoster {
		t.Fatalf("size %d ok %t", len(next)+len(cur), ok)
	}
	for _, k := range []string{"g000", "g001", "g002"} {
		if _, kept := next[k]; kept {
			t.Fatalf("an oldest gone lane %s was kept", k)
		}
	}
	for _, k := range []string{"left", "g198", "g003"} {
		if _, kept := next[k]; !kept {
			t.Fatalf("%s was dropped", k)
		}
	}
	if _, kept := next["g199"]; kept {
		t.Fatal("a returning lane stayed gone")
	}
	over := map[string]string{}
	for i := 0; i <= MaxLaneRoster; i++ {
		over[fmt.Sprint(i)] = "idle"
	}
	if kept, ok := MergeRoster(nil, gone, over, t0); ok || len(kept) != len(gone) {
		t.Fatalf("an oversized list was merged: %d %t", len(kept), ok)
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

func TestExtendForLanes(t *testing.T) {
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	base := LaneExtension{ChangedAt: t0, EvidenceAt: t0.Add(50 * time.Minute), Now: t0.Add(time.Hour), Timeout: time.Hour, Max: 3}
	for name, c := range map[string]struct {
		mod      func(*LaneExtension)
		want     time.Time
		extended bool
	}{
		"due with newer evidence":  {func(*LaneExtension) {}, t0.Add(50 * time.Minute), true},
		"not due yet":              {func(x *LaneExtension) { x.Now = t0.Add(59 * time.Minute) }, t0, false},
		"evidence before the last": {func(x *LaneExtension) { x.EvidenceAt = t0 }, t0, false},
		"evidence in the future":   {func(x *LaneExtension) { x.EvidenceAt = t0.Add(2 * time.Hour) }, t0, false},
		"extensions spent":         {func(x *LaneExtension) { x.Used = 3 }, t0, false},
		"no timeout":               {func(x *LaneExtension) { x.Timeout = 0 }, t0, false},
		"no evidence":              {func(x *LaneExtension) { x.EvidenceAt = time.Time{} }, t0, false},
		"evidence a timeout old":   {func(x *LaneExtension) { x.Now = t0.Add(2 * time.Hour) }, t0, false},
	} {
		t.Run(name, func(t *testing.T) {
			x := base
			c.mod(&x)
			got, ok := ExtendForLanes(x)
			if !got.Equal(c.want) || ok != c.extended {
				t.Fatalf("got %v %t", got, ok)
			}
		})
	}
}

func TestLaneActivityWithoutGitEndsInAHold(t *testing.T) {
	const timeout, interval, maxExt = time.Hour, 10 * time.Minute, DefaultLaneExtensions
	t0 := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for name, roster := range map[string]func(i int) map[string]string{
		"flapping lane": func(i int) map[string]string {
			if i%3 == 0 {
				return map[string]string{"a": "active"}
			}
			return map[string]string{"a": "idle"}
		},
		"poke and reply": func(i int) map[string]string {
			if i%2 == 1 {
				return map[string]string{"a": "active"}
			}
			return map[string]string{"a": "idle"}
		},
		"self-waking lane": func(i int) map[string]string {
			return map[string]string{"a": []string{"active", "idle"}[i%2], "b": "error"}
		},
		"throwaway spawns": func(i int) map[string]string {
			r := map[string]string{}
			for j := 0; j <= i; j++ {
				r[fmt.Sprint(j)] = "idle"
			}
			r[fmt.Sprint(i)] = "active"
			return r
		},
	} {
		t.Run(name, func(t *testing.T) {
			changed, used := t0, 0
			prev := map[string]string{}
			var gone map[string]time.Time
			var latest time.Time
			for i := 1; i < 24*6; i++ {
				now := t0.Add(time.Duration(i) * interval)
				cur := roster(i)
				if LaneProgress(Known(prev, gone), cur).Counted() {
					latest = now
				}
				gone, _ = MergeRoster(prev, gone, cur, now)
				prev = cur
				next, ok := ExtendForLanes(LaneExtension{ChangedAt: changed, EvidenceAt: latest, Now: now, Timeout: timeout, Used: used, Max: maxExt})
				if ok {
					changed, used = next, used+1
				}
				if !now.Before(changed.Add(timeout)) {
					if limit := t0.Add(time.Duration(maxExt+1) * timeout); now.After(limit) {
						t.Fatalf("held at %v, after the bound %v", now, limit)
					}
					if used != maxExt {
						t.Fatalf("held after %d extensions", used)
					}
					return
				}
			}
			t.Fatal("never held")
		})
	}
}
