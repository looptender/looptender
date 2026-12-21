package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

type studioDeviceActivity struct {
	SchemaVersion int                   `json:"schemaVersion"`
	ReadAt        time.Time             `json:"readAt"`
	From          time.Time             `json:"from"`
	Registered    int                   `json:"registered"`
	Counted       int                   `json:"counted"`
	Counts        *studioActivityCounts `json:"counts,omitempty"`
}

type studioActivityCounts struct {
	Silent          int  `json:"silent"`
	Withheld        int  `json:"withheld"`
	Sent            int  `json:"sent"`
	Resets          int  `json:"resets"`
	ActivityPartial bool `json:"activityPartial"`
	ResetsPartial   bool `json:"resetsPartial"`
}

func activityCountLimit() uint64 {
	return min(uint64(^uint(0)>>1), uint64(1<<53-1))
}

func activityInputsFit(j incident.Journal, rollup *state.ActivityRollup, from, now time.Time) bool {
	remaining := activityCountLimit()
	for _, r := range j.Records {
		if r.Kind != "tick" || r.DryRun || r.Outcome == "dry_run" {
			continue
		}
		if !r.CheckStartedAt.Before(from) && !r.CheckStartedAt.After(now) {
			if remaining == 0 {
				return false
			}
			remaining--
		}
		if r.Collapsed != nil && !r.Collapsed.FirstAt.Before(from) && !r.Collapsed.LastAt.After(now) {
			if r.Collapsed.Count > remaining {
				return false
			}
			remaining -= r.Collapsed.Count
		}
	}
	if rollup == nil {
		return true
	}
	start, end := from.Format(time.DateOnly), now.Format(time.DateOnly)
	allowance := [3]uint64{remaining, remaining, remaining}
	for _, d := range rollup.Days {
		if d.Day < start || d.Day > end {
			continue
		}
		for i, counts := range []map[string]int{d.Sends, d.ChecksSentNothing, d.WithheldWakes} {
			for _, n := range counts {
				if uint64(n) > allowance[i] {
					return false
				}
				allowance[i] -= uint64(n)
			}
		}
	}
	return true
}

func activityAdd(dst *int, n int) bool {
	if uint64(n) > activityCountLimit()-uint64(*dst) {
		return false
	}
	*dst += n
	return true
}

type activityBinding struct {
	entry     registry.Entry
	source    [sha256.Size]byte
	directory os.FileInfo
}

func readActivityBinding(entry registry.Entry) (activityBinding, bool) {
	raw, _, err := textfile.ReadRegularNoFollow(entry.ConfigPath, config.CaptureMaxBytes)
	if err != nil {
		return activityBinding{}, false
	}
	cfg, err := config.Parse(raw)
	if err != nil || cfg.Loop.Name != entry.Loop {
		return activityBinding{}, false
	}
	dir, err := filepath.EvalSymlinks(cfg.Loop.ResolvedStateDir(entry.ConfigPath))
	if err != nil || dir != entry.StateDir {
		return activityBinding{}, false
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() {
		return activityBinding{}, false
	}
	data, _, err := textfile.ReadRegularNoFollow(filepath.Join(dir, control.FileName), 1<<20)
	if !errors.Is(err, textfile.ErrNotExist) {
		var ctl *control.File
		if err != nil || json.Unmarshal(data, &ctl) != nil || ctl == nil || control.CheckOwner(*ctl, "", false) != nil || ctl.PendingTransfer != nil {
			return activityBinding{}, false
		}
		if ctl.BBTarget != "" && (cfg.Loop.BB == nil || cfg.Loop.BB.Thread != ctl.BBTarget || !transferThreadID.MatchString(ctl.BBTarget)) {
			return activityBinding{}, false
		}
	}
	return activityBinding{entry, sha256.Sum256(raw), info}, true
}

func (c *studioActivityCounts) include(j incident.Journal, rollup *state.ActivityRollup, from, now time.Time) bool {
	if !activityInputsFit(j, rollup, from, now) {
		return false
	}
	history := savingsHistory{Availability: "recorded"}
	withheld, silent, sent, resets, _, _, counts := savingsTallyWithRollup(j, rollup, from, now, &history)
	for _, n := range withheld {
		if !activityAdd(&c.Withheld, n) {
			return false
		}
	}
	for _, n := range silent {
		if !activityAdd(&c.Silent, n) {
			return false
		}
	}
	for _, kind := range savingsSendKinds {
		if !activityAdd(&c.Sent, sent[kind]) {
			return false
		}
	}
	c.ActivityPartial = c.ActivityPartial || counts.Partial
	c.ResetsPartial = c.ResetsPartial || savingsResetHistoryPartial(&j, from, now)
	return activityAdd(&c.Resets, len(resets))
}

func (s *studioAPI) serveDeviceActivity(w http.ResponseWriter, r *http.Request, load func() (registry.File, error)) {
	if r.Method != http.MethodGet {
		http.Error(w, "activity_get_required", http.StatusMethodNotAllowed)
		return
	}
	if r.URL.RawQuery != "" || r.URL.ForceQuery {
		http.Error(w, "activity_query_refused", http.StatusBadRequest)
		return
	}
	if !s.activityGate.TryLock() {
		http.Error(w, "activity_busy", http.StatusConflict)
		return
	}
	defer s.activityGate.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), dockReadTimeout)
	defer cancel()
	unavailable := func() { http.Error(w, "activity_unavailable", http.StatusServiceUnavailable) }
	changed := func() { http.Error(w, "activity_changed", http.StatusConflict) }
	if ctx.Err() != nil || s.reader == nil {
		unavailable()
		return
	}
	first, err := load()
	if err != nil || len(first.Entries) > registry.MaxEntries {
		unavailable()
		return
	}
	at := s.reader.clock()
	if _, ok := dockPRDeliveryTime(at); !ok {
		unavailable()
		return
	}
	out := studioDeviceActivity{SchemaVersion: studioSchemaVersion, ReadAt: at, From: at.Truncate(24*time.Hour).AddDate(0, 0, 1-savingsDays), Registered: len(first.Entries)}
	var counts studioActivityCounts
	var sources []activityBinding
	for _, entry := range first.Entries {
		if ctx.Err() != nil {
			unavailable()
			return
		}
		source, ok := readActivityBinding(entry)
		if !ok {
			continue
		}
		j, err := incident.LoadRecorded(entry.StateDir)
		if err != nil {
			continue
		}
		for _, prev := range sources {
			if os.SameFile(prev.directory, source.directory) {
				unavailable()
				return
			}
		}
		sources = append(sources, source)
		var rollup *state.ActivityRollup
		if j.Dropped > 0 || j.Collapsed > 0 {
			rollup, _ = state.LoadRecordedActivityRollup(entry.StateDir)
		}
		if !counts.include(j, rollup, out.From, at) {
			unavailable()
			return
		}
	}
	out.Counted = len(sources)
	if out.Counted > 0 {
		out.Counts = &counts
	}
	if ctx.Err() != nil {
		unavailable()
		return
	}
	second, err := load()
	if err != nil || !slices.Equal(first.Entries, second.Entries) {
		changed()
		return
	}
	for _, before := range sources {
		if ctx.Err() != nil {
			unavailable()
			return
		}
		after, ok := readActivityBinding(before.entry)
		if !ok || before.source != after.source || !os.SameFile(before.directory, after.directory) {
			changed()
			return
		}
	}
	body, err := dockPRDeliveryJSON(out, 512, true)
	if err != nil || ctx.Err() != nil {
		unavailable()
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(body)
}
