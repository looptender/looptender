package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const SendsName = "sends.json"

var ErrSendLimit = errors.New("loop send limit reached")
var ErrSendLedger = errors.New("send allowance unavailable; inspect private sends.json and runtime access")

var ErrSendRecord = errors.New("could not save the record of the send before making it, so nothing was sent")

type SendIntent struct {
	Seq    int64     `json:"seq"`
	At     time.Time `json:"at"`
	Action string    `json:"action"`
	Target string    `json:"target"`
	Key    string    `json:"key,omitempty"`
}

func (p SendIntent) ToAgent() bool {
	return p.Action != LaneMoveAction && p.Action != "stop" && !strings.HasPrefix(p.Action, "stop:") && p.Action != "new_thread" && !strings.HasPrefix(p.Action, "report:")
}

type Ledger struct {
	Version int          `json:"version"`
	Used    *int64       `json:"used"`
	Seq     int64        `json:"seq,omitempty"`
	Pending []SendIntent `json:"pending,omitempty"`
	Settled int64        `json:"settled,omitempty"`
}

const maxPending = 64

func LoadLedger(dir string) (Ledger, error) {
	zero := int64(0)
	b, err := snapshot.ReadRecord(filepath.Join(dir, SendsName))
	if errors.Is(err, os.ErrNotExist) {
		return Ledger{Version: 1, Used: &zero}, nil
	}
	var l Ledger
	if err != nil || json.Unmarshal(b, &l) != nil || l.Version != 1 || l.Used == nil || *l.Used < 0 || l.Seq < 0 || l.Settled < 0 || len(l.Pending) > maxPending {
		return Ledger{}, ErrSendLedger
	}
	return l, nil
}

func LoadSends(dir string) (int64, error) {
	l, err := LoadLedger(dir)
	if err != nil {
		return 0, err
	}
	return *l.Used, nil
}

func (l Ledger) Unrecorded(applied int64) []SendIntent {
	var out []SendIntent
	for _, p := range l.Pending {
		if p.Seq > applied {
			out = append(out, p)
		}
	}
	return out
}

func Reserve(dir string, limit, recorded int64, intent SendIntent) (int64, error) {
	l, err := LoadLedger(dir)
	if err != nil {
		return 0, err
	}
	if limit > 0 && *l.Used >= limit {
		return 0, ErrSendLimit
	}
	used := *l.Used
	if limit > 0 {
		used++
	}
	l.Used = &used
	l.Seq = max(l.Seq, recorded, l.Settled) + 1
	intent.Seq = l.Seq
	kept := l.Pending[:0:0]
	for _, p := range l.Pending {
		if p.Seq > recorded {
			kept = append(kept, p)
		}
	}
	kept = trimPending(kept, maxPending-1)
	l.Pending = append(kept, intent)
	l.Settled = max(l.Settled, recorded)
	b, _ := json.Marshal(l)
	if err := saveAllowance(dir, SendsName, b); err != nil {
		return 0, fmt.Errorf("%w: %w", ErrSendRecord, err)
	}
	return intent.Seq, nil
}

func Settle(dir string, seq int64) error {
	l, err := LoadLedger(dir)
	if err != nil {
		return err
	}
	if seq <= l.Settled {
		return nil
	}
	l.Settled = seq
	kept := l.Pending[:0:0]
	for _, p := range l.Pending {
		if p.Seq > seq {
			kept = append(kept, p)
		}
	}
	l.Pending = kept
	b, _ := json.Marshal(l)
	if err := saveAllowance(dir, SendsName, b); err != nil {
		return ErrSendLedger
	}
	return nil
}

func SettleIntoEpisode(dir string, f *File) error {
	l, err := LoadLedger(dir)
	if err != nil {
		return err
	}
	for _, p := range l.Unrecorded(max(f.SendsRecorded, l.Settled)) {
		if p.Action == "handoff" || p.Action == "switch_back" {
			break
		}
		if p.Action == LaneRetryAction {
			if f.Lanes != nil {
				r := f.Lanes.Retries[p.Key]
				if r.DayStart.IsZero() {
					r.DayStart = p.At
				}
				r.Attempts, r.DayRetries, r.LastAt, r.NoOps = r.Attempts+1, r.DayRetries+1, p.At, 0
				if f.Lanes.Retries == nil {
					f.Lanes.Retries = map[string]LaneRetry{}
				}
				f.Lanes.Retries[p.Key] = r
				f.Lanes.EpisodeRetries++
			}
			f.SendsRecorded = max(f.SendsRecorded, p.Seq)
			continue
		}
		if p.ToAgent() && p.At.After(f.LastSendAttemptAt) {
			f.LastSendAttemptAt = p.At
		}
		f.SendsRecorded = max(f.SendsRecorded, p.Seq)
	}
	return nil
}

const LaneRetryAction = "child_retry"

const LaneMoveAction = "child_model_move"

func trimPending(p []SendIntent, limit int) []SendIntent {
	drop := func(match func(SendIntent) bool) {
		for i := 0; i < len(p) && len(p) > limit; {
			if match(p[i]) {
				p = append(p[:i:i], p[i+1:]...)
				continue
			}
			i++
		}
	}
	drop(func(s SendIntent) bool { return strings.HasPrefix(s.Action, "stop:") })
	drop(func(s SendIntent) bool { return s.Action != "handoff" && s.Action != "switch_back" })
	return p
}

func RefundSend(dir string, max, seq int64) error {
	l, err := LoadLedger(dir)
	if err != nil {
		return err
	}
	used := *l.Used
	if max > 0 && used > 0 {
		used--
	}
	l.Used = &used
	kept := l.Pending[:0:0]
	for _, p := range l.Pending {
		if p.Seq != seq {
			kept = append(kept, p)
		}
	}
	l.Pending = kept
	b, _ := json.Marshal(l)
	if err := saveAllowance(dir, SendsName, b); err != nil {
		return ErrSendLedger
	}
	return nil
}

func SendReserved(dir string, seq, recorded int64) bool {
	l, err := LoadLedger(dir)
	if err != nil || seq <= 0 || seq > l.Seq {
		return false
	}
	if seq <= max(recorded, l.Settled) {
		return true
	}
	return slices.ContainsFunc(l.Pending, func(p SendIntent) bool { return p.Seq == seq && p.Action == LaneMoveAction })
}

func saveAllowance(dir, name string, b []byte) error {
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err = snapshot.Write(f, append(b, '\n')); err == nil {
		err = snapshot.Sync(f)
	}
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := snapshot.Replace(f.Name(), filepath.Join(dir, name)); err != nil {
		return err
	}
	return nil
}
