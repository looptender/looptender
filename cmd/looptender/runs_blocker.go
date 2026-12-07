package main

import (
	"os"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/state"
)

const (
	blockerBlocked    = "blocked"
	blockerHeld       = "held"
	blockerBeforeHold = "before_hold"
	blockerListed     = "listed"
	blockerNone       = "none"
	blockerUnknown    = "unknown"
)

var runsNow = func() time.Time { return time.Now().UTC() }

type runsBlocker struct {
	Availability    string            `json:"availability"`
	Reason          string            `json:"reason,omitempty"`
	CheckedAt       *time.Time        `json:"checkedAt,omitempty"`
	AgeSeconds      *int64            `json:"ageSeconds,omitempty"`
	Stale           bool              `json:"stale"`
	Target          string            `json:"target,omitempty"`
	LastCheckCause  string            `json:"lastCheckCause,omitempty"`
	Children        []runsChild       `json:"children"`
	OmittedChildren int               `json:"omittedChildren"`
	Owner           runsOwner         `json:"owner"`
	Lock            runsUnavailable   `json:"lock"`
	Locks           []lock.Inspection `json:"locks"`
}

type runsChild struct {
	Ref        string         `json:"ref"`
	Status     string         `json:"status"`
	Holds      bool           `json:"holds"`
	Supervised runsSupervised `json:"supervised"`
}

type runsSupervised struct {
	Availability   string `json:"availability"`
	RegistrationID string `json:"registrationId,omitempty"`
	Loop           string `json:"loop,omitempty"`
	Run            string `json:"run,omitempty"`
	RunReason      string `json:"runReason,omitempty"`
}

type runsOwner struct {
	Availability string         `json:"availability"`
	Reason       string         `json:"reason,omitempty"`
	Ref          string         `json:"ref,omitempty"`
	Generation   uint64         `json:"generation,omitempty"`
	BlocksCaller bool           `json:"blocksCaller"`
	Supervised   runsSupervised `json:"supervised"`
}

func childKeyOf(thread string) string { return decide.ChildHashes([]string{thread})[0] }

type runsCandidate struct {
	entry  registry.Entry
	thread string
}

func (c *runsContext) validConfig(entry registry.Entry) (*config.Config, bool) {
	if c.validated == nil {
		return clientConfig(entry)
	}
	cfg := c.validated[entry.ID]
	return cfg, cfg != nil
}

func (c *runsContext) candidates() []runsCandidate {
	if c.candidatesLoaded {
		return c.candidateList
	}
	c.candidatesLoaded = true
	own, err := canonicalFuturePath(c.dir)
	if err != nil {
		own = c.dir
	}
	for _, entry := range c.registry {
		if entry.StateDir == own {
			continue
		}
		cfg, ok := c.validConfig(entry)
		if !ok || cfg.Loop.Agent.Adapter != "bb" || cfg.Loop.Agent.BB == nil {
			continue
		}
		c.candidateList = append(c.candidateList, runsCandidate{entry: entry, thread: cfg.Loop.Agent.BB.Thread})
	}
	return c.candidateList
}

func (c *runsContext) supervised(thread, key string) runsSupervised {
	if !c.registryKnown {
		return runsSupervised{Availability: "registry_not_consulted"}
	}
	var found []runsSupervised
	for _, candidate := range c.candidates() {
		if (thread != "" && candidate.thread != thread) || (thread == "" && childKeyOf(candidate.thread) != key) {
			continue
		}
		s := runsSupervised{Availability: recordRecorded, RegistrationID: candidate.entry.ID, Loop: candidate.entry.Loop, RunReason: "no_open_run_recorded_for_this_conversation"}
		if g, availability := rungraph.Load(candidate.entry.StateDir); availability == rungraph.Available && !g.Completed {
			if run, status := g.Current(); status == rungraph.Found {
				for _, e := range run.Edges {
					if e.Type == rungraph.EdgeSession && e.To == rungraph.SessionRef("bb", candidate.thread) {
						s.Run, s.RunReason = run.Ref, ""
					}
				}
			}
		}
		found = append(found, s)
	}
	switch len(found) {
	case 0:
		return runsSupervised{Availability: "not_registered"}
	case 1:
		return found[0]
	}
	return runsSupervised{Availability: "ambiguous"}
}

func (c *runsContext) blocker(st state.File, stateKnown bool, ctl control.File, controlKnown bool) runsBlocker {
	b := runsBlocker{Availability: blockerUnknown, Children: []runsChild{}, Owner: c.owner(ctl, controlKnown),
		Lock:  runsUnavailable{Availability: recordUnavailable, Reason: "lock_holder_not_identified"},
		Locks: rungraph.InspectLocks(c.dir)}
	w := c.g.Waiting
	switch {
	case c.available == rungraph.Unsupported || c.available == rungraph.Corrupt:
		b.Reason = "graph_unavailable"
		return b
	case c.g.CurrentRun == "" || c.g.Completed:
		b.Reason = "no_open_run"
		return b
	case w == nil:
		b.Reason = "no_child_evidence_recorded"
		return b
	}
	at := w.CheckedAt
	age := int64(runsNow().Sub(at) / time.Second)
	b.CheckedAt, b.AgeSeconds, b.Target, b.Stale = &at, &age, w.Target, runsNow().Sub(at) > c.staleAfter
	if !stateKnown || st.LastCheck == nil {
		b.Reason = "last_check_not_recorded"
		return b
	}
	b.LastCheckCause = incident.Cause(st.LastCheck.Reason)
	sameRun := w.Run == c.g.CurrentRun && w.Target == c.active
	current := sameRun && st.LastCheck.At.Equal(w.CheckedAt)
	holding := false
	for _, child := range w.Children {
		holding = holding || rungraph.Holds(child.Status)
	}
	stuck := false
	for _, child := range w.Children {
		stuck = stuck || child.Status == rungraph.ChildAwaiting
	}
	list := func(holds bool) {
		for _, child := range w.Children {
			if len(b.Children) >= c.limit {
				b.OmittedChildren++
				continue
			}
			b.Children = append(b.Children, runsChild{Ref: rungraph.ChildRef(child.Key), Status: child.Status, Holds: holds && rungraph.Holds(child.Status), Supervised: c.supervised("", child.Key)})
		}
	}
	switch {
	case !current && sameRun && w.Listing == rungraph.ListingComplete && stuck && controlKnown && ctl.AwaitingUser && b.LastCheckCause == "awaiting_user":
		b.Availability, b.Reason = blockerHeld, "awaiting_user_hold; children last verified at that check"
		list(true)
	case !current && sameRun && w.Listing == rungraph.ListingComplete && controlKnown &&
		((ctl.Paused && b.LastCheckCause == "paused") || (ctl.AwaitingUser && b.LastCheckCause == "awaiting_user")):
		b.Availability, b.Reason = blockerBeforeHold, b.LastCheckCause+"; children last verified before it"
		list(false)
	case !current:
		b.Reason = "not_refreshed_by_the_last_check"
	case w.Listing != rungraph.ListingComplete:
		b.Reason = "child_listing_incomplete"
	case b.Stale:
		b.Reason = "last_check_older_than_stale_after"
	case !holding:
		b.Availability = blockerNone
		list(false)
	case b.LastCheckCause == "child_busy" || b.LastCheckCause == "child_input":
		b.Availability = blockerBlocked
		list(true)
	default:
		b.Availability, b.Reason = blockerListed, "last_check_recorded_another_reason"
		list(false)
	}
	return b
}

func (c *runsContext) owner(ctl control.File, controlKnown bool) runsOwner {
	o := runsOwner{Availability: blockerUnknown, Supervised: runsSupervised{Availability: "registry_not_consulted"}}
	switch {
	case !controlKnown:
		o.Reason = "control_not_readable_or_not_recorded"
	case ctl.PendingTransfer != nil:
		o.Reason = "transfer_pending"
	case ctl.Ownership == nil:
		o.Availability = recordNotRecorded
	case control.CheckOwner(ctl, "", false) != nil:
		o.Reason = "invalid_ownership_record"
	default:
		thread := ctl.Ownership.ThreadID
		o.Availability, o.Generation = recordRecorded, ctl.Ownership.Generation
		o.Ref = rungraph.SessionRef("bb", thread)
		if c.viaRegistry {
			o.Ref = "owner:" + childKeyOf(thread)
		}
		caller := os.Getenv("BB_THREAD_ID")
		o.BlocksCaller = caller != "" && caller != thread && control.CheckOwner(ctl, caller, false) != nil
		o.Supervised = c.supervised(thread, "")
	}
	return o
}

func (b runsBlocker) childEdges() (show, holds bool) {
	switch b.Availability {
	case blockerBlocked, blockerHeld:
		return true, true
	case blockerListed, blockerNone, blockerBeforeHold:
		return true, false
	}
	return false, false
}
