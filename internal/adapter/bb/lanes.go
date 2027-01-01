package bb

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const lanePages = 4

const FullLanePages = 100

func (a *Adapter) WithLanePages(n int) *Adapter {
	a.lanePages = n
	return a
}

const maxLaneSummaries = 200

type laneSummary struct {
	Cursor   Cursor `json:"cursor"`
	Complete bool   `json:"complete,omitempty"`
}

type lanesFile struct {
	Key   string                 `json:"key"`
	Lanes map[string]laneSummary `json:"lanes"`
}

func (a *Adapter) laneHash(id string) string {
	a.loadLanes()
	mac := hmac.New(sha256.New, a.laneKey)
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

const SuccessorLanesName = "bb-successor-lanes.json"

func NewSuccessorInspector(cli, coordinator, stateDir string) *Adapter {
	a := New(config.BB{CLI: cli, Thread: coordinator}).WithLanePages(FullLanePages)
	if stateDir != "" {
		a.WithLaneSummaries(filepath.Join(stateDir, SuccessorLanesName))
	}
	return a
}

func (a *Adapter) eventMark(e event) string {
	return a.laneHash(fmt.Sprintf("%d\x00%s\x00%s\x00%s", e.Seq, e.ID, e.Type, e.CreatedAt))
}

func (a *Adapter) KeepLanes(ids []string) {
	lanes := a.loadLanes()
	keep := map[string]bool{}
	for _, id := range ids {
		keep[a.laneHash(id)] = true
	}
	changed := false
	for k := range lanes {
		if !keep[k] {
			delete(lanes, k)
			changed = true
		}
	}
	if changed {
		a.saveLanes(lanes)
	}
}

func ForgetSuccessorLanes(stateDir string) {
	if stateDir == "" {
		return
	}
	p := filepath.Join(stateDir, SuccessorLanesName)
	snapshot.Remove(p)
	removeTemps(p)
}

func removeTemps(p string) {
	os.Remove(p + ".tmp")
	if left, err := filepath.Glob(p + ".*.tmp"); err == nil {
		for _, f := range left {
			os.Remove(f)
		}
	}
}

const staleTempAge = 10 * time.Minute

func removeStaleTemps(p string, now time.Time) {
	left, err := filepath.Glob(p + ".*.tmp")
	if err != nil {
		return
	}
	for _, f := range left {
		if info, err := os.Lstat(f); err == nil && info.Mode().IsRegular() && now.Sub(info.ModTime()) > staleTempAge {
			os.Remove(f)
		}
	}
}

func (a *Adapter) InspectionPages() int {
	if a.lanePages > 0 {
		return a.lanePages
	}
	return lanePages
}

func (a *Adapter) LaneSummaryFile() string { return a.lanesPath() }

func (a *Adapter) WithLaneSummaries(path string) *Adapter {
	a.lanesFile = path
	return a
}

func (a *Adapter) lanesPath() string {
	if a.lanesFile != "" {
		return a.lanesFile
	}
	if a.stateDir == "" {
		return ""
	}
	return filepath.Join(a.stateDir, "bb-lanes.json")
}

func (a *Adapter) loadLanes() map[string]laneSummary {
	if a.lanes != nil {
		return a.lanes
	}
	lanes := map[string]laneSummary{}
	if p := a.lanesPath(); p != "" {
		if b, err := snapshot.ReadRecord(p); err == nil {
			var stored lanesFile
			if json.Unmarshal(b, &stored) == nil && stored.Lanes != nil {
				if key, err := hex.DecodeString(stored.Key); err == nil && len(key) == laneKeyBytes {
					lanes, a.laneKey = stored.Lanes, key
				}
			}
		}
	}
	if len(a.laneKey) != laneKeyBytes {
		a.laneKey = make([]byte, laneKeyBytes)
		if _, err := rand.Read(a.laneKey); err != nil {
			panic("bb: no random source for the lane key: " + err.Error())
		}
		lanes = map[string]laneSummary{}
	}
	a.lanes = lanes
	return lanes
}

const laneKeyBytes = 32

func (a *Adapter) saveLanes(lanes map[string]laneSummary) bool {
	if len(lanes) > maxLaneSummaries {
		keys := make([]string, 0, len(lanes))
		for k := range lanes {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return lanes[keys[i]].Cursor.ScannedAt.After(lanes[keys[j]].Cursor.ScannedAt) })
		for _, k := range keys[maxLaneSummaries:] {
			delete(lanes, k)
		}
	}
	a.lanes = lanes
	p := a.lanesPath()
	if p == "" {
		return true
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return false
	}
	b, _ := json.Marshal(lanesFile{Key: hex.EncodeToString(a.laneKey), Lanes: lanes})
	removeStaleTemps(p, time.Now())
	f, err := os.CreateTemp(filepath.Dir(p), filepath.Base(p)+".*.tmp")
	if err != nil {
		return false
	}
	tmp := f.Name()
	_, werr := f.Write(append(b, '\n'))
	if cerr := f.Close(); werr != nil || cerr != nil {
		os.Remove(tmp)
		return false
	}
	if snapshot.Replace(tmp, p) != nil {
		os.Remove(tmp)
		return false
	}
	return true
}

func (a *Adapter) ForgetLanes() {
	a.lanes, a.laneKey = nil, nil
	if p := a.lanesPath(); p != "" {
		snapshot.Remove(p)
		removeTemps(p)
	}
}

func (a *Adapter) scanLane(ctx context.Context, id string) (Cursor, bool) {
	lanes := a.loadLanes()
	key := a.laneHash(id)
	sum := lanes[key]
	c := sum.Cursor
	if c.RetrySchema != summarySchema {
		c = Cursor{}
	}
	c.Thread, c.HashRefs, c.RetrySchema = "", true, summarySchema
	c.hashRef = a.laneHash
	seenAt := a.now().UTC()
	verify := c.LastSeq > 0
	for pages := 0; pages < a.InspectionPages(); pages++ {
		after := c.LastSeq
		if verify {
			after--
		}
		out, err := a.run(ctx, "", "thread", "log", id, "--json", "--after-seq", strconv.FormatInt(after, 10), "--limit", strconv.Itoa(pageSize))
		if err != nil || ctx.Err() != nil {
			return c, false
		}
		var events []event
		if json.Unmarshal(out, &events) != nil {
			return c, false
		}
		if verify {
			verify = false
			if len(events) == 0 || events[0].Seq != c.LastSeq || c.LastMark == "" || a.eventMark(events[0]) != c.LastMark {
				c = Cursor{HashRefs: true, RetrySchema: summarySchema, hashRef: a.laneHash}
				continue
			}
		}
		progressed := false
		for _, e := range events {
			if e.Seq > c.LastSeq {
				c.apply(e, seenAt)
				c.LastMark = a.eventMark(e)
				progressed = true
			}
		}
		c.Pending, c.ChildOutcomeSeq, c.CompletedNotices, c.OpenOutcomeSeq = nil, 0, 0, 0
		if len(events) < pageSize || !progressed {
			c.ScannedAt = seenAt
			lanes[key] = laneSummary{Cursor: c, Complete: true}
			return c, a.saveLanes(lanes)
		}
	}
	lanes[key] = laneSummary{Cursor: c}
	a.saveLanes(lanes)
	return c, false
}

func (a *Adapter) InspectLane(ctx context.Context, id string) decide.LaneFacts {
	return a.inspectLane(ctx, id, nil)
}

func (a *Adapter) InspectParkedLane(ctx context.Context, id string, released bool) (decide.LaneFacts, adapter.OwnRetry, error) {
	var own adapter.OwnRetry
	var failed error
	f := a.inspectLane(ctx, id, func(queued int) bool {
		if queued != 1 {
			return queued == 0 && released
		}
		own, failed = a.readOwnRetry(ctx, id)
		if errors.As(failed, new(adapter.ErrUnsupported)) {
			failed = nil
		}
		return failed == nil && own.Only()
	})
	return f, own, failed
}

type shownLane struct {
	ID         string          `json:"id"`
	Parent     *string         `json:"parentThreadId"`
	Status     string          `json:"status"`
	Queued     *int            `json:"queuedMessageCount"`
	Pending    json.RawMessage `json:"hasPendingInteraction"`
	Agents     json.RawMessage `json:"activeBackgroundAgentCount"`
	ArchivedAt *int64          `json:"archivedAt"`
	DeletedAt  *int64          `json:"deletedAt"`
}

func (a *Adapter) shownLane(raw json.RawMessage, id string) (shownLane, bool) {
	var t shownLane
	if !uniquePageFields(raw, "id", "parentThreadId", "status", "archivedAt", "deletedAt", "queuedMessageCount", "hasPendingInteraction") || json.Unmarshal(raw, &t) != nil {
		return t, false
	}
	return t, t.ID == id && t.Parent != nil && *t.Parent == a.cfg.Thread && t.Status != "" && t.ArchivedAt == nil && t.DeletedAt == nil && t.Queued != nil && *t.Queued >= 0
}

func (a *Adapter) inspectLane(ctx context.Context, id string, parked func(queued int) bool) decide.LaneFacts {
	var f decide.LaneFacts
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return f
	}
	out, err := a.showThread(ctx, id)
	if err != nil || ctx.Err() != nil {
		return f
	}
	raw, _ := childShowBody(out)
	t, ok := a.shownLane(raw, id)
	if !ok {
		return f
	}
	f.Queued = *t.Queued
	f.Verified = true
	f.Errored = t.Status == "error"
	if (!f.Errored || f.Queued > 0) && (parked == nil || !f.Errored && t.Status != "idle" || !parked(f.Queued)) {
		return f
	}
	pending, unknown := a.childPending(ctx, id)
	first, discovered := a.retryEvidence[id]
	var agents listedCount
	if !pending && (!uniquePageFields(raw, "activeBackgroundAgentCount") ||
		t.Agents != nil && json.Unmarshal(t.Agents, &agents) != nil ||
		discovered && agents != first.agents) {
		return decide.LaneFacts{}
	}
	f.WaitingOnPerson = pending
	f.InputKnown = !first.inputUnknown && !unknown && (t.Pending == nil || string(t.Pending) == strconv.FormatBool(pending))
	if !f.InputKnown || f.WaitingOnPerson {
		return f
	}
	c, read := a.scanLane(ctx, id)
	if !read {
		return f
	}
	blocked, resetsAt, window := c.limitReading()
	f.ClassKnown, f.Class, f.ResetsAt, f.Window = true, decide.ErrUnknown, resetsAt, window
	sig := signals{class: decide.ErrUnknown, ok: true, blocked: blocked, resetsAt: resetsAt, lastEventAt: c.LastEventAt, turnStartedMs: c.TurnStartedMs, turnRequestKey: c.TurnRequestKey}
	if c.Error != nil {
		sig.hasError, sig.class, sig.willRetry, sig.retryAt = true, c.Error.Class, c.Error.WillRetry, c.Error.At
		f.Class = c.Error.Class
	}
	if sig.blocked && sig.resetsAt.After(a.now()) && (f.Class == decide.ErrUnknown || f.Class == decide.ErrNone || f.Class == decide.ErrNetwork) {
		f.Class = decide.ErrRateLimit
	}
	f.Retrying = sig.willRetry && !a.retryExpired(decide.Error, sig) && !decide.RetryNoticeDead(a.retryService(ctx, id, sig.turnStartedMs, sig.turnRequestKey))
	return f
}

func (a *Adapter) RetryLane(ctx context.Context, id string) (adapter.TurnRetry, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return adapter.TurnRetry{}, adapter.ErrUnsupported{Op: "lane retry"}
	}
	return a.retryThread(ctx, id)
}
