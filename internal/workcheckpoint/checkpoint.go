package workcheckpoint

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
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/workdiff"
	"github.com/looptender/looptender/internal/worklog"
)

const (
	Version         = 1
	FileName        = "checkpoints.jsonl"
	lockName        = "workcheckpoint"
	MaxCheckpoints  = 50
	MaxFileBytes    = 1 << 20
	MaxLineBytes    = 64 << 10
	MaxRecentEvents = 12
	MaxDiffFiles    = 40
	MaxNoteBytes    = 1024
	MaxSummaryBytes = 16 << 10
)

const (
	StatusRecorded  = "recorded"
	StatusHandedOff = "handed_off"
	StatusUncertain = "uncertain"
)

var (
	ErrUnreadable   = errors.New("workcheckpoint: checkpoint log is unreadable or invalid")
	ErrSymlink      = errors.New("workcheckpoint: checkpoint log path is not a regular file")
	ErrMidTurn      = errors.New("workcheckpoint: lane is not at a clean turn boundary")
	ErrDeclinedLane = errors.New("workcheckpoint: lane ended with a provider refusal or account restriction")
)

type TurnBoundary struct {
	Clean              bool   `json:"clean"`
	Reason             string `json:"reason,omitempty"`
	Message            string `json:"message,omitempty"`
	LastEventSeq       int64  `json:"lastEventSeq"`
	LastTurnStopReason string `json:"lastTurnStopReason,omitempty"`
	EventCount         int    `json:"eventCount"`
}

type RouteSummary struct {
	Route        string `json:"route"`
	Source       string `json:"source,omitempty"`
	Provider     string `json:"provider,omitempty"`
	ProviderName string `json:"providerName,omitempty"`
	Model        string `json:"model,omitempty"`
	Effort       string `json:"effort,omitempty"`
	AccountID    string `json:"accountId,omitempty"`
	AccountLabel string `json:"accountLabel,omitempty"`
}

type EventSummary struct {
	Seq     int64     `json:"seq"`
	At      time.Time `json:"at"`
	Kind    string    `json:"kind"`
	Summary string    `json:"summary"`
}

type DiffSummary struct {
	Available      bool                `json:"available"`
	Branch         string              `json:"branch,omitempty"`
	Base           string              `json:"base,omitempty"`
	Ahead          int                 `json:"ahead"`
	Behind         int                 `json:"behind"`
	Dirty          bool                `json:"dirty"`
	StagedFiles    int                 `json:"stagedFiles"`
	UnstagedFiles  int                 `json:"unstagedFiles"`
	UntrackedFiles int                 `json:"untrackedFiles"`
	Additions      int                 `json:"additions"`
	Deletions      int                 `json:"deletions"`
	Files          []workdiff.FileStat `json:"files"`
	OmittedFiles   int                 `json:"omittedFiles,omitempty"`
	Error          string              `json:"error,omitempty"`
}

type CortexPointer struct {
	Configured bool   `json:"configured"`
	Project    string `json:"project,omitempty"`
	IndexFile  string `json:"indexFile,omitempty"`
	RecallHint string `json:"recallHint,omitempty"`
}

type Packet struct {
	Version      int            `json:"version"`
	ID           string         `json:"id"`
	CreatedAt    time.Time      `json:"createdAt"`
	Loop         string         `json:"loop"`
	Lane         string         `json:"lane"`
	Source       RouteSummary   `json:"source"`
	Destination  RouteSummary   `json:"destination"`
	Note         string         `json:"note,omitempty"`
	TurnBoundary TurnBoundary   `json:"turnBoundary"`
	RecentEvents []EventSummary `json:"recentEvents"`
	Diff         DiffSummary    `json:"diff"`
	Cortex       CortexPointer  `json:"cortex"`
	CarryOver    []string       `json:"carryOver"`
	SummaryText  string         `json:"summaryText"`
	Digest       string         `json:"digest"`
}

type Record struct {
	Version         int       `json:"version"`
	Seq             int64     `json:"seq"`
	ID              string    `json:"id"`
	At              time.Time `json:"at"`
	Loop            string    `json:"loop"`
	Lane            string    `json:"lane"`
	Digest          string    `json:"digest"`
	Origin          string    `json:"origin"`
	Device          string    `json:"device,omitempty"`
	Status          string    `json:"status"`
	SuccessorLaneID string    `json:"successorLaneId,omitempty"`
	Packet          Packet    `json:"packet"`
}

type BuildInput struct {
	Now          time.Time
	Loop         string
	Lane         string
	LaneState    string
	ErrorClass   string
	Source       RouteSummary
	Destination  RouteSummary
	Note         string
	Events       []worklog.Event
	Pending      []worklog.PendingItem
	Diff         *workdiff.Result
	DiffError    string
	Branch       string
	Base         string
	Cortex       CortexPointer
}

func IsDeclinedErrorClass(errorClass string) bool {
	c := strings.ToLower(strings.TrimSpace(errorClass))
	return c == "refused" || c == "restricted"
}

func CheckTurnBoundary(laneState string, events []worklog.Event, pending []worklog.PendingItem) TurnBoundary {
	tb := TurnBoundary{EventCount: len(events)}
	if len(events) > 0 {
		tb.LastEventSeq = events[len(events)-1].Seq
	}
	if laneState == "unknown" {
		tb.Reason = "unknown_state"
		tb.Message = "Lane state is unknown; checkpoint is refused until the lane state is known."
		return tb
	}
	if len(pending) > 0 {
		tb.Reason = "pending_request"
		tb.Message = "Lane has a pending permission or question request; resolve or interrupt it first."
		return tb
	}
	inTurn := false
	seenTurnEnd := false
	openTools := map[string]bool{}
	unnamedTools := 0
	for _, ev := range events {
		switch ev.Kind {
		case worklog.KindTurnStarted, worklog.KindAssistantDelta:
			inTurn = true
		case worklog.KindToolCall:
			inTurn = true
			if ev.ToolCallID != "" {
				openTools[ev.ToolCallID] = true
			} else {
				unnamedTools++
			}
		case worklog.KindToolResult:
			if ev.ToolCallID != "" {
				delete(openTools, ev.ToolCallID)
			} else if unnamedTools > 0 {
				unnamedTools--
			}
		case worklog.KindTurnEnded:
			inTurn = false
			seenTurnEnd = true
			tb.LastTurnStopReason = ev.StopReason
			clear(openTools)
			unnamedTools = 0
		}
	}
	if len(openTools) > 0 || unnamedTools > 0 {
		tb.Reason = "mid_tool_call"
		tb.Message = "Lane is mid-tool-call; wait for the turn to finish or interrupt it first."
		return tb
	}
	if inTurn {
		tb.Reason = "mid_turn"
		tb.Message = "Lane is mid-turn; wait for the turn to finish or interrupt it first."
		return tb
	}
	if laneState == "running" && !seenTurnEnd {
		tb.Reason = "mid_turn"
		tb.Message = "Lane is currently running a turn; wait for the turn to finish or interrupt it first."
		return tb
	}
	tb.Clean = true
	return tb
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	b := []byte(s[:maxBytes])
	for len(b) > 0 && !utf8.Valid(b) {
		b = b[:len(b)-1]
	}
	return string(b)
}

func summarizeEvent(ev worklog.Event) (EventSummary, bool) {
	if ev.Kind == worklog.KindAssistantDelta {
		return EventSummary{}, false
	}
	summary := ev.Summary
	if summary == "" {
		switch ev.Kind {
		case worklog.KindTurnStarted:
			summary = "Turn started"
		case worklog.KindTurnEnded:
			if ev.StopReason != "" {
				summary = "Turn ended (" + ev.StopReason + ")"
			} else {
				summary = "Turn ended"
			}
		case worklog.KindUserMessage:
			summary = ev.Text
		case worklog.KindAssistantMessage:
			summary = ev.Text
		case worklog.KindToolCall:
			if ev.ToolName != "" {
				summary = "Tool call: " + ev.ToolName
			} else {
				summary = "Tool call"
			}
		case worklog.KindToolResult:
			if ev.IsError {
				summary = "Tool error"
			} else {
				summary = "Tool completed"
			}
		case worklog.KindPermissionResolved, worklog.KindQuestionResolved:
			summary = "Resolved: " + ev.Decision
		case worklog.KindRawFallback:
			summary = "Unrecognized event (raw fallback)"
		default:
			summary = ev.Kind
		}
	}
	return EventSummary{
		Seq:     ev.Seq,
		At:      ev.At.UTC(),
		Kind:    ev.Kind,
		Summary: worklog.SingleLineSummary(summary),
	}, true
}

func recentEventSummaries(events []worklog.Event) []EventSummary {
	out := make([]EventSummary, 0, min(len(events), MaxRecentEvents))
	for i := len(events) - 1; i >= 0 && len(out) < MaxRecentEvents; i-- {
		if item, ok := summarizeEvent(events[i]); ok {
			out = append(out, item)
		}
	}
	for i, j := 0, len(out)-1; i < j; i, j = i+1, j-1 {
		out[i], out[j] = out[j], out[i]
	}
	return out
}

func summarizeDiff(res *workdiff.Result, diffErr, branch, base string) DiffSummary {
	if res == nil {
		out := DiffSummary{
			Available: false,
			Branch:    worklog.SingleLineSummary(branch),
			Base:      worklog.SingleLineSummary(base),
			Files:     []workdiff.FileStat{},
			Error:     worklog.SingleLineSummary(diffErr),
		}
		if out.Error == "" {
			out.Error = "worktree unavailable"
		}
		return out
	}
	files := res.Files
	omitted := res.OmittedFiles
	if len(files) > MaxDiffFiles {
		omitted += len(files) - MaxDiffFiles
		files = files[:MaxDiffFiles]
	}
	cleanFiles := make([]workdiff.FileStat, len(files))
	additions := 0
	deletions := 0
	for i, f := range files {
		cleanFiles[i] = f
		additions += f.Additions
		deletions += f.Deletions
	}
	return DiffSummary{
		Available:      true,
		Branch:         worklog.SingleLineSummary(res.Branch),
		Base:           worklog.SingleLineSummary(res.Base),
		Ahead:          res.Ahead,
		Behind:         res.Behind,
		Dirty:          res.Dirty,
		StagedFiles:    res.StagedFiles,
		UnstagedFiles:  res.UnstagedFiles,
		UntrackedFiles: res.UntrackedFiles,
		Additions:      additions,
		Deletions:      deletions,
		Files:          cleanFiles,
		OmittedFiles:   omitted,
	}
}

func formatRoute(r RouteSummary) string {
	var parts []string
	if r.Route != "" {
		parts = append(parts, r.Route)
	}
	if r.Model != "" {
		if r.Effort != "" {
			parts = append(parts, r.Model+" ("+r.Effort+")")
		} else {
			parts = append(parts, r.Model)
		}
	}
	if r.AccountLabel != "" {
		parts = append(parts, "account "+r.AccountLabel)
	}
	if len(parts) == 0 {
		return "configured route"
	}
	return strings.Join(parts, " · ")
}

func buildCarryOver(p Packet) []string {
	lines := []string{
		fmt.Sprintf("Destination route: %s.", formatRoute(p.Destination)),
	}
	if p.Diff.Available {
		state := "clean"
		if p.Diff.Dirty {
			state = fmt.Sprintf("dirty (%d staged, %d unstaged, %d untracked)", p.Diff.StagedFiles, p.Diff.UnstagedFiles, p.Diff.UntrackedFiles)
		}
		lines = append(lines, fmt.Sprintf("Git status: branch %s vs %s (ahead %d, behind %d, %s; %d files, +%d/-%d).",
			p.Diff.Branch, p.Diff.Base, p.Diff.Ahead, p.Diff.Behind, state, len(p.Diff.Files)+p.Diff.OmittedFiles, p.Diff.Additions, p.Diff.Deletions))
	} else {
		lines = append(lines, "Git status: unavailable ("+p.Diff.Error+").")
	}
	lines = append(lines, fmt.Sprintf("Recent activity: %d bounded event summaries through seq %d.", len(p.RecentEvents), p.TurnBoundary.LastEventSeq))
	if p.Cortex.Configured {
		lines = append(lines, fmt.Sprintf("Cortex memory pointer: %s (%s).", p.Cortex.Project, p.Cortex.IndexFile))
	} else {
		lines = append(lines, "Cortex memory pointer: none configured on this loop.")
	}
	if p.Note != "" {
		lines = append(lines, "Person note: "+worklog.SingleLineSummary(p.Note))
	}
	lines = append(lines, "Does not carry over: credentials, raw transcripts, unapproved permissions, or expanded tool authority.")
	return lines
}

func renderSummaryText(p Packet) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Checkpoint handoff for lane %s\n\n", p.Lane)
	fmt.Fprintf(&b, "- Source route: %s\n", formatRoute(p.Source))
	fmt.Fprintf(&b, "- Destination route: %s\n", formatRoute(p.Destination))
	if p.Cortex.Configured {
		fmt.Fprintf(&b, "- Cortex first: project %s (%s). %s\n", p.Cortex.Project, p.Cortex.IndexFile, p.Cortex.RecallHint)
	}
	if p.Note != "" {
		fmt.Fprintf(&b, "- Person note: %s\n", p.Note)
	}
	b.WriteString("\n## Git status\n")
	if p.Diff.Available {
		fmt.Fprintf(&b, "- Branch: %s (base %s, ahead %d, behind %d, dirty=%t)\n", p.Diff.Branch, p.Diff.Base, p.Diff.Ahead, p.Diff.Behind, p.Diff.Dirty)
		fmt.Fprintf(&b, "- Working tree: %d staged, %d unstaged, %d untracked (+%d/-%d)\n", p.Diff.StagedFiles, p.Diff.UnstagedFiles, p.Diff.UntrackedFiles, p.Diff.Additions, p.Diff.Deletions)
		for _, f := range p.Diff.Files {
			fmt.Fprintf(&b, "  - [%s] %s (+%d/-%d)\n", f.Status, f.Path, f.Additions, f.Deletions)
		}
		if p.Diff.OmittedFiles > 0 {
			fmt.Fprintf(&b, "  - ... and %d more file(s)\n", p.Diff.OmittedFiles)
		}
	} else {
		fmt.Fprintf(&b, "- Unavailable: %s\n", p.Diff.Error)
	}
	b.WriteString("\n## Recent events\n")
	if len(p.RecentEvents) == 0 {
		b.WriteString("- No canonical events recorded.\n")
	} else {
		for _, ev := range p.RecentEvents {
			fmt.Fprintf(&b, "- #%d [%s] %s\n", ev.Seq, ev.Kind, ev.Summary)
		}
	}
	return truncateUTF8(worklog.Redact(b.String()), MaxSummaryBytes)
}

func computeDigest(p Packet) string {
	copyP := p
	copyP.ID = ""
	copyP.CreatedAt = time.Time{}
	copyP.Digest = ""
	b, _ := json.Marshal(copyP)
	sum := sha256.Sum256(b)
	return "sha256:" + hex.EncodeToString(sum[:])
}

func Build(in BuildInput) (Packet, error) {
	if IsDeclinedErrorClass(in.ErrorClass) {
		return Packet{}, ErrDeclinedLane
	}
	tb := CheckTurnBoundary(in.LaneState, in.Events, in.Pending)
	if !tb.Clean {
		return Packet{}, fmt.Errorf("%w: %s", ErrMidTurn, tb.Message)
	}
	now := in.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}
	note := strings.TrimSpace(in.Note)
	if note != "" {
		note = truncateUTF8(worklog.Redact(note), MaxNoteBytes)
	}
	cortex := in.Cortex
	if cortex.Configured {
		if cortex.IndexFile == "" {
			cortex.IndexFile = "MEMORY.md"
		}
		if cortex.RecallHint == "" {
			cortex.RecallHint = "Run `looptender cortex recall` before searching conversation history."
		}
	}
	p := Packet{
		Version:      Version,
		CreatedAt:    now,
		Loop:         in.Loop,
		Lane:         in.Lane,
		Source:       in.Source,
		Destination:  in.Destination,
		Note:         note,
		TurnBoundary: tb,
		RecentEvents: recentEventSummaries(in.Events),
		Diff:         summarizeDiff(in.Diff, in.DiffError, in.Branch, in.Base),
		Cortex:       cortex,
	}
	p.CarryOver = buildCarryOver(p)
	p.SummaryText = renderSummaryText(p)
	p.Digest = computeDigest(p)
	shortHex := strings.TrimPrefix(p.Digest, "sha256:")
	if len(shortHex) > 12 {
		shortHex = shortHex[:12]
	}
	p.ID = "chk-" + shortHex
	return p, nil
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

func (s *Store) readAllUnlocked() ([]Record, int64, error) {
	f, size, err := s.openRead(FileName)
	if errors.Is(err, fs.ErrNotExist) {
		return []Record{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if size > MaxFileBytes*2 {
		return nil, 0, ErrUnreadable
	}
	var out []Record
	var lastSeq int64
	sc := bufio.NewScanner(io.LimitReader(f, MaxFileBytes*2))
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec Record
		if err := json.Unmarshal(line, &rec); err != nil || rec.Version != Version || rec.Seq <= lastSeq {
			return nil, 0, ErrUnreadable
		}
		lastSeq = rec.Seq
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, 0, ErrUnreadable
	}
	return out, lastSeq, nil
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
			return fmt.Errorf("workcheckpoint: busy: %w", err)
		}
	}
	defer held.Release()
	return fn()
}

func marshalRecordBounded(rec Record) ([]byte, error) {
	b, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	for len(b)+1 > MaxLineBytes {
		if len(rec.Packet.SummaryText) == 0 {
			return nil, ErrUnreadable
		}
		rec.Packet.SummaryText = truncateUTF8(rec.Packet.SummaryText, len(rec.Packet.SummaryText)/2)
		b, err = json.Marshal(rec)
		if err != nil {
			return nil, err
		}
	}
	return append(b, '\n'), nil
}

func (s *Store) writeBoundedUnlocked(records []Record) error {
	if len(records) > MaxCheckpoints {
		records = records[len(records)-MaxCheckpoints:]
	}
	lines := make([][]byte, 0, len(records))
	total := 0
	for _, rec := range records {
		b, err := marshalRecordBounded(rec)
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

func (s *Store) Append(rec Record) (Record, error) {
	var saved Record
	err := s.withLock(func() error {
		records, lastSeq, err := s.readAllUnlocked()
		if err != nil {
			return err
		}
		now := s.now().UTC()
		rec.Version = Version
		rec.Seq = lastSeq + 1
		if rec.At.IsZero() {
			rec.At = now
		} else {
			rec.At = rec.At.UTC()
		}
		if rec.ID == "" {
			rec.ID = rec.Packet.ID
		}
		if rec.Digest == "" {
			rec.Digest = rec.Packet.Digest
		}
		if rec.Status == "" {
			rec.Status = StatusRecorded
		}
		records = append(records, rec)
		if err := s.writeBoundedUnlocked(records); err != nil {
			return err
		}
		saved = rec
		return nil
	})
	return saved, err
}

func (s *Store) UpdateOutcome(seq int64, status, successorLaneID string) (Record, error) {
	var updated Record
	err := s.withLock(func() error {
		records, _, err := s.readAllUnlocked()
		if err != nil {
			return err
		}
		found := false
		for i := range records {
			if records[i].Seq == seq {
				records[i].Status = status
				records[i].SuccessorLaneID = successorLaneID
				updated = records[i]
				found = true
				break
			}
		}
		if !found {
			return ErrUnreadable
		}
		return s.writeBoundedUnlocked(records)
	})
	return updated, err
}

func (s *Store) ReadAll() ([]Record, error) {
	records, _, err := s.readAllUnlocked()
	return records, err
}

func (s *Store) Latest() (Record, bool, error) {
	records, _, err := s.readAllUnlocked()
	if err != nil {
		return Record{}, false, err
	}
	if len(records) == 0 {
		return Record{}, false, nil
	}
	return records[len(records)-1], true, nil
}
