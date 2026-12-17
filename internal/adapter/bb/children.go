package bb

import (
	"context"
	"encoding/json"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

var childIDPattern = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

const BackgroundWorkWindow = time.Hour
const childPageSize = 200

type childListing struct {
	ID         string          `json:"id"`
	Activity   json.RawMessage `json:"activity"`
	Parent     json.RawMessage `json:"parentThreadId"`
	Status     json.RawMessage `json:"status"`
	ArchivedAt json.RawMessage `json:"archivedAt"`
	DeletedAt  json.RawMessage `json:"deletedAt"`
}

type backgroundCounts struct {
	commands, agents, workflows int64
}

func (c childListing) backgroundCounts() (backgroundCounts, bool) {
	var counts backgroundCounts
	if len(c.Activity) == 0 {
		return counts, true
	}
	fields := &struct {
		Commands  *int64 `json:"activeBackgroundCommandCount"`
		Agents    *int64 `json:"activeBackgroundAgentCount"`
		Workflows *int64 `json:"activeWorkflowCount"`
	}{&counts.commands, &counts.agents, &counts.workflows}
	if json.Unmarshal(c.Activity, &fields) != nil || fields == nil {
		return backgroundCounts{}, false
	}
	valid := fields.Commands != nil && fields.Agents != nil && fields.Workflows != nil
	return counts, valid && counts.commands >= 0 && counts.agents >= 0 && counts.workflows >= 0
}

func (a *Adapter) betweenTurnsWorking(ctx context.Context, c childListing) bool {
	counts, _ := c.backgroundCounts()
	if counts.commands <= 0 && counts.agents <= 0 && counts.workflows <= 0 {
		return false
	}
	sum, ok := a.scanLane(ctx, c.ID)
	if !ok || sum.TurnEndedAt.IsZero() {
		return false
	}
	since := a.now().Sub(sum.TurnEndedAt)
	return since >= 0 && since < BackgroundWorkWindow
}

func (a *Adapter) childWork(ctx context.Context) (active int, unverified bool, awaiting, errored, healthy []string) {
	a.activeChildIDs, a.childTitles, a.childProviders = nil, map[string]string{}, map[string]string{}
	a.directChildren = &decide.DirectChildren{States: map[string]decide.ChildState{}}
	exact := false
	defer func() { a.directChildren.Complete = exact && !unverified }()
	callerDeadline, _ := ctx.Deadline()
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return 0, true, nil, nil, nil
	}
	var children []childListing
	if json.Unmarshal(out, &children) != nil || children == nil || len(children) > childPageSize {
		return 0, true, nil, nil, nil
	}
	exact = len(children) < childPageSize
	unique := children[:0]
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
		unique = append(unique, child)
	}
	reads := a.readChildren(ctx, unique)
	for i, child := range unique {
		r := reads[i]
		unverified = unverified || r.unknown
		t := r.thread
		if t == nil {
			continue
		}
		if t.Title != nil {
			a.childTitles[child.ID] = *t.Title
		}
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
			if ctx.Err() == nil && a.betweenTurnsWorking(ctx, child) {
				active++
				a.activeChildIDs = append(a.activeChildIDs, child.ID)
			}
		case "pending", "starting", "stopping":
			healthy = append(healthy, child.ID)
		default:
			unverified = true
		}
		pending := r.pending
		a.directChildren.States[child.ID] = decide.ChildState{Execution: t.Status, PendingInteraction: pending}
		if pending {
			awaiting = append(awaiting, child.ID)
		}
	}
	sort.Strings(awaiting)
	sort.Strings(errored)
	sort.Strings(healthy)
	if len(children) == childPageSize && !unverified && ctx.Err() == nil {
		discoveryDeadline, _ := ctx.Deadline()
		preservePending := len(awaiting) > 0 && discoveryDeadline.Equal(callerDeadline)
		unverified = preservePending || !a.verifyFullChildPage(ctx, unique)
	}
	unverified = unverified || ctx.Err() != nil
	return active, unverified, awaiting, errored, healthy
}

func (a *Adapter) verifyFullChildPage(ctx context.Context, first []childListing) bool {
	before := a.fullPageActivity(first)
	if before == nil || ctx.Err() != nil {
		return false
	}
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--limit", strconv.Itoa(childPageSize+1), "--json")
	var second []childListing
	if err != nil || ctx.Err() != nil || json.Unmarshal(out, &second) != nil {
		return false
	}
	return maps.Equal(before, a.fullPageActivity(second))
}

func (a *Adapter) fullPageActivity(page []childListing) map[string]backgroundCounts {
	if len(page) != childPageSize {
		return nil
	}
	counts := make(map[string]backgroundCounts, childPageSize)
	for _, c := range page {
		state, direct := a.directChildren.States[c.ID]
		if !direct || !matchesListedField(c.Parent, a.cfg.Thread) || !matchesListedField(c.Status, state.Execution) {
			return nil
		}
		if len(c.ArchivedAt) > 0 && string(c.ArchivedAt) != "null" || len(c.DeletedAt) > 0 && string(c.DeletedAt) != "null" {
			return nil
		}
		activity, valid := c.backgroundCounts()
		if !valid {
			return nil
		}
		counts[c.ID] = activity
	}
	if len(counts) != childPageSize {
		return nil
	}
	return counts
}

func matchesListedField(raw json.RawMessage, expected string) bool {
	var value string
	return len(raw) == 0 || json.Unmarshal(raw, &value) == nil && value == expected
}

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

type childThread struct {
	ID         string          `json:"id"`
	Parent     json.RawMessage `json:"parentThreadId"`
	Status     string          `json:"status"`
	Title      *string         `json:"title"`
	Provider   string          `json:"providerId"`
	ArchivedAt *int64          `json:"archivedAt"`
	DeletedAt  *int64          `json:"deletedAt"`
}
type childRead struct {
	thread           *childThread
	pending, unknown bool
}

func (a *Adapter) readChildren(ctx context.Context, children []childListing) []childRead {
	results := make([]childRead, len(children))
	const workers = 4
	if len(children) < workers {
		for i, c := range children {
			results[i] = a.readChild(ctx, c.ID)
		}
		return results
	}
	jobs := make(chan int, len(children))
	for i := range children {
		jobs <- i
	}
	close(jobs)
	var wg sync.WaitGroup
	for range workers {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				results[i] = a.readChild(ctx, children[i].ID)
			}
		})
	}
	wg.Wait()
	return results
}

func (a *Adapter) readChild(ctx context.Context, id string) childRead {
	if ctx.Err() != nil {
		return childRead{unknown: true}
	}
	out, err := a.run(ctx, "", "thread", "show", id, "--json")
	if ctx.Err() != nil {
		return childRead{unknown: true}
	}
	if code, ok := envelopeError(out); ok && code == "thread_not_found" {
		return childRead{}
	}
	if err != nil {
		return childRead{unknown: true}
	}
	var resp struct {
		OK     *bool           `json:"ok"`
		Error  json.RawMessage `json:"error"`
		Thread *childThread    `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || (resp.OK != nil && !*resp.OK) || (len(resp.Error) > 0 && string(resp.Error) != "null") || resp.Thread == nil || resp.Thread.ID != id {
		return childRead{unknown: true}
	}
	t := resp.Thread
	if (t.ArchivedAt != nil && *t.ArchivedAt <= 0) || (t.DeletedAt != nil && *t.DeletedAt <= 0) {
		return childRead{unknown: true}
	}
	var parent *string
	if len(t.Parent) == 0 || json.Unmarshal(t.Parent, &parent) != nil {
		return childRead{unknown: true}
	}
	if parent == nil || *parent != a.cfg.Thread || t.ArchivedAt != nil || t.DeletedAt != nil {
		return childRead{}
	}

	pending, unknown := a.childPending(ctx, id)
	return childRead{thread: t, pending: pending, unknown: unknown}
}
