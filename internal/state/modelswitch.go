package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	ModelSwitchName        = "model-switch.json"
	ModelSwitchRequestName = "model-switch-request.json"

	ModelSwitchVersion = 1

	MinModelSwitch = 15 * time.Minute
	MaxModelSwitch = 72 * time.Hour

	ModelSwitchByCommand = "command"
	ModelSwitchByStudio  = "studio"

	SwitchBeforeConfigured = "configured"
	SwitchBeforeObserved   = "observed"

	maxModelSwitchBytes = 8 << 10
)

var modelSwitchID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type ModelSwitchValues struct {
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

func (v ModelSwitchValues) valid() bool {
	return (v.Model != "" || v.Effort != "") &&
		(v.Model == "" || modelName.MatchString(v.Model)) &&
		(v.Effort == "" || laneModelEffort.MatchString(v.Effort))
}

type ModelSwitchBefore struct {
	Value  string `json:"value"`
	Source string `json:"source"`
}

func (b *ModelSwitchBefore) valid(pattern *regexp.Regexp) bool {
	switch {
	case b == nil:
		return true
	case b.Value == "":
		return b.Source == SwitchBeforeConfigured
	}
	return (b.Source == SwitchBeforeConfigured || b.Source == SwitchBeforeObserved) && pattern.MatchString(b.Value)
}

type ModelSwitchTerms struct {
	Version     int                `json:"version"`
	ID          string             `json:"id"`
	Route       string             `json:"route"`
	Provider    string             `json:"provider"`
	Set         ModelSwitchValues  `json:"set"`
	Lanes       *ModelSwitchValues `json:"lanes,omitempty"`
	By          string             `json:"by"`
	ConfirmedAt time.Time          `json:"confirmedAt"`
	EndsAt      time.Time          `json:"endsAt"`
}

func (t ModelSwitchTerms) valid() bool {
	length := t.EndsAt.Sub(t.ConfirmedAt)
	return t.Version == ModelSwitchVersion && modelSwitchID.MatchString(t.ID) &&
		config.ValidRouteID(t.Route) && laneModelProvider.MatchString(t.Provider) &&
		t.Set.valid() && (t.Lanes == nil || t.Lanes.valid()) &&
		(t.By == ModelSwitchByCommand || t.By == ModelSwitchByStudio) &&
		!t.ConfirmedAt.IsZero() && length >= MinModelSwitch && length <= MaxModelSwitch
}

func (t ModelSwitchTerms) decision() decide.SwitchRecord {
	return decide.SwitchRecord{
		State:       decide.SwitchPending,
		Route:       t.Route,
		Provider:    t.Provider,
		Model:       decide.SwitchPart{Set: t.Set.Model},
		Effort:      decide.SwitchPart{Set: t.Set.Effort},
		ConfirmedAt: t.ConfirmedAt,
		EndsAt:      t.EndsAt,
	}
}

type ModelSwitchRequest struct {
	ModelSwitchTerms
}

func (r ModelSwitchRequest) Decision() decide.SwitchRecord { return r.decision() }

type ModelSwitch struct {
	ModelSwitchTerms
	State           decide.SwitchState `json:"state"`
	BeforeModel     *ModelSwitchBefore `json:"beforeModel,omitempty"`
	BeforeEffort    *ModelSwitchBefore `json:"beforeEffort,omitempty"`
	ReplacedModel   string             `json:"replacedModel,omitempty"`
	ReplacedEffort  string             `json:"replacedEffort,omitempty"`
	ModelStoodDown  bool               `json:"modelStoodDown,omitempty"`
	EffortStoodDown bool               `json:"effortStoodDown,omitempty"`
	AppliedAt       time.Time          `json:"appliedAt,omitzero"`
	EndedAt         time.Time          `json:"endedAt,omitzero"`
}

func (s ModelSwitch) valid() bool {
	if !s.ModelSwitchTerms.valid() || !s.BeforeModel.valid(modelName) || !s.BeforeEffort.valid(laneModelEffort) {
		return false
	}
	if s.Set.Model == "" && (s.BeforeModel != nil || s.ModelStoodDown) || s.Set.Effort == "" && (s.BeforeEffort != nil || s.EffortStoodDown) {
		return false
	}
	if s.ReplacedModel != "" && (s.BeforeModel == nil || !modelName.MatchString(s.ReplacedModel)) ||
		s.ReplacedEffort != "" && (s.BeforeEffort == nil || !laneModelEffort.MatchString(s.ReplacedEffort)) {
		return false
	}
	applied := !s.AppliedAt.IsZero()
	changed := applied || s.ReplacedModel != "" || s.ReplacedEffort != ""
	if applied && (s.AppliedAt.Before(s.ConfirmedAt) || !s.AppliedAt.Before(s.EndsAt)) {
		return false
	}
	if applied && (s.Set.Model != "" && s.BeforeModel == nil || s.Set.Effort != "" && s.BeforeEffort == nil) {
		return false
	}
	ended := !s.EndedAt.IsZero()
	if ended && (s.EndedAt.Before(s.ConfirmedAt) || applied && s.EndedAt.Before(s.AppliedAt)) {
		return false
	}
	switch s.State {
	case decide.SwitchPending:
		return !applied && !ended
	case decide.SwitchApplyUnconfirmed, decide.SwitchInForce:
		return applied && !ended
	case decide.SwitchRevertUnconfirmed:
		return changed && !ended
	case decide.SwitchReverted, decide.SwitchEndedLeft, decide.SwitchEndedElsewhere, decide.SwitchStoodDown:
		return changed && ended
	case decide.SwitchExpired, decide.SwitchRefused:
		return !applied && ended
	}
	return false
}

func (s ModelSwitch) Decision() decide.SwitchRecord {
	r := s.decision()
	r.State = s.State
	r.Model.StoodDown, r.Effort.StoodDown = s.ModelStoodDown, s.EffortStoodDown
	r.Model.Replaced, r.Effort.Replaced = s.ReplacedModel, s.ReplacedEffort
	if s.BeforeModel != nil {
		r.Model.Before = s.BeforeModel.Value
	}
	if s.BeforeEffort != nil {
		r.Effort.Before = s.BeforeEffort.Value
	}
	return r
}

func (s ModelSwitch) Window() *config.SwitchWindow {
	if s.State != decide.SwitchInForce && s.State != decide.SwitchApplyUnconfirmed {
		return nil
	}
	w := &config.SwitchWindow{Route: s.Route, Provider: s.Provider, From: s.AppliedAt, Until: s.EndsAt}
	if !s.ModelStoodDown {
		w.Model = s.Set.Model
	}
	if !s.EffortStoodDown {
		w.Effort = s.Set.Effort
	}
	return w
}

func LoadModelSwitch(stateDir string) (*ModelSwitch, error) {
	var s ModelSwitch
	found, err := loadModelSwitchFile(stateDir, ModelSwitchName, &s)
	if err != nil || !found {
		return nil, err
	}
	if !s.valid() {
		return nil, fmt.Errorf("%s: not a valid model switch", ModelSwitchName)
	}
	return &s, nil
}

func LoadModelSwitchRequest(stateDir string) (*ModelSwitchRequest, error) {
	var r ModelSwitchRequest
	found, err := loadModelSwitchFile(stateDir, ModelSwitchRequestName, &r)
	if err != nil || !found {
		return nil, err
	}
	if !r.valid() {
		return nil, fmt.Errorf("%s: not a valid model switch request", ModelSwitchRequestName)
	}
	return &r, nil
}

func loadModelSwitchFile(stateDir, name string, v any) (bool, error) {
	path := filepath.Join(stateDir, name)
	info, err := snapshot.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) || !ownedByUser(info, false) {
		return false, fmt.Errorf("%s: not a private regular file of this user", name)
	}
	f, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxModelSwitchBytes+1))
	f.Close()
	if err != nil {
		return false, fmt.Errorf("%s: %w", name, err)
	}
	if len(b) > maxModelSwitchBytes {
		return false, fmt.Errorf("%s: too large", name)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return false, fmt.Errorf("%s: not readable", name)
	}
	return true, nil
}
