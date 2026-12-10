package state

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const SendWindowName = "send-window.json"

const SendWindowVersion = 1

var ErrSendWindow = errors.New("send window record unreadable or not this build's; it is left as it is and the allowance is not renewed")

type SendWindow struct {
	Version    int       `json:"version"`
	Number     int64     `json:"number"`
	Cause      string    `json:"cause,omitempty"`
	OpenedAt   time.Time `json:"openedAt,omitzero"`
	Earlier    int64     `json:"earlier,omitempty"`
	Generation uint64    `json:"generation,omitempty"`
	Target     string    `json:"target"`
	BaseSeq    int64     `json:"baseSeq,omitempty"`
	Own        []int64   `json:"own,omitempty"`
	Unmatched  int64     `json:"unmatched,omitempty"`
	Seq        int64     `json:"seq"`
}

const maxOwnSends = 64

type SendWindowBase struct {
	Generation uint64
	Target     string
	LogSeq     int64
}

func (w *SendWindow) valid() bool {
	if w.Version != SendWindowVersion || w.Number < 0 || w.Earlier < 0 || w.BaseSeq < 0 || w.Unmatched < 0 || w.Seq < 0 ||
		len(w.Target) > 256 || (w.Number == 0) != (w.Cause == "") || len(w.Own) > maxOwnSends {
		return false
	}
	for _, s := range w.Own {
		if s <= w.BaseSeq {
			return false
		}
	}
	return true
}

func LoadSendWindow(dir string) (*SendWindow, error) {
	b, err := snapshot.ReadRecord(filepath.Join(dir, SendWindowName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var w SendWindow
	if err != nil || len(b) > 4<<10 || json.Unmarshal(b, &w) != nil || !w.valid() {
		return nil, ErrSendWindow
	}
	return &w, nil
}

func saveSendWindow(dir string, w SendWindow) error {
	w.Version = SendWindowVersion
	b, _ := json.Marshal(w)
	return saveAllowance(dir, SendWindowName, b)
}

func (w *SendWindow) Lifetime(used int64) int64 {
	if w == nil {
		return used
	}
	return w.Earlier + used
}

func toldTarget(action string) bool {
	return action != "stop" && !strings.HasPrefix(action, "stop:") && !strings.HasPrefix(action, "report:") && action != "new_thread" && action != LaneRetryAction
}

func noteSendInWindow(dir string, ledgerSeq, seq int64, counted bool, intent SendIntent) {
	w, err := LoadSendWindow(dir)
	if err != nil || w == nil || w.Seq != ledgerSeq {
		return
	}
	if counted && intent.Target == w.Target && toldTarget(intent.Action) {
		w.Unmatched++
	}
	w.Seq = seq
	_ = saveSendWindow(dir, *w)
}

func RebaseSendWindow(dir string, base SendWindowBase) error {
	l, err := LoadLedger(dir)
	if err != nil {
		return err
	}
	w, err := LoadSendWindow(dir)
	if err != nil {
		return err
	}
	next := SendWindow{Generation: base.Generation, Target: base.Target, BaseSeq: base.LogSeq, Seq: l.Seq}
	if w != nil {
		next.Number, next.Cause, next.OpenedAt, next.Earlier = w.Number, w.Cause, w.OpenedAt, w.Earlier
	}
	return saveSendWindow(dir, next)
}

func RenewSendWindow(dir, cause string, at time.Time, base SendWindowBase) error {
	l, err := LoadLedger(dir)
	if err != nil {
		return err
	}
	w, err := LoadSendWindow(dir)
	if err != nil {
		return err
	}
	next := SendWindow{Number: 1, Cause: cause, OpenedAt: at.UTC(), Earlier: *l.Used, Generation: base.Generation, Target: base.Target, BaseSeq: base.LogSeq, Seq: l.Seq}
	if w != nil {
		next.Number, next.Earlier = w.Number+1, w.Earlier+*l.Used
	}
	if err := saveSendWindow(dir, next); err != nil {
		return ErrSendLedger
	}
	zero := int64(0)
	l.Used = &zero
	b, _ := json.Marshal(l)
	if err := saveAllowance(dir, SendsName, b); err != nil {
		return ErrSendLedger
	}
	return nil
}

func SettleOwnSend(dir, target string, seq int64, delivered bool) error {
	w, err := LoadSendWindow(dir)
	if err != nil || w == nil || w.Target != target || w.Unmatched == 0 {
		return err
	}
	switch {
	case seq > w.BaseSeq && len(w.Own) < maxOwnSends:
		w.Unmatched--
		w.Own = append(w.Own, seq)
	case !delivered && seq == 0:
		w.Unmatched--
	default:
		return nil
	}
	return saveSendWindow(dir, *w)
}
