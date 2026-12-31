package state

import (
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const (
	UsageAfterErrorName = "usage-after-error.json"
	LimitAnswerName     = "limit-answer.json"
	UnfamiliarTryName   = "unfamiliar-try.json"
)

type UsageAfterError struct {
	Target      string    `json:"target"`
	Model       string    `json:"model,omitempty"`
	At          time.Time `json:"at"`
	NotRead     string    `json:"notRead,omitempty"`
	Window      string    `json:"window,omitempty"`
	AllModels   bool      `json:"allModels,omitempty"`
	UsedPercent float64   `json:"usedPercent,omitempty"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
}

type ErrorSaid struct {
	Category   string `json:"category,omitempty"`
	Code       string `json:"code,omitempty"`
	HTTPStatus string `json:"httpStatus,omitempty"`
	ExitCode   string `json:"exitCode,omitempty"`
}

type LimitAnswer struct {
	Question  string    `json:"question"`
	Target    string    `json:"target"`
	Model     string    `json:"model,omitempty"`
	Account   string    `json:"account,omitempty"`
	Turn      string    `json:"turn,omitempty"`
	Error     ErrorSaid `json:"error"`
	Window    string    `json:"window,omitempty"`
	AllModels bool      `json:"allModels,omitempty"`
	At        time.Time `json:"at"`
	ResetsAt  time.Time `json:"resetsAt,omitzero"`
}

func LoadUsageAfterError(stateDir string) (*UsageAfterError, error) {
	var r UsageAfterError
	found, err := loadSmallRecord(stateDir, UsageAfterErrorName, &r)
	if err != nil || !found {
		return nil, err
	}
	return &r, nil
}

func SaveUsageAfterError(stateDir string, r UsageAfterError) error {
	return saveSmallRecord(stateDir, UsageAfterErrorName, r)
}

func LoadLimitAnswer(stateDir string) (*LimitAnswer, error) {
	var a LimitAnswer
	found, err := loadSmallRecord(stateDir, LimitAnswerName, &a)
	if err != nil || !found {
		return nil, err
	}
	return &a, nil
}

func SaveLimitAnswer(stateDir string, a LimitAnswer) error {
	return saveSmallRecord(stateDir, LimitAnswerName, a)
}

func DropLimitAnswer(stateDir string) error { return removeRecord(stateDir, LimitAnswerName) }

func LoadUnfamiliarTry(stateDir string) (*decide.UnfamiliarTry, error) {
	var u decide.UnfamiliarTry
	found, err := loadSmallRecord(stateDir, UnfamiliarTryName, &u)
	if err != nil || !found {
		return nil, err
	}
	return &u, nil
}

func SaveUnfamiliarTry(stateDir string, u decide.UnfamiliarTry) error {
	return saveSmallRecord(stateDir, UnfamiliarTryName, u)
}

func DropUnfamiliarTry(stateDir string) error { return removeRecord(stateDir, UnfamiliarTryName) }

func StartUnfamiliarTryOver(stateDir string) error {
	u, err := LoadUnfamiliarTry(stateDir)
	if err != nil || u == nil {
		return nil
	}
	return SaveUnfamiliarTry(stateDir, u.StartOver())
}
