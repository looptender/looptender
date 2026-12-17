package bb

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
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
	ID, status                                          string
	hasPending, pending                                 bool
	hasParent, hasArchivedAt, hasDeletedAt, hasActivity bool
	counts                                              childActivity
}

type laneEvidence struct {
	agents       listedCount
	inputUnknown bool
}

type childActivity struct {
	Commands  listedCount `json:"activeBackgroundCommandCount"`
	Agents    listedCount `json:"activeBackgroundAgentCount"`
	Workflows listedCount `json:"activeWorkflowCount"`
}

func (c childListing) backgroundCounted() bool {
	return c.counts.Commands.value > 0 || c.counts.Agents.value > 0 || c.counts.Workflows.value > 0
}

func (c childListing) matches(r childRead) bool {
	if r.thread == nil {
		return c == (childListing{ID: c.ID})
	}
	if (c.status != "" && c.status != r.status) || (c.hasPending && (r.unknown || c.pending != r.pending)) {
		return false
	}
	if r.thread.Pending != nil && (r.unknown || string(r.thread.Pending) != strconv.FormatBool(r.pending)) {
		return false
	}
	var shown listedCount
	return r.thread.Agents == nil || json.Unmarshal(r.thread.Agents, &shown) == nil && shown.value == c.counts.Agents.value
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
	a.retryEvidence = make(map[string]laneEvidence)
	a.directChildren = &decide.DirectChildren{States: map[string]decide.ChildState{}}
	exact := false
	defer func() { a.directChildren.Complete = exact && !unverified }()
	budget := a.Timeout
	if deadline, ok := ctx.Deadline(); ok {
		left := time.Until(deadline)
		budget = min(budget, left-left/4)
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return 0, true, nil, nil, nil
	}
	disputed := make(map[string]bool)
	children := a.decodeChildListings(out, childPageSize, disputed)
	if children == nil {
		return 0, true, nil, nil, nil
	}
	exact = len(children) < childPageSize
	unique := children[:0]
	seen := make(map[string]childListing, len(children))
	for _, child := range children {
		if !childIDPattern.MatchString(child.ID) || child.ID == a.cfg.Thread {
			unverified = true
			continue
		}
		if previous, ok := seen[child.ID]; ok {
			if previous != child {
				disputed[child.ID] = true
			}
			exact = false
			continue
		}
		seen[child.ID] = child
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
		if r.ambiguous || !child.matches(r) {
			disputed[child.ID] = true
		}
		unverified = unverified || r.unknown
		t := r.thread
		if t == nil {
			continue
		}
		if t.Title != nil {
			a.childTitles[child.ID] = *t.Title
		}
		a.childProviders[child.ID] = plainName(t.Provider, laneProviderName)
		switch r.status {
		case "active":
			healthy = append(healthy, child.ID)
			if !r.unknown {
				a.activeChildIDs = append(a.activeChildIDs, child.ID)
			}
		case "error":
			agents := child.counts.Agents
			agents.present = agents.present || t.Agents != nil
			a.retryEvidence[child.ID] = laneEvidence{agents: agents, inputUnknown: r.unknown}
			errored = append(errored, child.ID)
		case "idle":
			healthy = append(healthy, child.ID)
			if !child.backgroundCounted() {
				break
			}
			if len(awaiting) > 0 || ctx.Err() != nil {
				unverified = true
			} else if a.recentTurnEnd(ctx, child.ID) && !r.unknown {
				a.activeChildIDs = append(a.activeChildIDs, child.ID)
			}
		case "pending", "starting", "stopping":
			healthy = append(healthy, child.ID)
		default:
			unverified = true
		}
		a.directChildren.States[child.ID] = decide.ChildState{Execution: r.status, PendingInteraction: r.pending}
	}
	sort.Strings(awaiting)
	sort.Strings(errored)
	sort.Strings(healthy)
	if len(children) == childPageSize && !unverified && len(disputed) == 0 && ctx.Err() == nil {
		unverified = len(awaiting) > 0 || !a.verifyFullChildPage(ctx, seen, disputed)
	}
	if len(disputed) != 0 {
		unverified = true
		exclude := func(id string) bool { return disputed[id] }
		a.activeChildIDs = slices.DeleteFunc(a.activeChildIDs, exclude)
		errored = slices.DeleteFunc(errored, exclude)
		healthy = slices.DeleteFunc(healthy, exclude)
	}
	unverified = unverified || ctx.Err() != nil
	return len(a.activeChildIDs), unverified, awaiting, errored, healthy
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

func (a *Adapter) decodeChildListings(out []byte, limit int, disputed map[string]bool) []childListing {
	var rows []json.RawMessage
	if json.Unmarshal(out, &rows) != nil || rows == nil || len(rows) > limit {
		return nil
	}
	children := make([]childListing, len(rows))
	for i, row := range rows {
		if !children[i].decode(row, a.cfg.Thread) {
			disputed[children[i].ID] = true
		}
	}
	return children
}

func (c *childListing) decode(row json.RawMessage, parent string) bool {
	var fields struct {
		ID         string          `json:"id"`
		Activity   json.RawMessage `json:"activity"`
		Pending    json.RawMessage `json:"hasPendingInteraction"`
		Parent     json.RawMessage `json:"parentThreadId"`
		Status     json.RawMessage `json:"status"`
		ArchivedAt json.RawMessage `json:"archivedAt"`
		DeletedAt  json.RawMessage `json:"deletedAt"`
	}
	if json.Unmarshal(row, &fields) != nil {
		return false
	}
	unique := uniquePageFields(row, "id", "parentThreadId", "status", "archivedAt", "deletedAt", "hasPendingInteraction", "activity")
	if !unique && !uniquePageFields(row, "id") {
		return false
	}
	c.ID = fields.ID
	c.hasParent = fields.Parent != nil
	c.hasArchivedAt = fields.ArchivedAt != nil
	c.hasDeletedAt = fields.DeletedAt != nil
	c.hasActivity = fields.Activity != nil
	if c.hasActivity {
		var counts childActivity
		if (!unique && !uniquePageFields(row, "activity")) ||
			!uniquePageFields(fields.Activity, "activeBackgroundCommandCount", "activeBackgroundAgentCount", "activeWorkflowCount") ||
			json.Unmarshal(fields.Activity, &counts) != nil {
			return false
		}
		c.counts = counts
	}
	if !unique || !matchesListedField(fields.Parent, parent) {
		return false
	}
	if (c.hasArchivedAt && string(fields.ArchivedAt) != "null") || (c.hasDeletedAt && string(fields.DeletedAt) != "null") {
		return false
	}
	if fields.Status != nil && (json.Unmarshal(fields.Status, &c.status) != nil || c.status == "") {
		return false
	}
	c.hasPending = fields.Pending != nil
	c.pending = string(fields.Pending) == "true"
	return !c.hasPending || c.pending || string(fields.Pending) == "false"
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

func (a *Adapter) verifyFullChildPage(ctx context.Context, first map[string]childListing, disputed map[string]bool) bool {
	if len(a.directChildren.States) != childPageSize || ctx.Err() != nil {
		return false
	}
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--limit", strconv.Itoa(childPageSize+1), "--json")
	var second []childListing
	if err == nil && ctx.Err() == nil {
		second = a.decodeChildListings(out, childPageSize+1, disputed)
	}
	after := make(map[string]childListing, len(second))
	for _, child := range second {
		if _, duplicate := after[child.ID]; duplicate {
			disputed[child.ID] = true
		}
		after[child.ID] = child
	}
	for id, child := range first {
		if child != after[id] {
			disputed[id] = true
		}
	}
	return len(second) == childPageSize && len(disputed) == 0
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
	Status     json.RawMessage `json:"status"`
	Agents     json.RawMessage `json:"activeBackgroundAgentCount"`
	Pending    json.RawMessage `json:"hasPendingInteraction"`
	Title      *string         `json:"title"`
	Provider   string          `json:"providerId"`
	ArchivedAt *int64          `json:"archivedAt"`
	DeletedAt  *int64          `json:"deletedAt"`
}
type childRead struct {
	thread                      *childThread
	status                      string
	pending, unknown, ambiguous bool
}

func (a *Adapter) readChildren(ctx context.Context, children []childListing) []childRead {
	results := make([]childRead, len(children))
	runChildReads(ctx, len(children), func(i int) {
		results[i] = a.readChild(ctx, children[i].ID)
	})
	var missingStatus []int
	for i, r := range results {
		if r.thread != nil && r.status == "" {
			missingStatus = append(missingStatus, i)
		}
	}
	runChildReads(ctx, len(missingStatus), func(i int) {
		r := &results[missingStatus[i]]
		r.pending, _ = a.childPending(ctx, r.thread.ID)
	})
	return results
}

func runChildReads(ctx context.Context, count int, read func(int)) {
	const workers = 4
	if count < workers {
		for i := range count {
			if ctx.Err() != nil {
				return
			}
			read(i)
		}
		return
	}
	jobs := make(chan int, count)
	for i := range count {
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
				read(i)
			}
		})
	}
	wg.Wait()
}

func (a *Adapter) readChild(ctx context.Context, id string) childRead {
	if ctx.Err() != nil {
		return childRead{unknown: true}
	}
	out, err := a.run(ctx, "", "thread", "show", id, "--json")
	if ctx.Err() != nil {
		return childRead{unknown: true}
	}
	raw, gone := childShowBody(out)
	if gone {
		return childRead{}
	}
	if err != nil || raw == nil {
		return childRead{unknown: true}
	}
	t := new(childThread)
	if json.Unmarshal(raw, t) != nil || t.ID != id {
		return childRead{unknown: true}
	}
	ambiguous := !uniquePageFields(raw, "id", "parentThreadId", "archivedAt", "deletedAt", "status", "activeBackgroundAgentCount", "hasPendingInteraction")
	if ambiguous && !uniquePageFields(raw, "id", "parentThreadId", "archivedAt", "deletedAt") {
		return childRead{unknown: true}
	}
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

	var status string
	if (ambiguous && !uniquePageFields(raw, "status")) || json.Unmarshal(t.Status, &status) != nil || status == "" {
		return childRead{thread: t, unknown: true}
	}
	pending, unknown := a.childPending(ctx, id)
	return childRead{thread: t, status: status, pending: pending, unknown: unknown, ambiguous: ambiguous}
}

func childShowBody(out []byte) (thread json.RawMessage, gone bool) {
	var resp struct {
		OK     json.RawMessage `json:"ok"`
		Error  json.RawMessage `json:"error"`
		Thread json.RawMessage `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || !uniquePageFields(out, "ok", "error", "thread") {
		return nil, false
	}
	if string(resp.OK) == "false" && (resp.Thread == nil || string(resp.Thread) == "null") && uniquePageFields(resp.Error, "code") {
		if code, ok := envelopeError(out); ok && code == "thread_not_found" {
			return nil, true
		}
	}
	if (resp.OK != nil && string(resp.OK) != "true") || (resp.Error != nil && string(resp.Error) != "null") {
		return nil, false
	}
	return resp.Thread, false
}
