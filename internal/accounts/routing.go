package accounts

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	ReservesFileName    = "account-reserves.json"
	RoutingFileName     = "account-routing.json"
	MaxReservePercent   = 50
	ReserveStepPercent  = 5
	ReserveHistoryLimit = 20
	maxRoutingBytes     = 64 << 10
)

var ErrPersonRequired = errors.New("only a person may lower a personal usage reserve")

var ErrReserveMoved = errors.New("personal usage reserve changed since it was read")

type ReserveChanger struct {
	By     string
	Caller string
	Via    string
}

func (w ReserveChanger) valid() bool {
	return w.By != "" && slices.Contains(config.TimingCallerKinds, w.Caller) && (w.Via == "command" || w.Via == "panel")
}

type ReserveChange struct {
	Account string    `json:"account"`
	From    int       `json:"from"`
	To      int       `json:"to"`
	By      string    `json:"by"`
	Caller  string    `json:"caller"`
	Via     string    `json:"via"`
	At      time.Time `json:"at"`
}

type ReservesFile struct {
	SchemaVersion int             `json:"schemaVersion"`
	Reserves      map[string]int  `json:"reserves"`
	History       []ReserveChange `json:"history,omitempty"`
}

type RoutingFile struct {
	SchemaVersion     int       `json:"schemaVersion"`
	DefaultRouteOrder bool      `json:"defaultRouteOrder"`
	UpdatedAt         time.Time `json:"updatedAt,omitempty"`
	By                string    `json:"by,omitempty"`
	Caller            string    `json:"caller,omitempty"`
	Via               string    `json:"via,omitempty"`
}

func ValidReservePercent(pct int) bool {
	return pct >= 0 && pct <= MaxReservePercent && pct%ReserveStepPercent == 0
}

func LoadReserves(dir string) (ReservesFile, error) {
	if checkDir(dir) != nil {
		return ReservesFile{}, ErrInvalid
	}
	p := filepath.Join(dir, ReservesFileName)
	st, err := snapshot.LstatRecord(p)
	if errors.Is(err, os.ErrNotExist) {
		return ReservesFile{SchemaVersion: 1, Reserves: map[string]int{}}, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > maxRoutingBytes {
		return ReservesFile{}, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(p)
	if err != nil {
		return ReservesFile{}, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Size() > maxRoutingBytes {
		return ReservesFile{}, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(opened, maxRoutingBytes+1))
	if err != nil || len(raw) > maxRoutingBytes {
		return ReservesFile{}, ErrInvalid
	}
	var rf ReservesFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&rf) != nil || d.Decode(new(any)) != io.EOF || rf.SchemaVersion != 1 || rf.Reserves == nil || len(rf.Reserves) > MaxEntries || len(rf.History) > ReserveHistoryLimit {
		return ReservesFile{}, ErrInvalid
	}
	for id, pct := range rf.Reserves {
		if !validToken(id) || !ValidReservePercent(pct) {
			return ReservesFile{}, ErrInvalid
		}
	}
	return rf, nil
}

func SetReserve(dir, accountID string, pct int, person bool, who ReserveChanger, at time.Time) (int, int, error) {
	return setReserve(dir, accountID, -1, pct, person, who, at)
}

func SetReserveFrom(dir, accountID string, from, pct int, person bool, who ReserveChanger, at time.Time) (int, int, error) {
	if !ValidReservePercent(from) {
		return 0, 0, ErrInvalid
	}
	return setReserve(dir, accountID, from, pct, person, who, at)
}

func setReserve(dir, accountID string, from, pct int, person bool, who ReserveChanger, at time.Time) (int, int, error) {
	if checkDir(dir) != nil || !validToken(accountID) || !ValidReservePercent(pct) || !who.valid() || at.IsZero() {
		return 0, 0, ErrInvalid
	}
	if checkFile(filepath.Join(dir, "account-reserves.lock")) != nil {
		return 0, 0, ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "account-reserves")
	if err != nil {
		return 0, 0, err
	}
	defer held.Release()
	f, err := Load(dir)
	if err != nil {
		return 0, 0, err
	}
	if Find(&f, accountID) == nil {
		return 0, 0, ErrChanged
	}
	rf, err := LoadReserves(dir)
	if err != nil {
		return 0, 0, err
	}
	before := rf.Reserves[accountID]
	if from >= 0 && before != from {
		return before, before, ErrReserveMoved
	}
	if pct < before && !person {
		return before, before, ErrPersonRequired
	}
	if pct == before {
		return before, pct, nil
	}
	if pct == 0 {
		delete(rf.Reserves, accountID)
	} else {
		rf.Reserves[accountID] = pct
	}
	at = at.UTC()
	rf.History = append(rf.History, ReserveChange{
		Account: accountID,
		From:    before,
		To:      pct,
		By:      who.By,
		Caller:  who.Caller,
		Via:     who.Via,
		At:      at,
	})
	if n := len(rf.History); n > ReserveHistoryLimit {
		rf.History = append([]ReserveChange(nil), rf.History[n-ReserveHistoryLimit:]...)
	}
	raw, err := json.MarshalIndent(rf, "", "  ")
	if err != nil || len(raw) > maxRoutingBytes {
		return before, before, ErrInvalid
	}
	if err := control.WritePrivateFile(filepath.Join(dir, ReservesFileName), append(raw, '\n')); err != nil {
		return before, before, ErrInvalid
	}
	return before, pct, nil
}

func LoadRouting(dir string) (RoutingFile, error) {
	if checkDir(dir) != nil {
		return RoutingFile{}, ErrInvalid
	}
	p := filepath.Join(dir, RoutingFileName)
	st, err := snapshot.LstatRecord(p)
	if errors.Is(err, os.ErrNotExist) {
		return RoutingFile{SchemaVersion: 1}, nil
	}
	if err != nil || !config.PrivateFile(st) || st.Mode()&os.ModeSymlink != 0 || st.Size() > maxRoutingBytes {
		return RoutingFile{}, ErrInvalid
	}
	opened, err := snapshot.OpenRecord(p)
	if err != nil {
		return RoutingFile{}, ErrInvalid
	}
	defer opened.Close()
	info, err := opened.Stat()
	if err != nil || !config.PrivateFile(info) || info.Size() > maxRoutingBytes {
		return RoutingFile{}, ErrInvalid
	}
	raw, err := io.ReadAll(io.LimitReader(opened, maxRoutingBytes+1))
	if err != nil || len(raw) > maxRoutingBytes {
		return RoutingFile{}, ErrInvalid
	}
	var rf RoutingFile
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&rf) != nil || d.Decode(new(any)) != io.EOF || rf.SchemaVersion != 1 {
		return RoutingFile{}, ErrInvalid
	}
	return rf, nil
}

func SetDefaultRouteOrder(dir string, enabled bool, who ReserveChanger, at time.Time) (bool, bool, error) {
	if checkDir(dir) != nil || !who.valid() || at.IsZero() {
		return false, false, ErrInvalid
	}
	if who.Caller != "person" {
		return false, false, ErrPersonRequired
	}
	if checkFile(filepath.Join(dir, "account-routing.lock")) != nil {
		return false, false, ErrInvalid
	}
	held, err := lock.AcquireNamed(dir, "account-routing")
	if err != nil {
		return false, false, err
	}
	defer held.Release()
	rf, err := LoadRouting(dir)
	if err != nil {
		return false, false, err
	}
	before := rf.DefaultRouteOrder
	if before == enabled {
		return before, enabled, nil
	}
	rf.DefaultRouteOrder = enabled
	rf.UpdatedAt = at.UTC()
	rf.By = who.By
	rf.Caller = who.Caller
	rf.Via = who.Via
	raw, err := json.MarshalIndent(rf, "", "  ")
	if err != nil || len(raw) > maxRoutingBytes {
		return before, before, ErrInvalid
	}
	if err := control.WritePrivateFile(filepath.Join(dir, RoutingFileName), append(raw, '\n')); err != nil {
		return before, before, ErrInvalid
	}
	return before, enabled, nil
}

func ProjectRouteOrder(accountOrder []string, routes []config.Route) []string {
	if len(routes) == 0 {
		return nil
	}
	rank := make(map[string]int, len(accountOrder))
	for i, id := range accountOrder {
		if _, exists := rank[id]; !exists {
			rank[id] = i
		}
	}
	type boundItem struct {
		id   string
		rank int
	}
	bound := map[string][]boundItem{}
	isBound := make([]bool, len(routes))
	for i, rt := range routes {
		if r, ok := rank[rt.Account]; ok {
			isBound[i] = true
			bound[rt.Provider] = append(bound[rt.Provider], boundItem{id: rt.ID, rank: r})
		}
	}
	for _, items := range bound {
		sort.SliceStable(items, func(i, j int) bool {
			return items[i].rank < items[j].rank
		})
	}
	out := make([]string, len(routes))
	next := map[string]int{}
	for i, rt := range routes {
		if isBound[i] {
			out[i] = bound[rt.Provider][next[rt.Provider]].id
			next[rt.Provider]++
		} else {
			out[i] = rt.ID
		}
	}
	return out
}
