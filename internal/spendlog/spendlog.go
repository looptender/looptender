package spendlog

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"math"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const FileName = "spend.json"

const lockName = "spend"

const (
	maxBytes = 8 << 20
	keepFor  = 14 * 24 * time.Hour
	lockWait = 3 * time.Second
)

var keepTurns = 5000

var ErrUnreadable = errors.New("the loop's spend record (" + FileName + ") could not be read")

var ErrNoUnknownTurn = errors.New("no metered turn with unknown spend, or dated ahead of this device's clock, has that ID")

type Turn struct {
	ID        string    `json:"id"`
	Route     string    `json:"route"`
	At        time.Time `json:"at"`
	Turn      string    `json:"turn,omitempty"`
	Open      bool      `json:"open,omitempty"`
	CostUSD   *float64  `json:"estimatedCostUsd,omitempty"`
	Basis     string    `json:"priceBasis,omitempty"`
	Counted   string    `json:"costCounted,omitempty"`
	NoUsage   bool      `json:"noUsageReported,omitempty"`
	ClearedAt time.Time `json:"clearedAt,omitzero"`
}

type File struct {
	Version  int    `json:"version"`
	Turns    []Turn `json:"turns"`
	HeldTurn string `json:"heldTurn,omitempty"`
}

func Load(stateDir string) (File, error) {
	b, err := snapshot.ReadRecord(filepath.Join(stateDir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return File{Version: 1}, nil
	}
	if err != nil || len(b) > maxBytes {
		return File{}, ErrUnreadable
	}
	var f File
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if dec.Decode(&f) != nil || f.Version != 1 {
		return File{}, ErrUnreadable
	}
	seen := map[string]bool{}
	for _, r := range f.Turns {
		if r.ID == "" || r.Route == "" || r.At.IsZero() || seen[r.ID] || (r.CostUSD != nil && !validCost(*r.CostUSD)) {
			return File{}, ErrUnreadable
		}
		seen[r.ID] = true
	}
	return f, nil
}

func validCost(v float64) bool { return v >= 0 && !math.IsInf(v, 0) }

func Update(stateDir string, change func(*File) error) (File, error) {
	var guard *lock.Lock
	var err error
	for until := time.Now().Add(lockWait); ; time.Sleep(20 * time.Millisecond) {
		if guard, err = lock.AcquireNamed(stateDir, lockName); !errors.Is(err, lock.ErrHeld) || time.Now().After(until) {
			break
		}
	}
	if err != nil {
		return File{}, err
	}
	defer guard.Release()
	f, err := Load(stateDir)
	if err != nil {
		return File{}, err
	}
	before, err := json.Marshal(f)
	if err != nil {
		return File{}, err
	}
	if err := change(&f); err != nil {
		return File{}, err
	}
	f.prune()
	after, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return File{}, err
	}
	var compact bytes.Buffer
	if json.Compact(&compact, after) == nil && bytes.Equal(compact.Bytes(), before) {
		return f, nil
	}
	if err := snapshot.WriteFileAtomic(filepath.Join(stateDir, FileName), append(after, '\n'), 0o600, true); err != nil {
		return File{}, errors.New("the loop's spend record (" + FileName + ") could not be written")
	}
	return f, nil
}

func (f *File) prune() {
	var latest time.Time
	for _, r := range f.Turns {
		if r.At.After(latest) {
			latest = r.At
		}
	}
	excess := len(f.Turns) - keepTurns
	kept := f.Turns[:0:0]
	for i, r := range f.Turns {
		if i >= excess || r.Unknown() || latest.Sub(r.At) <= keepFor {
			kept = append(kept, r)
		}
	}
	f.Turns = kept
}

func (r Turn) Unknown() bool { return (r.CostUSD == nil || r.Open) && r.ClearedAt.IsZero() }

func (r Turn) Marks() decide.SpendMarks {
	if r.CostUSD == nil {
		return decide.SpendMarks{}
	}
	return decide.MarkSpend(*r.CostUSD, r.Basis, r.Counted)
}

func (f File) RunningTurn(route, turn string) string {
	untagged := ""
	for _, r := range f.Turns {
		if !r.Open || r.Route != route || !r.ClearedAt.IsZero() {
			continue
		}
		if turn != "" && r.Turn == turn {
			return r.ID
		}
		if r.Turn == "" {
			untagged = r.ID
		}
	}
	return untagged
}

func (f File) Records(running string) []decide.SpendRecord {
	out := make([]decide.SpendRecord, 0, len(f.Turns))
	for _, r := range f.Turns {
		if r.Open && r.ID == running {
			continue
		}
		rec := decide.SpendRecord{ID: r.ID, Route: r.Route, At: r.At, NoUsage: r.NoUsage}
		if r.CostUSD != nil && !r.Open {
			rec.Known, rec.CostUSD, rec.Marks = true, *r.CostUSD, r.Marks()
		}
		out = append(out, rec)
		if !r.ClearedAt.IsZero() {
			out = append(out, decide.SpendRecord{Route: r.Route, At: r.At, Clears: r.ID})
		}
	}
	return out
}

func (f *File) Begin(route string, at time.Time) (string, error) {
	id, err := newID()
	if err != nil {
		return "", err
	}
	f.Turns = append(f.Turns, Turn{ID: id, Route: route, At: at.UTC(), Open: true})
	return id, nil
}

func newID() (string, error) {
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", errors.New("a spend record ID could not be made")
	}
	return "turn-" + hex.EncodeToString(b[:]), nil
}

func (f *File) Tag(id, turn string) {
	for i := range f.Turns {
		if f.Turns[i].ID == id {
			f.Turns[i].Turn = turn
		}
	}
}

func (f *File) Drop(id string) {
	kept := f.Turns[:0:0]
	for _, r := range f.Turns {
		if r.ID != id {
			kept = append(kept, r)
		}
	}
	f.Turns = kept
}

func (f *File) Settle(route string, s adapter.TurnSpend, now time.Time) error {
	turn, ended, cost := s.ID, s.EndedAt, s.CostUSD
	if cost != nil && !validCost(*cost) {
		cost = nil
	}
	if ended.IsZero() {
		ended = now
	}
	match := -1
	for i, r := range f.Turns {
		if r.Route != route {
			continue
		}
		if r.Turn == turn {
			if !r.Open {
				return nil
			}
			match = i
			break
		}
		if r.Open && r.Turn == "" && r.ClearedAt.IsZero() && !ended.Before(r.At) {
			match = i
		}
	}
	if match < 0 {
		if _, err := f.Begin(route, earlier(ended, now)); err != nil {
			return err
		}
		match = len(f.Turns) - 1
	}
	r := &f.Turns[match]
	r.Turn, r.Open, r.CostUSD, r.Basis, r.Counted = turn, false, cost, s.Basis, s.Counted
	r.NoUsage = s.NoUsage && cost == nil
	if cost == nil {
		r.ClearedAt, r.Basis, r.Counted = time.Time{}, "", ""
	}
	if at := earlier(ended, now); at.After(r.At) {
		r.At = at.UTC()
	}
	return nil
}

func earlier(a, b time.Time) time.Time {
	if a.Before(b) {
		return a
	}
	return b
}

func (f *File) Clear(id string, at time.Time) (Turn, error) {
	for i := range f.Turns {
		r := &f.Turns[i]
		if r.ID != id || (!r.Unknown() && !r.At.After(at)) {
			continue
		}
		if r.Unknown() {
			r.ClearedAt = at.UTC()
		}
		if r.At.After(at) {
			r.At = at.UTC()
		}
		return *r, nil
	}
	return Turn{}, ErrNoUnknownTurn
}

func (f File) Find(id string) (Turn, bool) {
	for _, r := range f.Turns {
		if r.ID == id {
			return r, true
		}
	}
	return Turn{}, false
}

func (f File) Unanswered(now time.Time) []Turn {
	var out []Turn
	for _, r := range f.Turns {
		if r.Unknown() || r.At.After(now) {
			out = append(out, r)
		}
	}
	return out
}
