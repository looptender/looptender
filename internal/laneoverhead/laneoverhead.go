// Package laneoverhead attributes recorded lane tokens to structured
// categories: redundant retries, duplicate assignments, and lane startup,
// review and handoff overhead. It reads only a coordinator-supplied export of
// attempt, assignment/revision and ownership fields; it never reads
// transcript text, and it never turns an attribution into a saving. Where the
// structured evidence cannot tell duplicated work from useful parallel work,
// or a retry from a necessary one, the attempt stays unresolved.
package laneoverhead

import (
	"fmt"
	"regexp"
	"sort"
	"time"
)

// MaxAttempts bounds one export.
const MaxAttempts = 500

// Categories, in report order.
const (
	Work                 = "work"
	DeclaredParallel     = "declared parallel work"
	Retry                = "retry after a rejected or failed attempt"
	RedundantRetry       = "redundant retry of accepted work"
	RedundantAfterAccept = "repeated work after acceptance"
	DuplicateAssignment  = "duplicate assignment"
	UnresolvedRetry      = "unresolved: retry after an unknown outcome"
	UnresolvedOwnership  = "unresolved: ownership not recorded"
	Startup              = "lane startup"
	Review               = "review"
	Handoff              = "handoff"
)

var categoryOrder = []string{Work, DeclaredParallel, Retry, RedundantRetry, RedundantAfterAccept, DuplicateAssignment, UnresolvedRetry, UnresolvedOwnership, Startup, Review, Handoff}

// avoidable marks the categories the structured evidence shows as repeated
// or misassigned work. Attribution is not a saving: removing that work has
// not been shown to cost less without a comparison of equivalent workloads.
var avoidable = map[string]bool{RedundantRetry: true, RedundantAfterAccept: true, DuplicateAssignment: true}

var label = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_. -]{0,79}$`)

// Tokens are recorded counters for one attempt. Missing counters are unknown,
// never zero. Cached input and reasoning are subsets and are not accepted
// here, so they cannot be added twice.
type Tokens struct {
	Input  *int64 `json:"input"`
	Output *int64 `json:"output"`
}

// Attempt is one lane turn or attempt as recorded by the coordinator.
type Attempt struct {
	ID         string `json:"attempt"`
	Assignment string `json:"assignment"`
	Revision   int    `json:"assignmentRevision"`
	Lane       string `json:"lane"`
	// AssignedLane is the owner the assignment record names for this
	// revision; empty when no ownership was recorded.
	AssignedLane string `json:"assignedLane"`
	// DeclaredParallel is the coordinator's explicit statement that this
	// lane works the revision alongside its owner on purpose.
	DeclaredParallel bool      `json:"declaredParallel"`
	Kind             string    `json:"kind"`
	RetryOf          string    `json:"retryOf"`
	Outcome          string    `json:"outcome"`
	Started          time.Time `json:"started"`
	Ended            time.Time `json:"ended"`
	Tokens           Tokens    `json:"tokens"`
}

// Export is one workload's attempts over a declared period.
type Export struct {
	Version  int       `json:"version"`
	Workload string    `json:"workload"`
	From     time.Time `json:"from"`
	To       time.Time `json:"to"`
	Attempts []Attempt `json:"attempts"`
}

// Category totals for one category.
type Category struct {
	Name               string `json:"category"`
	Avoidable          bool   `json:"repeatedOrMisassigned"`
	Attempts           int    `json:"attempts"`
	AttemptsWithTokens int    `json:"attemptsWithTokens"`
	RecordedTokens     int64  `json:"recordedTokens"`
}

// Assignment records quality and rework next to the assignment's tokens.
type Assignment struct {
	ID             string `json:"assignment"`
	LatestRevision int    `json:"latestRevision"`
	Accepted       bool   `json:"accepted"`
	// AcceptedBy is "review" or "work": what decided the acceptance.
	AcceptedBy         string   `json:"acceptedBy,omitempty"`
	Rejected           int      `json:"rejectedOrFailed"`
	Unknown            int      `json:"unknownOutcomes"`
	ReworkAttempts     int      `json:"reworkAttempts"`
	ReworkTokens       int64    `json:"reworkRecordedTokens"`
	Attempts           int      `json:"attempts"`
	AttemptsWithTokens int      `json:"attemptsWithTokens"`
	RecordedTokens     int64    `json:"recordedTokens"`
	LatencySeconds     *float64 `json:"latencyToAcceptanceSeconds"`
}

// Report is the attribution of one export.
type Report struct {
	Status      string       `json:"status"`
	Workload    string       `json:"workload,omitempty"`
	From        *time.Time   `json:"from,omitempty"`
	To          *time.Time   `json:"to,omitempty"`
	Attempts    int          `json:"attempts"`
	Accepted    int          `json:"acceptedAssignments"`
	Categories  []Category   `json:"categories"`
	Assignments []Assignment `json:"assignments"`
	attempts    []Attempt
	categories  map[string]string
}

func tokens(a Attempt) (int64, bool) {
	if a.Tokens.Input == nil || a.Tokens.Output == nil {
		return 0, false
	}
	return *a.Tokens.Input + *a.Tokens.Output, true
}

// MaxCounter bounds one attempt's counter so that sums over MaxAttempts
// attempts cannot overflow.
const MaxCounter = int64(1e15)

func counter(v *int64) bool { return v == nil || (*v >= 0 && *v <= MaxCounter) }

func validate(x Export) error {
	if x.Version == 0 {
		return fmt.Errorf("missing or unreadable export")
	}
	if x.Version != 1 {
		return fmt.Errorf("unsupported version")
	}
	if !label.MatchString(x.Workload) {
		return fmt.Errorf("invalid workload label")
	}
	if x.From.IsZero() || !x.To.After(x.From) {
		return fmt.Errorf("invalid period")
	}
	if len(x.Attempts) == 0 || len(x.Attempts) > MaxAttempts {
		return fmt.Errorf("attempt count out of range")
	}
	seen := map[string]Attempt{}
	owners := map[string]string{}
	for _, a := range x.Attempts {
		// One revision has one recorded owner, or none at all.
		key := fmt.Sprintf("%s\x00%d", a.Assignment, a.Revision)
		if o, ok := owners[key]; ok && o != a.AssignedLane {
			return fmt.Errorf("inconsistent ownership")
		}
		owners[key] = a.AssignedLane
		if !label.MatchString(a.ID) || !label.MatchString(a.Assignment) || !label.MatchString(a.Lane) || (a.AssignedLane != "" && !label.MatchString(a.AssignedLane)) {
			return fmt.Errorf("invalid label")
		}
		if _, dup := seen[a.ID]; dup {
			return fmt.Errorf("repeated attempt id")
		}
		if a.Revision < 1 {
			return fmt.Errorf("invalid assignment revision")
		}
		switch a.Kind {
		case "work", "startup", "review", "handoff":
		default:
			return fmt.Errorf("invalid kind")
		}
		switch a.Outcome {
		case "accepted", "rejected", "failed", "unknown":
		default:
			return fmt.Errorf("invalid outcome")
		}
		if a.Started.Before(x.From) || a.Ended.Before(a.Started) || a.Ended.After(x.To) {
			return fmt.Errorf("attempt outside period")
		}
		if !counter(a.Tokens.Input) || !counter(a.Tokens.Output) {
			return fmt.Errorf("counter out of range")
		}
		if a.RetryOf != "" {
			// A retry names an earlier attempt of the same assignment
			// revision; anything else is not structured retry evidence.
			p, ok := seen[a.RetryOf]
			if !ok || p.Assignment != a.Assignment || p.Revision != a.Revision || a.Kind != "work" || p.Kind != "work" {
				return fmt.Errorf("invalid retry reference")
			}
		}
		seen[a.ID] = a
	}
	return nil
}

// settled reports whether the attempt's assignment revision had been
// accepted, by another attempt, when this one started: an accepted review, or accepted work, ended by then with no
// rejected or failed review ended after it and by then. A review that
// rejects accepted work reopens the revision.
func settled(x Export, self Attempt) bool {
	var accepted, reopened time.Time
	for _, b := range x.Attempts {
		if b.ID == self.ID || b.Assignment != self.Assignment || b.Revision != self.Revision || b.Ended.After(self.Started) {
			continue
		}
		switch {
		case (b.Kind == "work" || b.Kind == "review") && b.Outcome == "accepted":
			if b.Ended.After(accepted) {
				accepted = b.Ended
			}
		case b.Kind == "review" && (b.Outcome == "rejected" || b.Outcome == "failed"):
			if b.Ended.After(reopened) {
				reopened = b.Ended
			}
		}
	}
	return !accepted.IsZero() && !reopened.After(accepted)
}

func classify(x Export) map[string]string {
	byID := map[string]Attempt{}
	for _, a := range x.Attempts {
		byID[a.ID] = a
	}
	out := map[string]string{}
	for _, a := range x.Attempts {
		switch a.Kind {
		case "startup":
			out[a.ID] = Startup
			continue
		case "review":
			out[a.ID] = Review
			continue
		case "handoff":
			out[a.ID] = Handoff
			continue
		}
		done := settled(x, a)
		if a.RetryOf != "" {
			switch byID[a.RetryOf].Outcome {
			case "unknown":
				out[a.ID] = UnresolvedRetry
			case "accepted":
				if done {
					out[a.ID] = RedundantRetry
				} else {
					out[a.ID] = Retry
				}
			default:
				out[a.ID] = Retry
			}
			continue
		}
		otherLane := false
		for _, b := range x.Attempts {
			if b.ID != a.ID && b.Assignment == a.Assignment && b.Revision == a.Revision && b.Kind == "work" && b.Lane != a.Lane && !b.DeclaredParallel {
				otherLane = true
			}
		}
		switch {
		case done:
			out[a.ID] = RedundantAfterAccept
		case a.DeclaredParallel:
			out[a.ID] = DeclaredParallel
		case a.AssignedLane != "" && a.AssignedLane != a.Lane:
			out[a.ID] = DuplicateAssignment
		case a.AssignedLane == "" && otherLane:
			out[a.ID] = UnresolvedOwnership
		default:
			out[a.ID] = Work
		}
	}
	return out
}

// Attribute classifies every attempt of one export. An invalid export is
// refused whole; no partial attribution is reported.
func Attribute(x Export) Report {
	r := Report{Categories: []Category{}, Assignments: []Assignment{}}
	if err := validate(x); err != nil {
		r.Status = "invalid: " + err.Error()
		return r
	}
	from, to := x.From.UTC(), x.To.UTC()
	r.Status, r.Workload, r.From, r.To, r.Attempts = "attributed", x.Workload, &from, &to, len(x.Attempts)
	r.attempts = x.Attempts
	r.categories = classify(x)
	cats := map[string]*Category{}
	for _, name := range categoryOrder {
		cats[name] = &Category{Name: name, Avoidable: avoidable[name]}
	}
	assignments := map[string]*Assignment{}
	rejectedRevision := map[string]int{}
	sorted := append([]Attempt{}, x.Attempts...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].Started.Before(sorted[j].Started) })
	for _, a := range sorted {
		if s := assignments[a.Assignment]; s == nil {
			assignments[a.Assignment] = &Assignment{ID: a.Assignment}
		}
		if a.Revision > assignments[a.Assignment].LatestRevision {
			assignments[a.Assignment].LatestRevision = a.Revision
		}
	}
	first := map[string]time.Time{}
	for _, a := range sorted {
		c := cats[r.categories[a.ID]]
		s := assignments[a.Assignment]
		c.Attempts++
		s.Attempts++
		n, known := tokens(a)
		if known {
			c.AttemptsWithTokens++
			c.RecordedTokens += n
			s.AttemptsWithTokens++
			s.RecordedTokens += n
		}
		if _, ok := first[a.Assignment]; !ok {
			first[a.Assignment] = a.Started
		}
		// Rework: work that retries a rejected or failed attempt, or work on
		// a later revision of an assignment whose earlier revision was
		// rejected or failed.
		if a.Kind == "work" {
			rework := r.categories[a.ID] == Retry
			if rv, ok := rejectedRevision[a.Assignment]; ok && a.Revision > rv {
				rework = true
			}
			if rework {
				s.ReworkAttempts++
				if known {
					s.ReworkTokens += n
				}
			}
		}
		if a.Kind == "startup" || a.Kind == "handoff" {
			continue
		}
		// Quality counts work and review outcomes only.
		switch a.Outcome {
		case "rejected", "failed":
			s.Rejected++
			if rv, ok := rejectedRevision[a.Assignment]; !ok || a.Revision < rv {
				rejectedRevision[a.Assignment] = a.Revision
			}
		case "unknown":
			s.Unknown++
		}
	}
	// Acceptance counts only on the assignment's latest revision. When that
	// revision was reviewed, its last review decides; otherwise its earliest
	// accepted work does. Latency runs from the assignment's first attempt to
	// the deciding attempt's end.
	decider := map[string]Attempt{}
	for _, a := range sorted {
		s := assignments[a.Assignment]
		if a.Revision != s.LatestRevision {
			continue
		}
		d, seen := decider[a.Assignment]
		switch {
		case a.Kind == "review" && (!seen || d.Kind != "review" || !a.Ended.Before(d.Ended)):
			decider[a.Assignment] = a
		case a.Kind == "work" && a.Outcome == "accepted" && (!seen || (d.Kind == "work" && a.Ended.Before(d.Ended))):
			decider[a.Assignment] = a
		}
	}
	for id, d := range decider {
		if d.Outcome != "accepted" {
			continue
		}
		s := assignments[id]
		secs := d.Ended.Sub(first[id]).Seconds()
		s.LatencySeconds = &secs
		s.Accepted = true
		s.AcceptedBy = d.Kind
	}
	for _, name := range categoryOrder {
		r.Categories = append(r.Categories, *cats[name])
	}
	ids := make([]string, 0, len(assignments))
	for id := range assignments {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		r.Assignments = append(r.Assignments, *assignments[id])
		if assignments[id].Accepted {
			r.Accepted++
		}
	}
	return r
}

// CategoryOf returns the category given to an attempt, for tests and
// reviewers; empty when the report is invalid or the ID is unknown.
func (r Report) CategoryOf(id string) string { return r.categories[id] }

// Comparison sets two workloads side by side. It reports a recorded token
// difference only when the workloads are equivalent and useful work and
// quality held; it never calls the difference a saving.
type Comparison struct {
	Status                string   `json:"status"`
	Reasons               []string `json:"reasons"`
	Baseline              Report   `json:"baseline"`
	Candidate             Report   `json:"candidate"`
	RecordedTokenDelta    *int64   `json:"recordedTokenDifference"`
	LatencyDeltaSeconds   *float64 `json:"totalLatencyDifferenceSeconds"`
	AcceptedDelta         int      `json:"acceptedAssignmentDifference"`
	ReworkAttemptDelta    int      `json:"reworkAttemptDifference"`
	RejectedOrFailedDelta int      `json:"rejectedOrFailedDifference"`
}

func totals(r Report) (tokens int64, complete bool, latency float64, latencyComplete bool, rework, rejected, unknown int) {
	complete, latencyComplete = true, true
	for _, s := range r.Assignments {
		tokens += s.RecordedTokens
		if s.AttemptsWithTokens < s.Attempts {
			complete = false
		}
		if s.LatencySeconds == nil {
			latencyComplete = false
		} else {
			latency += *s.LatencySeconds
		}
		rework += s.ReworkAttempts
		rejected += s.Rejected
		unknown += s.Unknown
	}
	return
}

// Compare reports candidate minus baseline. Status is one of:
// "not comparable", "useful work lost", "quality regressed",
// "incomplete token coverage" or "difference recorded".
func Compare(baseline, candidate Export) Comparison {
	c := Comparison{Baseline: Attribute(baseline), Candidate: Attribute(candidate), Reasons: []string{}}
	if c.Baseline.Status != "attributed" || c.Candidate.Status != "attributed" {
		c.Status = "not comparable"
		c.Reasons = append(c.Reasons, "an export is invalid")
		return c
	}
	if baseline.Workload != candidate.Workload {
		c.Reasons = append(c.Reasons, "different workload labels")
	}
	if !sameAssignments(c.Baseline, c.Candidate) {
		c.Reasons = append(c.Reasons, "different assignment sets")
	}
	if len(c.Reasons) > 0 {
		c.Status = "not comparable"
		return c
	}
	bt, bc, bl, blc, brw, brj, bun := totals(c.Baseline)
	ct, cc, cl, clc, crw, crj, cun := totals(c.Candidate)
	lost, unreviewed := false, false
	for i, b := range c.Baseline.Assignments {
		cand := c.Candidate.Assignments[i]
		if b.Accepted && !cand.Accepted {
			lost = true
		}
		// Acceptance by a lane's own work outcome is weaker evidence than
		// a review's: dropping the review is not a quality hold.
		if b.AcceptedBy == "review" && cand.Accepted && cand.AcceptedBy != "review" {
			unreviewed = true
		}
	}
	c.AcceptedDelta = c.Candidate.Accepted - c.Baseline.Accepted
	c.ReworkAttemptDelta = crw - brw
	c.RejectedOrFailedDelta = crj - brj
	if blc && clc {
		d := cl - bl
		c.LatencyDeltaSeconds = &d
	}
	switch {
	case lost:
		c.Status = "useful work lost"
		c.Reasons = append(c.Reasons, "an assignment accepted in the baseline is not accepted in the candidate")
	case unreviewed:
		c.Status = "quality regressed"
		c.Reasons = append(c.Reasons, "an assignment accepted by review in the baseline is accepted without review in the candidate")
	case c.ReworkAttemptDelta > 0 || c.RejectedOrFailedDelta > 0 || cun > bun:
		// An unknown outcome is not a pass: relabelling a failure as unknown
		// must not hide it.
		c.Status = "quality regressed"
		c.Reasons = append(c.Reasons, "more rework, rejected/failed or unknown outcomes in the candidate")
	case !bc || !cc:
		c.Status = "incomplete token coverage"
		c.Reasons = append(c.Reasons, "an attempt has no recorded counters")
	default:
		c.Status = "difference recorded"
		d := ct - bt
		c.RecordedTokenDelta = &d
	}
	return c
}

func sameAssignments(a, b Report) bool {
	if len(a.Assignments) != len(b.Assignments) {
		return false
	}
	for i := range a.Assignments {
		if a.Assignments[i].ID != b.Assignments[i].ID {
			return false
		}
	}
	return true
}
