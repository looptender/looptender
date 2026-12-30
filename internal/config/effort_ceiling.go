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

	snapfile "github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const EffortCeilingFileName = "effort-ceiling.json"

var EffortScale = []string{"minimal", "low", "medium", "high", "xhigh", "max"}

func EffortRank(level string) int { return slices.Index(EffortScale, level) }

const effortCeilingLimit = 64 << 10

const EffortCeilingHistoryLimit = 20

var EffortCeilingPath = func() (string, error) { return userdir.Config(EffortCeilingFileName) }

var ErrEffortCeilingUnreadable = errors.New(EffortCeilingFileName + " could not be read")

type EffortCeiling struct {
	Version int                   `json:"version"`
	Effort  string                `json:"effort,omitempty"`
	By      string                `json:"by,omitempty"`
	At      time.Time             `json:"at,omitzero"`
	History []EffortCeilingChange `json:"history,omitempty"`
}

type EffortCeilingChange struct {
	From   string    `json:"from"`
	To     string    `json:"to"`
	By     string    `json:"by"`
	At     time.Time `json:"at"`
	Caller string    `json:"caller"`
	Via    string    `json:"via"`
}

const (
	CeilingSame  = "unchanged"
	CeilingLower = "lower"
	CeilingRaise = "raise"
)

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

func LoadEffortCeiling(path string) (EffortCeiling, error) {
	f, err := snapfile.OpenRegular(path)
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

type CeilingRoute struct {
	ID       string
	Role     string
	Provider string
	Model    string
	Effort   string
	Disabled bool
	Verdict  string
}

const (
	CeilingAbove    = "above"
	CeilingOffScale = "off_scale"
	CeilingUnstated = "unstated"
	CeilingWithin   = "within"
)

func (r CeilingRoute) Refused() bool {
	return r.Verdict == CeilingAbove || r.Verdict == CeilingOffScale
}

func EffortCeilingVerdict(effort, ceiling string) string {
	switch rank := EffortRank(effort); {
	case ceiling == "":
		return CeilingWithin
	case effort == "":
		return CeilingUnstated
	case rank < 0:
		return CeilingOffScale
	case rank > EffortRank(ceiling):
		return CeilingAbove
	}
	return CeilingWithin
}

func (c *Config) EffortCeilingRoutes(ceiling string) []CeilingRoute {
	if ceiling == "" {
		return nil
	}
	check := func(id, role string, disabled bool, provider, model, effort string) CeilingRoute {
		return CeilingRoute{ID: id, Role: role, Provider: provider, Model: model, Effort: effort, Disabled: disabled, Verdict: EffortCeilingVerdict(effort, ceiling)}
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
