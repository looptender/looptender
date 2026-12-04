package main

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prready"
)

// No private source/address/control hashes or owner/caller IDs are displayed.
// Observed remote IDs/check names are structured diagnostic data, not authority.
type deliveryView struct {
	Repo        string               `json:"repo,omitempty"`
	PR          int                  `json:"pr,omitempty"`
	State       string               `json:"state"`
	Revision    uint64               `json:"revision"`
	Attempt     uint64               `json:"attempt"`
	Attribution string               `json:"attribution"`
	CallerKind  string               `json:"callerKind,omitempty"`
	Freshness   string               `json:"freshness,omitempty"`
	Latest      *prready.Observation `json:"latest,omitempty"`
	Historical  []deliveryHistorical `json:"historical,omitempty"`
}

type deliveryHistorical struct {
	Observation prready.Observation `json:"observation"`
	Freshness   string              `json:"freshness"`
	Attribution string              `json:"attribution"`
	CallerKind  string              `json:"callerKind"`
}

func deliveryViewOf(r prready.DeliveryRecord, now time.Time, current bool) *deliveryView {
	v := &deliveryView{State: "tracked", Repo: r.Repo, PR: r.PR, Revision: r.Revision, Attempt: r.Attempt, Attribution: "not_captured"}
	history := func(c *prready.DeliveryCapture) {
		if c != nil {
			v.Historical = append(v.Historical, deliveryHistorical{c.Observation, c.Observation.DisplayFreshness(now), "historical_only", c.Stamp.CallerKind})
		}
	}
	if r.Cleared {
		v.State = "cleared"
		return v
	}
	if r.Pending != nil {
		v.State = "pending"
		v.Attribution = "historical_only"
		history(r.Historical)
		return v
	}
	if r.Settled != nil {
		v.Freshness = r.Settled.Observation.DisplayFreshness(now)
		v.CallerKind = r.Settled.Stamp.CallerKind
		if current && v.Freshness == "fresh" {
			v.Latest = &r.Settled.Observation
			v.State = "cached"
			v.Attribution = "local_binding_matches_remote_uncompared"
		} else {
			history(r.Settled)
			v.State = "historical"
			v.Attribution = "historical_only"
		}
	}
	history(r.Historical)
	return v
}

// Read-only bracket: no lock, gh, creation, repair or source load beyond the
// caller's captured config. Matching reads do not exclude ABA or later changes.
func readDeliveryStatus(cfg *config.Config, now time.Time) *deliveryView {
	return readDeliveryStatusWith(cfg, now, func() {})
}
func readDeliveryStatusWith(cfg *config.Config, now time.Time, between func()) *deliveryView {
	bad := func() *deliveryView { return &deliveryView{State: "unavailable", Attribution: "unknown"} }
	path := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
	if _, e := os.Lstat(path); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return bad()
	}
	if cfg.Path() == "" || !deliveryDigest.MatchString(cfg.SourcesDigest()) || cfg.CheckSources() != nil {
		return bad()
	}
	sources := cfg.SourcesDigest()
	loc, e := deliveryLocate(cfg.Loop.StateDir)
	if e != nil {
		return bad()
	}
	ctl, c1, e := deliveryControl(cfg)
	if e != nil {
		return bad()
	}
	first, e := deliveryRead(path, prready.DeliveryMaxBytes)
	if e != nil {
		return bad()
	}
	r, e := prready.DecodeDeliveryRecord(first)
	if e != nil || r.Loop != cfg.Loop.Name {
		return bad()
	}
	between()
	second, e := deliveryRead(path, prready.DeliveryMaxBytes)
	if e != nil || !bytes.Equal(first, second) {
		return bad()
	}
	_, c2, e := deliveryControl(cfg)
	if e != nil || !bytes.Equal(c1, c2) || loc.check() != nil || cfg.CheckSources() != nil || cfg.SourcesDigest() != sources {
		return bad()
	}
	current := deliveryFence(cfg, ctl) == nil
	if r.Settled != nil {
		s := r.Settled.Stamp
		current = current && s.SourcesDigest == sources && s.AddressDigest == deliveryHash([]byte(loc.address)) && s.ControlDigest == deliveryHash(c1)
		if ctl.Ownership == nil {
			current = current && s.OwnerThread == "" && s.OwnerGeneration == 0
		} else {
			current = current && s.OwnerThread == ctl.Ownership.ThreadID && s.OwnerGeneration == ctl.Ownership.Generation
		}
	}
	return deliveryViewOf(r, now, current)
}
func printDelivery(w io.Writer, v *deliveryView) error {
	if v == nil {
		return nil
	}
	_, e := fmt.Fprintf(w, "PR delivery: %s repo=%s PR=%d revision=%d attempt=%d attribution=%s freshness=%s (cached; no readiness or action authority)\n", v.State, v.Repo, v.PR, v.Revision, v.Attempt, v.Attribution, v.Freshness)
	if e != nil {
		return e
	}
	items := []struct {
		label, freshness string
		o                *prready.Observation
	}{{"latest", v.Freshness, v.Latest}}
	for i := range v.Historical {
		h := &v.Historical[i]
		items = append(items, struct {
			label, freshness string
			o                *prready.Observation
		}{"historical", h.Freshness, &h.Observation})
	}
	for _, item := range items {
		if item.o == nil {
			continue
		}
		o := item.o
		draft := "unknown"
		if o.PR.Draft != nil {
			draft = strconv.FormatBool(*o.PR.Draft)
		}
		comments := "unknown"
		if o.PR.Comments != nil {
			comments = strconv.Itoa(*o.PR.Comments)
		}
		if _, e = fmt.Fprintf(w, "    observed PR: state=%s draft=%s mergeable=%s merge_state=%s head=%s base=%s potential_merge=%s identity=%s\n", o.PR.State, draft, o.PR.Mergeable, o.PR.MergeState, o.PR.Head, o.PR.Base, o.PR.Merge, o.PR.Identity); e != nil {
			return e
		}
		if _, e = fmt.Fprintf(w, "    reviews: decision=%s current_approvals=%d stale_approvals=%d changes_requested=%d unstructured=%d unknown=%d; threads=%s unresolved=%d general_comments=%s (findings not classified)\n", o.PR.ReviewDecision, o.PR.Reviews.CurrentApprovals, o.PR.Reviews.StaleApprovals, o.PR.Reviews.ChangesRequested, o.PR.Reviews.Unstructured, o.PR.Reviews.Unknown, o.PR.Threads.Completeness, o.PR.Threads.Unresolved, comments); e != nil {
			return e
		}
		_, e = fmt.Fprintf(w, "  %s: finished=%s freshness=%s %s remote=%s PR=%s head_checks=%s merge_checks=%s reviews=%s queue_requirement=%s queue_membership=%s\n", item.label, o.Finished.UTC().Format(time.RFC3339Nano), item.freshness, o.Consistency, o.Revision, o.PR.Endpoint.Outcome, o.HeadChecks.Endpoint.Outcome, o.MergeChecks.Endpoint.Outcome, o.PR.Reviews.Completeness, o.Policy.QueueRequirement, o.QueueMembership)
		if e != nil {
			return e
		}
		_, e = fmt.Fprintf(w, "    check results: head=%v (%s, %s) merge=%v (%s, %s); collection statuses=%s/%s policy=%s\n", o.HeadChecks.Results, o.HeadChecks.Completeness, o.HeadChecks.Summary, o.MergeChecks.Results, o.MergeChecks.Completeness, o.MergeChecks.Summary, o.HeadStatuses.Endpoint.Outcome, o.MergeStatuses.Endpoint.Outcome, o.Policy.Endpoint.Outcome)
		if e != nil {
			return e
		}
	}
	return nil
}
