package bb

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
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

// A lane is a direct child thread of the supervised thread. This file is
// everything the adapter can do about one, and it is used only when the loop
// has set bb.children.retry_errored:
//
//   - InspectLane reads a lane's status, its pending interactions and the
//     typed fields of its log events, through the same reader as the
//     supervised thread's own log.
//   - RetryLane runs `bb thread retry` for it.
//
// Nothing here sends a message, stops, creates, archives or re-parents a
// thread. No message text is decoded: the log reader unmarshals each event's
// data only into structs of codes, flags, numbers and identifiers, and what
// it keeps between checks holds no identifier of the lane.

// lanePages bounds how much of a lane's log one check reads. A long log is
// read across several checks; until it has been read to the end the lane's
// failure is unknown and it is not retried.
const lanePages = 4

// FullLanePages bounds one read of a lane's log when the whole log is read in
// one inspection: replacing lanes blocked on a usage limit, where a lane is
// judged in one pass. It is 50,000 events, about 20 seconds of bb calls; with
// WithLaneSummaries a later inspection reads only what was logged since.
const FullLanePages = 100

// WithLanePages sets how many pages of a lane's log one inspection reads, in
// place of lanePages.
func (a *Adapter) WithLanePages(n int) *Adapter {
	a.lanePages = n
	return a
}

// maxLaneSummaries bounds the stored summaries. It matches the limit on
// children inspected in one listing.
const maxLaneSummaries = 200

// laneSummary is a lane's log summary between checks.
type laneSummary struct {
	Cursor Cursor `json:"cursor"`
	// Complete: the log has been read to its end at least once.
	Complete bool `json:"complete,omitempty"`
}

// lanesFile is bb-lanes.json: the summaries, filed under a keyed hash of each
// lane's ID, and the key. The key is random, made once per target and kept
// only here, in the loop's private state, so the same lane has a different
// name in every loop and a hash cannot be looked up in a table made
// elsewhere. It is not protection from someone who can read this file.
type lanesFile struct {
	Key   string                 `json:"key"`
	Lanes map[string]laneSummary `json:"lanes"`
}

// laneHash is the name a lane, or its provider reference, is filed under.
func (a *Adapter) laneHash(id string) string {
	a.loadLanes()
	mac := hmac.New(sha256.New, a.laneKey)
	mac.Write([]byte(id))
	return hex.EncodeToString(mac.Sum(nil)[:12])
}

// SuccessorLanesName is the file in a loop's state directory where replacing
// blocked lanes keeps its lane summaries.
const SuccessorLanesName = "bb-successor-lanes.json"

// NewSuccessorInspector is the adapter replacing blocked child lanes of
// coordinator uses: it reads a lane's whole log, and with a state directory
// keeps the summaries there so a later check reads only what is new.
func NewSuccessorInspector(cli, coordinator, stateDir string) *Adapter {
	a := New(config.BB{CLI: cli, Thread: coordinator}).WithLanePages(FullLanePages)
	if stateDir != "" {
		a.WithLaneSummaries(filepath.Join(stateDir, SuccessorLanesName))
	}
	return a
}

// eventMark is the keyed identity of an event: its ID, seq, type and time.
func (a *Adapter) eventMark(e event) string {
	return a.laneHash(fmt.Sprintf("%d\x00%s\x00%s\x00%s", e.Seq, e.ID, e.Type, e.CreatedAt))
}

// KeepLanes removes every lane summary but those of ids, so a lane that left
// the loop or was replaced is not kept.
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

// ForgetSuccessorLanes removes the summaries replacing blocked lanes keeps in
// a loop's state directory.
func ForgetSuccessorLanes(stateDir string) {
	if stateDir == "" {
		return
	}
	p := filepath.Join(stateDir, SuccessorLanesName)
	snapshot.Remove(p)
	removeTemps(p)
}

// removeTemps removes what a writer of p left behind.
func removeTemps(p string) {
	os.Remove(p + ".tmp")
	if left, err := filepath.Glob(p + ".*.tmp"); err == nil {
		for _, f := range left {
			os.Remove(f)
		}
	}
}

// staleTempAge is how old a writer's temporary file must be before another
// writer removes it: a save takes well under a second, so an older one was
// left by a writer that stopped between creating and renaming it.
const staleTempAge = 10 * time.Minute

// removeStaleTemps removes temporary files of p that a stopped writer left
// behind, keeping any a concurrent writer may still be using.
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

// InspectionPages is how many pages of a lane's log one inspection reads.
func (a *Adapter) InspectionPages() int {
	if a.lanePages > 0 {
		return a.lanePages
	}
	return lanePages
}

// LaneSummaryFile is where lane summaries are kept; "" keeps them in memory.
func (a *Adapter) LaneSummaryFile() string { return a.lanesPath() }

// WithLaneSummaries keeps lane summaries in path, apart from the loop's own
// lane recovery: replacing blocked lanes then reads only what a lane logged
// since the last check, and an unchanged lane costs one page read.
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
		// No usable file: a new key, and nothing filed under an old one.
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
	// Keep the most recently scanned summaries.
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
	// A temporary file of this writer's own: a check and a person's run may
	// save the same file.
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

// ForgetLanes implements adapter.LaneRecoverer: the summaries and their key
// are removed, so nothing about a lane outlives the option being switched off.
func (a *Adapter) ForgetLanes() {
	a.lanes, a.laneKey = nil, nil
	if p := a.lanesPath(); p != "" {
		snapshot.Remove(p)
		removeTemps(p)
	}
}

// scanLane reads the lane's log events after its summary, at most lanePages
// pages (or the adapter's WithLanePages), and saves the progress. ok is true only when the log was read to its
// end, so the summary describes the lane's latest turn.
func (a *Adapter) scanLane(ctx context.Context, id string) (Cursor, bool) {
	lanes := a.loadLanes()
	key := a.laneHash(id)
	sum := lanes[key]
	c := sum.Cursor
	if c.RetrySchema != summarySchema {
		// A summary derived by an earlier build keeps the error class as that
		// build read it: a refusal or restriction may be cached as unknown
		// or auth, and would be retried. Read the lane's log again from the
		// start, as the supervised thread's own summary is.
		c = Cursor{}
	}
	// The summary holds no thread ID, hashes the provider reference, and
	// keeps no interaction IDs.
	c.Thread, c.HashRefs, c.RetrySchema = "", true, summarySchema
	c.hashRef = a.laneHash
	seenAt := a.now().UTC()
	// A summary is trusted only while the log still holds the event it ended
	// on: the first page starts one event earlier to find it.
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
				// The log shrank or was renumbered under the summary: read
				// it again from the start.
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
	// More remains. Keep the progress; the failure is not known yet.
	lanes[key] = laneSummary{Cursor: c}
	a.saveLanes(lanes)
	return c, false
}

// InspectLane implements adapter.LaneRecoverer. It establishes each fact
// from a fresh read and leaves it false when the read failed or did not
// match, so the caller withholds the retry.
func (a *Adapter) InspectLane(ctx context.Context, id string) decide.LaneFacts {
	var f decide.LaneFacts
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return f
	}
	out, err := a.run(ctx, "", "thread", "show", id, "--json")
	if err != nil || ctx.Err() != nil {
		return f
	}
	if _, bad := envelopeError(out); bad {
		return f
	}
	var resp struct {
		Thread *struct {
			ID         string          `json:"id"`
			Parent     json.RawMessage `json:"parentThreadId"`
			Status     string          `json:"status"`
			Queued     int             `json:"queuedMessageCount"`
			ArchivedAt *int64          `json:"archivedAt"`
			DeletedAt  *int64          `json:"deletedAt"`
		} `json:"thread"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Thread == nil || resp.Thread.ID != id {
		return f
	}
	t := resp.Thread
	var parent *string
	if len(t.Parent) == 0 || json.Unmarshal(t.Parent, &parent) != nil || parent == nil || *parent != a.cfg.Thread || t.ArchivedAt != nil || t.DeletedAt != nil {
		return f
	}
	f.Verified = true
	f.Errored = t.Status == "error"
	f.Queued = max(0, t.Queued)
	if !f.Errored || f.Queued > 0 {
		return f
	}
	pending, unknown := a.childPending(ctx, id)
	f.InputKnown, f.WaitingOnPerson = !unknown, pending
	if !f.InputKnown || f.WaitingOnPerson {
		return f
	}
	c, ok := a.scanLane(ctx, id)
	if !ok {
		return f
	}
	f.ClassKnown, f.Class, f.ResetsAt, f.Window = true, decide.ErrUnknown, c.ResetsAt, c.Window
	sig := signals{class: decide.ErrUnknown, ok: true, blocked: c.Blocked, resetsAt: c.ResetsAt, lastEventAt: c.LastEventAt, turnStartedMs: c.TurnStartedMs, turnRequestKey: c.TurnRequestKey}
	if c.Error != nil {
		sig.hasError, sig.class, sig.willRetry, sig.retryAt = true, c.Error.Class, c.Error.WillRetry, c.Error.At
		f.Class = c.Error.Class
	}
	// A blocked subscription window is a rate limit whatever the last error said.
	if sig.blocked && sig.resetsAt.After(a.now()) && (f.Class == decide.ErrUnknown || f.Class == decide.ErrNone || f.Class == decide.ErrNetwork) {
		f.Class = decide.ErrRateLimit
	}
	// The same rules as for the supervised thread: a notice counts while it
	// is fresh and BB's retry plugin has not declined the failure.
	f.Retrying = sig.willRetry && !a.retryExpired(decide.Error, sig) && !decide.RetryNoticeDead(a.retryService(ctx, id, sig.turnStartedMs, sig.turnRequestKey))
	return f
}

// RetryLane implements adapter.LaneRecoverer via `bb thread retry <lane>`.
func (a *Adapter) RetryLane(ctx context.Context, id string) (adapter.TurnRetry, error) {
	if !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return adapter.TurnRetry{}, adapter.ErrUnsupported{Op: "lane retry"}
	}
	return a.retryThread(ctx, id)
}
