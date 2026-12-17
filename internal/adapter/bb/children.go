package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/looptender/looptender/internal/decide"
)

var childIDPattern = regexp.MustCompile(`^thr_[A-Za-z0-9_-]{1,128}$`)

const BackgroundWorkWindow = time.Hour

type childListing struct {
	ID       string          `json:"id"`
	Activity json.RawMessage `json:"activity"`
}

func (c childListing) backgroundCounted() bool {
	var activity struct {
		Commands  int64 `json:"activeBackgroundCommandCount"`
		Agents    int64 `json:"activeBackgroundAgentCount"`
		Workflows int64 `json:"activeWorkflowCount"`
	}
	if json.Unmarshal(c.Activity, &activity) != nil {
		return false
	}
	return activity.Commands > 0 || activity.Agents > 0 || activity.Workflows > 0
}

func (a *Adapter) recentTurnEnd(ctx context.Context, id string) bool {
	sum, ok := a.scanLane(ctx, id)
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
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return 0, true, nil, nil, nil
	}
	var children []childListing
	if json.Unmarshal(out, &children) != nil || children == nil || len(children) > 200 {
		return 0, true, nil, nil, nil
	}
	exact = len(children) < 200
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
	for _, r := range reads {
		if r.thread != nil && r.pending {
			awaiting = append(awaiting, r.thread.ID)
		}
	}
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
			if !child.backgroundCounted() {
				break
			}
			if len(awaiting) > 0 || ctx.Err() != nil {
				unverified = true
			} else if a.recentTurnEnd(ctx, child.ID) {
				active++
				a.activeChildIDs = append(a.activeChildIDs, child.ID)
			}
		case "pending", "starting", "stopping":
			healthy = append(healthy, child.ID)
		default:
			unverified = true
		}
		a.directChildren.States[child.ID] = decide.ChildState{Execution: t.Status, PendingInteraction: r.pending}
	}
	sort.Strings(awaiting)
	sort.Strings(errored)
	sort.Strings(healthy)
	unverified = unverified || ctx.Err() != nil
	return active, unverified, awaiting, errored, healthy
}

type childInteraction struct {
	thread string
	status string
}

var errInvalidInteraction = errors.New("invalid child interaction")

func (i *childInteraction) UnmarshalJSON(data []byte) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('{') {
		return errInvalidInteraction
	}
	for dec.More() {
		tok, err := dec.Token()
		key, ok := tok.(string)
		if err != nil || !ok {
			return errInvalidInteraction
		}
		var field *string
		switch key {
		case "threadId":
			field = &i.thread
		case "status":
			field = &i.status
		default:
			if strings.EqualFold(key, "threadId") || strings.EqualFold(key, "status") {
				return errInvalidInteraction
			}
			var ignored json.RawMessage
			if dec.Decode(&ignored) != nil {
				return errInvalidInteraction
			}
			continue
		}
		var value string
		if *field != "" || dec.Decode(&value) != nil || value == "" {
			return errInvalidInteraction
		}
		*field = value
	}
	if i.thread == "" || i.status == "" {
		return errInvalidInteraction
	}
	return nil
}

func (a *Adapter) childPending(ctx context.Context, id string) (pending, unverified bool) {
	out, err := a.run(ctx, "", "thread", "interactions", "list", id, "--json")
	if err != nil || ctx.Err() != nil || !json.Valid(out) {
		return false, true
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	if tok, err := dec.Token(); err != nil || tok != json.Delim('[') {
		return false, true
	}
	for n := 0; dec.More(); n++ {
		if n >= 500 {
			return false, true
		}
		var item childInteraction
		if dec.Decode(&item) != nil || item.thread != id {
			unverified = true
			continue
		}
		switch item.status {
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
