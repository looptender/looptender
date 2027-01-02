package sessionpipe

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	LimitsStateFile         = "sessionpipe-limits.json"
	limitsStateVersion      = 1
	limitsUnresolvedVersion = 2
	maxLimitWindows         = 8
	maxResetAhead           = 35 * 24 * time.Hour
)

var (
	ErrAboveTierOne       = errors.New("the sessionpipe limits file holds an event above tier 1 or of another protocol; looptender reads limits only from a tier-1 file sink (sessionpipe sink add file:PATH --tier 1); replace the file")
	ErrLimitsOpenToOthers = errors.New("other users can read or write the sessionpipe limits file, so it is not read; make it private (chmod 600)")
	ErrLimitsNotRegular   = errors.New("the sessionpipe limits file is not a regular file; point sessionpipe.limits_file at the tier-1 file sink's file")
)

var harnessClasses = map[string]map[string]decide.ErrorClass{
	"claude-code": {
		"rate_limit":            decide.ErrRateLimit,
		"authentication_failed": decide.ErrAuth,
	},
	"codex": {
		"usage_limit_exceeded": decide.ErrRateLimit,
		"server_overloaded":    decide.ErrOverloaded,
		"unauthorized":         decide.ErrAuth,
		"cyber_policy":         decide.ErrRestricted,
	},
}

func HarnessClass(harness, class string) decide.ErrorClass {
	if mapped, ok := harnessClasses[harness][class]; ok {
		return mapped
	}
	return decide.ErrUnknown
}

func MappedHarnessClasses() map[string]map[string]decide.ErrorClass {
	out := make(map[string]map[string]decide.ErrorClass, len(harnessClasses))
	for harness, classes := range harnessClasses {
		out[harness] = make(map[string]decide.ErrorClass, len(classes))
		for class, mapped := range classes {
			out[harness][class] = mapped
		}
	}
	return out
}

var limitWindowID = regexp.MustCompile(`^[a-z0-9_]{1,40}$`)

type limitWindow struct {
	ID          string    `json:"id"`
	UsedPercent float64   `json:"usedPercent"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
	Minutes     int       `json:"minutes,omitempty"`
}

type limitsState struct {
	ErrorSeq   *int64        `json:"errorSeq,omitempty"`
	Version    int           `json:"version"`
	Binding    string        `json:"binding"`
	Offset     int64         `json:"offset"`
	Size       int64         `json:"size,omitempty"`
	FileID     string        `json:"fileId,omitempty"`
	Prefix     string        `json:"prefix,omitempty"`
	PrefixLen  int           `json:"prefixLen,omitempty"`
	Skipping   bool          `json:"skipping,omitempty"`
	HasSeq     bool          `json:"hasSeq,omitempty"`
	LastSeq    int64         `json:"lastSeq,omitempty"`
	ErrorAt    time.Time     `json:"errorAt,omitzero"`
	ErrorClass string        `json:"errorClass,omitempty"`
	Windows    []limitWindow `json:"windows,omitempty"`
	TurnPassed bool          `json:"turnPassed,omitempty"`
}

func (s *limitsState) forget() {
	s.ErrorSeq = nil
	s.Offset, s.Size, s.PrefixLen = 0, 0, 0
	s.FileID, s.Prefix, s.Skipping = "", "", false
	s.HasSeq, s.LastSeq = false, 0
	s.ErrorAt, s.ErrorClass = time.Time{}, ""
	s.Windows, s.TurnPassed = nil, false
}

func (a *Adapter) limitsStatePath() string { return filepath.Join(a.dir, LimitsStateFile) }

func knownClass(c string) bool {
	switch decide.ErrorClass(c) {
	case decide.ErrRateLimit, decide.ErrAuth, decide.ErrRestricted, decide.ErrRefused, decide.ErrOverloaded, decide.ErrNetwork:
		return true
	}
	return false
}

func (a *Adapter) loadLimits() limitsState {
	fresh := limitsState{Version: limitsStateVersion, Binding: a.binding()}
	b, err := snapshot.ReadFile(a.limitsStatePath())
	if err != nil {
		return fresh
	}
	var s limitsState
	if json.Unmarshal(b, &s) != nil || (s.Version != limitsStateVersion && s.Version != limitsUnresolvedVersion) ||
		s.Binding != fresh.Binding || s.Offset < 0 ||
		s.LastSeq < 0 || s.LastSeq > (1<<53)-1 || (s.ErrorSeq != nil && (!s.HasSeq || *s.ErrorSeq < 0 || *s.ErrorSeq > s.LastSeq || s.ErrorAt.IsZero() || s.ErrorClass == "")) ||
		len(s.Windows) > maxLimitWindows || (s.ErrorClass != "" && !knownClass(s.ErrorClass)) {
		return fresh
	}
	for _, w := range s.Windows {
		if !limitWindowID.MatchString(w.ID) || math.IsNaN(w.UsedPercent) || w.UsedPercent < 0 {
			return fresh
		}
	}
	return s
}

func (a *Adapter) saveLimits(s limitsState) error {
	if s.Version != limitsUnresolvedVersion || s.ErrorSeq != nil || s.ErrorClass == "" {
		s.Version = limitsStateVersion
	}
	s.Binding = a.binding()
	if err := os.MkdirAll(a.dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(s)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(a.limitsStatePath(), b, 0o600, false)
}

type limitsEnvelope struct {
	Protocol *int   `json:"protocol"`
	Type     string `json:"type"`
	Time     string `json:"time"`
	Tier     *int   `json:"tier"`
	Harness  struct {
		Name string `json:"name"`
	} `json:"harness"`
	Session struct {
		ID  string `json:"id"`
		Seq *int64 `json:"seq"`
	} `json:"session"`
	Data json.RawMessage `json:"data"`
}

type turnEndClass struct {
	Reason string `json:"reason"`
	Error  string `json:"error"`
}

type observedWindows struct {
	Windows []struct {
		ID            string   `json:"id"`
		UsedPercent   *float64 `json:"used_percent"`
		ResetsAt      string   `json:"resets_at"`
		WindowMinutes *int     `json:"window_minutes"`
	} `json:"windows"`
}

func (a *Adapter) applyLimits(line []byte, s *limitsState) error {
	var e limitsEnvelope
	if json.Unmarshal(line, &e) != nil {
		return nil
	}
	if e.Tier == nil || *e.Tier < 0 || *e.Tier > 1 || e.Protocol == nil || *e.Protocol != 1 {
		return ErrAboveTierOne
	}
	if e.Harness.Name != a.harness || e.Session.ID != a.id {
		return nil
	}
	if e.Session.Seq == nil || *e.Session.Seq < 0 || *e.Session.Seq > (1<<53)-1 {
		return nil
	}
	at, err := time.Parse(time.RFC3339Nano, e.Time)
	if err != nil {
		return nil
	}
	if now := a.now(); at.After(now.Add(5 * time.Minute)) {
		at = now
	}
	if s.HasSeq && *e.Session.Seq <= s.LastSeq {
		return nil
	}
	s.HasSeq, s.LastSeq = true, *e.Session.Seq
	switch e.Type {
	case "turn.started":
		s.ErrorSeq = nil
		s.ErrorAt, s.ErrorClass = time.Time{}, ""
	case "turn.ended":
		s.ErrorSeq = nil
		s.ErrorAt, s.ErrorClass = time.Time{}, ""
		var d turnEndClass
		if json.Unmarshal(e.Data, &d) != nil {
			return nil
		}
		switch d.Reason {
		case "stop":
			s.TurnPassed = len(s.Windows) > 0
		case "error":
			if class := HarnessClass(a.harness, d.Error); class != decide.ErrUnknown {
				s.ErrorAt, s.ErrorClass = at, string(class)
				s.ErrorSeq = e.Session.Seq
			}
		}
	case "limits.observed":
		var d observedWindows
		if json.Unmarshal(e.Data, &d) != nil {
			return nil
		}
		windows := make([]limitWindow, 0, min(len(d.Windows), maxLimitWindows))
		for _, w := range d.Windows {
			if len(windows) == maxLimitWindows {
				break
			}
			if !limitWindowID.MatchString(w.ID) || w.UsedPercent == nil || math.IsNaN(*w.UsedPercent) || math.IsInf(*w.UsedPercent, 0) || *w.UsedPercent < 0 {
				continue
			}
			kept := limitWindow{ID: w.ID, UsedPercent: math.Min(*w.UsedPercent, 1000)}
			if reset, err := time.Parse(time.RFC3339Nano, w.ResetsAt); err == nil {
				kept.ResetsAt = reset.UTC()
			}
			if w.WindowMinutes != nil && *w.WindowMinutes > 0 && *w.WindowMinutes <= 366*24*60 {
				kept.Minutes = *w.WindowMinutes
			}
			windows = append(windows, kept)
		}
		if len(windows) > 0 {
			s.Windows, s.TurnPassed = windows, false
		}
	}
	return nil
}

func CheckLimitsFile(path string) (os.FileInfo, error) {
	info, err := snapshot.Stat(path)
	if err != nil {
		return nil, fmt.Errorf("the sessionpipe limits file cannot be read: %w", pathless(err))
	}
	if !info.Mode().IsRegular() {
		return nil, ErrLimitsNotRegular
	}
	if refused, known := othersCanWrite(path, info); known && (refused || info.Mode().Perm()&0o077 != 0 && !FolderIsPrivate(path)) {
		return nil, ErrLimitsOpenToOthers
	}
	return info, nil
}

func FolderIsPrivate(path string) bool {
	file, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false
	}
	folder, err := os.Stat(filepath.Dir(file))
	return err == nil && folder.IsDir() && folder.Mode().Perm()&0o077 == 0
}

func (a *Adapter) observeLimits(o decide.Observation, events readState, eventsCaughtUp, keep bool) decide.Observation {
	if a.limitsFile == "" {
		return o
	}
	s, caughtUp, err := a.readLimits(keep)
	if err != nil {
		return o
	}
	matches := caughtUp && events.failedTurn() && events.ErrorSeq != nil && s.ErrorSeq != nil && *events.ErrorSeq == *s.ErrorSeq
	if matches && events.Phase == "working_failed" {
		return withLimits(o, s, events, matches, a.now())
	}
	if matches && o.State == decide.Unknown && !s.endedAtLimit().IsZero() {
		if last := a.observationOf(events, eventsCaughtUp, false); !last.AwaitingInput {
			o = last
		}
	}
	if events.failedTurn() && !o.Gone && o.State != decide.Unknown && !o.AwaitingInput {
		o.State, o.ErrorClass, o.ErrorTurn = decide.Error, decide.ErrUnknown, events.TurnID
	}
	if !caughtUp {
		return o
	}
	o = withLimits(o, s, events, matches, a.now())
	if keep && o.State == decide.Error && o.ErrorClass == decide.ErrRateLimit && !o.IdleUsageLimit {
		a.observedLimit = s.endedAtLimit()
	}
	return o
}

func (a *Adapter) readLimits(keep bool) (limitsState, bool, error) {
	s := a.loadLimits()
	before, err := CheckLimitsFile(a.limitsFile)
	if err != nil {
		return s, false, err
	}
	f, err := openEvents(a.limitsFile)
	if err != nil {
		return s, false, fmt.Errorf("the sessionpipe limits file cannot be read: %w", pathless(err))
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return s, false, fmt.Errorf("the sessionpipe limits file cannot be read: %w", pathless(err))
	}
	if !info.Mode().IsRegular() || !os.SameFile(before, info) {
		return s, false, errors.New("the sessionpipe limits file changed while it was opened; the next check reads it again")
	}
	size, id := info.Size(), fileIdentity(f, info)
	cursor := readState{Offset: s.Offset, Prefix: s.Prefix, PrefixLen: s.PrefixLen, Skipping: s.Skipping}
	if s.Offset > size || size < s.Size || (s.FileID != "" && id != "" && id != s.FileID) || !a.samePrefix(f, cursor) {
		s.forget()
		cursor = readState{}
	}
	previousSeq := s.LastSeq
	caughtUp, rerr := a.readLines(f, size, &cursor, func(line []byte, _ *readState) error { return a.applyLimits(line, &s) })
	if rerr != nil {
		return s, false, rerr
	}
	if caughtUp && s.Version == limitsStateVersion && s.ErrorClass != "" && s.ErrorSeq == nil {
		var prior limitsState
		replayed := a.replayTail(f, s.Offset, size, &readState{}, func(line []byte, _ *readState) error {
			return a.applyLimits(line, &prior)
		})
		if replayed && prior.LastSeq == previousSeq && prior.ErrorClass == s.ErrorClass && prior.ErrorAt.Equal(s.ErrorAt) {
			s.ErrorSeq = prior.ErrorSeq
		}
		if s.ErrorSeq == nil {
			s.Version = limitsUnresolvedVersion
		}
	}
	if !keep {
		return s, caughtUp, nil
	}
	if err := a.remember(f, size, &cursor); err != nil {
		return s, false, err
	}
	s.Offset, s.Skipping, s.Prefix, s.PrefixLen = cursor.Offset, cursor.Skipping, cursor.Prefix, cursor.PrefixLen
	s.Size, s.FileID = size, id
	if err := a.saveLimits(s); err != nil {
		return s, false, fmt.Errorf("the sessionpipe limits record cannot be saved: %w", pathless(err))
	}
	return s, caughtUp, nil
}

var limitWindowWords = map[string]string{"five_hour": "5-hour limit", "seven_day": "weekly limit"}

func (s limitsState) spent(now time.Time) (time.Time, decide.LimitWindow) {
	var reset time.Time
	var window decide.LimitWindow
	for _, w := range s.Windows {
		if w.UsedPercent < 100 || !w.ResetsAt.After(now) || w.ResetsAt.Sub(now) > maxResetAhead {
			continue
		}
		if w.ResetsAt.After(reset) {
			reset, window = w.ResetsAt, decide.CleanLimitWindow(w.ID, limitWindowWords[w.ID], "")
		}
	}
	return reset, window
}

func withLimits(o decide.Observation, s limitsState, events readState, matches bool, now time.Time) decide.Observation {
	class := decide.ErrorClass(s.ErrorClass)
	switch {
	case matches && decide.Declined(class) && o.State != decide.Unknown:
		o.State, o.ErrorClass, o.ErrorTurn = decide.Error, class, events.TurnID
		if o.ErrorTurn == "" {
			o.ErrorTurn = idToken(s.ErrorAt.UTC().Format(time.RFC3339Nano))
		}
		o.Evidence = evidence.Clean(evidence.Detail{Source: EvidenceSource, Category: string(class), Code: string(class)})
	case matches && o.State == decide.Error && o.ErrorClass == decide.ErrUnknown:
		o.ErrorClass = class
		o.Evidence = evidence.Clean(evidence.Detail{Source: EvidenceSource, Category: string(class), Code: string(class)})
		if class == decide.ErrRateLimit {
			reset, window := s.spent(now)
			if reset.IsZero() {
				o.ResetUnknown = true
			} else {
				o.ResetsAt, o.LimitWindow = reset, window
			}
		}
	case o.State == decide.Idle && !o.Gone && !s.TurnPassed:
		reset, window := s.spent(now)
		if reset.IsZero() {
			return o
		}
		o.State, o.ErrorClass, o.IdleUsageLimit = decide.Error, decide.ErrRateLimit, true
		o.ResetsAt, o.LimitWindow = reset, window
		o.Evidence = evidence.Clean(evidence.Detail{Source: EvidenceSource, Category: string(decide.ErrRateLimit), Code: "usage_limit_reached"})
	}
	return o
}
