package sessionpipe

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	MaxReadPerCheck = 4 << 20
	MaxLine         = 64 << 10
	maxAttentions   = 16
	prefixLen       = 256
	ReadStateFile   = "sessionpipe-read.json"
	EvidenceSource  = "sessionpipe_events"
)

var (
	ErrNotRegular       = errors.New("the sessionpipe events file is not a regular file; point sessionpipe.events_file at the file sink's file")
	ErrWritableByOthers = errors.New("other users can write the sessionpipe events file, so it is not read; remove group and other write access (chmod go-w)")
)

var ErrNotTierZero = errors.New("the sessionpipe events file holds an event above tier 0 or of another protocol; looptender reads only a tier-0 file sink (sessionpipe sink add file:PATH --tier 0); replace the file")

type Adapter struct {
	harness, id   string
	file          string
	staleAfter    time.Duration
	dir           string
	now           func() time.Time
	cli           string
	wake          bool
	children      bool
	ackWindow     time.Duration
	extraEnv      []string
	limitsFile    string
	observedLimit time.Time
	listens       func(context.Context) string
}

func New(c config.Sessionpipe, dir string) *Adapter {
	harness, id, _ := config.SplitSessionpipeRef(c.Session)
	stale := c.StaleAfter.Duration
	if stale <= 0 {
		stale = config.DefaultSessionpipeStaleAfter
	}
	cli := c.CLI
	if cli == "" {
		cli = "sessionpipe"
	}
	a := &Adapter{harness: harness, id: id, file: c.EventsFile, staleAfter: stale, dir: dir, now: time.Now,
		cli: cli, wake: c.Send == config.SessionpipeSendWakeOnly, children: c.Children == config.SessionpipeChildrenObserved,
		limitsFile: c.LimitsFile}
	a.listens = a.listeningCode
	return a
}

func (a *Adapter) CheckAt(t time.Time) { a.now = func() time.Time { return t } }

func (a *Adapter) Name() string { return config.SessionpipeAdapter }

func (a *Adapter) ConversationKey() (string, bool) { return a.harness + ":" + a.id, a.id != "" }

func (a *Adapter) Stop(context.Context) error {
	return adapter.ErrUnsupported{Op: "stopping an observed sessionpipe session"}
}

type readState struct {
	Version           int    `json:"version"`
	Binding           string `json:"binding,omitempty"`
	invalid           bool
	ErrorSeq          *int64    `json:"errorSeq,omitempty"`
	Offset            int64     `json:"offset"`
	Size              int64     `json:"size,omitempty"`
	FileID            string    `json:"fileId,omitempty"`
	Prefix            string    `json:"prefix,omitempty"`
	PrefixLen         int       `json:"prefixLen,omitempty"`
	Skipping          bool      `json:"skipping,omitempty"`
	Seen              bool      `json:"seen,omitempty"`
	HasSeq            bool      `json:"hasSeq,omitempty"`
	LastSeq           int64     `json:"lastSeq,omitempty"`
	LastAt            time.Time `json:"lastAt,omitzero"`
	LastTurnAt        time.Time `json:"lastTurnAt,omitzero"`
	Phase             string    `json:"phase,omitempty"`
	Background        int       `json:"background,omitempty"`
	Attention         []string  `json:"attention,omitempty"`
	AttentionOverflow bool      `json:"attentionOverflow,omitempty"`
	TurnID            string    `json:"turnId,omitempty"`
	Skipped           int       `json:"skipped,omitempty"`
	childSet
}

const readStateVersion = 4

func (a *Adapter) statePath() string { return filepath.Join(a.dir, ReadStateFile) }

func (a *Adapter) binding() string {
	b, _ := json.Marshal([2]string{a.harness, a.id})
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (s *readState) rewind() {
	s.Offset, s.Size, s.PrefixLen, s.Skipped = 0, 0, 0, 0
	s.FileID, s.Prefix, s.Skipping = "", "", false
}

func (a *Adapter) load() readState {
	fresh := readState{Version: a.stateVersion(), Binding: a.binding()}
	b, err := snapshot.ReadFile(a.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return fresh
	}
	var s readState
	if err != nil || json.Unmarshal(b, &s) != nil || s.Offset < 0 ||
		s.Version < 2 || s.Version > childStateVersion || (s.Version >= readStateVersion && s.Binding == "") ||
		s.LastSeq < 0 || s.LastSeq > (1<<53)-1 || (s.ErrorSeq != nil && (!s.HasSeq || *s.ErrorSeq < 0 || *s.ErrorSeq > s.LastSeq)) ||
		len(s.Attention) > maxAttentions ||
		len(s.Children) > maxChildren || (s.Version < childStateVersion && (len(s.Children) > 0 || s.ChildOverflow)) {
		fresh.invalid = true
		return fresh
	}
	for _, c := range s.Children {
		if !c.valid() {
			fresh.invalid = true
			return fresh
		}
	}
	if s.Binding != "" {
		decoded, err := hex.DecodeString(s.Binding)
		if err != nil || len(decoded) != sha256.Size || hex.EncodeToString(decoded) != s.Binding {
			fresh.invalid = true
			return fresh
		}
		if s.Binding != fresh.Binding {
			return fresh
		}
	}
	if s.Version < readStateVersion || s.Binding == "" {
		fresh.AttentionOverflow = true
		fresh.HasSeq, fresh.LastSeq = s.HasSeq, s.LastSeq
		return fresh
	}
	if !a.children {
		s.Children, s.ChildOverflow = nil, false
	}
	s.Version = a.stateVersion()
	return s
}

func (a *Adapter) save(s readState) error {
	if s.invalid {
		return errors.New("the sessionpipe reader record is invalid")
	}
	if s.Version >= readStateVersion {
		s.Binding = a.binding()
	}
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(a.statePath(), b, 0o600, false)
}

func unknown() decide.Observation {
	return decide.Observation{State: decide.Unknown, ErrorClass: decide.ErrNone, Evidence: evidence.Detail{Source: EvidenceSource, Category: "unavailable", Code: "unavailable"}}
}

func (a *Adapter) Observe(ctx context.Context) (decide.Observation, error) {
	a.observedLimit = time.Time{}
	return a.readEvents(ctx, true)
}

func (a *Adapter) Peek(ctx context.Context) (decide.Observation, error) {
	return a.readEvents(ctx, false)
}

func (a *Adapter) readEvents(ctx context.Context, keep bool) (decide.Observation, error) {
	if err := ctx.Err(); err != nil {
		return unknown(), err
	}
	s := a.load()
	if s.invalid {
		return unknown(), errors.New("the sessionpipe reader record cannot be interpreted")
	}
	before, err := snapshot.Stat(a.file)
	if err != nil {
		return unknown(), fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	if !before.Mode().IsRegular() {
		return unknown(), ErrNotRegular
	}
	if refused, known := othersCanWrite(a.file, before); known && refused {
		return unknown(), ErrWritableByOthers
	}
	f, err := openEvents(a.file)
	if err != nil {
		return unknown(), fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return unknown(), fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return unknown(), errors.New("the sessionpipe events file changed while it was opened; the next check reads it again")
	}
	size, id := info.Size(), fileIdentity(f, info)
	replaced := s.Offset > size || size < s.Size || (s.FileID != "" && id != "" && id != s.FileID) || !a.samePrefix(f, s)
	if replaced {
		s.AttentionOverflow = s.AttentionOverflow || s.Seen || s.HasSeq
		s.ChildOverflow = s.ChildOverflow || len(s.Children) > 0
		s.rewind()
	}
	caughtUp, rerr := a.read(f, size, &s)
	if rerr != nil {
		return unknown(), rerr
	}
	if !keep {
		return a.observeLimits(a.observation(s, caughtUp), s, caughtUp, false), nil
	}
	if err := a.remember(f, size, &s); err != nil {
		return unknown(), err
	}
	s.Size, s.FileID = size, id
	if err := a.save(s); err != nil {
		return unknown(), fmt.Errorf("the sessionpipe reader's record cannot be saved: %w", pathless(err))
	}
	return a.observeLimits(a.observation(s, caughtUp), s, caughtUp, true), nil
}

func (a *Adapter) samePrefix(f *os.File, s readState) bool {
	if s.PrefixLen == 0 {
		return true
	}
	b := make([]byte, s.PrefixLen)
	if _, err := f.ReadAt(b, 0); err != nil {
		return false
	}
	return hash(b) == s.Prefix
}

func (a *Adapter) remember(f *os.File, size int64, s *readState) error {
	n := int64(prefixLen)
	if size < n {
		n = size
	}
	if int(n) == s.PrefixLen {
		return nil
	}
	b := make([]byte, n)
	if _, err := f.ReadAt(b, 0); err != nil && !errors.Is(err, io.EOF) {
		return fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(err))
	}
	s.Prefix, s.PrefixLen = hash(b), int(n)
	return nil
}

func hash(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func (a *Adapter) read(f *os.File, size int64, s *readState) (bool, error) {
	if a.limitsFile != "" && s.ErrorSeq == nil && (s.Phase == "error" || s.Phase == "ended") {
		a.recoverTurn(f, size, s)
	}
	return a.readLines(f, size, s, a.apply)
}

func (a *Adapter) recoverTurn(f *os.File, size int64, s *readState) {
	closed := s.closed()
	var prior readState
	replayed := size-s.Offset < MaxReadPerCheck && a.replayTail(f, s.Offset, size, &prior, a.apply) &&
		prior.HasSeq && prior.LastSeq == s.LastSeq && closed == prior.closed()
	foundTurn := !prior.LastTurnAt.IsZero() && prior.LastTurnAt.Equal(s.LastTurnAt)
	if replayed && !prior.failedTurn() && (size <= MaxReadPerCheck || foundTurn) {
		if closed {
			s.Phase = "closed"
		} else {
			s.Phase = "noticed_error"
		}
		return
	}
	s.TurnID = ""
	if replayed && prior.failedTurn() {
		s.ErrorSeq, s.TurnID = prior.ErrorSeq, prior.TurnID
	}
	if closed {
		s.Phase = "closed_failed"
	} else {
		s.Phase = "failed"
	}
}

func (a *Adapter) replayTail(f *os.File, offset, size int64, cursor *readState, apply func([]byte, *readState) error) bool {
	if size > MaxReadPerCheck {
		cursor.Offset, cursor.Skipping = size-MaxReadPerCheck, true
	}
	caughtUp, err := a.readLines(f, offset, cursor, apply)
	return err == nil && caughtUp && cursor.Offset == offset
}

func (a *Adapter) readLines(f *os.File, size int64, s *readState, apply func([]byte, *readState) error) (caughtUp bool, err error) {
	want := size - s.Offset
	if want <= 0 {
		return true, nil
	}
	caughtUp = true
	if want > MaxReadPerCheck {
		want, caughtUp = MaxReadPerCheck, false
	}
	buf := make([]byte, want)
	n, rerr := f.ReadAt(buf, s.Offset)
	if rerr != nil && !errors.Is(rerr, io.EOF) {
		return false, fmt.Errorf("the sessionpipe events file cannot be read: %w", pathless(rerr))
	}
	buf = buf[:n]
	pos := 0
	for pos < len(buf) {
		nl := bytes.IndexByte(buf[pos:], '\n')
		if nl < 0 {
			rest := len(buf) - pos
			if s.Skipping || rest > MaxLine {
				s.Skipping = true
				s.Offset += int64(rest)
				pos = len(buf)
			}
			break
		}
		line := buf[pos : pos+nl]
		pos += nl + 1
		if s.Skipping {
			s.Skipping = false
			s.Skipped++
		} else if len(line) > MaxLine {
			s.Skipped++
		} else if len(bytes.TrimSpace(line)) > 0 {
			if err := apply(line, s); err != nil {
				return false, err
			}
		}
		s.Offset += int64(nl + 1)
	}
	return caughtUp && n == int(want), nil
}

type event struct {
	Protocol *int   `json:"protocol"`
	Type     string `json:"type"`
	Time     string `json:"time"`
	Tier     *int   `json:"tier"`
	Harness  struct {
		Name string `json:"name"`
	} `json:"harness"`
	Session struct {
		ID          string          `json:"id"`
		Seq         *int64          `json:"seq"`
		ParentID    json.RawMessage `json:"parent_id"`
		DelegatedBy json.RawMessage `json:"delegated_by"`
	} `json:"session"`
	Data struct {
		Reason      string `json:"reason"`
		Kind        string `json:"kind"`
		AttentionID string `json:"attention_id"`
		Background  *int   `json:"background"`
		TurnID      string `json:"turn_id"`
	} `json:"data"`
}

func idWord(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == ':', r == '-':
		default:
			return false
		}
	}
	return true
}

func opaqueID(s string) bool {
	if s == "" || len(s) > 128 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] <= ' ' || s[i] > '~' {
			return false
		}
	}
	return true
}

func idToken(id string) string {
	h := sha256.Sum256([]byte("sessionpipe-id\x00" + id))
	return hex.EncodeToString(h[:8])
}

func (a *Adapter) apply(line []byte, s *readState) error {
	var e event
	if json.Unmarshal(line, &e) != nil {
		s.Skipped++
		return nil
	}
	if e.Tier == nil || *e.Tier != 0 || e.Protocol == nil || *e.Protocol != 1 {
		return ErrNotTierZero
	}
	if e.Harness.Name != a.harness || e.Session.ID != a.id {
		if a.children {
			a.applyChild(e, s)
		}
		return nil
	}
	if e.Session.Seq == nil || *e.Session.Seq < 0 || *e.Session.Seq > (1<<53)-1 {
		s.Skipped++
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, e.Time)
	if err != nil {
		return nil
	}
	if now := a.now(); at.After(now.Add(5 * time.Minute)) {
		at = now
	}
	if e.Session.Seq != nil {
		if s.HasSeq && *e.Session.Seq <= s.LastSeq {
			return nil
		}
	}
	wasClosed := s.closed()
	if !a.applyType(e, s) {
		return nil
	}
	if e.Session.Seq != nil {
		s.HasSeq, s.LastSeq = true, *e.Session.Seq
	}
	s.Seen = true
	if at.After(s.LastAt) && !(wasClosed && s.closed()) {
		s.LastAt = at
	}
	if (e.Type == "turn.started" || e.Type == "turn.ended") && at.After(s.LastTurnAt) {
		s.LastTurnAt = at
	}
	return nil
}

func (s readState) closed() bool {
	return s.Phase == "ended" || s.Phase == "closed" || s.Phase == "closed_failed"
}

func (s *readState) reopen() {
	switch s.Phase {
	case "closed_failed":
		s.Phase = "reopened_failed"
	case "ended", "closed":
		s.Phase = "idle"
	}
}

func (s readState) failedTurn() bool {
	switch s.Phase {
	case "failed", "closed_failed", "reopened_failed", "working_failed":
		return true
	}
	return false
}

func (a *Adapter) applyType(e event, s *readState) bool {
	d := e.Data
	switch e.Type {
	case "session.started":
		if s.failedTurn() {
			s.Phase = "reopened_failed"
		} else {
			s.Phase = "idle"
		}
		s.Background = 0
	case "session.heartbeat":
		switch s.Phase {
		case "reopened_failed":
			s.Phase = "working_failed"
		case "", "idle":
			s.Phase = "active"
		}
	case "turn.started":
		s.Phase, s.Background, s.Attention, s.TurnID = "active", 0, nil, ""
		s.ErrorSeq = nil
		if a.limitsFile != "" {
			s.Phase = "turn"
		}
		if opaqueID(d.TurnID) {
			s.TurnID = idToken(d.TurnID)
		}
	case "turn.ended":
		started := s.Phase == "turn"
		switch d.Reason {
		case "stop", "interrupt":
			s.Phase = "idle"
		case "error":
			s.Phase = "error"
		default:
			return false
		}
		s.ErrorSeq = nil
		if a.limitsFile != "" {
			if !started {
				s.TurnID = ""
			}
			if d.Reason == "error" {
				s.Phase = "failed"
				s.ErrorSeq = e.Session.Seq
				if s.TurnID == "" {
					s.TurnID = idToken(fmt.Sprintf("end\x00%d", *e.Session.Seq))
				}
			}
		}
		s.Attention, s.Background = nil, 0
		if d.Background != nil && *d.Background > 0 {
			s.Background = min(*d.Background, 1000)
		}
		if opaqueID(d.TurnID) {
			s.TurnID = idToken(d.TurnID)
		}
	case "attention.needed":
		switch d.Kind {
		case "permission", "question", "elicitation":
			if !opaqueID(d.AttentionID) {
				return false
			}
			s.reopen()
			tok := idToken(d.AttentionID)
			for _, id := range s.Attention {
				if id == tok {
					return true
				}
			}
			if len(s.Attention) >= maxAttentions {
				s.AttentionOverflow = true
				s.Attention = s.Attention[1:]
			}
			s.Attention = append(s.Attention, tok)
		case "idle", "error":
			switch {
			case s.Phase == "closed_failed", s.Phase == "working_failed" && d.Kind == "idle":
				s.Phase = "reopened_failed"
			case !s.failedTurn():
				s.Phase = d.Kind
			}
		default:
			return false
		}
	case "attention.cleared":
		if !opaqueID(d.AttentionID) {
			return false
		}
		tok := idToken(d.AttentionID)
		kept := s.Attention[:0]
		for _, id := range s.Attention {
			if id != tok {
				kept = append(kept, id)
			}
		}
		s.Attention = kept
		if len(s.Attention) == 0 {
			s.Attention = nil
		}
	case "session.ended", "session.forgotten":
		if s.failedTurn() {
			s.Phase = "closed_failed"
		} else if a.limitsFile != "" {
			s.Phase = "closed"
		} else {
			s.Phase = "ended"
		}
		s.Attention, s.Background = nil, 0
	default:
		return false
	}
	return true
}

func (a *Adapter) observation(s readState, caughtUp bool) decide.Observation {
	return a.observationOf(s, caughtUp, a.now().Sub(s.LastAt) > a.staleAfter)
}

func (a *Adapter) observationOf(s readState, caughtUp, silent bool) decide.Observation {
	o := unknown()
	if s.invalid || s.AttentionOverflow || !caughtUp || !s.Seen {
		return o
	}
	if s.closed() {
		o.State, o.Gone, o.GoneSince = decide.Idle, true, s.LastAt
		return o
	}
	if silent || a.limitsFile != "" && s.failedTurn() && s.ErrorSeq == nil {
		return o
	}
	o.Background = s.Background
	if a.children {
		o.ActiveChildren, o.ChildrenUnverified = a.childWork(s)
	}
	switch {
	case len(s.Attention) > 0:
		o.State, o.AwaitingInput = decide.Active, true
	case s.Phase == "active" || s.Phase == "turn" || s.Phase == "working_failed":
		o.State = decide.Active
	case s.Phase == "idle" || s.Phase == "reopened_failed":
		o.State = decide.Idle
	case s.Phase == "error" || s.Phase == "noticed_error" || s.Phase == "failed":
		o.State, o.ErrorClass, o.ErrorTurn = decide.Error, decide.ErrUnknown, s.TurnID
	}
	return o
}

func pathless(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}
