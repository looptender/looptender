package loopmsg

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	LockName      = "messages"
	SchemaVersion = 1

	KindReport = "report"
	KindReply  = "reply"

	StateQueued    = "queued"
	StateDelivered = "delivered"

	MaxBodyBytes = 2048
	MaxQueued    = 32
	MaxPerDay    = 20
	MaxUnread    = 64
	MaxFileBytes = 256 * 1024
	MaxReadBytes = 2 * MaxFileBytes
	MaxPairs     = 256
	Expiry       = 7 * 24 * time.Hour

	stateChangeHeadroom = 160
	carryFile           = "loop-messages.json"

	pairsFile = "pairs.json"
	lockWait  = 2 * time.Second
)

var (
	ErrInvalid    = errors.New("the messages record is unreadable or invalid; nothing was written; a person can inspect it")
	ErrNotAllowed = errors.New("no person has allowed messages from this loop to that loop")
	ErrFull       = errors.New("the recipient already has the most queued messages it may hold")
	ErrUnread     = errors.New("the recipient already holds 64 carried messages it has not read; nothing is dropped, so new messages are refused until it reads some or they expire")
	ErrTooLarge   = errors.New("the recipient's mailbox has no room for a message this size; a shorter one may fit, and room returns as messages are read or expire")
	ErrDailyCap   = errors.New("this pair has sent the most messages allowed today (UTC)")
	ErrBody       = errors.New("the message body must be 1 to 2048 bytes of UTF-8 text without control characters other than newline and tab")
	ErrKind       = errors.New("the kind must be report or reply")
	ErrNotFound   = errors.New("no such message for this loop")
	ErrSelf       = errors.New("a loop cannot send a message to itself")

	keyPattern  = regexp.MustCompile(`^[0-9a-f]{32}$`)
	idPattern   = regexp.MustCompile(`^msg_[0-9a-f]{32}$`)
	namePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)
)

type Loop struct {
	Key  string `json:"key"`
	Name string `json:"name"`
}

type Message struct {
	ID          string     `json:"id"`
	From        Loop       `json:"from"`
	To          Loop       `json:"to"`
	Kind        string     `json:"kind"`
	ReplyTo     string     `json:"replyTo,omitempty"`
	SentAt      time.Time  `json:"sentAt"`
	Body        string     `json:"body"`
	State       string     `json:"state"`
	DeliveredAt *time.Time `json:"deliveredAt,omitempty"`
}

type SentCount struct {
	From  string `json:"from"`
	Day   string `json:"day"`
	Count int    `json:"count"`
}

type Box struct {
	Recipient  string
	Messages   []Message
	Sent       []SentCount
	Unreadable int
	bad        []json.RawMessage
}

type boxFile struct {
	SchemaVersion int               `json:"schemaVersion"`
	Recipient     string            `json:"recipient"`
	Messages      []json.RawMessage `json:"messages"`
	Sent          []SentCount       `json:"sent"`
}

type Pair struct {
	From      Loop      `json:"from"`
	To        Loop      `json:"to"`
	AllowedAt time.Time `json:"allowedAt"`
	By        string    `json:"by"`
}

type Pairs struct {
	SchemaVersion int    `json:"schemaVersion"`
	Pairs         []Pair `json:"pairs"`
}

func Dir() (string, error) {
	return userdir.State("messages")
}

func KeyOf(stateDir string) string {
	p := filepath.Clean(stateDir)
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	if r, err := filepath.EvalSymlinks(p); err == nil {
		p = r
	}
	sum := sha256.Sum256([]byte(p))
	return hex.EncodeToString(sum[:16])
}

func LoopOf(stateDir, name string) Loop {
	return Loop{Key: KeyOf(stateDir), Name: name}
}

func ValidBody(body string) error {
	if body == "" || len(body) > MaxBodyBytes || !utf8.ValidString(body) || strings.TrimSpace(body) == "" {
		return ErrBody
	}
	for _, r := range body {
		if r == '\n' || r == '\t' {
			continue
		}
		if unicode.IsControl(r) || r == utf8.RuneError {
			return ErrBody
		}
	}
	return nil
}

func validLoop(l Loop) bool {
	return keyPattern.MatchString(l.Key) && namePattern.MatchString(l.Name)
}

func validKind(k string) bool {
	return k == KindReport || k == KindReply
}

func validMessage(m Message, recipient string) bool {
	if !idPattern.MatchString(m.ID) || !validLoop(m.From) || !validLoop(m.To) || m.To.Key != recipient || !validKind(m.Kind) {
		return false
	}
	if m.ReplyTo != "" && !idPattern.MatchString(m.ReplyTo) {
		return false
	}
	if m.SentAt.IsZero() || ValidBody(m.Body) != nil {
		return false
	}
	switch m.State {
	case StateQueued:
		return m.DeliveredAt == nil
	case StateDelivered:
		return m.DeliveredAt != nil
	}
	return false
}

func boxPath(dir, recipient string) string {
	return filepath.Join(dir, "box-"+recipient+".json")
}

func private(info os.FileInfo) bool {
	return runtime.GOOS == "windows" || info.Mode().Perm()&0o077 == 0
}

func checkDir(dir string) (bool, error) {
	if dir == "" || !filepath.IsAbs(dir) {
		return false, ErrInvalid
	}
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.IsDir() || !private(info) {
		return false, ErrInvalid
	}
	return true, nil
}

func readFile(path string) ([]byte, bool, error) {
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || !private(info) || info.Size() > MaxReadBytes {
		return nil, false, ErrInvalid
	}
	f, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, ErrInvalid
	}
	defer f.Close()
	finfo, err := f.Stat()
	if err != nil || !os.SameFile(info, finfo) {
		return nil, false, ErrInvalid
	}
	data, err := io.ReadAll(io.LimitReader(f, MaxReadBytes+1))
	if err != nil || len(data) > MaxReadBytes {
		return nil, false, ErrInvalid
	}
	return data, true, nil
}

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(v) != nil || dec.Decode(new(any)) != io.EOF {
		return ErrInvalid
	}
	return nil
}

func loadBox(dir, recipient string) (Box, error) {
	empty := Box{Recipient: recipient, Messages: []Message{}, Sent: []SentCount{}}
	if !keyPattern.MatchString(recipient) {
		return Box{}, ErrInvalid
	}
	exists, err := checkDir(dir)
	if err != nil || !exists {
		return empty, err
	}
	data, found, err := readFile(boxPath(dir, recipient))
	if err != nil || !found {
		return empty, err
	}
	var f boxFile
	if decodeStrict(data, &f) != nil || f.SchemaVersion != SchemaVersion || f.Recipient != recipient {
		return Box{}, ErrInvalid
	}
	for _, s := range f.Sent {
		if !keyPattern.MatchString(s.From) || s.Count < 0 || len(s.Day) != 10 {
			return Box{}, ErrInvalid
		}
	}
	b := empty
	if f.Sent != nil {
		b.Sent = f.Sent
	}
	seen := map[string]bool{}
	for _, raw := range f.Messages {
		var m Message
		if decodeStrict(raw, &m) != nil || !validMessage(m, recipient) || seen[m.ID] {
			b.bad = append(b.bad, raw)
			continue
		}
		seen[m.ID] = true
		b.Messages = append(b.Messages, m)
	}
	b.Unreadable = len(b.bad)
	return b, nil
}

func LoadPairs(dir string) (Pairs, error) {
	empty := Pairs{SchemaVersion: SchemaVersion, Pairs: []Pair{}}
	exists, err := checkDir(dir)
	if err != nil || !exists {
		return empty, err
	}
	data, found, err := readFile(filepath.Join(dir, pairsFile))
	if err != nil || !found {
		return empty, err
	}
	var p Pairs
	if decodeStrict(data, &p) != nil || p.SchemaVersion != SchemaVersion || len(p.Pairs) > MaxPairs {
		return Pairs{}, ErrInvalid
	}
	seen := map[[2]string]bool{}
	for _, x := range p.Pairs {
		k := [2]string{x.From.Key, x.To.Key}
		if !validLoop(x.From) || !validLoop(x.To) || x.From.Key == x.To.Key || x.AllowedAt.IsZero() || x.By == "" || seen[k] {
			return Pairs{}, ErrInvalid
		}
		seen[k] = true
	}
	if p.Pairs == nil {
		p.Pairs = []Pair{}
	}
	return p, nil
}

func (p Pairs) Allowed(from, to string) bool {
	for _, x := range p.Pairs {
		if x.From.Key == from && x.To.Key == to {
			return true
		}
	}
	return false
}

func acquire(dir string) (*lock.Lock, error) {
	if _, err := checkDir(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if _, err := checkDir(dir); err != nil {
		return nil, err
	}
	deadline := time.Now().Add(lockWait)
	for {
		held, err := lock.AcquireNamed(dir, LockName)
		if err == nil {
			return held, nil
		}
		if !errors.Is(err, lock.ErrHeld) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func encode(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func compact(v any) (json.RawMessage, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return json.RawMessage(bytes.TrimRight(buf.Bytes(), "\n")), nil
}

func Unread(b Box) int {
	n := 0
	for _, m := range b.Messages {
		if m.State == StateDelivered {
			n++
		}
	}
	return n
}

func writeJSON(path string, v any) error {
	data, err := encode(v)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(path, data, 0o600, true)
}

func dayOf(t time.Time) string {
	return t.UTC().Format("2006-01-02")
}

func expire(b *Box, now time.Time) {
	kept := b.Messages[:0]
	for _, m := range b.Messages {
		if now.Before(m.SentAt.Add(Expiry)) {
			kept = append(kept, m)
		}
	}
	b.Messages = kept
}

func prune(b *Box, now time.Time) {
	expire(b, now)
	today := dayOf(now)
	sent := b.Sent[:0]
	for _, s := range b.Sent {
		if s.Day == today {
			sent = append(sent, s)
		}
	}
	b.Sent = sent
}

func fileOf(b Box) (boxFile, error) {
	f := boxFile{SchemaVersion: SchemaVersion, Recipient: b.Recipient, Messages: []json.RawMessage{}, Sent: b.Sent}
	if f.Sent == nil {
		f.Sent = []SentCount{}
	}
	for _, m := range b.Messages {
		raw, err := compact(m)
		if err != nil {
			return boxFile{}, err
		}
		f.Messages = append(f.Messages, raw)
	}
	f.Messages = append(f.Messages, b.bad...)
	return f, nil
}

func saveBox(dir string, b Box, now time.Time) error {
	prune(&b, now)
	f, err := fileOf(b)
	if err != nil {
		return err
	}
	return writeJSON(boxPath(dir, b.Recipient), f)
}

func fits(b Box) bool {
	f, err := fileOf(b)
	if err != nil {
		return false
	}
	data, err := encode(f)
	return err == nil && len(data)+stateChangeHeadroom*(len(b.Messages)+len(b.bad)) <= MaxFileBytes
}

func queued(b Box) int {
	n := 0
	for _, m := range b.Messages {
		if m.State == StateQueued {
			n++
		}
	}
	return n
}

func newID() (string, error) {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	return "msg_" + hex.EncodeToString(raw[:]), nil
}

type SendRequest struct {
	From    Loop
	To      Loop
	Kind    string
	ReplyTo string
	Body    string
}

func Send(dir string, req SendRequest, now time.Time) (Message, error) {
	now = now.UTC()
	if !validLoop(req.From) || !validLoop(req.To) {
		return Message{}, ErrInvalid
	}
	if req.From.Key == req.To.Key {
		return Message{}, ErrSelf
	}
	if !validKind(req.Kind) {
		return Message{}, ErrKind
	}
	if req.ReplyTo != "" && !idPattern.MatchString(req.ReplyTo) {
		return Message{}, fmt.Errorf("%w: --reply-to must be a message ID", ErrNotFound)
	}
	if err := ValidBody(req.Body); err != nil {
		return Message{}, err
	}
	held, err := acquire(dir)
	if err != nil {
		return Message{}, err
	}
	defer held.Release()
	pairs, err := LoadPairs(dir)
	if err != nil {
		return Message{}, err
	}
	if !pairs.Allowed(req.From.Key, req.To.Key) {
		return Message{}, ErrNotAllowed
	}
	b, err := loadBox(dir, req.To.Key)
	if err != nil {
		return Message{}, err
	}
	prune(&b, now)
	if queued(b) >= MaxQueued {
		return Message{}, ErrFull
	}
	if Unread(b) >= MaxUnread {
		return Message{}, ErrUnread
	}
	today := dayOf(now)
	idx := -1
	for i, s := range b.Sent {
		if s.From == req.From.Key && s.Day == today {
			idx = i
		}
	}
	if idx >= 0 && b.Sent[idx].Count >= MaxPerDay {
		return Message{}, ErrDailyCap
	}
	id, err := newID()
	if err != nil {
		return Message{}, err
	}
	m := Message{ID: id, From: req.From, To: req.To, Kind: req.Kind, ReplyTo: req.ReplyTo, SentAt: now, Body: req.Body, State: StateQueued}
	b.Messages = append(b.Messages, m)
	prune(&b, now)
	if !fits(b) {
		return Message{}, ErrTooLarge
	}
	if idx >= 0 {
		b.Sent[idx].Count++
	} else {
		b.Sent = append(b.Sent, SentCount{From: req.From.Key, Day: today, Count: 1})
	}
	if err := saveBox(dir, b, now); err != nil {
		return Message{}, err
	}
	return m, nil
}

func Deliverable(dir, recipient string, now time.Time) ([]Message, error) {
	if !keyPattern.MatchString(recipient) {
		return nil, ErrInvalid
	}
	b, err := loadBox(dir, recipient)
	if err != nil || len(b.Messages) == 0 {
		return nil, err
	}
	pairs, err := LoadPairs(dir)
	if err != nil {
		return nil, err
	}
	var out []Message
	for _, m := range b.Messages {
		if m.State == StateQueued && now.Before(m.SentAt.Add(Expiry)) && pairs.Allowed(m.From.Key, recipient) {
			out = append(out, m)
		}
	}
	return out, nil
}

func setState(dir, recipient string, ids []string, from, to string, now time.Time) error {
	if len(ids) == 0 {
		return nil
	}
	now = now.UTC()
	held, err := acquire(dir)
	if err != nil {
		return err
	}
	defer held.Release()
	b, err := loadBox(dir, recipient)
	if err != nil {
		return err
	}
	want := map[string]bool{}
	for _, id := range ids {
		want[id] = true
	}
	for i := range b.Messages {
		m := &b.Messages[i]
		if !want[m.ID] || m.State != from {
			continue
		}
		m.State = to
		if to == StateDelivered {
			at := now
			m.DeliveredAt = &at
		} else {
			m.DeliveredAt = nil
		}
	}
	return saveBox(dir, b, now)
}

func MarkDelivered(dir, recipient string, ids []string, now time.Time) error {
	return setState(dir, recipient, ids, StateQueued, StateDelivered, now)
}

func Requeue(dir, recipient string, ids []string, now time.Time) error {
	return setState(dir, recipient, ids, StateDelivered, StateQueued, now)
}

func Read(dir, recipient, id, fromName string, now time.Time) ([]Message, error) {
	now = now.UTC()
	if (id == "") == (fromName == "") {
		return nil, ErrNotFound
	}
	held, err := acquire(dir)
	if err != nil {
		return nil, err
	}
	defer held.Release()
	b, err := loadBox(dir, recipient)
	if err != nil {
		return nil, err
	}
	pairs, perr := LoadPairs(dir)
	prune(&b, now)
	var out []Message
	kept := b.Messages[:0]
	for _, m := range b.Messages {
		readable := m.State == StateDelivered || (m.State == StateQueued && perr == nil && pairs.Allowed(m.From.Key, recipient))
		match := (id != "" && m.ID == id) || (fromName != "" && m.From.Name == fromName)
		if readable && match {
			out = append(out, m)
			continue
		}
		kept = append(kept, m)
	}
	if len(out) == 0 {
		return nil, ErrNotFound
	}
	b.Messages = kept
	if err := saveBox(dir, b, now); err != nil {
		return nil, err
	}
	return out, nil
}

func List(dir, recipient string) (Box, error) {
	return loadBox(dir, recipient)
}

func Allow(dir string, from, to Loop, by string, now time.Time) (bool, error) {
	if !validLoop(from) || !validLoop(to) || by == "" {
		return false, ErrInvalid
	}
	if from.Key == to.Key {
		return false, ErrSelf
	}
	held, err := acquire(dir)
	if err != nil {
		return false, err
	}
	defer held.Release()
	p, err := LoadPairs(dir)
	if err != nil {
		return false, err
	}
	if p.Allowed(from.Key, to.Key) {
		return false, nil
	}
	if len(p.Pairs) >= MaxPairs {
		return false, ErrFull
	}
	p.Pairs = append(p.Pairs, Pair{From: from, To: to, AllowedAt: now.UTC(), By: by})
	sort.SliceStable(p.Pairs, func(i, j int) bool { return p.Pairs[i].AllowedAt.Before(p.Pairs[j].AllowedAt) })
	return true, writeJSON(filepath.Join(dir, pairsFile), p)
}

func Withdraw(dir, fromKey, toKey string) (bool, error) {
	held, err := acquire(dir)
	if err != nil {
		return false, err
	}
	defer held.Release()
	p, err := LoadPairs(dir)
	if err != nil {
		return false, err
	}
	kept := p.Pairs[:0]
	removed := false
	for _, x := range p.Pairs {
		if x.From.Key == fromKey && x.To.Key == toKey {
			removed = true
			continue
		}
		kept = append(kept, x)
	}
	if !removed {
		return false, nil
	}
	p.Pairs = kept
	return true, writeJSON(filepath.Join(dir, pairsFile), p)
}

const (
	ProblemUnreadable = "mailbox_unreadable"
	ProblemUnwritable = "mailbox_unwritable"
)

type CarryProblem struct {
	At      time.Time `json:"at"`
	Problem string    `json:"problem"`
}

func carryPath(stateDir string) string {
	return filepath.Join(stateDir, carryFile)
}

func SaveCarryProblem(stateDir string, p CarryProblem) error {
	if p.Problem != ProblemUnreadable && p.Problem != ProblemUnwritable {
		return ErrInvalid
	}
	return writeJSON(carryPath(stateDir), p)
}

func ClearCarryProblem(stateDir string) error {
	err := os.Remove(carryPath(stateDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func LoadCarryProblem(stateDir string) (*CarryProblem, error) {
	data, found, err := readFile(carryPath(stateDir))
	if err != nil || !found {
		return nil, err
	}
	var p CarryProblem
	if decodeStrict(data, &p) != nil || p.At.IsZero() || (p.Problem != ProblemUnreadable && p.Problem != ProblemUnwritable) {
		return nil, ErrInvalid
	}
	return &p, nil
}
