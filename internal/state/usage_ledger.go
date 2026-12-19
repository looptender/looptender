package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	UsageLedgerFileName    = "usage-ledger.json"
	UsageLedgerVersion     = 1
	UsageLedgerDaysKept    = 31
	UsageLedgerDedupeKept  = 64
	MaxUsageLedgerTokens   = 10_000_000_000
	MaxUsageLedgerCostUSD  = 1_000_000.0
	maxUsageLedgerBytes    = 256 << 10
	maxUsageLedgerKeyBytes = 128
)

type UsageLedgerEntry struct {
	At              time.Time
	Target          string
	TurnID          string
	Input           *int64
	CachedInput     *int64
	CacheWriteInput *int64
	Output          *int64
	ReasoningOutput *int64
	CostUSD         *float64
}

type UsageLedger struct {
	Version        int              `json:"version"`
	Since          time.Time        `json:"since"`
	LastAt         time.Time        `json:"lastAt,omitzero"`
	LastTurnKey    string           `json:"lastTurnKey,omitempty"`
	RecentTurnKeys []string         `json:"recentTurnKeys,omitempty"`
	Totals         UsageLedgerSums  `json:"totals"`
	Days           []UsageLedgerDay `json:"days"`
}

type UsageLedgerSums struct {
	Input              int64   `json:"input,omitempty"`
	CachedInput        int64   `json:"cachedInput,omitempty"`
	CacheWriteInput    int64   `json:"cacheWriteInput,omitempty"`
	Output             int64   `json:"output,omitempty"`
	ReasoningOutput    int64   `json:"reasoningOutput,omitempty"`
	CostUSD            float64 `json:"costUsd,omitempty"`
	TurnsWithTokens    int     `json:"turnsWithTokens,omitempty"`
	TurnsWithoutTokens int     `json:"turnsWithoutTokens,omitempty"`
	TurnsWithCost      int     `json:"turnsWithCost,omitempty"`
	TurnsWithoutCost   int     `json:"turnsWithoutCost,omitempty"`
}

type UsageLedgerDay struct {
	Day string `json:"day"`
	UsageLedgerSums
}

func usageLedgerTurnKey(target, turnID string) string {
	sum := sha256.Sum256([]byte(target + "\x00" + turnID))
	return hex.EncodeToString(sum[:16])
}

func sanitizeLedgerTokens(v *int64) *int64 {
	if v == nil || *v < 0 || *v > MaxUsageLedgerTokens {
		return nil
	}
	n := *v
	return &n
}

func sanitizeLedgerCost(v *float64) *float64 {
	if v == nil || math.IsNaN(*v) || math.IsInf(*v, 0) || *v < 0 || *v > MaxUsageLedgerCostUSD {
		return nil
	}
	c := *v
	return &c
}

func addTokensSat(a, b int64) int64 {
	if b <= 0 {
		return a
	}
	if a > math.MaxInt64-b {
		return math.MaxInt64
	}
	return a + b
}

func (s UsageLedgerSums) TotalTokens() int64 {
	var total int64
	total = addTokensSat(total, s.Input)
	total = addTokensSat(total, s.CachedInput)
	total = addTokensSat(total, s.CacheWriteInput)
	total = addTokensSat(total, s.Output)
	total = addTokensSat(total, s.ReasoningOutput)
	return total
}

func (s *UsageLedgerSums) add(in, cached, cacheWrite, out, reasoning *int64, cost *float64) {
	if in != nil || cached != nil || cacheWrite != nil || out != nil || reasoning != nil {
		s.TurnsWithTokens++
		if in != nil {
			s.Input += *in
		}
		if cached != nil {
			s.CachedInput += *cached
		}
		if cacheWrite != nil {
			s.CacheWriteInput += *cacheWrite
		}
		if out != nil {
			s.Output += *out
		}
		if reasoning != nil {
			s.ReasoningOutput += *reasoning
		}
	} else {
		s.TurnsWithoutTokens++
	}
	if cost != nil {
		s.TurnsWithCost++
		s.CostUSD += *cost
	} else {
		s.TurnsWithoutCost++
	}
}

func (s UsageLedgerSums) valid() bool {
	if s.Input < 0 || s.CachedInput < 0 || s.CacheWriteInput < 0 || s.Output < 0 || s.ReasoningOutput < 0 {
		return false
	}
	if s.TurnsWithTokens < 0 || s.TurnsWithoutTokens < 0 || s.TurnsWithCost < 0 || s.TurnsWithoutCost < 0 {
		return false
	}
	if math.IsNaN(s.CostUSD) || math.IsInf(s.CostUSD, 0) || s.CostUSD < 0 {
		return false
	}
	return true
}

func (l *UsageLedger) Record(e UsageLedgerEntry) bool {
	if e.At.IsZero() || e.TurnID == "" {
		return false
	}
	turnKey := usageLedgerTurnKey(e.Target, e.TurnID)
	if l.LastTurnKey == turnKey || slices.Contains(l.RecentTurnKeys, turnKey) {
		return false
	}
	at := e.At.UTC()
	l.Version = UsageLedgerVersion
	if l.Days == nil {
		l.Days = []UsageLedgerDay{}
	}
	if l.Since.IsZero() {
		l.Since = at
	} else if at.Before(l.Since) {
		return false
	}
	if at.After(l.LastAt) {
		l.LastAt = at
	}
	in := sanitizeLedgerTokens(e.Input)
	cached := sanitizeLedgerTokens(e.CachedInput)
	cacheWrite := sanitizeLedgerTokens(e.CacheWriteInput)
	out := sanitizeLedgerTokens(e.Output)
	reasoning := sanitizeLedgerTokens(e.ReasoningOutput)
	cost := sanitizeLedgerCost(e.CostUSD)

	l.Totals.add(in, cached, cacheWrite, out, reasoning, cost)

	dayKey := at.Format(time.DateOnly)
	idx := sort.Search(len(l.Days), func(i int) bool { return l.Days[i].Day >= dayKey })
	if idx == len(l.Days) || l.Days[idx].Day != dayKey {
		l.Days = append(l.Days, UsageLedgerDay{})
		copy(l.Days[idx+1:], l.Days[idx:])
		l.Days[idx] = UsageLedgerDay{Day: dayKey}
	}
	l.Days[idx].add(in, cached, cacheWrite, out, reasoning, cost)

	if drop := len(l.Days) - UsageLedgerDaysKept; drop > 0 {
		l.Days = append([]UsageLedgerDay(nil), l.Days[drop:]...)
	}

	l.LastTurnKey = turnKey
	l.RecentTurnKeys = append(l.RecentTurnKeys, turnKey)
	if drop := len(l.RecentTurnKeys) - UsageLedgerDedupeKept; drop > 0 {
		l.RecentTurnKeys = append([]string(nil), l.RecentTurnKeys[drop:]...)
	}
	return true
}

func (l *UsageLedger) valid() bool {
	if l == nil || l.Version != UsageLedgerVersion || l.Since.IsZero() || len(l.Days) > UsageLedgerDaysKept {
		return false
	}
	if !l.LastAt.IsZero() && l.LastAt.Before(l.Since) {
		return false
	}
	if len(l.LastTurnKey) > maxUsageLedgerKeyBytes || len(l.RecentTurnKeys) > UsageLedgerDedupeKept {
		return false
	}
	for _, k := range l.RecentTurnKeys {
		if k == "" || len(k) > maxUsageLedgerKeyBytes {
			return false
		}
	}
	if !l.Totals.valid() {
		return false
	}
	sinceDay := l.Since.UTC().Format(time.DateOnly)
	prev := ""
	for _, d := range l.Days {
		t, err := time.Parse(time.DateOnly, d.Day)
		if err != nil || t.Format(time.DateOnly) != d.Day || d.Day <= prev || d.Day < sinceDay {
			return false
		}
		prev = d.Day
		if !d.UsageLedgerSums.valid() {
			return false
		}
	}
	return true
}

func loadUsageLedgerStrict(stateDir string) (*UsageLedger, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, UsageLedgerFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &UsageLedger{Version: UsageLedgerVersion, Days: []UsageLedgerDay{}}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxUsageLedgerBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxUsageLedgerBytes {
		return nil, fmt.Errorf("%s: too large", UsageLedgerFileName)
	}
	var l UsageLedger
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&l); err != nil {
		return nil, fmt.Errorf("%s: %w", UsageLedgerFileName, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data", UsageLedgerFileName)
	}
	if l.Days == nil {
		l.Days = []UsageLedgerDay{}
	}
	if !l.valid() {
		return nil, fmt.Errorf("%s: invalid record", UsageLedgerFileName)
	}
	return &l, nil
}

func LoadUsageLedger(stateDir string) (*UsageLedger, bool) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, UsageLedgerFileName))
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxUsageLedgerBytes+1))
	f.Close()
	if err != nil || len(b) > maxUsageLedgerBytes {
		return nil, false
	}
	var l UsageLedger
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&l) != nil || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	if l.Days == nil {
		l.Days = []UsageLedgerDay{}
	}
	if !l.valid() {
		return nil, false
	}
	return &l, true
}

func SaveUsageLedger(stateDir string, l *UsageLedger) error {
	if l == nil {
		return errors.New("usage ledger is nil")
	}
	cp := *l
	cp.Version = UsageLedgerVersion
	cp.Since = cp.Since.UTC()
	if !cp.LastAt.IsZero() {
		cp.LastAt = cp.LastAt.UTC()
	}
	if cp.Days == nil {
		cp.Days = []UsageLedgerDay{}
	}
	if !cp.valid() {
		return fmt.Errorf("%s: invalid record", UsageLedgerFileName)
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+UsageLedgerFileName+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err := snapshot.Sync(tmp); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return snapshot.Replace(name, filepath.Join(stateDir, UsageLedgerFileName))
}

func RecordUsageLedger(stateDir string, e UsageLedgerEntry) error {
	if e.At.IsZero() || e.TurnID == "" {
		return nil
	}
	l, err := loadUsageLedgerStrict(stateDir)
	if err != nil {
		return err
	}
	if !l.Record(e) {
		return nil
	}
	return SaveUsageLedger(stateDir, l)
}
