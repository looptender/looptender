package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/wakecache"
)

const WakeCacheName = "wake-cache.json"

const (
	WakeCacheVersion  = 1
	WakeCacheDaysKept = 31
	maxWakeCacheBytes = 16 << 10
	maxWakeCacheCount = 1 << 20
)

var ErrWakeCache = errors.New("wake cache record unavailable")

type WakeCache struct {
	Version    int            `json:"version"`
	LifetimeNs int64          `json:"lifetimeNs"`
	Last       *WakeCacheWake `json:"last,omitempty"`
	Days       []WakeCacheDay `json:"days"`
}

type WakeCacheWake struct {
	At     time.Time        `json:"at"`
	Label  wakecache.Label  `json:"label"`
	Source wakecache.Source `json:"source,omitempty"`
}

type WakeCacheDay struct {
	Day        string `json:"day"`
	Warm       int    `json:"warm,omitempty"`
	Cold       int    `json:"cold,omitempty"`
	Unknown    int    `json:"unknown,omitempty"`
	FromTokens int    `json:"fromTokens,omitempty"`
}

func validWakeLabel(l wakecache.Label, s wakecache.Source) bool {
	switch l {
	case wakecache.Unknown:
		return s == wakecache.NoSource
	case wakecache.Warm, wakecache.Cold:
		return s == wakecache.FromTimes || s == wakecache.FromTokens
	}
	return false
}

func (d *WakeCacheDay) add(l wakecache.Label, s wakecache.Source, n int) {
	switch l {
	case wakecache.Warm:
		d.Warm += n
	case wakecache.Cold:
		d.Cold += n
	default:
		d.Unknown += n
	}
	if s == wakecache.FromTokens {
		d.FromTokens += n
	}
}

func (f *WakeCache) Note(at time.Time, l wakecache.Label, s wakecache.Source) {
	if !validWakeLabel(l, s) {
		l, s = wakecache.Unknown, wakecache.NoSource
	}
	day := at.UTC().Format(time.DateOnly)
	n := len(f.Days)
	if n == 0 || f.Days[n-1].Day < day {
		f.Days = append(f.Days, WakeCacheDay{Day: day})
		n++
	}
	f.Days[n-1].add(l, s, 1)
	if n > WakeCacheDaysKept {
		f.Days = slices.Clone(f.Days[n-WakeCacheDaysKept:])
	}
	f.Last = &WakeCacheWake{At: at.UTC(), Label: l, Source: s}
}

func (f *WakeCache) Relabel(l wakecache.Label) bool {
	w := f.Last
	n := len(f.Days)
	if w == nil || n == 0 || w.Source == wakecache.FromTokens || (l != wakecache.Warm && l != wakecache.Cold) {
		return false
	}
	d := &f.Days[n-1]
	old := WakeCacheDay{}
	old.add(w.Label, w.Source, 1)
	if d.Warm < old.Warm || d.Cold < old.Cold || d.Unknown < old.Unknown {
		return false
	}
	d.add(w.Label, w.Source, -1)
	d.add(l, wakecache.FromTokens, 1)
	w.Label, w.Source = l, wakecache.FromTokens
	return true
}

func (f *WakeCache) valid() bool {
	if f.Version != WakeCacheVersion || f.LifetimeNs <= 0 || f.Days == nil || len(f.Days) > WakeCacheDaysKept {
		return false
	}
	prev := ""
	for _, d := range f.Days {
		if t, err := time.Parse(time.DateOnly, d.Day); err != nil || t.Format(time.DateOnly) != d.Day || d.Day <= prev {
			return false
		}
		prev = d.Day
		for _, n := range []int{d.Warm, d.Cold, d.Unknown, d.FromTokens} {
			if n < 0 || n > maxWakeCacheCount {
				return false
			}
		}
		if d.FromTokens > d.Warm+d.Cold {
			return false
		}
	}
	return f.Last == nil || (!f.Last.At.IsZero() && validWakeLabel(f.Last.Label, f.Last.Source))
}

func LoadWakeCache(dir string) (*WakeCache, error) {
	path := filepath.Join(dir, WakeCacheName)
	if info, err := snapshot.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxWakeCacheBytes {
		return nil, ErrWakeCache
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxWakeCacheBytes {
		return nil, ErrWakeCache
	}
	var f WakeCache
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&f) != nil || d.Decode(new(any)) != io.EOF || !f.valid() {
		return nil, ErrWakeCache
	}
	return &f, nil
}

func SaveWakeCache(dir string, f *WakeCache) error {
	f.Version = WakeCacheVersion
	if f.Days == nil {
		f.Days = []WakeCacheDay{}
	}
	if !f.valid() {
		return ErrWakeCache
	}
	b, err := json.Marshal(f)
	if err != nil {
		return ErrWakeCache
	}
	return saveAllowance(dir, WakeCacheName, b)
}
