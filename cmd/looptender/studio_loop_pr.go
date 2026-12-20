package main

import (
	"fmt"
	"strings"
)

type studioLoopPR struct {
	State      string                `json:"state"`
	Repo       string                `json:"repo"`
	Number     string                `json:"number"`
	Latest     *studioLoopPRCapture  `json:"latest,omitempty"`
	Historical []studioLoopPRCapture `json:"historical"`
}

type studioLoopPRCapture struct {
	FinishedAt string `json:"finishedAt"`
	Freshness  string `json:"freshness"`
	Head       string `json:"head"`
	Checks     string `json:"checks"`
	Reviews    string `json:"reviews"`
}

func studioLoopPROf(v dockPRDeliveryView) studioLoopPR {
	p := studioLoopPR{State: v.State, Historical: make([]studioLoopPRCapture, len(v.Historical))}
	if b := v.Binding; b != nil && b.Repo != nil && b.Pr != nil {
		p.Repo, p.Number = *b.Repo, *b.Pr
	}
	if v.Latest != nil {
		latest := studioLoopPRCaptureOf(*v.Latest)
		p.Latest = &latest
	}
	for i, c := range v.Historical {
		p.Historical[i] = studioLoopPRCaptureOf(c)
	}
	return p
}

func studioLoopPRCaptureOf(c dockPRDeliveryCapture) studioLoopPRCapture {
	out := studioLoopPRCapture{
		FinishedAt: c.FinishedAt, Freshness: c.FreshnessAtRead,
		Checks:  studioLoopPRChecks(c.HeadChecks),
		Reviews: studioLoopPRReviews(c.Pr),
	}
	if c.Pr.Head != nil {
		out.Head = shortCommit(*c.Pr.Head)
	}
	return out
}

func studioLoopPRChecks(c dockPRDeliveryChecks) string {
	if c.ObservedCount == 0 {
		switch c.Completeness {
		case "complete":
			return "No head checks observed"
		case "unknown":
			return "Head checks unavailable"
		}
	}
	r := c.Results
	if c.Completeness == "complete" && r.Success == c.ObservedCount {
		return fmt.Sprintf("Head checks · %d passed", r.Success)
	}
	parts := []string{fmt.Sprintf("Head checks · %d observed", c.ObservedCount)}
	for _, result := range []struct {
		count int
		label string
	}{
		{r.Failure, "failed"}, {r.Cancelled, "cancelled"}, {r.Running, "running"},
		{r.TimedOut, "timed out"}, {r.ActionRequired, "need action"}, {r.Skipped, "skipped"},
		{r.Neutral, "neutral"}, {r.Stale, "stale"}, {r.Unknown, "unknown"},
	} {
		if result.count > 0 {
			parts = append(parts, fmt.Sprintf("%d %s", result.count, result.label))
		}
	}
	if c.Completeness != "complete" {
		parts = append(parts, "incomplete")
	}
	return strings.Join(parts, ", ")
}

func studioLoopPRReviews(pr dockPRDeliveryPR) string {
	decision := "unavailable"
	switch pr.ReviewDecision {
	case "CHANGES_REQUESTED":
		decision = "changes requested"
	case "APPROVED":
		decision = "approved"
	case "REVIEW_REQUIRED":
		decision = "review required"
	}
	r, t := pr.Reviews, pr.Threads
	requests := fmt.Sprintf("Change requests in latest observed review per author: %d", r.ChangesRequested)
	threads := fmt.Sprintf("Unresolved threads: %d", t.Unresolved)
	if r.Completeness == "unknown" && r.ChangesRequested == 0 {
		requests = "Reviews unavailable"
	} else if r.Completeness != "complete" || r.Unknown > 0 {
		requests += " (incomplete)"
	}
	if t.Completeness == "unknown" && t.Unresolved == 0 {
		threads = "Threads unavailable"
	} else if t.Completeness != "complete" {
		threads += " (incomplete)"
	}
	return "Saved decision: " + decision + " · " + requests + " · " + threads
}
