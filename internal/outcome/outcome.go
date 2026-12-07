package outcome

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	Implemented = "implemented"
	Reviewed    = "reviewed"
	Checked     = "checked"
	Merged      = "merged"
	Installed   = "installed"
	Verified    = "verified"
)

const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

const (
	Contains    = "yes"
	NotContains = "no"
	NotChecked  = "unknown"
)

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	prefixRE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

func Commit(s string) bool { return shaRE.MatchString(s) }

func CommitPrefix(s string) bool { return prefixRE.MatchString(s) }

type PR struct {
	Number      int
	State       string
	Draft       bool
	Head        string
	MergeCommit string

	Reviews         []Review
	ReviewsComplete bool
	OpenThreads     int
	ThreadsComplete bool

	Checks         []Check
	ChecksCommit   string
	ChecksComplete bool
}

type Review struct {
	State  string
	Commit string
}

type Check struct {
	Name   string
	Result string
}

const (
	CheckPassed    = "passed"
	CheckFailed    = "failed"
	CheckRunning   = "running"
	CheckCancelled = "cancelled"
)

type Install struct {
	Pointer       string
	Commit        string
	Since         time.Time
	ContainsMerge string
	Problem       string
}

type Verification struct {
	Commit string    `json:"commit"`
	Result string    `json:"result"`
	At     time.Time `json:"at"`
	Scope  string    `json:"scope"`
}

type Evidence struct {
	Repo                string
	Number              int
	PR                  *PR
	PRProblem           string
	Install             *Install
	Verifications       []Verification
	VerificationGiven   bool
	VerificationProblem string
}

type Stage struct {
	Stage  string `json:"stage"`
	State  string `json:"state"`
	Label  string `json:"label"`
	Scope  string `json:"scope,omitempty"`
	Source string `json:"source"`
	Caveat string `json:"caveat"`
}

type Report struct {
	Version int     `json:"version"`
	Repo    string  `json:"repo"`
	PR      int     `json:"pr"`
	Stages  []Stage `json:"stages"`
}

const (
	srcPR      = "github pull request"
	srcReviews = "github reviews"
	srcChecks  = "github checks"
	srcInstall = "install directory"
	srcVerify  = "verification file"
)

const (
	cavImplemented = "A commit exists on the pull request. Says nothing about review, checks or install."
	cavReviewed    = "An approving review on this exact head with no open review threads. Comments alone are not review."
	cavChecked     = "Checks reported on this head, against the base as it was when they ran. Not the merge result, not an install."
	cavMerged      = "The change is on the base branch. Merging installs nothing."
	cavInstalled   = "The install pointer names a build whose commit contains the merge. Does not show that running supervisors, the panel or the plugin restarted onto it."
	cavVerified    = "A recorded check passed on the installed build, in the scope it names. looptender did not run it; it is only as good as the record."
)

func short(s string) string {
	if len(s) > 12 {
		return s[:12]
	}
	return s
}

func Assess(e Evidence) Report {
	r := Report{Version: 1, Repo: e.Repo, PR: e.Number}
	impl, rev, chk, mrg := prStages(e)
	inst := installed(e, mrg)
	ver := verified(e, inst)
	r.Stages = []Stage{impl, rev, chk, mrg, inst, ver}
	return r
}

func prStages(e Evidence) (impl, rev, chk, mrg Stage) {
	impl = Stage{Stage: Implemented, Source: srcPR, Caveat: cavImplemented}
	rev = Stage{Stage: Reviewed, Source: srcReviews, Caveat: cavReviewed}
	chk = Stage{Stage: Checked, Source: srcChecks, Caveat: cavChecked}
	mrg = Stage{Stage: Merged, Source: srcPR, Caveat: cavMerged}
	p := e.PR
	if p == nil {
		label := "github unavailable"
		if e.PRProblem != "" {
			label = e.PRProblem
		}
		for _, s := range []*Stage{&impl, &rev, &chk, &mrg} {
			s.State, s.Label = Unknown, label
		}
		return
	}
	if !Commit(p.Head) {
		for _, s := range []*Stage{&impl, &rev, &chk} {
			s.State, s.Label = Unknown, "no head commit"
		}
	} else {
		impl.State, impl.Label, impl.Scope = Yes, "on head", p.Head
		if p.Draft {
			impl.Label = "draft head"
		}
		rev = reviewed(p, rev)
		chk = checked(p, chk)
	}
	switch p.State {
	case "MERGED":
		if Commit(p.MergeCommit) {
			mrg.State, mrg.Label, mrg.Scope = Yes, "merged", p.MergeCommit
		} else {
			mrg.State, mrg.Label = Unknown, "merged, no merge commit"
		}
	case "OPEN":
		mrg.State, mrg.Label = No, "open"
	case "CLOSED":
		mrg.State, mrg.Label = No, "closed unmerged"
	default:
		mrg.State, mrg.Label = Unknown, "state unknown"
	}
	return
}

func reviewed(p *PR, s Stage) Stage {
	s.Scope = p.Head
	if !p.ReviewsComplete || !p.ThreadsComplete {
		s.State, s.Label = Unknown, "reviews incomplete"
		return s
	}
	onHead, older, changes := 0, 0, 0
	for _, r := range p.Reviews {
		switch r.State {
		case "CHANGES_REQUESTED":
			changes++
		case "APPROVED":
			if r.Commit == p.Head {
				onHead++
			} else {
				older++
			}
		}
	}
	switch {
	case changes > 0:
		s.State, s.Label = No, plural(changes, "change request", "change requests")
	case p.OpenThreads > 0:
		s.State, s.Label = No, plural(p.OpenThreads, "open thread", "open threads")
	case onHead > 0:
		s.State, s.Label = Yes, plural(onHead, "approval", "approvals")
	case older > 0:
		s.State, s.Label = No, "approval on older head"
	default:
		s.State, s.Label = No, "no approval"
	}
	return s
}

func checked(p *PR, s Stage) Stage {
	s.Scope = p.Head
	if !p.ChecksComplete {
		s.State, s.Label = Unknown, "checks incomplete"
		return s
	}
	if p.ChecksCommit != p.Head {
		s.State, s.Label = Unknown, "checks not on head"
		return s
	}
	if len(p.Checks) == 0 {
		s.State, s.Label = Unknown, "no checks reported"
		return s
	}
	type tally struct{ passed, failed, cancelled, running bool }
	byName := map[string]*tally{}
	var names []string
	for _, c := range p.Checks {
		t := byName[c.Name]
		if t == nil {
			t = &tally{}
			byName[c.Name] = t
			names = append(names, c.Name)
		}
		switch c.Result {
		case CheckPassed:
			t.passed = true
		case CheckFailed:
			t.failed = true
		case CheckCancelled:
			t.cancelled = true
		default:
			t.running = true
		}
	}
	passed, failed, running := 0, 0, 0
	for _, name := range names {
		t := byName[name]
		switch {
		case t.failed, t.cancelled && !t.passed && !t.running:
			failed++
		case t.running:
			running++
		default:
			passed++
		}
	}
	n := len(names)
	switch {
	case failed > 0:
		s.State, s.Label = No, ratio(failed, n, "failed")
	case running > 0:
		s.State, s.Label = No, ratio(running, n, "running")
	default:
		s.State, s.Label = Yes, ratio(passed, n, "passed")
	}
	return s
}

func installed(e Evidence, mrg Stage) Stage {
	s := Stage{Stage: Installed, Source: srcInstall, Caveat: cavInstalled}
	switch mrg.State {
	case No:
		s.State, s.Label = No, "not merged"
		return s
	case Unknown:
		s.State, s.Label = Unknown, "merge unknown"
		return s
	}
	in := e.Install
	if in == nil {
		s.State, s.Label = Unknown, "no install evidence"
		return s
	}
	if in.Problem != "" {
		s.State, s.Label = Unknown, in.Problem
		return s
	}
	s.Scope = in.Commit
	build := in.Pointer
	if build == "" {
		build = short(in.Commit)
	}
	switch in.ContainsMerge {
	case Contains:
		s.State, s.Label = Yes, "in "+build
	case NotContains:
		s.State, s.Label = No, "not in "+build
	default:
		s.State, s.Label = Unknown, "ancestry not checked"
	}
	return s
}

func samePrefix(a, b string) bool {
	if !CommitPrefix(a) || !CommitPrefix(b) {
		return false
	}
	if len(a) > len(b) {
		a, b = b, a
	}
	return strings.HasPrefix(b, a)
}

func verified(e Evidence, inst Stage) Stage {
	s := Stage{Stage: Verified, Source: srcVerify, Caveat: cavVerified}
	switch inst.State {
	case No:
		s.State, s.Label = No, "not installed"
		return s
	case Unknown:
		s.State, s.Label = Unknown, "install unknown"
		return s
	}
	if e.VerificationProblem != "" {
		s.State, s.Label = Unknown, e.VerificationProblem
		return s
	}
	if !e.VerificationGiven {
		s.State, s.Label = Unknown, "no verification file"
		return s
	}
	var latest *Verification
	other := false
	for i := range e.Verifications {
		v := &e.Verifications[i]
		if !samePrefix(v.Commit, inst.Scope) {
			other = true
			continue
		}
		if latest == nil || v.At.After(latest.At) || (v.At.Equal(latest.At) && v.Result != "pass") {
			latest = v
		}
	}
	switch {
	case latest != nil && latest.Result == "pass":
		s.State, s.Label, s.Scope = Yes, "passed "+latest.At.UTC().Format("2006-01-02"), short(inst.Scope)+": "+latest.Scope
	case latest != nil:
		s.State, s.Label, s.Scope = No, "failed "+latest.At.UTC().Format("2006-01-02"), short(inst.Scope)+": "+latest.Scope
	case other:
		s.State, s.Label = No, "other build verified"
	default:
		s.State, s.Label = No, "no record for build"
	}
	return s
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return itoa(n) + " " + many
}

func ratio(n, of int, what string) string { return itoa(n) + "/" + itoa(of) + " " + what }

func itoa(n int) string { return strconv.Itoa(n) }
