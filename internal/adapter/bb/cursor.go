package bb

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/snapshot"
)

const pageSize = 500

type fallbackReason bool

func (r *fallbackReason) UnmarshalJSON(b []byte) error {
	*r = string(b) == `"refusal"`
	return nil
}

type sharedLimit struct {
	ResetsAt time.Time          `json:"resetsAt,omitzero"`
	Window   decide.LimitWindow `json:"window"`
}

type Cursor struct {
	RetrySchema      int    `json:"retrySchema,omitempty"`
	ProviderThread   string `json:"providerThread,omitempty"`
	HashRefs         bool   `json:"hashRefs,omitempty"`
	hashRef          func(string) string
	ChildOutcomeSeq  int64              `json:"childOutcomeSeq,omitempty"`
	Thread           string             `json:"thread"`
	LastSeq          int64              `json:"lastSeq"`
	LastMark         string             `json:"lastMark,omitempty"`
	TurnSeq          int64              `json:"turnSeq,omitempty"`
	TurnRequests     int64              `json:"turnRequests,omitempty"`
	TurnStarts       int64              `json:"turnStarts,omitempty"`
	CompletedNotices int64              `json:"completedNotices,omitempty"`
	OpenOutcomeSeq   int64              `json:"openOutcomeSeq,omitempty"`
	TurnStartedMs    int64              `json:"turnStartedMs,omitempty"`
	TurnRequestKey   string             `json:"turnRequestKey,omitempty"`
	Error            *errorSignal       `json:"error,omitempty"`
	Blocked          bool               `json:"blocked,omitempty"`
	ResetsAt         time.Time          `json:"resetsAt,omitempty"`
	Window           decide.LimitWindow `json:"window,omitempty"`
	Model            string             `json:"model,omitempty"`
	LimitModel       string             `json:"limitModel,omitempty"`
	SharedLimit      *sharedLimit       `json:"sharedLimit,omitempty"`
	LimitSeq         int64              `json:"limitSeq,omitempty"`
	Pending          map[string]string  `json:"pending,omitempty"`
	LastEventAt      time.Time          `json:"lastEventAt,omitempty"`
	TurnEndedAt      time.Time          `json:"turnEndedAt,omitempty"`
	TurnCompletedAt  time.Time          `json:"turnCompletedAt,omitzero"`
	ScannedAt        time.Time          `json:"scannedAt,omitempty"`
	AnsweringRequest bool               `json:"answeringRequest,omitempty"`
	TurnStartSeq     int64              `json:"turnStartSeq,omitempty"`
	OutputTurnSeq    int64              `json:"outputTurnSeq,omitempty"`
	FallbackSeq      int64              `json:"fallbackSeq,omitempty"`
	OpenTools        map[string]bool    `json:"openTools,omitempty"`
	ToolsUncertain   bool               `json:"toolsUncertain,omitempty"`
	LastTurn         *loggedTurn        `json:"lastTurn,omitempty"`
	NextRequest      *loggedRequest     `json:"nextRequest,omitempty"`
	BlockedWindows   []sharedLimit      `json:"blockedWindows,omitempty"`
	LimitAt          time.Time          `json:"limitAt,omitzero"`
	WorkedAt         time.Time          `json:"workedAt,omitzero"`
}

var (
	modelItems = map[string]bool{"reasoning": true, "agentMessage": true, "userMessage": true}
	toolItems  = map[string]bool{"commandExecution": true, "fileRead": true, "fileChange": true, "toolCall": true, "backgroundTask": true, "webSearch": true, "mcpToolCall": true}
)

const maxOpenTools = 64

func (c *Cursor) trackItem(e event) {
	var d struct {
		ProviderThread string `json:"providerThreadId"`
		Item           struct {
			ID   string `json:"id"`
			Type string `json:"type"`
		} `json:"item"`
	}
	if json.Unmarshal(e.Data, &d) != nil {
		c.ToolsUncertain = true
		return
	}
	if d.ProviderThread != "" && c.ProviderThread != "" && d.ProviderThread != c.ProviderThread {
		return
	}
	if e.Type != "item/started" {
		delete(c.OpenTools, itemKey(d.Item.ID))
		return
	}
	switch {
	case d.Item.ID == "" || d.Item.Type == "":
		c.ToolsUncertain = true
	case modelItems[d.Item.Type]:
	case !toolItems[d.Item.Type] || len(c.OpenTools) >= maxOpenTools:
		c.ToolsUncertain = true
	default:
		if c.OpenTools == nil {
			c.OpenTools = map[string]bool{}
		}
		c.OpenTools[itemKey(d.Item.ID)] = true
	}
}

func itemKey(id string) string {
	sum := sha256.Sum256([]byte(id))
	return hex.EncodeToString(sum[:12])
}

func (c *Cursor) ref(id string) string {
	if !c.HashRefs || id == "" {
		return id
	}
	if c.hashRef == nil {
		return "h:"
	}
	return "h:" + c.hashRef(id)
}

func (c *Cursor) eventTime(e event, seenAt time.Time) time.Time {
	t := e.time()
	if t.IsZero() || t.After(seenAt) {
		return seenAt
	}
	if !c.ScannedAt.IsZero() && t.Before(c.ScannedAt) {
		t = c.ScannedAt
		if t.After(seenAt) {
			t = seenAt
		}
	}
	return t
}

type errorSignal struct {
	Evidence   evidence.Detail   `json:"evidence"`
	Seq        int64             `json:"seq"`
	Class      decide.ErrorClass `json:"class"`
	Unfamiliar bool              `json:"unfamiliar,omitempty"`
	named      decide.UnfamiliarError
	WillRetry  bool      `json:"willRetry,omitempty"`
	RetryKnown bool      `json:"retryKnown,omitempty"`
	At         time.Time `json:"at,omitempty"`
}

type event struct {
	ID        json.RawMessage `json:"id"`
	Seq       int64           `json:"seq"`
	Type      string          `json:"type"`
	Data      json.RawMessage `json:"data"`
	CreatedAt json.RawMessage `json:"createdAt"`
}

const (
	minEventMillis = int64(1_000_000_000_000)
	maxEventMillis = int64(9_999_999_999_999)
)

func (e event) time() time.Time {
	var ms int64
	if len(e.CreatedAt) == 0 || json.Unmarshal(e.CreatedAt, &ms) != nil || ms < minEventMillis || ms > maxEventMillis {
		return time.Time{}
	}
	return time.UnixMilli(ms).UTC()
}

func (c *Cursor) apply(e event, seenAt time.Time) {
	c.LastSeq = e.Seq
	when := c.eventTime(e, seenAt)
	switch {
	case strings.HasPrefix(e.Type, "client/"):
		c.AnsweringRequest = true
	case e.Type == "turn/input/accepted":
	case e.Type == "provider/unhandled" && c.AnsweringRequest:
		c.AnsweringRequest = false
	default:
		c.AnsweringRequest = false
		c.LastEventAt = when
	}
	if e.Type == "item/started" || e.Type == "item/completed" || e.Type == "item/backgroundTask/completed" {
		c.trackItem(e)
	}
	if notice, completed := childNotice(e, c.Thread); notice {
		if c.CompletedNotices == 0 && c.OpenOutcomeSeq == 0 {
			c.OpenOutcomeSeq = c.ChildOutcomeSeq
		}
		if !completed {
			c.OpenOutcomeSeq = e.Seq
		}
		c.ChildOutcomeSeq = e.Seq
	}
	c.logTurn(e)
	switch {
	case e.Type == "client/turn/requested":
		c.TurnSeq = e.Seq
		if m := requestModel(e); m != "" {
			c.Model = m
		}
		if !retriedRequest(e) {
			c.TurnRequests++
		}
		c.TurnRequestKey = requestKey(e)
	case e.Type == "client/thread/start" || e.Type == "client/turn/start":
		c.TurnRequestKey = ""
	case e.Type == "turn/started":
		if c.TurnSeq != 0 && c.TurnSeq == c.ChildOutcomeSeq && c.ChildOutcomeSeq != c.OpenOutcomeSeq {
			c.CompletedNotices++
		}
		c.TurnSeq, c.Error = e.Seq, nil
		c.TurnStarts++
		c.TurnStartSeq, c.OpenTools, c.ToolsUncertain = e.Seq, nil, false
		c.TurnStartedMs, c.TurnEndedAt, c.TurnCompletedAt = 0, time.Time{}, time.Time{}
		if at := e.time(); !at.IsZero() {
			c.TurnStartedMs = at.UnixMilli()
		}
		var d struct {
			ProviderThread string `json:"providerThreadId"`
		}
		_ = json.Unmarshal(e.Data, &d)
		c.ProviderThread = c.ref(d.ProviderThread)
	case e.Type == "provider/error":
		var d struct {
			ProviderThread string `json:"providerThreadId"`
			WillRetry      *bool  `json:"willRetry"`
			Info           struct {
				Category     string `json:"category"`
				HTTPStatus   *int   `json:"httpStatusCode"`
				ProviderCode string `json:"providerCode"`
			} `json:"errorInfo"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			if d.ProviderThread != "" && c.ProviderThread != "" && c.ref(d.ProviderThread) != c.ProviderThread {
				return
			}
			if c.ProviderThread == "" {
				c.ProviderThread = c.ref(d.ProviderThread)
			}
			c.setError(&errorSignal{Evidence: evidence.Clean(evidence.Detail{Source: "bb_provider_error", Category: d.Info.Category, Code: d.Info.ProviderCode, HTTPStatus: d.Info.HTTPStatus}), Seq: e.Seq, Class: firstKnown(d.Info.Category, httpCode(d.Info.HTTPStatus), d.Info.ProviderCode), named: adapter.Unfamiliar(d.Info.HTTPStatus, d.Info.Category, d.Info.ProviderCode), WillRetry: d.WillRetry != nil && *d.WillRetry, RetryKnown: d.WillRetry != nil, At: when})
		}
	case e.Type == "item/agentMessage/delta" || e.Type == "item/started" || e.Type == "turn/completed":
		if e.Type == "turn/completed" {
			c.TurnEndedAt = time.Time{}
			if at := e.time(); !at.IsZero() && !at.After(seenAt) {
				c.TurnEndedAt = at
			}
		}
		var d struct {
			ProviderThread string `json:"providerThreadId"`
			ItemID         string `json:"itemId"`
			Status         string `json:"status"`
			Item           struct {
				ID   string `json:"id"`
				Type string `json:"type"`
			} `json:"item"`
		}
		if json.Unmarshal(e.Data, &d) != nil || c.ProviderThread == "" || c.ref(d.ProviderThread) != c.ProviderThread {
			return
		}
		if e.Type == "turn/completed" {
			c.TurnCompletedAt = time.Time{}
			if d.Status == "completed" {
				c.TurnCompletedAt = c.TurnEndedAt
				if c.TurnStartedMs > 0 && (!c.Blocked || c.LimitSeq < c.TurnStartSeq) {
					c.WorkedAt = time.UnixMilli(c.TurnStartedMs).UTC()
				}
			}
		}
		if c.TurnStartSeq > 0 && (e.Type == "item/agentMessage/delta" && d.ItemID != "" ||
			e.Type == "item/started" && d.Item.ID != "" && d.Item.Type != "" && d.Item.Type != "userMessage") {
			c.OutputTurnSeq = c.TurnStartSeq
		}
		if c.Error == nil {
			return
		}
		switch {
		case e.Type == "item/agentMessage/delta" && d.ItemID != "":
			c.Error = nil
		case e.Type == "item/started" && d.Item.ID != "" && d.Item.Type != "" && d.Item.Type != "userMessage":
			c.Error = nil
		case e.Type == "turn/completed" && d.Status == "completed":
			c.Error = nil
		case e.Type == "turn/completed" && (d.Status == "failed" || d.Status == "interrupted"):
			ended := *c.Error
			ended.WillRetry, ended.RetryKnown = false, true
			c.Error = &ended
		}
	case e.Type == "system/error" || strings.HasSuffix(e.Type, "/failed"):
		var d struct {
			Code string `json:"code"`
		}
		if json.Unmarshal(e.Data, &d) == nil {
			source := "bb_system_error"
			if e.Type != "system/error" {
				source = "bb_failure_event"
			}
			c.setError(&errorSignal{Evidence: evidence.Clean(evidence.Detail{Source: source, Code: d.Code}), Seq: e.Seq, Class: adapter.ClassifyCode(d.Code), named: adapter.Unfamiliar(nil, "", d.Code), At: when})
		}
	case e.Type == "provider/modelFallback":
		var d struct {
			ProviderThread string         `json:"providerThreadId"`
			Refusal        fallbackReason `json:"reason"`
		}
		if json.Unmarshal(e.Data, &d) == nil && bool(d.Refusal) && (d.ProviderThread == "" || c.ProviderThread == "" || c.ref(d.ProviderThread) == c.ProviderThread) {
			c.FallbackSeq = e.Seq
		}
	case e.Type == "provider/rateLimits/updated":
		c.Blocked, c.ResetsAt, c.Window, c.SharedLimit = rateLimits(e.Data)
		c.LimitModel, c.LimitSeq, c.LimitAt = "", e.Seq, when
		c.BlockedWindows = blockedWindows(e.Data)
		if c.Blocked {
			c.LimitModel = c.Model
		}
	case e.Type == "system/interaction/lifecycle":
		var d struct {
			Interaction struct {
				ID     string `json:"id"`
				Status string `json:"status"`
			} `json:"interaction"`
		}
		if json.Unmarshal(e.Data, &d) == nil && d.Interaction.ID != "" {
			if c.Pending == nil {
				c.Pending = map[string]string{}
			}
			if d.Interaction.Status == "pending" {
				c.Pending[d.Interaction.ID] = "pending"
			} else {
				delete(c.Pending, d.Interaction.ID)
			}
		}
	}
}

func (a *Adapter) cursorPath() string {
	if a.stateDir == "" {
		return ""
	}
	return filepath.Join(a.stateDir, "bb-cursor.json")
}

func (a *Adapter) loadCursor() Cursor {
	if a.mem != nil && a.mem.Thread == a.cfg.Thread {
		return *a.mem
	}
	var c Cursor
	if p := a.cursorPath(); p != "" {
		if b, err := snapshot.ReadRecord(p); err == nil && json.Unmarshal(b, &c) == nil && c.Thread == a.cfg.Thread {
			return c
		}
	}
	return Cursor{Thread: a.cfg.Thread}
}

func (a *Adapter) saveCursor(c Cursor) bool {
	p := a.cursorPath()
	if p == "" {
		a.mem = &c
		return true
	}
	if err := os.MkdirAll(a.stateDir, 0o700); err != nil {
		return false
	}
	b, _ := json.Marshal(c)
	tmp := p + ".tmp"
	if snapshot.WriteRegular(tmp, append(b, '\n'), 0o600) != nil {
		os.Remove(tmp)
		return false
	}
	if snapshot.Replace(tmp, p) != nil {
		os.Remove(tmp)
		return false
	}
	a.mem = &c
	return true
}

func (c *Cursor) setError(sig *errorSignal) {
	sig.Unfamiliar = sig.named.Any()
	if c.Error != nil && adapter.Prefer(c.Error.Class, sig.Class) == c.Error.Class && decide.Declined(c.Error.Class) && c.Error.Class != sig.Class {
		return
	}
	if c.Error != nil && c.Error.Class == decide.ErrRestricted && sig.Class == decide.ErrRestricted && decide.WiderRestriction(sig.Evidence, c.Error.Evidence) {
		sig.Evidence = c.Error.Evidence
	}
	c.Error = sig
}

func (a *Adapter) unfamiliarError(ctx context.Context, sig errorSignal, providerThread string) decide.UnfamiliarError {
	if !sig.Unfamiliar || sig.named.Any() {
		return sig.named
	}
	notRead := decide.UnfamiliarError{Code: adapter.CodeNotRead}
	out, err := a.run(ctx, "", "thread", "log", a.cfg.Thread, "--json", "--after-seq", strconv.FormatInt(sig.Seq-1, 10), "--limit", "1")
	var events []event
	if err != nil || json.Unmarshal(out, &events) != nil || len(events) != 1 || events[0].Seq != sig.Seq {
		return notRead
	}
	again := Cursor{Thread: a.cfg.Thread, ProviderThread: providerThread}
	again.apply(events[0], a.now().UTC())
	if again.Error == nil || !again.Error.named.Any() {
		return notRead
	}
	return again.Error.named
}

const summarySchema = 2

func (a *Adapter) scan(ctx context.Context) (Cursor, bool) {
	c := a.loadCursor()
	if c.RetrySchema != summarySchema {
		c = Cursor{Thread: a.cfg.Thread, RetrySchema: summarySchema}
	}
	seenAt := a.now().UTC()
	if c.LastSeq > 0 && c.LastEventAt.IsZero() {
		c.LastEventAt = seenAt
	}
	if c.Error != nil && c.Error.At.IsZero() {
		aged := *c.Error
		aged.At = seenAt
		c.Error = &aged
	}
	readBefore := c.LastSeq > 0
	for pages := 0; pages < 10000; pages++ {
		out, err := a.run(ctx, "", "thread", "log", a.cfg.Thread, "--json", "--after-seq", strconv.FormatInt(c.LastSeq, 10), "--limit", strconv.Itoa(pageSize))
		if err != nil || ctx.Err() != nil {
			return c, false
		}
		var events []event
		if json.Unmarshal(out, &events) != nil {
			a.checkLogFormat(out)
			return c, false
		}
		if slices.ContainsFunc(events, func(e event) bool { return e.Seq == 0 || e.Type == "" }) {
			a.checkLogFormat(out)
		}
		progressed := false
		for _, e := range events {
			if e.Seq > c.LastSeq {
				if readBefore {
					a.checkEventFormat(e)
				}
				c.apply(e, seenAt)
				progressed = true
			}
		}
		if len(events) < pageSize || !progressed {
			c.ScannedAt = seenAt
			return c, a.saveCursor(c)
		}
	}
	return c, false
}

var requestModelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)

func (c *Cursor) limitReading() (bool, time.Time, decide.LimitWindow) {
	limited, _, _ := strings.Cut(c.LimitModel, "[")
	now, _, _ := strings.Cut(c.Model, "[")
	family := c.Window.Model()
	switch {
	case !c.Blocked || limited == "" || now == "" || limited == now || c.Window.AllModels():
	case family != "" && strings.Contains(strings.ToLower(now), family):
	case c.SharedLimit != nil:
		return true, c.SharedLimit.ResetsAt, c.SharedLimit.Window
	default:
		return false, time.Time{}, c.Window
	}
	return c.Blocked, c.ResetsAt, c.Window
}

func requestModel(e event) string {
	var d struct {
		Execution struct {
			Model string `json:"model"`
		} `json:"execution"`
	}
	if json.Unmarshal(e.Data, &d) != nil || !requestModelName.MatchString(d.Execution.Model) {
		return ""
	}
	return d.Execution.Model
}

func requestKey(e event) string {
	var d struct {
		RequestID string `json:"requestId"`
	}
	if json.Unmarshal(e.Data, &d) != nil || d.RequestID == "" {
		return ""
	}
	return requestIDKey(d.RequestID)
}

func requestIDKey(id string) string {
	sum := sha256.Sum256([]byte("request\x00" + id))
	return hex.EncodeToString(sum[:12])
}

func retriedRequest(e event) bool {
	var d struct {
		RetryOf string `json:"retryOfRequestId"`
	}
	return json.Unmarshal(e.Data, &d) == nil && d.RetryOf != ""
}
