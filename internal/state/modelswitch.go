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
	"strings"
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

	ModelSwitchChangesName  = "model-switch-changes.json"
	ModelSwitchChangesLimit = 20
	ModelSwitchShownFor     = 24 * time.Hour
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

func (v ModelSwitchValues) Valid() bool { return v.valid() }

func (v ModelSwitchValues) Words() string {
	return strings.TrimSpace(v.Model + " " + v.Effort)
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

func (s ModelSwitch) BeforeWords() string {
	var v ModelSwitchValues
	if s.BeforeModel != nil && !s.ModelStoodDown {
		v.Model = s.BeforeModel.Value
	}
	if s.BeforeEffort != nil && !s.EffortStoodDown {
		v.Effort = s.BeforeEffort.Value
	}
	return v.Words()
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

func (r ModelSwitchRequest) Pending() ModelSwitch {
	return ModelSwitch{ModelSwitchTerms: r.ModelSwitchTerms, State: decide.SwitchPending}
}

func (s ModelSwitch) ReplacedBy(r ModelSwitchRequest) ModelSwitch {
	next := r.Pending()
	d := decide.ReplaceSwitch(s.Decision(), r.Decision())
	next.Set = ModelSwitchValues{Model: d.Model.Set, Effort: d.Effort.Set}
	next.ReplacedModel, next.ReplacedEffort = d.Model.Replaced, d.Effort.Replaced
	if next.ReplacedModel != "" {
		next.BeforeModel = s.BeforeModel
	}
	if next.ReplacedEffort != "" {
		next.BeforeEffort = s.BeforeEffort
	}
	return next
}

func EncodeModelSwitchRequest(r ModelSwitchRequest) ([]byte, error) {
	if !r.valid() {
		return nil, fmt.Errorf("%s: not a valid model switch request", ModelSwitchRequestName)
	}
	b, err := json.Marshal(r)
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func SaveModelSwitch(stateDir string, s ModelSwitch) error {
	if !s.valid() {
		return fmt.Errorf("%s: not a valid model switch", ModelSwitchName)
	}
	return saveSmallRecord(stateDir, ModelSwitchName, s)
}

func ModelSwitchClaims(stateDir, route string) bool {
	s, err := LoadModelSwitch(stateDir)
	return err != nil || s != nil && s.State.Live() && s.Route == route
}

type ModelSwitchChange struct {
	At     time.Time          `json:"at"`
	ID     string             `json:"id,omitempty"`
	State  decide.SwitchState `json:"state"`
	Reason string             `json:"reason,omitempty"`
	Route  string             `json:"route,omitempty"`
	Model  string             `json:"model,omitempty"`
	Effort string             `json:"effort,omitempty"`
	EndsAt time.Time          `json:"endsAt,omitzero"`
	By     string             `json:"by,omitempty"`
}

type ModelSwitchChanges struct {
	Version int                 `json:"version"`
	Changes []ModelSwitchChange `json:"changes"`
}

func LoadModelSwitchChanges(stateDir string) ([]ModelSwitchChange, error) {
	var c ModelSwitchChanges
	raw, err := loadModelSwitchFile(stateDir, ModelSwitchChangesName, &c)
	if err != nil || raw == nil {
		return nil, err
	}
	if c.Version != ModelSwitchVersion || len(c.Changes) > ModelSwitchChangesLimit {
		return nil, fmt.Errorf("%s: not a list of model switch changes", ModelSwitchChangesName)
	}
	return c.Changes, nil
}

func RecordModelSwitchChange(stateDir string, change ModelSwitchChange) error {
	changes, _ := LoadModelSwitchChanges(stateDir)
	changes = append(changes, change)
	changes = changes[max(0, len(changes)-ModelSwitchChangesLimit):]
	return saveSmallRecord(stateDir, ModelSwitchChangesName, ModelSwitchChanges{Version: ModelSwitchVersion, Changes: changes})
}

func LoadModelSwitch(stateDir string) (*ModelSwitch, error) {
	var s ModelSwitch
	raw, err := loadModelSwitchFile(stateDir, ModelSwitchName, &s)
	if err != nil || raw == nil {
		return nil, err
	}
	if !s.valid() {
		return nil, fmt.Errorf("%s: not a valid model switch", ModelSwitchName)
	}
	return &s, nil
}

func LoadModelSwitchRequest(stateDir string) (*ModelSwitchRequest, error) {
	r, _, err := ReadModelSwitchRequest(stateDir)
	return r, err
}

func ReadModelSwitchRequest(stateDir string) (*ModelSwitchRequest, []byte, error) {
	var r ModelSwitchRequest
	raw, err := loadModelSwitchFile(stateDir, ModelSwitchRequestName, &r)
	if err != nil || raw == nil {
		return nil, raw, err
	}
	if !r.valid() {
		return nil, raw, fmt.Errorf("%s: not a valid model switch request", ModelSwitchRequestName)
	}
	return &r, raw, nil
}

func loadModelSwitchFile(stateDir, name string, v any) ([]byte, error) {
	path := filepath.Join(stateDir, name)
	info, err := snapshot.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) || !ownedByUser(info, false) {
		return nil, fmt.Errorf("%s: not a private regular file of this user", name)
	}
	f, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	b, err := io.ReadAll(io.LimitReader(f, maxModelSwitchBytes+1))
	f.Close()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	if len(b) > maxModelSwitchBytes {
		return nil, fmt.Errorf("%s: too large", name)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(new(any)) != io.EOF {
		return b, fmt.Errorf("%s: not readable", name)
	}
	return b, nil
}
