package outcome

import (
	"strings"
	"testing"
	"time"
)

const (
	head   = "1111111111111111111111111111111111111111"
	older  = "2222222222222222222222222222222222222222"
	merge  = "3333333333333333333333333333333333333333"
	build  = "4444444444444444444444444444444444444444"
	other  = "5555555555555555555555555555555555555555"
	repoID = "example-org/example-app"
)

func greenOpen() *PR {
	return &PR{
		Number: 42, State: "OPEN", Head: head,
		Reviews: []Review{{State: "APPROVED", Commit: head}}, ReviewsComplete: true, ThreadsComplete: true,
		Checks: []Check{{Name: "test", Result: CheckPassed}, {Name: "lint", Result: CheckPassed}}, ChecksCommit: head, ChecksComplete: true,
	}
}

func mergedPR() *PR {
	p := greenOpen()
	p.State, p.MergeCommit = "MERGED", merge
	return p
}

func states(r Report) string {
	var b []string
	for _, s := range r.Stages {
		b = append(b, s.State)
	}
	return strings.Join(b, " ")
}

func stage(r Report, name string) Stage {
	for _, s := range r.Stages {
		if s.Stage == name {
			return s
		}
	}
	return Stage{}
}

func TestAssessKeepsEveryStageOnItsOwnEvidence(t *testing.T) {
	at := time.Date(2026, 12, 6, 9, 0, 0, 0, time.UTC)
	installed := &Install{Pointer: "builds/444444444444", Commit: build, ContainsMerge: Contains}
	pass := []Verification{{Commit: build[:12], Result: "pass", At: at, Scope: "smoke on example host"}}
	cases := []struct {
		name  string
		ev    Evidence
		want  string
		check func(*testing.T, Report)
	}{
		{
			// The core rule: a green, approved pull request is not merged,
			// installed or verified.
			name: "green open PR is not merged or installed",
			ev:   Evidence{PR: greenOpen(), Install: installed, Verifications: pass, VerificationGiven: true},
			want: "yes yes yes no no no",
			check: func(t *testing.T, r Report) {
				if l := stage(r, Checked).Label; l != "2/2 passed" {
					t.Errorf("checked label %q", l)
				}
				if l := stage(r, Installed).Label; l != "not merged" {
					t.Errorf("installed label %q", l)
				}
			},
		},
		{
			name: "merged without install evidence is not installed",
			ev:   Evidence{PR: mergedPR()},
			want: "yes yes yes yes unknown unknown",
		},
		{
			name: "merged but the installed build lacks the merge",
			ev:   Evidence{PR: mergedPR(), Install: &Install{Pointer: "builds/444444444444", Commit: build, ContainsMerge: NotContains}},
			want: "yes yes yes yes no no",
		},
		{
			name: "install whose ancestry was not checked stays unknown",
			ev:   Evidence{PR: mergedPR(), Install: &Install{Pointer: "builds/444444444444", Commit: build, ContainsMerge: NotChecked}},
			want: "yes yes yes yes unknown unknown",
		},
		{
			name: "installed without a verification file is not verified",
			ev:   Evidence{PR: mergedPR(), Install: installed},
			want: "yes yes yes yes yes unknown",
		},
		{
			name: "every stage met",
			ev:   Evidence{PR: mergedPR(), Install: installed, Verifications: pass, VerificationGiven: true},
			want: "yes yes yes yes yes yes",
			check: func(t *testing.T, r Report) {
				v := stage(r, Verified)
				if v.Label != "passed 2026-12-06" || v.Scope != "444444444444: smoke on example host" {
					t.Errorf("verified %+v", v)
				}
				if s := stage(r, Installed).Scope; s != build {
					t.Errorf("installed scope %q", s)
				}
			},
		},
		{
			name: "verification of another build does not count",
			ev:   Evidence{PR: mergedPR(), Install: installed, VerificationGiven: true, Verifications: []Verification{{Commit: other, Result: "pass", At: at, Scope: "smoke"}}},
			want: "yes yes yes yes yes no",
		},
		{
			name: "latest record for the build wins",
			ev: Evidence{PR: mergedPR(), Install: installed, VerificationGiven: true, Verifications: []Verification{
				{Commit: build, Result: "pass", At: at, Scope: "smoke"},
				{Commit: build, Result: "fail", At: at.Add(time.Hour), Scope: "smoke"},
			}},
			want: "yes yes yes yes yes no",
		},
		{
			name: "a pass and a fail at the same time is a fail (pass first)",
			ev: Evidence{PR: mergedPR(), Install: installed, VerificationGiven: true, Verifications: []Verification{
				{Commit: build, Result: "pass", At: at, Scope: "smoke"},
				{Commit: build, Result: "fail", At: at, Scope: "smoke"},
			}},
			want: "yes yes yes yes yes no",
		},
		{
			name: "a pass and a fail at the same time is a fail (fail first)",
			ev: Evidence{PR: mergedPR(), Install: installed, VerificationGiven: true, Verifications: []Verification{
				{Commit: build, Result: "fail", At: at, Scope: "smoke"},
				{Commit: build, Result: "pass", At: at, Scope: "smoke"},
			}},
			want: "yes yes yes yes yes no",
		},
		{
			name: "approval on an older head is not review of this head",
			ev: func() Evidence {
				p := greenOpen()
				p.Reviews = []Review{{State: "APPROVED", Commit: older}}
				return Evidence{PR: p}
			}(),
			want: "yes no yes no no no",
		},
		{
			name: "comments alone are not review",
			ev: func() Evidence {
				p := greenOpen()
				p.Reviews = []Review{{State: "COMMENTED", Commit: head}}
				return Evidence{PR: p}
			}(),
			want: "yes no yes no no no",
		},
		{
			name: "an open thread blocks review",
			ev: func() Evidence {
				p := greenOpen()
				p.OpenThreads = 1
				return Evidence{PR: p}
			}(),
			want: "yes no yes no no no",
		},
		{
			name: "a failed check is not checked",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = append(p.Checks, Check{Name: "race", Result: CheckFailed})
				return Evidence{PR: p}
			}(),
			want: "yes yes no no no no",
		},
		{
			name: "a cancelled attempt superseded by a pass is checked",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = append(p.Checks, Check{Name: "test", Result: CheckCancelled})
				return Evidence{PR: p}
			}(),
			want: "yes yes yes no no no",
			check: func(t *testing.T, r Report) {
				if l := stage(r, Checked).Label; l != "2/2 passed" {
					t.Errorf("checked label %q", l)
				}
			},
		},
		{
			name: "a check only cancelled is not checked",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = append(p.Checks, Check{Name: "race", Result: CheckCancelled})
				return Evidence{PR: p}
			}(),
			want: "yes yes no no no no",
		},
		{
			name: "a pass does not excuse a failed attempt",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = append(p.Checks, Check{Name: "test", Result: CheckFailed})
				return Evidence{PR: p}
			}(),
			want: "yes yes no no no no",
		},
		{
			name: "a running check is not checked",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = append(p.Checks, Check{Name: "race", Result: CheckRunning})
				return Evidence{PR: p}
			}(),
			want: "yes yes no no no no",
		},
		{
			name: "no checks reported is unknown, not passed",
			ev: func() Evidence {
				p := greenOpen()
				p.Checks = nil
				return Evidence{PR: p}
			}(),
			want: "yes yes unknown no no no",
		},
		{
			name: "checks on another commit are unknown",
			ev: func() Evidence {
				p := greenOpen()
				p.ChecksCommit = older
				return Evidence{PR: p}
			}(),
			want: "yes yes unknown no no no",
		},
		{
			name: "partial reviews and checks are unknown",
			ev: func() Evidence {
				p := greenOpen()
				p.ReviewsComplete, p.ChecksComplete = false, false
				return Evidence{PR: p}
			}(),
			want: "yes unknown unknown no no no",
		},
		{
			name: "closed unmerged",
			ev: func() Evidence {
				p := greenOpen()
				p.State = "CLOSED"
				return Evidence{PR: p}
			}(),
			want: "yes yes yes no no no",
		},
		{
			name: "github unavailable leaves everything unknown",
			ev:   Evidence{PRProblem: "github unavailable", Install: installed},
			want: "unknown unknown unknown unknown unknown unknown",
		},
		{
			name: "unreadable install is unknown",
			ev:   Evidence{PR: mergedPR(), Install: &Install{Problem: "install pointer unreadable"}},
			want: "yes yes yes yes unknown unknown",
		},
		{
			name: "invalid verification file is unknown",
			ev:   Evidence{PR: mergedPR(), Install: installed, VerificationGiven: true, VerificationProblem: "verification file invalid"},
			want: "yes yes yes yes yes unknown",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.ev.Repo, c.ev.Number = repoID, 42
			r := Assess(c.ev)
			if got := states(r); got != c.want {
				t.Fatalf("states = %q, want %q", got, c.want)
			}
			for i, s := range r.Stages {
				if s.Label == "" || s.Caveat == "" || s.Source == "" {
					t.Errorf("stage %d lacks label, caveat or source: %+v", i, s)
				}
			}
			if c.check != nil {
				c.check(t, r)
			}
		})
	}
}

func TestAssessStageOrder(t *testing.T) {
	r := Assess(Evidence{PR: mergedPR()})
	var names []string
	for _, s := range r.Stages {
		names = append(names, s.Stage)
	}
	if got := strings.Join(names, " "); got != "implemented reviewed checked merged installed verified" {
		t.Fatalf("order %q", got)
	}
}
