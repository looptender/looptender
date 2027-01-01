package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	ActivityRollupFileName = "activity-rollup.json"
	ActivityRollupVersion  = 1
	ActivityRollupDaysKept = 31
	maxActivityRollupBytes = 256 << 10
	maxActivityKeyLen      = 64
)

const startRefusedCause = "start_refused"

var ActivitySendKinds = []string{"wake", "nudge", "reprompt", "turn_retry", "handoff", "switch_back"}

type ActivityCheck struct {
	At             time.Time
	Action         string
	Cause          string
	Outcome        string
	TurnRetry      string
	DryRun         bool
	ControlEnabled bool
	ObservedIdle   bool
	ContextBytes   int
}

type ActivityClass struct {
	SendKind      string
	NothingReason string
	WithheldWake  bool
	ContextBytes  int
}

type ActivityRollup struct {
	Version int                 `json:"version"`
	Since   time.Time           `json:"since"`
	LastAt  time.Time           `json:"lastAt,omitzero"`
	Days    []ActivityRollupDay `json:"days"`
}

type ActivityRollupDay struct {
	Day               string         `json:"day"`
	Sends             map[string]int `json:"sends,omitempty"`
	WithheldWakes     map[string]int `json:"withheldWakes,omitempty"`
	ChecksSentNothing map[string]int `json:"checksSentNothing,omitempty"`
	ContextBlocks     int            `json:"contextBlocks,omitempty"`
	ContextBytes      int64          `json:"contextBytes,omitempty"`
}

func ClassifyActivityCheck(c ActivityCheck) ActivityClass {
	if c.DryRun || c.Outcome == "dry_run" {
		return ActivityClass{}
	}
	var out ActivityClass
	if c.ContextBytes > 0 {
		out.ContextBytes = c.ContextBytes
	}
	if c.Outcome != "succeeded" {
		return out
	}
	refusedStart := c.Cause == startRefusedCause && IsActivitySendKind(c.Action)
	heldNudge := c.Action == "nudge" && c.Cause == "nudge_held"
	switch {
	case refusedStart:
		out.NothingReason = c.Cause
	case c.Action == "none" || c.Action == "await_user" || heldNudge:
		out.NothingReason = c.Cause
		if c.Action != "await_user" && c.ControlEnabled && !isActivityHoldCause(c.Cause) && c.ObservedIdle {
			out.WithheldWake = true
		}
	case c.Action == "reprompt" && (c.TurnRetry == "retried" || c.TurnRetry == "queued"):
		out.SendKind = "turn_retry"
	case IsActivitySendKind(c.Action):
		out.SendKind = c.Action
	}
	return out
}

func IsActivitySendKind(kind string) bool {
	for _, k := range ActivitySendKinds {
		if k == kind {
			return true
		}
	}
	return false
}

func isActivityHoldCause(cause string) bool {
	switch cause {
	case "disabled", "paused", "awaiting_user", "completed", "stop":
		return true
	}
	return false
}

func (r *ActivityRollup) Record(c ActivityCheck) bool {
	if c.DryRun || c.Outcome == "dry_run" || c.At.IsZero() {
		return false
	}
	at := c.At.UTC()
	r.Version = ActivityRollupVersion
	if r.Days == nil {
		r.Days = []ActivityRollupDay{}
	}
	if r.Since.IsZero() {
		r.Since = at
	} else if at.Before(r.Since) {
		return false
	}
	if at.After(r.LastAt) {
		r.LastAt = at
	}
	cls := ClassifyActivityCheck(c)
	if cls.SendKind == "" && cls.NothingReason == "" && !cls.WithheldWake && cls.ContextBytes == 0 {
		return true
	}
	dayKey := at.Format(time.DateOnly)
	idx := sort.Search(len(r.Days), func(i int) bool { return r.Days[i].Day >= dayKey })
	if idx == len(r.Days) || r.Days[idx].Day != dayKey {
		r.Days = append(r.Days, ActivityRollupDay{})
		copy(r.Days[idx+1:], r.Days[idx:])
		r.Days[idx] = ActivityRollupDay{Day: dayKey}
	}
	d := &r.Days[idx]
	if cls.SendKind != "" {
		if d.Sends == nil {
			d.Sends = map[string]int{}
		}
		d.Sends[cls.SendKind]++
	}
	if cls.NothingReason != "" {
		if d.ChecksSentNothing == nil {
			d.ChecksSentNothing = map[string]int{}
		}
		d.ChecksSentNothing[cls.NothingReason]++
		if cls.WithheldWake {
			if d.WithheldWakes == nil {
				d.WithheldWakes = map[string]int{}
			}
			d.WithheldWakes[cls.NothingReason]++
		}
	}
	if cls.ContextBytes > 0 {
		d.ContextBlocks++
		d.ContextBytes += int64(cls.ContextBytes)
	}
	if drop := len(r.Days) - ActivityRollupDaysKept; drop > 0 {
		lastDropped := r.Days[drop-1].Day
		r.Days = append([]ActivityRollupDay(nil), r.Days[drop:]...)
		if t, err := time.Parse(time.DateOnly, lastDropped); err == nil {
			nextDay := t.UTC().AddDate(0, 0, 1)
			if nextDay.After(r.Since) {
				r.Since = nextDay
			}
		}
	}
	return true
}

func (r *ActivityRollup) valid() bool {
	if r == nil || r.Version != ActivityRollupVersion || r.Since.IsZero() || len(r.Days) > ActivityRollupDaysKept {
		return false
	}
	if !r.LastAt.IsZero() && r.LastAt.Before(r.Since) {
		return false
	}
	sinceDay := r.Since.UTC().Format(time.DateOnly)
	prev := ""
	for _, d := range r.Days {
		t, err := time.Parse(time.DateOnly, d.Day)
		if err != nil || t.Format(time.DateOnly) != d.Day || d.Day <= prev || d.Day < sinceDay {
			return false
		}
		prev = d.Day
		if d.ContextBlocks < 0 || d.ContextBytes < 0 {
			return false
		}
		if !validActivityCounts(d.Sends) || !validActivityCounts(d.WithheldWakes) || !validActivityCounts(d.ChecksSentNothing) {
			return false
		}
	}
	return true
}

func validActivityCounts(m map[string]int) bool {
	for k, n := range m {
		if k == "" || len(k) > maxActivityKeyLen || n < 0 {
			return false
		}
	}
	return true
}

func loadActivityRollupStrict(stateDir string) (*ActivityRollup, error) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, ActivityRollupFileName))
	if errors.Is(err, os.ErrNotExist) {
		return &ActivityRollup{Version: ActivityRollupVersion, Days: []ActivityRollupDay{}}, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(f, maxActivityRollupBytes+1))
	f.Close()
	if err != nil {
		return nil, err
	}
	if len(b) > maxActivityRollupBytes {
		return nil, fmt.Errorf("%s: too large", ActivityRollupFileName)
	}
	var r ActivityRollup
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&r); err != nil {
		return nil, fmt.Errorf("%s: %w", ActivityRollupFileName, err)
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return nil, fmt.Errorf("%s: trailing data", ActivityRollupFileName)
	}
	if r.Days == nil {
		r.Days = []ActivityRollupDay{}
	}
	if !r.valid() {
		return nil, fmt.Errorf("%s: invalid record", ActivityRollupFileName)
	}
	return &r, nil
}

func LoadActivityRollup(stateDir string) (*ActivityRollup, bool) {
	f, err := snapshot.OpenRecord(filepath.Join(stateDir, ActivityRollupFileName))
	if err != nil {
		return nil, false
	}
	b, err := io.ReadAll(io.LimitReader(f, maxActivityRollupBytes+1))
	f.Close()
	if err != nil || len(b) > maxActivityRollupBytes {
		return nil, false
	}
	return decodeActivityRollup(b)
}

func LoadRecordedActivityRollup(dir string) (*ActivityRollup, bool) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, ActivityRollupFileName), maxActivityRollupBytes)
	if err != nil {
		return nil, false
	}
	return decodeActivityRollup(b)
}

func decodeActivityRollup(b []byte) (*ActivityRollup, bool) {
	var r ActivityRollup
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF {
		return nil, false
	}
	if r.Days == nil {
		r.Days = []ActivityRollupDay{}
	}
	if !r.valid() {
		return nil, false
	}
	return &r, true
}

func SaveActivityRollup(stateDir string, r *ActivityRollup) error {
	if r == nil {
		return errors.New("activity rollup is nil")
	}
	cp := *r
	cp.Version = ActivityRollupVersion
	cp.Since = cp.Since.UTC()
	if !cp.LastAt.IsZero() {
		cp.LastAt = cp.LastAt.UTC()
	}
	if cp.Days == nil {
		cp.Days = []ActivityRollupDay{}
	}
	if !cp.valid() {
		return fmt.Errorf("%s: invalid record", ActivityRollupFileName)
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(stateDir, "."+ActivityRollupFileName+"-*")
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
	return snapshot.Replace(name, filepath.Join(stateDir, ActivityRollupFileName))
}

func RecordActivityRollup(stateDir string, c ActivityCheck) error {
	if c.DryRun || c.Outcome == "dry_run" || c.At.IsZero() {
		return nil
	}
	r, err := loadActivityRollupStrict(stateDir)
	if err != nil {
		return err
	}
	if !r.Record(c) {
		return nil
	}
	return SaveActivityRollup(stateDir, r)
}
