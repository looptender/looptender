package laneoverhead

import "testing"

func boundWork() (Bindings, map[string]Owner) {
	parallel := false
	accepted := "accepted"
	return Bindings{
		Version: 1, Workload: "workload-1", From: at(0), To: at(30),
		Assignments: []Alias{{"docs", "task-1"}},
		Lanes:       []Alias{{"thr_example_docs", "lane-1"}, {"thr_example_review", "lane-2"}},
		Attempts: []AttemptBinding{
			{ID: "attempt-1", Assignment: "task-1", Revision: 2, Lane: "lane-1", Kind: "work", DeclaredParallel: &parallel, Started: at(0), Ended: at(5), Tokens: &AttemptCounters{Evidence: "usage-1", Input: n(0)}},
			{ID: "attempt-2", Assignment: "task-1", Revision: 2, Lane: "lane-1", Kind: "work", DeclaredParallel: &parallel, Started: at(5), Ended: at(10), RetryOf: "attempt-1"},
			{ID: "attempt-3", Assignment: "task-1", Revision: 2, Lane: "lane-2", Kind: "review", Started: at(10), Ended: at(12), Outcome: &accepted},
		},
	}, map[string]Owner{"docs": {Lane: "thr_example_docs", Revision: 2, Since: at(0)}}
}

func TestBoundExport(t *testing.T) {
	b, owners := boundWork()
	x, err := BuildExport(b, owners)
	if err != nil {
		t.Fatal(err)
	}
	r := Attribute(x)
	a := x.Attempts[0]
	if a.Tokens.Input == nil || *a.Tokens.Input != 0 || a.Tokens.Output != nil || a.Outcome != "unknown" || r.CategoryOf("attempt-2") != UnresolvedRetry || r.Assignments[0].AttemptsWithTokens != 0 || r.Assignments[0].AcceptedBy != "review" {
		t.Fatalf("incomplete evidence or review lost: %+v %+v", a, r)
	}
	b.Attempts[1].RetryOf = ""
	b.Attempts[1].Lane = "lane-2"
	parallel := true
	b.Attempts[1].DeclaredParallel = &parallel
	x, err = BuildExport(b, owners)
	if err != nil || Attribute(x).CategoryOf("attempt-2") != DeclaredParallel {
		t.Fatalf("parallel work: %v %+v", err, x)
	}
}

func TestBoundExportRefusals(t *testing.T) {
	for name, change := range map[string]func(*Bindings){
		"private workload": func(b *Bindings) { b.Workload = "private prompt" },
		"raw thread":       func(b *Bindings) { b.Lanes[1].Alias = "thr_example_review"; b.Attempts[2].Lane = b.Lanes[1].Alias },
		"raw assignment": func(b *Bindings) {
			b.Assignments[0].Alias = "docs"
			for i := range b.Attempts {
				b.Attempts[i].Assignment = "docs"
			}
		},
		"private attempt":     func(b *Bindings) { b.Attempts[2].ID = "private" },
		"unknown owner":       func(b *Bindings) { b.Lanes[0].ID = "thr_example_other" },
		"unknown worker":      func(b *Bindings) { b.Attempts[2].Lane = "lane-3" },
		"unknown task":        func(b *Bindings) { b.Attempts[2].Assignment = "task-2" },
		"two aliases":         func(b *Bindings) { b.Lanes[1].ID = b.Lanes[0].ID },
		"two identities":      func(b *Bindings) { b.Lanes = append(b.Lanes, Alias{"thr_example_more", "lane-2"}) },
		"stale revision":      func(b *Bindings) { b.Attempts[2].Revision = 1 },
		"duplicate attempt":   func(b *Bindings) { b.Attempts[2].ID = "attempt-2" },
		"missing parallel":    func(b *Bindings) { b.Attempts[0].DeclaredParallel = nil },
		"missing time":        func(b *Bindings) { b.Attempts[0].Started = Bindings{}.From },
		"outside period":      func(b *Bindings) { b.To = at(11) },
		"overlap":             func(b *Bindings) { b.Attempts[1].RetryOf = ""; b.Attempts[1].Started = at(4) },
		"retry before parent": func(b *Bindings) { b.Attempts[0].Started, b.Attempts[0].Ended = at(10), at(11) },
		"cross lane retry":    func(b *Bindings) { b.Attempts[1].Lane = "lane-2" },
		"non-work retry":      func(b *Bindings) { b.Attempts[1].Kind = "handoff" },
		"retry twice": func(b *Bindings) {
			a := b.Attempts[1]
			a.ID = "attempt-4"
			a.Started, a.Ended = at(15), at(20)
			b.Attempts = append(b.Attempts, a)
		},
		"counter reuse":     func(b *Bindings) { b.Attempts[2].Tokens = b.Attempts[0].Tokens },
		"unbound counter":   func(b *Bindings) { b.Attempts[0].Tokens.Evidence = "" },
		"negative counter":  func(b *Bindings) { b.Attempts[0].Tokens.Output = n(-1) },
		"too many attempts": func(b *Bindings) { b.Attempts = make([]AttemptBinding, MaxAttempts+1) },
	} {
		t.Run(name, func(t *testing.T) {
			b, owners := boundWork()
			change(&b)
			if x, err := BuildExport(b, owners); err == nil || x.Version != 0 || len(x.Attempts) != 0 {
				t.Fatal("invalid bindings yielded an export")
			}
		})
	}
}
