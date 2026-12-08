package worklog

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	ActionApprove    = "approve"
	ActionDeny       = "deny"
	ActionInterrupt  = "interrupt"
	ActionReply      = "reply"
	ActionQueue      = "queue"
	ActionCheckpoint = "checkpoint"
	MaxActions       = 500
	MaxActionsBytes  = 1 << 20
)

type ActionRecord struct {
	Version   int       `json:"version"`
	Seq       int64     `json:"seq"`
	At        time.Time `json:"at"`
	Action    string    `json:"action"`
	RequestID string    `json:"requestId,omitempty"`
	OptionID  string    `json:"optionId,omitempty"`
	Digest    string    `json:"digest,omitempty"`
	Text      string    `json:"text,omitempty"`
	Origin    string    `json:"origin"`
	Device    string    `json:"device,omitempty"`
}

func (s *Store) ActionsPath() string { return filepath.Join(s.dir, ActionsFileName) }

func (s *Store) readActionsUnlocked() ([]ActionRecord, int64, error) {
	f, size, err := s.openRead(ActionsFileName)
	if errors.Is(err, fs.ErrNotExist) {
		return []ActionRecord{}, 0, nil
	}
	if err != nil {
		return nil, 0, err
	}
	defer f.Close()
	if size > MaxActionsBytes*2 {
		return nil, 0, ErrUnreadable
	}
	var out []ActionRecord
	var last int64
	sc := bufio.NewScanner(io.LimitReader(f, MaxActionsBytes*2))
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		var rec ActionRecord
		if err := json.Unmarshal(line, &rec); err != nil || rec.Version != Version || rec.Seq <= last {
			return nil, 0, ErrUnreadable
		}
		last = rec.Seq
		out = append(out, rec)
	}
	if err := sc.Err(); err != nil {
		return nil, 0, ErrUnreadable
	}
	return out, last, nil
}

func marshalActionBounded(rec ActionRecord) ([]byte, error) {
	b, err := json.Marshal(rec)
	if err != nil {
		return nil, err
	}
	for len(b)+1 > MaxLineBytes {
		if len(rec.Text) == 0 {
			return nil, ErrUnreadable
		}
		rec.Text = truncateBytes(rec.Text, len(rec.Text)/2)
		b, err = json.Marshal(rec)
		if err != nil {
			return nil, err
		}
	}
	return append(b, '\n'), nil
}

func (s *Store) RecordAction(rec ActionRecord, ev *Event) (ActionRecord, *Event, error) {
	var saved ActionRecord
	var savedEv *Event
	err := s.withLock(func() error {
		actions, lastAct, err := s.readActionsUnlocked()
		if err != nil {
			return err
		}
		var events []Event
		var lastSeq int64
		if ev != nil {
			events, lastSeq, err = s.readAllUnlocked()
			if err != nil {
				return err
			}
		}
		now := s.now().UTC()
		rec.Version = Version
		rec.Seq = lastAct + 1
		if rec.At.IsZero() {
			rec.At = now
		} else {
			rec.At = rec.At.UTC()
		}
		if rec.Text != "" {
			rec.Text = truncateBytes(Redact(rec.Text), MaxTextBytes)
		}
		actions = append(actions, rec)
		if len(actions) > MaxActions {
			actions = actions[len(actions)-MaxActions:]
		}
		lines := make([][]byte, 0, len(actions))
		total := 0
		for _, a := range actions {
			b, err := marshalActionBounded(a)
			if err != nil {
				return err
			}
			lines = append(lines, b)
			total += len(b)
		}
		start := 0
		for total > MaxActionsBytes && start < len(lines)-1 {
			total -= len(lines[start])
			start++
		}
		var buf bytes.Buffer
		buf.Grow(total)
		for _, line := range lines[start:] {
			buf.Write(line)
		}
		if err := snapshot.WriteFileAtomic(s.ActionsPath(), buf.Bytes(), 0o600, true); err != nil {
			return err
		}
		saved = rec
		if ev != nil {
			clean := sanitizeEvent(*ev, now)
			clean.Seq = lastSeq + 1
			events = append(events, clean)
			if err := s.writeBoundedUnlocked(events); err != nil {
				return err
			}
			savedEv = &clean
		}
		return nil
	})
	return saved, savedEv, err
}

func (s *Store) ReadActions() ([]ActionRecord, error) {
	out, _, err := s.readActionsUnlocked()
	return out, err
}
