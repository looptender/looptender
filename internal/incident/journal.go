package incident

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const FileName = "incidents.json"

const SchemaVersion = 15

const (
	KeyReserved       = 64
	ConditionReserved = 48
	ActivityReserved  = 80
	RoutineReserved   = 64
	MaxRecords        = KeyReserved + ConditionReserved + ActivityReserved + RoutineReserved
	MaxBytes          = 512 * 1024
	RouteChangeCap    = 16
)

var pruneOrder = []string{TierRoutine, TierActivity, TierCondition, TierKey}

var ErrUnavailable = errors.New("incident history unavailable; check private state storage")

type Journal struct {
	SchemaVersion int      `json:"schemaVersion"`
	NextSequence  uint64   `json:"nextSequence"`
	Dropped       uint64   `json:"dropped"`
	Collapsed     uint64   `json:"collapsed"`
	Pruned        Pruned   `json:"pruned"`
	Records       []Record `json:"records"`
}

type Pruned struct {
	Key       TierPruned `json:"key"`
	Condition TierPruned `json:"condition"`
	Activity  TierPruned `json:"activity"`
	Routine   TierPruned `json:"routine"`
}

func (p Pruned) Total() uint64 {
	return p.Key.Count + p.Condition.Count + p.Activity.Count + p.Routine.Count
}

func (p Pruned) total() uint64 {
	return p.Total()
}

type TierPruned struct {
	Count    uint64     `json:"count"`
	NewestAt *time.Time `json:"newestAt"`
}

func (p *Pruned) tier(name string) *TierPruned {
	switch name {
	case TierKey:
		return &p.Key
	case TierCondition:
		return &p.Condition
	case TierActivity:
		return &p.Activity
	}
	return &p.Routine
}

func Reserved(tier string) int {
	switch tier {
	case TierKey:
		return KeyReserved
	case TierCondition:
		return ConditionReserved
	case TierActivity:
		return ActivityReserved
	}
	return RoutineReserved
}

func Load(dir string) (Journal, error) {
	j, _, err := LoadWithPresence(dir)
	return j, err
}

func LoadWithPresence(dir string) (Journal, bool, error) {
	path := filepath.Join(dir, FileName)
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return Journal{SchemaVersion: SchemaVersion, NextSequence: 1, Records: []Record{}}, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBytes {
		return Journal{}, false, ErrUnavailable
	}
	f, err := snapshot.OpenRecord(path)
	if err != nil {
		return Journal{}, false, ErrUnavailable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || len(b) > MaxBytes {
		return Journal{}, false, ErrUnavailable
	}
	j, err := decodeJournal(b)
	return j, err == nil, err
}

func LoadRecorded(dir string) (Journal, error) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, FileName), MaxBytes)
	if err != nil {
		return Journal{}, ErrUnavailable
	}
	return decodeJournal(b)
}

func decodeJournal(b []byte) (Journal, error) {
	var j Journal
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&j) != nil || d.Decode(new(any)) != io.EOF || (j.SchemaVersion < 1 || j.SchemaVersion > SchemaVersion) || len(j.Records) > MaxRecords || j.NextSequence == 0 {
		return Journal{}, ErrUnavailable
	}
	if j.SchemaVersion < 6 && (j.Collapsed != 0 || j.Pruned.total() != 0) {
		return Journal{}, ErrUnavailable
	}
	if j.Dropped > j.NextSequence-1 || j.Collapsed > j.NextSequence-1-j.Dropped || j.NextSequence-1-j.Dropped-j.Collapsed != uint64(len(j.Records)) {
		return Journal{}, ErrUnavailable
	}
	if j.Pruned.total() > j.Dropped {
		return Journal{}, ErrUnavailable
	}
	var previous, folded uint64
	for i, r := range j.Records {
		if r.CheckStartedAt.IsZero() || r.Sequence <= previous || r.Sequence >= j.NextSequence {
			return Journal{}, ErrUnavailable
		}
		if j.SchemaVersion < 6 && (r.Sequence != j.Dropped+uint64(i)+1 || r.Collapsed != nil) {
			return Journal{}, ErrUnavailable
		}
		previous = r.Sequence
		if j.SchemaVersion == 1 {
			r.Observation.Source = ""
			r.Observation.Category = ""
			r.Observation.ProviderCode = "unavailable"
			r.Observation.HTTPStatus = nil
			r.Observation.ExitCode = nil
		}
		if j.SchemaVersion < 3 {
			r.Decisions = Decisions{}
		}
		if j.SchemaVersion < 4 {
			r.Kind, r.ControlChange = "tick", nil
		}
		if j.SchemaVersion < 5 {
			r.TargetKeyAfter, r.Probes = "", Probes{}
			if r.Kind == "retarget" {
				r.Kind = "unavailable"
			}
		}
		if j.SchemaVersion < 7 {
			r.LimitWaitReport = ""
		}
		if j.SchemaVersion < 8 {
			r.TurnRetry = ""
		}
		if j.SchemaVersion < 9 && r.ControlChange != nil {
			c := *r.ControlChange
			c.Caller, c.NewEpisode = "", false
			r.ControlChange = &c
		}
		if j.SchemaVersion < 10 {
			r.Lanes = LaneWork{}
		}
		if j.SchemaVersion < 15 {
			r.Runtime = nil
			if r.Kind == "daemon_start" || r.Kind == "daemon_stop" || r.Kind == "check_refused" {
				return Journal{}, ErrUnavailable
			}
		}
		if j.SchemaVersion < 14 {
			r.ContextBytes = 0
		}
		if j.SchemaVersion < 13 {
			r.Returned = nil
			if r.Kind == "probe" {
				return Journal{}, ErrUnavailable
			}
		}
		if !validRecord(r) {
			return Journal{}, ErrUnavailable
		}
		r = clean(r)
		if r.Collapsed != nil {
			if !repeatable(r) {
				return Journal{}, ErrUnavailable
			}
			folded += r.Collapsed.Count
		}
		j.Records[i] = r
	}
	if folded > j.Collapsed {
		return Journal{}, ErrUnavailable
	}
	return j, nil
}

func Append(dir string, r Record) error {
	l, err := acquire(dir)
	if err != nil {
		return ErrUnavailable
	}
	defer l.Release()
	j, err := Load(dir)
	if err != nil {
		return err
	}
	r.Collapsed = nil
	if !validRecord(r) || j.NextSequence == ^uint64(0) {
		return ErrUnavailable
	}
	if j.SchemaVersion < SchemaVersion {
		j = upgrade(j)
	}
	r.Sequence = j.NextSequence
	j.NextSequence++
	j.add(clean(r))
	b, err := j.encode()
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "."+FileName+"-*")
	if err != nil {
		return ErrUnavailable
	}
	name := f.Name()
	defer os.Remove(name)
	if err = snapshot.Write(f, append(b, '\n')); err != nil {
		f.Close()
		return ErrUnavailable
	}
	if err = snapshot.Sync(f); err != nil {
		f.Close()
		return ErrUnavailable
	}
	if err = f.Close(); err != nil {
		return ErrUnavailable
	}
	if err = snapshot.Replace(name, filepath.Join(dir, FileName)); err != nil {
		return ErrUnavailable
	}
	return nil
}

var lockWait = 2 * time.Second

func acquire(dir string) (*lock.Lock, error) {
	deadline := time.Now().Add(lockWait)
	for {
		l, err := lock.AcquireNamed(dir, "incident")
		if err == nil || !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return l, err
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func (j *Journal) encode() ([]byte, error) {
	b, err := json.Marshal(j)
	if err != nil {
		return nil, ErrUnavailable
	}
	for len(b)+1 > MaxBytes && len(j.Records) > 1 {
		j.dropFromFullestTier()
		if b, err = json.Marshal(j); err != nil {
			return nil, ErrUnavailable
		}
	}
	if len(b)+1 > MaxBytes {
		return nil, ErrUnavailable
	}
	return b, nil
}

func upgrade(old Journal) Journal {
	if old.SchemaVersion >= 6 {
		old.SchemaVersion = SchemaVersion
		return old
	}
	j := Journal{SchemaVersion: SchemaVersion, NextSequence: old.NextSequence, Dropped: old.Dropped, Records: make([]Record, 0, len(old.Records))}
	for _, r := range old.Records {
		j.add(r)
	}
	return j
}

func (j *Journal) add(r Record) {
	n := len(j.Records)
	if foldsLatest(j.Records, r) {
		last := j.Records[n-1]
		c := Collapsed{Count: 1, FirstAt: last.CheckStartedAt, LastAt: last.CheckStartedAt}
		if p := last.Collapsed; p != nil {
			c.Count += p.Count
			c.PassedProbes, c.FailedProbes = p.PassedProbes, p.FailedProbes
			if p.FirstAt.Before(c.FirstAt) {
				c.FirstAt = p.FirstAt
			}
			if p.LastAt.After(c.LastAt) {
				c.LastAt = p.LastAt
			}
		}
		failed := failedProbes(last)
		c.FailedProbes += failed
		c.PassedProbes += len(last.Probes.Results) - failed
		if p := last.Collapsed; p != nil {
			c.ProbeTargetKeys = p.ProbeTargetKeys
		}
		c.ProbeTargetKeys = foldedProbeTargets(c.ProbeTargetKeys, last.Probes.Results)
		r.Collapsed = &c
		j.Records[n-1] = r
		j.Collapsed++
		return
	}
	j.Records = append(j.Records, r)
	if r.Kind == "route_change" {
		j.capRouteChanges()
	}
	if r.Kind == "probe" {
		n := 0
		for _, x := range j.Records {
			if x.Kind == "probe" {
				n++
			}
		}
		for i := 0; n > MaxProbeRecords && i < len(j.Records)-1; {
			if j.Records[i].Kind == "probe" {
				j.prune(i)
				n--
				continue
			}
			i++
		}
	}
	for len(j.Records) > MaxRecords {
		j.dropFromFullestTier()
	}
}

const MaxProbeRecords = 16

func (j *Journal) capRouteChanges() {
	n := 0
	for _, r := range j.Records {
		if r.Kind == "route_change" {
			n++
		}
	}
	for i := 0; n > RouteChangeCap && i < len(j.Records); {
		r := j.Records[i]
		if r.Kind != "route_change" {
			i++
			continue
		}
		p := j.Pruned.tier(r.Tier)
		p.Count++
		if p.NewestAt == nil || r.CheckStartedAt.After(*p.NewestAt) {
			at := r.CheckStartedAt
			p.NewestAt = &at
		}
		j.Dropped++
		j.Records = append(j.Records[:i], j.Records[i+1:]...)
		n--
	}
}

func (j *Journal) dropFromFullestTier() {
	newest := j.Records[len(j.Records)-1]
	j.Records = j.Records[:len(j.Records)-1]
	counts := map[string]int{}
	for _, r := range j.Records {
		counts[r.Tier]++
	}
	counts[newest.Tier]++
	dropped := false
	for _, tier := range pruneOrder {
		if counts[tier] > Reserved(tier) && j.dropOldest(tier) {
			dropped = true
			break
		}
	}
	for _, tier := range pruneOrder {
		if dropped || j.dropOldest(tier) {
			break
		}
	}
	j.Records = append(j.Records, newest)
}

func (j *Journal) dropOldest(tier string) bool {
	for i, r := range j.Records {
		if r.Tier != tier {
			continue
		}
		j.prune(i)
		return true
	}
	return false
}

func (j *Journal) prune(i int) {
	r := j.Records[i]
	p := j.Pruned.tier(r.Tier)
	p.Count++
	if p.NewestAt == nil || r.CheckStartedAt.After(*p.NewestAt) {
		at := r.CheckStartedAt
		p.NewestAt = &at
	}
	j.Dropped++
	j.Records = append(j.Records[:i], j.Records[i+1:]...)
}

func validRecord(r Record) bool {
	if r.CheckStartedAt.IsZero() {
		return false
	}
	if c := r.Collapsed; c != nil && (r.Kind != "tick" || c.Count == 0 || c.FirstAt.IsZero() || c.LastAt.Before(c.FirstAt) || c.PassedProbes < 0 || c.FailedProbes < 0 || len(c.ProbeTargetKeys) > MaxProbes) {
		return false
	}
	if c := r.Collapsed; c != nil {
		for _, key := range c.ProbeTargetKeys {
			if !keyPattern.MatchString(key) {
				return false
			}
		}
	}
	if r.Kind == "retarget" && (!keyPattern.MatchString(r.TargetKey) || !keyPattern.MatchString(r.TargetKeyAfter) || r.TargetKey == r.TargetKeyAfter) {
		return false
	}
	if r.Kind == "route_change" && (r.RouteChange == nil || (!keyPattern.MatchString(r.RouteChange.TargetKey) && r.RouteChange.TargetKey != "unavailable")) {
		return false
	}
	if r.Kind == "probe" && (r.Probes.Availability != "captured" || len(r.Probes.Results) == 0) {
		return false
	}
	return r.Kind != "control" || (r.ControlChange != nil && !r.ControlChange.SaveObservedAt.IsZero() && r.ControlBefore != nil && r.ControlAfter != nil)
}
