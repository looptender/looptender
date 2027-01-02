package worklog

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const Version = 1

const (
	KindTurnStarted         = "turn.started"
	KindTurnEnded           = "turn.ended"
	KindUserMessage         = "message.user"
	KindAssistantDelta      = "message.assistant.delta"
	KindAssistantMessage    = "message.assistant"
	KindToolCall            = "tool.call"
	KindToolResult          = "tool.result"
	KindPermissionRequested = "permission.requested"
	KindPermissionResolved  = "permission.resolved"
	KindQuestionRequested   = "question.requested"
	KindQuestionResolved    = "question.resolved"
	KindRawFallback         = "raw.fallback"
)

const (
	RiskStandard = "standard"
	RiskElevated = "elevated"
)

const (
	DecisionApprove = "approve"
	DecisionDeny    = "deny"
)

const (
	FileName             = "events.jsonl"
	ActionsFileName      = "actions.jsonl"
	lockName             = "worklog"
	MaxFileBytes         = 4 << 20
	MaxReadBytes         = MaxFileBytes * 2
	MaxEvents            = 2000
	MaxLineBytes         = 64 << 10
	MaxSummaryRunes      = 240
	MaxTextBytes         = 32 << 10
	MaxPayloadBytes      = 16 << 10
	MaxRawBytes          = 4 << 10
	DefaultPageLimit     = 200
	MaxPageLimit         = 500
	maxPermissionOptions = 16
)

var (
	ErrUnreadable = errors.New("worklog: event log is unreadable or invalid")
	ErrSymlink    = errors.New("worklog: event log path is not a regular file")
)

var secretPatterns = []*regexp.Regexp{
	regexp.MustCompile(`(?s)-----BEGIN (?:[A-Z0-9 ]+ )?PRIVATE KEY-----.*?-----END (?:[A-Z0-9 ]+ )?PRIVATE KEY-----`),
	regexp.MustCompile(`\bsk-ant-[A-Za-z0-9_-]{12,}\b`),
	regexp.MustCompile(`\bsk-[A-Za-z0-9_-]{16,}\b`),
	regexp.MustCompile(`\b(?:ghp|gho|ghu|ghs|ghr)_[A-Za-z0-9]{20,}\b`),
	regexp.MustCompile(`\bgithub_pat_[A-Za-z0-9_]{20,}\b`),
	regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{20,}\b`),
	regexp.MustCompile(`\bxox[baprs]-[0-9A-Za-z-]{10,}\b`),
	regexp.MustCompile(`(?i)\b(Bearer\s+)[A-Za-z0-9._~+/=-]{12,}`),
	regexp.MustCompile(`(?i)(Authorization:\s*(?:Basic|Token)\s+)[A-Za-z0-9._~+/=-]{8,}`),
}

type PermissionOption struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
}

type Event struct {
	Version    int                `json:"version"`
	Seq        int64              `json:"seq"`
	At         time.Time          `json:"at"`
	Provider   string             `json:"provider"`
	TurnID     string             `json:"turnId,omitempty"`
	Kind       string             `json:"kind"`
	Text       string             `json:"text,omitempty"`
	ToolCallID string             `json:"toolCallId,omitempty"`
	ToolName   string             `json:"toolName,omitempty"`
	ToolKind   string             `json:"toolKind,omitempty"`
	Status     string             `json:"status,omitempty"`
	Summary    string             `json:"summary,omitempty"`
	Payload    string             `json:"payload,omitempty"`
	IsError    bool               `json:"isError,omitempty"`
	StopReason string             `json:"stopReason,omitempty"`
	RequestID  string             `json:"requestId,omitempty"`
	Risk       string             `json:"risk,omitempty"`
	Options    []PermissionOption `json:"options,omitempty"`
	Digest     string             `json:"digest,omitempty"`
	Decision   string             `json:"decision,omitempty"`
	OptionID   string             `json:"optionId,omitempty"`
	By         string             `json:"by,omitempty"`
	Reason     string             `json:"reason,omitempty"`
	Raw        string             `json:"raw,omitempty"`
}

type PendingItem struct {
	RequestID  string             `json:"requestId"`
	Kind       string             `json:"kind"`
	Seq        int64              `json:"seq"`
	At         time.Time          `json:"at"`
	ToolCallID string             `json:"toolCallId,omitempty"`
	ToolName   string             `json:"toolName,omitempty"`
	ToolKind   string             `json:"toolKind,omitempty"`
	Summary    string             `json:"summary"`
	Risk       string             `json:"risk"`
	Options    []PermissionOption `json:"options,omitempty"`
	Digest     string             `json:"digest"`
}

type Page struct {
	Version int           `json:"version"`
	Events  []Event       `json:"events"`
	LastSeq int64         `json:"lastSeq"`
	HasMore bool          `json:"hasMore"`
	Pending []PendingItem `json:"pending"`
}

func Redact(s string) string {
	out := strings.ToValidUTF8(s, "")
	for _, re := range secretPatterns {
		if re.NumSubexp() > 0 {
			out = re.ReplaceAllString(out, "${1}[REDACTED]")
		} else {
			out = re.ReplaceAllString(out, "[REDACTED]")
		}
	}
	return out
}

func truncateBytes(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s[:maxBytes])
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}

func SingleLineSummary(s string) string {
	s = Redact(s)
	s = strings.Join(strings.Fields(s), " ")
	if utf8.RuneCountInString(s) <= MaxSummaryRunes {
		return s
	}
	r := []rune(s)
	return string(r[:MaxSummaryRunes-1]) + "…"
}

func RequestDigest(ev Event) string {
	canonical := struct {
		Kind       string             `json:"kind"`
		RequestID  string             `json:"requestId"`
		ToolCallID string             `json:"toolCallId,omitempty"`
		ToolName   string             `json:"toolName,omitempty"`
		ToolKind   string             `json:"toolKind,omitempty"`
		Risk       string             `json:"risk"`
		Summary    string             `json:"summary"`
		Options    []PermissionOption `json:"options,omitempty"`
	}{
		Kind:       ev.Kind,
		RequestID:  ev.RequestID,
		ToolCallID: ev.ToolCallID,
		ToolName:   ev.ToolName,
		ToolKind:   ev.ToolKind,
		Risk:       ev.Risk,
		Summary:    ev.Summary,
		Options:    ev.Options,
	}
	b, _ := json.Marshal(canonical)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func sanitizeEvent(ev Event, now time.Time) Event {
	ev.Version = Version
	if ev.At.IsZero() {
		ev.At = now.UTC()
	} else {
		ev.At = ev.At.UTC()
	}
	ev.Provider = SingleLineSummary(ev.Provider)
	ev.TurnID = SingleLineSummary(ev.TurnID)
	ev.ToolName = SingleLineSummary(ev.ToolName)
	ev.ToolKind = SingleLineSummary(ev.ToolKind)
	ev.Status = SingleLineSummary(ev.Status)
	ev.StopReason = SingleLineSummary(ev.StopReason)
	ev.Reason = SingleLineSummary(ev.Reason)
	if ev.Summary != "" {
		ev.Summary = SingleLineSummary(ev.Summary)
	}
	if ev.Text != "" {
		ev.Text = truncateBytes(Redact(ev.Text), MaxTextBytes)
	}
	if ev.Payload != "" {
		ev.Payload = truncateBytes(Redact(ev.Payload), MaxPayloadBytes)
	}
	if ev.Raw != "" {
		ev.Raw = truncateBytes(Redact(ev.Raw), MaxRawBytes)
	}
	if len(ev.Options) > 0 {
		limit := min(len(ev.Options), maxPermissionOptions)
		opts := make([]PermissionOption, 0, limit)
		for _, o := range ev.Options[:limit] {
			opts = append(opts, PermissionOption{
				ID:   SingleLineSummary(o.ID),
				Name: SingleLineSummary(o.Name),
				Kind: SingleLineSummary(o.Kind),
			})
		}
		ev.Options = opts
	}
	if ev.Kind == KindPermissionRequested || ev.Kind == KindQuestionRequested {
		if ev.Risk != RiskStandard && ev.Risk != RiskElevated {
			ev.Risk = RiskElevated
		}
		if ev.Summary == "" {
			ev.Summary = SingleLineSummary(ev.Text)
		}
		ev.Digest = RequestDigest(ev)
	}
	return ev
}

type Store struct {
	dir string
	now func() time.Time
}

func NewStore(laneDir string, now func() time.Time) *Store {
	if now == nil {
		now = time.Now
	}
	return &Store{dir: laneDir, now: now}
}

func (s *Store) Path() string { return filepath.Join(s.dir, FileName) }

func (s *Store) openRead(name string) (*os.File, int64, error) {
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, 0, err
	}
	defer root.Close()
	before, err := root.Lstat(name)
	if err != nil {
		return nil, 0, err
	}
	if !before.Mode().IsRegular() {
		return nil, 0, ErrSymlink
	}
	f, err := root.OpenFile(name, os.O_RDONLY|openNoFollow, 0)
	if err != nil {
		return nil, 0, ErrSymlink
	}
	after, err := f.Stat()
	if err != nil || !after.Mode().IsRegular() || !os.SameFile(before, after) {
		_ = f.Close()
		return nil, 0, ErrSymlink
	}
	return f, after.Size(), nil
}

func (s *Store) readAllUnlocked() ([]Event, int64, error) {
	f, size, err := s.openRead(FileName)
	if errors.Is(err, fs.ErrNotExist) {
		return []Event{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if size > MaxReadBytes {
		return nil, 0, ErrUnreadable
	}
	var events []Event
	var lastSeq int64
	sc := bufio.NewScanner(io.LimitReader(f, MaxReadBytes))
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil || ev.Version != Version || ev.Seq <= lastSeq {
			return nil, 0, ErrUnreadable
		}
		lastSeq = ev.Seq
		events = append(events, ev)
	}
	if err := sc.Err(); err != nil {
		return nil, 0, ErrUnreadable
	}
	return events, lastSeq, nil
}

func (s *Store) withLock(fn func() error) error {
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	var held *lock.Lock
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		l, err := lock.AcquireNamed(s.dir, lockName)
		if err == nil {
			held = l
			break
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return fmt.Errorf("worklog: busy: %w", err)
		}
	}
	defer held.Release()
	return fn()
}

func (s *Store) Append(ev Event) (Event, error) {
	var written Event
	err := s.withLock(func() error {
		events, lastSeq, err := s.readAllUnlocked()
		if err != nil {
			return err
		}
		ev = sanitizeEvent(ev, s.now())
		ev.Seq = lastSeq + 1
		events = append(events, ev)
		if err := s.writeBoundedUnlocked(events); err != nil {
			return err
		}
		written = ev
		return nil
	})
	return written, err
}

func (s *Store) AppendBatch(batch []Event) ([]Event, error) {
	if len(batch) == 0 {
		return nil, nil
	}
	var written []Event
	err := s.withLock(func() error {
		events, lastSeq, err := s.readAllUnlocked()
		if err != nil {
			return err
		}
		now := s.now()
		written = make([]Event, 0, len(batch))
		for _, ev := range batch {
			ev = sanitizeEvent(ev, now)
			lastSeq++
			ev.Seq = lastSeq
			events = append(events, ev)
			written = append(written, ev)
		}
		return s.writeBoundedUnlocked(events)
	})
	return written, err
}

func marshalEventBounded(ev Event) ([]byte, error) {
	b, err := json.Marshal(ev)
	if err != nil {
		return nil, err
	}
	for len(b)+1 > MaxLineBytes {
		switch {
		case len(ev.Raw) > 0:
			ev.Raw = truncateBytes(ev.Raw, len(ev.Raw)/2)
		case len(ev.Payload) > 0:
			ev.Payload = truncateBytes(ev.Payload, len(ev.Payload)/2)
		case len(ev.Text) > 0:
			ev.Text = truncateBytes(ev.Text, len(ev.Text)/2)
		default:
			return nil, ErrUnreadable
		}
		b, err = json.Marshal(ev)
		if err != nil {
			return nil, err
		}
	}
	return append(b, '\n'), nil
}

func (s *Store) writeBoundedUnlocked(events []Event) error {
	if len(events) > MaxEvents {
		events = events[len(events)-MaxEvents:]
	}
	lines := make([][]byte, 0, len(events))
	total := 0
	for _, ev := range events {
		b, err := marshalEventBounded(ev)
		if err != nil {
			return err
		}
		lines = append(lines, b)
		total += len(b)
	}
	start := 0
	for total > MaxFileBytes && start < len(lines)-1 {
		total -= len(lines[start])
		start++
	}
	var buf bytes.Buffer
	buf.Grow(total)
	for _, line := range lines[start:] {
		buf.Write(line)
	}
	return snapshot.WriteFileAtomic(s.Path(), buf.Bytes(), 0o600, true)
}

func computePending(events []Event) []PendingItem {
	byID := map[string]PendingItem{}
	for _, ev := range events {
		switch ev.Kind {
		case KindPermissionRequested, KindQuestionRequested:
			if ev.RequestID == "" {
				continue
			}
			byID[ev.RequestID] = PendingItem{
				RequestID:  ev.RequestID,
				Kind:       ev.Kind,
				Seq:        ev.Seq,
				At:         ev.At,
				ToolCallID: ev.ToolCallID,
				ToolName:   ev.ToolName,
				ToolKind:   ev.ToolKind,
				Summary:    ev.Summary,
				Risk:       ev.Risk,
				Options:    ev.Options,
				Digest:     ev.Digest,
			}
		case KindPermissionResolved, KindQuestionResolved:
			delete(byID, ev.RequestID)
		}
	}
	out := make([]PendingItem, 0, len(byID))
	for _, item := range byID {
		out = append(out, item)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Seq < out[j].Seq })
	return out
}

func (s *Store) Read(afterSeq int64, limit int) (Page, error) {
	if limit <= 0 {
		limit = DefaultPageLimit
	}
	if limit > MaxPageLimit {
		limit = MaxPageLimit
	}
	events, lastSeq, err := s.readAllUnlocked()
	if err != nil {
		return Page{}, err
	}
	pending := computePending(events)
	filtered := make([]Event, 0, min(len(events), limit))
	hasMore := false
	for _, ev := range events {
		if ev.Seq <= afterSeq {
			continue
		}
		if len(filtered) >= limit {
			hasMore = true
			break
		}
		filtered = append(filtered, ev)
	}
	return Page{
		Version: Version,
		Events:  filtered,
		LastSeq: lastSeq,
		HasMore: hasMore,
		Pending: pending,
	}, nil
}

func (s *Store) PendingByID(requestID string) (PendingItem, bool, error) {
	events, _, err := s.readAllUnlocked()
	if err != nil {
		return PendingItem{}, false, err
	}
	for _, item := range computePending(events) {
		if item.RequestID == requestID {
			return item, true, nil
		}
	}
	return PendingItem{}, false, nil
}
