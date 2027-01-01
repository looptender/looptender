package state

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const ModelStepSettingName = "model-step-setting.json"

const ModelStepName = "model-step.json"

type ModelStepSetting struct {
	Models []string  `json:"models"`
	SetAt  time.Time `json:"setAt"`
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,79}$`)

func (s ModelStepSetting) Valid() bool {
	if len(s.Models) < 2 || len(s.Models) > 6 {
		return false
	}
	seen := map[string]bool{}
	for _, m := range s.Models {
		f := ModelFamily(m)
		if !modelName.MatchString(m) || f == "" || seen[f] {
			return false
		}
		seen[f] = true
	}
	return true
}

func ModelFamily(m string) string {
	for _, p := range strings.FieldsFunc(strings.ToLower(m), func(r rune) bool { return r == '-' || r == '_' || r == '.' || r == ':' || r == '/' }) {
		if p == "claude" || p == "anthropic" || p == "" || (p[0] >= '0' && p[0] <= '9') {
			continue
		}
		return p
	}
	return ""
}

type ModelStep struct {
	From         string        `json:"from"`
	To           string        `json:"to"`
	Window       string        `json:"window"`
	ResetsAt     time.Time     `json:"resetsAt"`
	At           time.Time     `json:"at"`
	NoReset      bool          `json:"noReset,omitempty"`
	Effort       string        `json:"effort,omitempty"`
	EffortAfter  string        `json:"effortAfter,omitempty"`
	Unsent       bool          `json:"unsent,omitempty"`
	SetBackError string        `json:"setBackError,omitempty"`
	SetBack      *ModelSetBack `json:"setBack,omitempty"`
	NextFailed   bool          `json:"nextFailed,omitempty"`
	Failed       bool          `json:"failed,omitempty"`
	Failure      string        `json:"failure,omitempty"`
	StoodDown    bool          `json:"stoodDown,omitempty"`
	StoodDownAt  time.Time     `json:"stoodDownAt,omitempty"`
	StoodDownWhy string        `json:"stoodDownWhy,omitempty"`
}

type ModelSetBack struct {
	Model      string    `json:"model"`
	Effort     string    `json:"effort,omitempty"`
	On         string    `json:"on"`
	OnEffort   string    `json:"onEffort,omitempty"`
	Unread     bool      `json:"unread,omitempty"`
	FailedStep bool      `json:"failedStep,omitempty"`
	Tries      int       `json:"tries,omitempty"`
	LastAt     time.Time `json:"lastAt"`
}

func ModelAt(model, effort string) string {
	if effort == "" {
		return model
	}
	return model + " at effort " + effort
}

func (b ModelSetBack) RunsOn() string {
	if b.Unread {
		return "it may be on " + b.On + ": what it runs on could not be read"
	}
	return "it runs on " + ModelAt(b.On, b.OnEffort)
}

func (b ModelSetBack) LeftOn() string {
	if b.Unread {
		return "may have been left on " + b.On + ": what it was left on could not be read"
	}
	return "was left on " + ModelAt(b.On, b.OnEffort)
}

func (b ModelSetBack) ChangedSince(model, effort string) bool {
	if model == "" || model == b.Model && effort == b.Effort {
		return model != ""
	}
	if b.Unread {
		return model != b.On && model != b.Model
	}
	return model != b.On || effort != b.OnEffort
}

const UnconfirmedFor = 24 * time.Hour

const StoodDownShown = 24 * time.Hour

const ModelStepNoteName = "model-step-note.json"

type ModelStepNote struct {
	Text string    `json:"text"`
	At   time.Time `json:"at"`
}

func LoadModelStepNote(stateDir string) (*ModelStepNote, error) {
	var n ModelStepNote
	found, err := loadSmallRecord(stateDir, ModelStepNoteName, &n)
	if err != nil || !found {
		return nil, err
	}
	return &n, nil
}

func SaveModelStepNote(stateDir string, n *ModelStepNote) error {
	if n == nil {
		return removeRecord(stateDir, ModelStepNoteName)
	}
	return saveSmallRecord(stateDir, ModelStepNoteName, n)
}

func LoadModelStepSetting(stateDir string) (*ModelStepSetting, error) {
	var s ModelStepSetting
	found, err := loadSmallRecord(stateDir, ModelStepSettingName, &s)
	if err != nil || !found {
		return nil, err
	}
	if !s.Valid() {
		return nil, fmt.Errorf("%s: not a valid setting", ModelStepSettingName)
	}
	return &s, nil
}

func SaveModelStepSetting(stateDir string, s *ModelStepSetting) error {
	if s == nil {
		return removeRecord(stateDir, ModelStepSettingName)
	}
	if !s.Valid() {
		return fmt.Errorf("%s: not a valid setting", ModelStepSettingName)
	}
	return saveSmallRecord(stateDir, ModelStepSettingName, s)
}

func LoadModelStep(stateDir string) (*ModelStep, error) {
	var s ModelStep
	found, err := loadSmallRecord(stateDir, ModelStepName, &s)
	if err != nil || !found {
		return nil, err
	}
	return &s, nil
}

func SaveModelStep(stateDir string, s *ModelStep) error {
	if s == nil {
		return removeRecord(stateDir, ModelStepName)
	}
	return saveSmallRecord(stateDir, ModelStepName, s)
}

func removeRecord(stateDir, name string) error {
	if err := snapshot.Remove(filepath.Join(stateDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}
