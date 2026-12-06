package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/looptender/looptender/internal/userdir"
)

// The owner's effort ceiling (roadmap U8, part of P7) is one effort level,
// for example high, that no loop on this device may be configured above. It
// is one small file of its own, effort-ceiling.json in the tool's directory
// under the user configuration directory, beside the standard route list and
// the timing switch. No file is no ceiling. A build from before it neither
// reads nor writes it, and no other record's format changes.
//
// The ceiling is checked by validate, which refuses a loop that configures a
// route, or the lanes a route starts, above it and names the rule, and by
// doctor, which reports the same. It is not read when a check loads the
// configuration: a ceiling lowered under a running loop never moves, stops or
// re-routes it; the loop is reported until a person changes its routes.
//
// This is the one place looptender orders effort levels, and only along the
// fixed scale below, so that "at most high" has a meaning. Models are not
// ordered, and with no ceiling nothing is compared.
const EffortCeilingFileName = "effort-ceiling.json"

// EffortScale is the order the ceiling compares effort levels in, lowest
// first: the levels the providers looptender drives accept today.
var EffortScale = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

// EffortRank is a level's place on EffortScale, or -1 for a level not on it.
func EffortRank(level string) int { return slices.Index(EffortScale, level) }

// effortCeilingLimit bounds the file; a larger one is unreadable.
const effortCeilingLimit = 64 << 10

// EffortCeilingHistoryLimit is how many changes the file keeps, newest last.
const EffortCeilingHistoryLimit = 20

// EffortCeilingPath is where the ceiling is kept. Tests replace it.
var EffortCeilingPath = func() (string, error) { return userdir.Config(EffortCeilingFileName) }

// ErrEffortCeilingUnreadable is a ceiling file that exists and cannot be read.
var ErrEffortCeilingUnreadable = errors.New(EffortCeilingFileName + " could not be read")

// EffortCeiling is the owner's ceiling: the highest effort level any loop may
// be configured with ("" for none), who set it last and when, and the recent
// changes.
type EffortCeiling struct {
	Version int                   `json:"version"`
	Effort  string                `json:"effort,omitempty"`
	By      string                `json:"by,omitempty"`
	At      time.Time             `json:"at,omitzero"`
	History []EffortCeilingChange `json:"history,omitempty"`
}

// EffortCeilingChange is one change of the ceiling: from what to what ("" is
// none, "unreadable" a file that could not be read), by whom and how, and when.
type EffortCeilingChange struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Caller string    `json:"caller"`
	Via    string    `json:"via"`
}

// Directions of a ceiling change.
const (
	CeilingSame  = "unchanged"
	CeilingLower = "lower" // more restrictive: open to any caller
	CeilingRaise = "raise" // less restrictive, or replacing what could not be read: a person's
)

// CeilingDirection says whether moving the ceiling from one level to another
// lowers it, raises it or leaves it. "" is no ceiling, the least restrictive.
// A from that could not be read ("unreadable") counts as raised by any
// change, the cautious side, so only a person replaces it.
func CeilingDirection(from, to string) string {
	switch {
	case from == to:
		return CeilingSame
	case from == "unreadable", to == "":
		return CeilingRaise
	case from == "":
		return CeilingLower
	case EffortRank(to) < EffortRank(from):
		return CeilingLower
	}
	return CeilingRaise
}

// LoadEffortCeiling reads the ceiling at path. No file is no ceiling, with no
// error.
func LoadEffortCeiling(path string) (EffortCeiling, error) {
	f, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return EffortCeiling{Version: 1}, nil
	}
	if err != nil {
		return EffortCeiling{}, ErrEffortCeilingUnreadable
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, effortCeilingLimit+1))
	var c EffortCeiling
	if err != nil || len(b) > effortCeilingLimit || json.Unmarshal(b, &c) != nil || c.Version != 1 || (c.Effort != "" && EffortRank(c.Effort) < 0) {
		return EffortCeiling{}, ErrEffortCeilingUnreadable
	}
	return c, nil
}

// SetEffortCeiling records a change of the ceiling at path to effort ("" to
// remove it), by whom and when, and returns the ceiling as saved. The caller
// decides who may make the change (CeilingDirection); this only records it.
func SetEffortCeiling(path, effort string, who TimingChanger, at time.Time) (EffortCeiling, error) {
	if !who.valid() || at.IsZero() {
		return EffortCeiling{}, errors.New("an effort ceiling change needs who made it, how and when")
	}
	if effort != "" && EffortRank(effort) < 0 {
		return EffortCeiling{}, fmt.Errorf("effort ceiling %q is not one of %v", effort, EffortScale)
	}
	c, err := LoadEffortCeiling(path)
	from := c.Effort
	if err != nil {
		c, from = EffortCeiling{Version: 1}, "unreadable"
	}
	at = at.UTC()
	c.Version, c.Effort, c.By, c.At = 1, effort, who.By, at
	c.History = append(c.History, EffortCeilingChange{From: from, To: effort, By: who.By, At: at, Caller: who.Caller, Via: who.Via})
	if n := len(c.History); n > EffortCeilingHistoryLimit {
		c.History = append([]EffortCeilingChange(nil), c.History[n-EffortCeilingHistoryLimit:]...)
	}
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return EffortCeiling{}, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return EffortCeiling{}, err
	}
	if err := writeFileAtomic(path, append(b, '\n')); err != nil {
		return EffortCeiling{}, err
	}
	return c, nil
}

// CeilingRoute is one configured route, or the lanes one starts, as it stands
// against the ceiling.
type CeilingRoute struct {
	ID       string // primary or a fallback's ID
	Role     string // PolicyRoleLoop or PolicyRoleLanes
	Provider string
	Model    string
	Effort   string
	Disabled bool
	// Verdict: above (higher on the scale than the ceiling), off_scale (a
	// level the scale does not list, so it cannot be shown to be at or
	// below it), unstated (no effort configured: the provider's default
	// applies and is not compared) or within.
	Verdict string
}

// Ceiling verdicts.
const (
	CeilingAbove    = "above"
	CeilingOffScale = "off_scale"
	CeilingUnstated = "unstated"
	CeilingWithin   = "within"
)

// Refused reports whether validate refuses the route under the ceiling.
func (r CeilingRoute) Refused() bool {
	return r.Verdict == CeilingAbove || r.Verdict == CeilingOffScale
}

// EffortCeilingRoutes checks the first route, every route in the loop's list
// (its own fallbacks or the standard list it follows, switched off or not:
// a switched-off route can be switched back on without validate) and the
// successor lanes a new-conversation route starts, against ceiling. It is nil
// when ceiling is "". It reads configuration only.
func (c *Config) EffortCeilingRoutes(ceiling string) []CeilingRoute {
	if ceiling == "" {
		return nil
	}
	max := EffortRank(ceiling)
	check := func(id, role string, disabled bool, provider, model, effort string) CeilingRoute {
		r := CeilingRoute{ID: id, Role: role, Provider: provider, Model: model, Effort: effort, Disabled: disabled, Verdict: CeilingWithin}
		switch rank := EffortRank(effort); {
		case effort == "":
			r.Verdict = CeilingUnstated
		case rank < 0:
			r.Verdict = CeilingOffScale
		case rank > max:
			r.Verdict = CeilingAbove
		}
		return r
	}
	a := c.Loop.Agent
	out := []CeilingRoute{check("primary", PolicyRoleLoop, false, a.Provider, a.Model(), a.Effort())}
	if c.FallbackSet == nil {
		return out
	}
	for _, f := range c.FallbackSet.Candidates {
		out = append(out, check(f.ID, PolicyRoleLoop, f.Disabled, f.Provider, f.Model(), f.Effort()))
		if f.BB != nil && f.BB.ReplacesChildren() {
			m, r := f.BB.SuccessorModel()
			out = append(out, check(f.ID, PolicyRoleLanes, f.Disabled, f.Provider, m, r))
		}
	}
	return out
}
