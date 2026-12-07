package main

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/diskspace"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/state"
)

type diskSpaceStatus struct {
	Level          string     `json:"level"`
	MeasuredAt     *time.Time `json:"measuredAt,omitempty"`
	Source         string     `json:"source"`
	AvailableBytes uint64     `json:"availableBytes,omitempty"`
	TotalBytes     uint64     `json:"totalBytes,omitempty"`
	Message        string     `json:"message,omitempty"`
	volume         string
}

func describeDiskSpace(dir string) diskSpaceStatus {
	return describeDiskSpaceWithClock(dir, time.Now)
}

func describeDiskSpaceWithClock(dir string, now func() time.Time) diskSpaceStatus {
	at := now().UTC()
	r := diskspace.Of(dir)
	var measuredAt *time.Time
	if r.Known {
		measuredAt = &at
	}
	return diskSpaceStatus{MeasuredAt: measuredAt, Source: "filesystem", Level: r.Level(), AvailableBytes: r.Available, TotalBytes: r.Total, Message: r.Sentence(), volume: diskspace.VolumeID(dir)}
}

func (d diskSpaceStatus) lowDisk() bool {
	return d.Level == diskspace.Low || d.Level == diskspace.Critical
}

func doctorDiskSpace(r *doctorReport, dir string) {
	s := describeDiskSpace(dir)
	switch s.Level {
	case diskspace.OK:
		r.add("state.disk_space", "ok", "The volume that holds the state directory has "+diskspace.Size(s.AvailableBytes)+" free of "+diskspace.Size(s.TotalBytes)+".", "")
	case diskspace.Low:
		r.add("state.disk_space", "warning", capitalize(s.Message)+".", "Free space on the volume now. If free space falls below 100 MiB, records may fail to save, and doctor reports this as an error.")
	case diskspace.Critical:
		r.add("state.disk_space", "error", capitalize(s.Message)+".", "Free space on the volume now. Nothing is sent without its record saved first, but holds, history and reports need room to be saved.")
	default:
		r.add("state.disk_space", "unavailable", capitalize(s.Message)+".", "")
	}
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]-'a'+'A') + s[1:]
}

type diskWatch struct {
	level      string
	told       map[string]bool
	lastReport time.Time
	now        func() time.Time
}

const diskReportEvery = time.Hour

func diskRecoveryMargin(threshold uint64) uint64 {
	if m := threshold / 10; m > 256<<20 {
		return m
	}
	return 256 << 20
}

func diskLevelWithMargin(r diskspace.Reading, current string) string {
	level := r.Level()
	switch {
	case current == diskspace.Critical && level != diskspace.Critical && r.Available < diskspace.FloorBytes+diskRecoveryMargin(diskspace.FloorBytes):
		return diskspace.Critical
	case (current == diskspace.Critical || current == diskspace.Low) && level == diskspace.OK && r.Available < r.LowAt()+diskRecoveryMargin(r.LowAt()):
		return diskspace.Low
	}
	return level
}

func (w *diskWatch) check(e env, cfg *config.Config) {
	if w == nil {
		return
	}
	now := time.Now
	if w.now != nil {
		now = w.now
	}
	if w.level == "" {
		w.level = diskspace.OK
	}
	r := diskspace.Of(cfg.Loop.StateDir)
	if !r.Known {
		return
	}
	level := diskLevelWithMargin(r, w.level)
	rank := map[string]int{diskspace.OK: 0, diskspace.Low: 1, diskspace.Critical: 2}
	switch {
	case level == diskspace.OK && w.level != diskspace.OK:
		_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "disk_ok",
			Extra: map[string]any{"availableBytes": r.Available, "totalBytes": r.Total}})
		w.level, w.told = diskspace.OK, nil
	case rank[level] > rank[w.level] || (level != diskspace.OK && !w.told[level] && rank[level] >= rank[w.level]):
		if rank[level] > rank[w.level] {
			w.level = level
		}
		soon := !w.lastReport.IsZero() && now().Sub(w.lastReport) < diskReportEvery && level != diskspace.Critical
		if w.told[level] || soon {
			return
		}
		if w.told == nil {
			w.told = map[string]bool{}
		}
		w.told[level], w.lastReport = true, now()
		_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "daemon", Reason: "disk_" + level, Error: r.Sentence(),
			Extra: map[string]any{"availableBytes": r.Available, "totalBytes": r.Total}})
		ctx, cancel := context.WithTimeout(e.ctx, 2*time.Second)
		defer cancel()
		event := report.Event{Type: "error", Loop: cfg.Loop.Name, At: time.Now().UTC(), Text: cfg.Loop.Name + ": " + r.Sentence() + ".",
			Data: map[string]any{"cause": "disk_space_" + level, "availableBytes": r.Available, "totalBytes": r.Total}}
		if err := reporter(e, cfg).Report(ctx, event); err != nil {
			e.errf("disk space report attempt failed; it will not be repeated for this episode")
		}
	}
}

type diskEpisode struct {
	Level      string    `json:"level"`
	Told       []string  `json:"told,omitempty"`
	LastReport time.Time `json:"lastReport,omitempty"`
}

func (w *diskWatch) episode() *diskEpisode {
	if w == nil || w.level == "" || w.level == diskspace.OK {
		return nil
	}
	e := &diskEpisode{Level: w.level, LastReport: w.lastReport}
	for _, l := range []string{diskspace.Low, diskspace.Critical} {
		if w.told[l] {
			e.Told = append(e.Told, l)
		}
	}
	return e
}

func (e *diskEpisode) watch() *diskWatch {
	if e == nil || (e.Level != diskspace.Low && e.Level != diskspace.Critical) {
		return nil
	}
	w := &diskWatch{level: e.Level, lastReport: e.LastReport, told: map[string]bool{}}
	for _, l := range e.Told {
		if l == diskspace.Low || l == diskspace.Critical {
			w.told[l] = true
		}
	}
	return w
}
