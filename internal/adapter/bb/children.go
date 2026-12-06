package bb

import (
	"context"
	"encoding/json"
	"github.com/looptender/looptender/internal/decide"
	"regexp"
	"sort"
	"time"
)

var childIDPattern = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

// BackgroundWorkWindow bounds how long a lane between turns counts as working
// because of its own background work. A lane can end a turn while a command,
// agent or workflow it started keeps running; the lane's next turn starts
// when that work ends. The listing's updatedAt is when the lane last changed,
// which for an idle lane is when its last turn ended. Past this window the
// background work alone no longer withholds the parent's wake: a lane that
// finished and left a server running must still let its parent be woken.
const BackgroundWorkWindow = time.Hour

// childListing is one row of the parent-filtered listing. Only identity, the
// activity counts and updatedAt are read. The last two are kept raw and
// decoded on their own, so a change in their shape is no evidence of
// background work and never makes the listing unreadable.
type childListing struct {
	ID        string          `json:"id"`
	UpdatedAt json.RawMessage `json:"updatedAt"`
	Activity  json.RawMessage `json:"activity"`
}

// backgroundWork reports whether the listing shows the lane's own background
// work still running, with its last change less than BackgroundWorkWindow
// before now. Missing, malformed or negative counts, a missing time, or a
// time ahead of now are no evidence: the lane is then treated as BB's status
// alone says.
func (c childListing) backgroundWork(now time.Time) bool {
	var activity struct {
		Commands  int64 `json:"activeBackgroundCommandCount"`
		Agents    int64 `json:"activeBackgroundAgentCount"`
		Workflows int64 `json:"activeWorkflowCount"`
	}
	var updated int64
	if json.Unmarshal(c.Activity, &activity) != nil || json.Unmarshal(c.UpdatedAt, &updated) != nil || updated <= 0 {
		return false
	}
	if activity.Commands <= 0 && activity.Agents <= 0 && activity.Workflows <= 0 {
		return false
	}
	since := now.Sub(time.UnixMilli(updated))
	return since >= 0 && since < BackgroundWorkWindow
}

// childWork observes direct children only. Listing discovers IDs; show verifies
// the current relationship and status. No child is sent a message, stopped,
// spawned, or re-parented. Incomplete discovery must not authorize a wake.
//
// errored lists verified direct children whose status is error. They are not
// running work. Only the status field decides this. Only a child's title is
// read, for display; no log or message is read, and no decision uses the
// title.
//
// healthy lists verified direct children with a known status other than error.
// It lets a caller tell a child that is verifiably no longer in error from one
// an incomplete listing simply did not show.
//
// active also counts a lane that is idle between turns while background work
// it started still runs (childListing.backgroundWork): it is still working,
// and its next turn starts when that work ends. A lane in error, or waiting on
// a person, is classified as before whatever the listing's counts say.
func (a *Adapter) childWork(ctx context.Context) (active int, unverified bool, awaiting, errored, healthy []string) {
	a.activeChildIDs, a.childTitles, a.childProviders = nil, map[string]string{}, map[string]string{}
	a.directChildren = &decide.DirectChildren{States: map[string]decide.ChildState{}}
	exact := false
	defer func() { a.directChildren.Complete = exact && !unverified }()
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return 0, true, nil, nil, nil
	}
	var children []childListing
	// A bare array is required: null, envelopes, and missing data are not an
	// empty inventory. Bound the number of show calls in addition to time.
	if json.Unmarshal(out, &children) != nil || children == nil || len(children) > 200 {
		return 0, true, nil, nil, nil
	}
	exact = len(children) < 200
	seen := make(map[string]bool)
	for _, child := range children {
		if !childIDPattern.MatchString(child.ID) || child.ID == a.cfg.Thread {
			unverified = true
			continue
		}
		if seen[child.ID] {
			exact = false
			continue
		}
		seen[child.ID] = true
		if ctx.Err() != nil {
			return active, true, awaiting, errored, healthy
		}
		out, err := a.run(ctx, "", "thread", "show", child.ID, "--json")
		if ctx.Err() != nil {
			return active, true, awaiting, errored, healthy
		}
		if code, ok := envelopeError(out); ok && code == "thread_not_found" {
			continue // Child disappeared after discovery.
		}
		if err != nil || ctx.Err() != nil {
			unverified = true
			continue
		}
		var resp struct {
			OK     *bool           `json:"ok"`
			Error  json.RawMessage `json:"error"`
			Thread *struct {
				ID         string          `json:"id"`
				Parent     json.RawMessage `json:"parentThreadId"`
				Status     string          `json:"status"`
				Title      *string         `json:"title"`
				Provider   string          `json:"providerId"`
				ArchivedAt *int64          `json:"archivedAt"`
				DeletedAt  *int64          `json:"deletedAt"`
			} `json:"thread"`
		}
		if json.Unmarshal(out, &resp) != nil || (resp.OK != nil && !*resp.OK) || (len(resp.Error) > 0 && string(resp.Error) != "null") || resp.Thread == nil || resp.Thread.ID != child.ID {
			unverified = true
			continue
		}
		t := resp.Thread
		if (t.ArchivedAt != nil && *t.ArchivedAt <= 0) || (t.DeletedAt != nil && *t.DeletedAt <= 0) {
			unverified = true
			continue
		}
		var parent *string
		if len(t.Parent) == 0 || json.Unmarshal(t.Parent, &parent) != nil {
			unverified = true
			continue
		}
		if parent == nil || *parent != a.cfg.Thread || t.ArchivedAt != nil || t.DeletedAt != nil {
			continue
		}
		if t.Title != nil {
			a.childTitles[child.ID] = *t.Title
		}
		// Kept for every verified direct child, so "" means BB did not
		// report a provider, not that the child was not seen.
		a.childProviders[child.ID] = plainName(t.Provider, laneProviderName)
		switch t.Status {
		case "active":
			active++
			healthy = append(healthy, child.ID)
			a.activeChildIDs = append(a.activeChildIDs, child.ID)
		case "error":
			errored = append(errored, child.ID)
		case "idle":
			healthy = append(healthy, child.ID)
			if child.backgroundWork(a.now()) {
				active++
				a.activeChildIDs = append(a.activeChildIDs, child.ID)
			}
		case "pending", "starting", "stopping":
			healthy = append(healthy, child.ID)
			// Known non-active state; it may still be waiting on a person.
		default:
			unverified = true
		}
		pending, unknown := a.childPending(ctx, child.ID)
		a.directChildren.States[child.ID] = decide.ChildState{Execution: t.Status, PendingInteraction: pending}
		unverified = unverified || unknown
		if pending {
			awaiting = append(awaiting, child.ID)
		}
	}
	sort.Strings(awaiting)
	sort.Strings(errored)
	sort.Strings(healthy)
	return active, unverified, awaiting, errored, healthy
}

// childPending inspects only identity and status, never interaction contents.
// Resolving means a response is in flight: withhold a wake without asking the
// person to answer it again. Unknown data cannot establish an input-free child.
func (a *Adapter) childPending(ctx context.Context, id string) (pending, unverified bool) {
	out, err := a.run(ctx, "", "thread", "interactions", "list", id, "--json")
	if err != nil || ctx.Err() != nil {
		return false, true
	}
	var items []struct {
		Thread string `json:"threadId"`
		Status string `json:"status"`
	}
	if json.Unmarshal(out, &items) != nil || items == nil || len(items) > 500 {
		return false, true
	}
	for _, item := range items {
		if item.Thread != id {
			unverified = true
			continue
		}
		switch item.Status {
		case "pending":
			pending = true
		case "resolved", "interrupted":
		default:
			unverified = true
		}
	}
	return pending, unverified
}
