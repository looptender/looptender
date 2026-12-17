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
	ID, status                                          string
	hasPending, pending                                 bool
	hasParent, hasArchivedAt, hasDeletedAt, hasActivity bool
	counts                                              childActivity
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
	if (c.status != "" && c.status != r.status) || (c.hasPending && c.pending != r.pending) {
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
	a.directChildren = &decide.DirectChildren{States: map[string]decide.ChildState{}}
	exact := false
	defer func() { a.directChildren.Complete = exact && !unverified }()
	ctx, cancel := context.WithTimeout(ctx, a.Timeout)
	defer cancel()
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--json")
	if err != nil || ctx.Err() != nil {
		return 0, true, nil, nil, nil
	}
	children, valid := a.decodeChildListings(out)
	if children == nil {
		return 0, true, nil, nil, nil
	}
	unverified = !valid
	exact = len(children) < childPageSize
	unique := children[:0]
	seen := make(map[string]childListing, len(children))
	for _, child := range children {
		if !childIDPattern.MatchString(child.ID) || child.ID == a.cfg.Thread {
			unverified = true
			continue
		}
		if previous, ok := seen[child.ID]; ok {
			unverified = unverified || previous != child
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
		unverified = unverified || r.unknown || !child.matches(r)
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
		a.directChildren.States[child.ID] = decide.ChildState{Execution: r.status, PendingInteraction: r.pending}
	}
	sort.Strings(awaiting)
	sort.Strings(errored)
	sort.Strings(healthy)
	if len(children) == childPageSize && !unverified && ctx.Err() == nil {
		unverified = len(awaiting) > 0 || !a.verifyFullChildPage(ctx, seen)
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

func (a *Adapter) decodeChildListings(out []byte) ([]childListing, bool) {
	var rows []json.RawMessage
	if json.Unmarshal(out, &rows) != nil || rows == nil || len(rows) > childPageSize {
		return nil, false
	}
	children := make([]childListing, len(rows))
	valid := true
	for i, row := range rows {
		if !children[i].decode(row, a.cfg.Thread) {
			valid = false
		}
	}
	return children, valid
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

func (a *Adapter) verifyFullChildPage(ctx context.Context, first map[string]childListing) bool {
	if len(a.directChildren.States) != childPageSize || ctx.Err() != nil {
		return false
	}
	out, err := a.run(ctx, "", "thread", "list", "--parent-thread", a.cfg.Thread, "--include-hidden", "--limit", strconv.Itoa(childPageSize+1), "--json")
	if err != nil || ctx.Err() != nil {
		return false
	}
	second, valid := a.decodeChildListings(out)
	if !valid || len(second) != childPageSize {
		return false
	}
	after := make(map[string]childListing, len(second))
	for _, child := range second {
		after[child.ID] = child
	}
	return maps.Equal(first, after)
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
	Title      *string         `json:"title"`
	Provider   string          `json:"providerId"`
	ArchivedAt *int64          `json:"archivedAt"`
	DeletedAt  *int64          `json:"deletedAt"`
}
type childRead struct {
	thread           *childThread
	status           string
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
	var resp struct {
		OK     json.RawMessage `json:"ok"`
		Error  json.RawMessage `json:"error"`
		Thread json.RawMessage `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || !uniquePageFields(out, "ok", "error", "thread") {
		return childRead{unknown: true}
	}
	if string(resp.OK) == "false" && (resp.Thread == nil || string(resp.Thread) == "null") && uniquePageFields(resp.Error, "code") {
		if code, ok := envelopeError(out); ok && code == "thread_not_found" {
			return childRead{}
		}
	}
	if err != nil || (resp.OK != nil && string(resp.OK) != "true") || (resp.Error != nil && string(resp.Error) != "null") {
		return childRead{unknown: true}
	}
	t := new(childThread)
	if json.Unmarshal(resp.Thread, t) != nil || t.ID != id {
		return childRead{unknown: true}
	}
	ambiguous := !uniquePageFields(resp.Thread, "id", "parentThreadId", "archivedAt", "deletedAt", "status", "activeBackgroundAgentCount")
	if ambiguous && !uniquePageFields(resp.Thread, "id", "parentThreadId", "archivedAt", "deletedAt") {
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
	if (ambiguous && !uniquePageFields(resp.Thread, "status")) || json.Unmarshal(t.Status, &status) != nil {
		status = ""
	}
	pending, unknown := a.childPending(ctx, id)
	return childRead{thread: t, status: status, pending: pending, unknown: unknown || ambiguous}
}
