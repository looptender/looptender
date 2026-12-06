// Package outcome says how far one pull request's change has travelled:
// implemented, reviewed, checked, merged, installed and verified. Each stage
// is judged only from its own evidence and names the commit it applies to.
// No stage implies another: a green pull request is not merged, a merge is not
// installed, and an install is not verified.
//
// Assess is a pure function. Reading GitHub, an install directory, git and a
// verification file happens in the command layer, which hands the results in.
package outcome

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

// Stages, in delivery order.
const (
	Implemented = "implemented"
	Reviewed    = "reviewed"
	Checked     = "checked"
	Merged      = "merged"
	Installed   = "installed"
	Verified    = "verified"
)

// Stage states. Unknown means the evidence was missing or could not be read;
// it is never treated as yes or as no.
const (
	Yes     = "yes"
	No      = "no"
	Unknown = "unknown"
)

// Ancestry answers whether the installed build contains the merge commit.
const (
	Contains    = "yes"
	NotContains = "no"
	NotChecked  = "unknown"
)

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40}$`)
	prefixRE = regexp.MustCompile(`^[0-9a-f]{7,40}$`)
)

// Commit reports whether s is a full lower-case commit id.
func Commit(s string) bool { return shaRE.MatchString(s) }

// CommitPrefix reports whether s is an abbreviated or full commit id.
func CommitPrefix(s string) bool { return prefixRE.MatchString(s) }

// PR is the GitHub evidence for one pull request.
type PR struct {
	Number      int
	State       string // OPEN, CLOSED or MERGED
	Draft       bool
	Head        string
	MergeCommit string

	// Latest review state per reviewer, with the commit each was given on.
	Reviews         []Review
	ReviewsComplete bool
	OpenThreads     int
	ThreadsComplete bool

	// Checks reported on ChecksCommit (the head when read).
	Checks         []Check
	ChecksCommit   string
	ChecksComplete bool
}

type Review struct {
	State  string // APPROVED, CHANGES_REQUESTED, COMMENTED, DISMISSED, PENDING
	Commit string
}

type Check struct {
	Name   string
	Result string // passed, failed or running
}

// Check results.
const (
	CheckPassed  = "passed"
	CheckFailed  = "failed"
	CheckRunning = "running"
	// CheckCancelled is a cancelled attempt. It counts against the stage
	// only when no attempt of the same check passed on the same commit,
	// as when a newer run supersedes it.
	CheckCancelled = "cancelled"
)

// Install is what an install directory says is installed.
type Install struct {
	Pointer string // the build the install pointer names, e.g. builds/1a2b3c4d5e6f
	Commit  string // that build's commit, full when the switch log names it, else the pointer's prefix
	Since   time.Time
	// ContainsMerge is the answer of an ancestry check of the merge commit
	// against Commit: Contains, NotContains or NotChecked.
	ContainsMerge string
	Problem       string // set when the directory could not be read as an install
}

// Verification is one recorded check of a build, written by whoever ran it.
type Verification struct {
	Commit string    `json:"commit"`
	Result string    `json:"result"` // pass or fail
	At     time.Time `json:"at"`
	Scope  string    `json:"scope"`
}

// Evidence is everything Assess judges from. A nil PR or Install means that
// evidence was not available; PRProblem and the Problem fields say why.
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

// Stage is the judgement of one stage. Label is a short dashboard label;
// Scope names the full commit, or for verified the build and the record's
// own scope, it applies to; Caveat says what it does not
// show, for a tooltip.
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

// Assess judges every stage from its own evidence.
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
		// An empty list is not proof that nothing is required.
		s.State, s.Label = Unknown, "no checks reported"
		return s
	}
	// One verdict per check name: a failure anywhere fails it, a pass
	// excuses only cancelled attempts, and anything else is running.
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

// samePrefix reports whether two commit ids name the same commit, allowing
// either to be abbreviated to at least seven characters.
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
		// On a tie, a fail wins, so file order never changes the answer.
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
