package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"regexp"
	"sort"
	"strconv"
	"strings"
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
	Pending    json.RawMessage `json:"hasPendingInteraction"`
	Parent     json.RawMessage `json:"parentThreadId"`
	Status     json.RawMessage `json:"status"`
	ArchivedAt json.RawMessage `json:"archivedAt"`
	DeletedAt  json.RawMessage `json:"deletedAt"`
}

type childActivity[T any] struct {
	Commands  T `json:"activeBackgroundCommandCount"`
	Agents    T `json:"activeBackgroundAgentCount"`
	Workflows T `json:"activeWorkflowCount"`
}

func (c childListing) backgroundCounted() bool {
	var counts childActivity[int64]
	if len(c.Activity) == 0 || json.Unmarshal(c.Activity, &counts) != nil {
		return false
	}
	return counts.Commands > 0 || counts.Agents > 0 || counts.Workflows > 0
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
	children, valid := decodeChildListings(out)
	if children == nil {
		return 0, true, nil, nil, nil
	}
	unverified = !valid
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
	reads := a.readChildren(ctx, unique, len(children) == childPageSize)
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
	if len(children) == childPageSize && !unverified && ctx.Err() == nil {
		unverified = len(awaiting) > 0 || !a.verifyFullChildPage(ctx, unique, reads)
	}
	unverified = unverified || ctx.Err() != nil
	return active, unverified, awaiting, errored, healthy
}

type skippedPageValue struct{}

func (*skippedPageValue) UnmarshalJSON([]byte) error { return nil }

func uniquePageFields(raw []byte, names ...string) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return false
	}
	seen := make(map[string]bool, len(names))
	for d.More() {
		token, err := d.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return false
		}
		for _, name := range names {
			if strings.EqualFold(key, name) {
				if key != name || seen[name] {
					return false
				}
				seen[name] = true
				break
			}
		}
		var skip skippedPageValue
		if d.Decode(&skip) != nil {
			return false
		}
	}
	t, err := d.Token()
	return err == nil && t == json.Delim('}')
}

func decodeChildListings(out []byte) ([]childListing, bool) {
	var children []childListing
	err := json.Unmarshal(out, &children)
	if len(children) != childPageSize {
		if err != nil || children == nil || len(children) > childPageSize {
			return nil, false
		}
		return children, true
	}
	var rows []json.RawMessage
	if json.Unmarshal(out, &rows) != nil || len(rows) != childPageSize {
		return nil, false
	}
	valid := err == nil
	for i, row := range rows {
		if !uniquePageFields(row, "id", "parentThreadId", "status", "archivedAt", "deletedAt", "hasPendingInteraction", "activity") {
			valid = false
			if !uniquePageFields(row, "id") {
				children[i].ID = ""
			}
		}
	}
	return children, valid
}

type listedCount struct {
	present bool
	value   uint64
}

func (c *listedCount) UnmarshalJSON(raw []byte) error {
	n, err := strconv.ParseUint(string(raw), 10, 63)
	if err != nil {
		return err
	}
	*c = listedCount{present: true, value: n}
	return nil
}

type childPageEvidence struct {
	hasParent, hasStatus, hasArchivedAt, hasDeletedAt bool
	hasPendingFlag, hasActivity                       bool
	counts                                            childActivity[listedCount]
}

func (a *Adapter) verifyFullChildPage(ctx context.Context, first []childListing, reads []childRead) bool {
	before := a.fullPageEvidence(first)
	if before == nil {
		return false
	}
	for _, r := range reads {
		t := r.thread
		if t == nil {
			return false
		}
		if t.Agents != nil {
			var shown listedCount
			if json.Unmarshal(t.Agents, &shown) != nil || shown.value != before[t.ID].counts.Agents.value {
				return false
			}
		}
	}
	if ctx.Err() != nil {
		return false
	}
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--limit", strconv.Itoa(childPageSize+1), "--json")
	if err != nil || ctx.Err() != nil {
		return false
	}
	second, valid := decodeChildListings(out)
	return valid && maps.Equal(before, a.fullPageEvidence(second))
}

func (a *Adapter) fullPageEvidence(page []childListing) map[string]childPageEvidence {
	if len(page) != childPageSize {
		return nil
	}
	evidence := make(map[string]childPageEvidence, childPageSize)
	for _, c := range page {
		state, direct := a.directChildren.States[c.ID]
		if !direct || !matchesListedField(c.Parent, a.cfg.Thread) || !matchesListedField(c.Status, state.Execution) {
			return nil
		}
		row := childPageEvidence{
			hasParent: c.Parent != nil, hasStatus: c.Status != nil,
			hasArchivedAt: c.ArchivedAt != nil, hasDeletedAt: c.DeletedAt != nil,
			hasPendingFlag: c.Pending != nil, hasActivity: c.Activity != nil,
		}
		if row.hasArchivedAt && string(c.ArchivedAt) != "null" || row.hasDeletedAt && string(c.DeletedAt) != "null" {
			return nil
		}
		if row.hasPendingFlag && string(c.Pending) != strconv.FormatBool(state.PendingInteraction) {
			return nil
		}
		if row.hasActivity {
			if !uniquePageFields(c.Activity, "activeBackgroundCommandCount", "activeBackgroundAgentCount", "activeWorkflowCount") ||
				json.Unmarshal(c.Activity, &row.counts) != nil {
				return nil
			}
		}
		evidence[c.ID] = row
	}
	if len(evidence) != childPageSize {
		return nil
	}
	return evidence
}

func matchesListedField(raw json.RawMessage, expected string) bool {
	var value string
	return len(raw) == 0 || json.Unmarshal(raw, &value) == nil && value == expected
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
	Agents     json.RawMessage `json:"activeBackgroundAgentCount"`
	Title      *string         `json:"title"`
	Provider   string          `json:"providerId"`
	ArchivedAt *int64          `json:"archivedAt"`
	DeletedAt  *int64          `json:"deletedAt"`
}
type childRead struct {
	thread           *childThread
	pending, unknown bool
}

func (a *Adapter) readChildren(ctx context.Context, children []childListing, fullPage bool) []childRead {
	results := make([]childRead, len(children))
	const workers = 4
	if len(children) < workers {
		for i, c := range children {
			results[i] = a.readChild(ctx, c.ID, fullPage)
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
				results[i] = a.readChild(ctx, children[i].ID, fullPage)
			}
		})
	}
	wg.Wait()
	return results
}

func (a *Adapter) readChild(ctx context.Context, id string, fullPage bool) childRead {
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

	ambiguous := false
	if fullPage {
		var show struct {
			Thread json.RawMessage `json:"thread"`
		}
		if !uniquePageFields(out, "ok", "error", "thread") || json.Unmarshal(out, &show) != nil {
			return childRead{unknown: true}
		}
		if !uniquePageFields(show.Thread, "id", "parentThreadId", "archivedAt", "deletedAt", "status", "activeBackgroundAgentCount") {
			if !uniquePageFields(show.Thread, "id", "parentThreadId", "archivedAt", "deletedAt") {
				return childRead{unknown: true}
			}
			if !uniquePageFields(show.Thread, "status") {
				t.Status = ""
			}
			ambiguous = true
		}
	}
	pending, unknown := a.childPending(ctx, id)
	return childRead{thread: t, pending: pending, unknown: unknown || ambiguous}
}
