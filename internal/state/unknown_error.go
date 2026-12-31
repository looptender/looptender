package state

import "time"

const (
	UsageAfterErrorName = "usage-after-error.json"
	LimitAnswerName     = "limit-answer.json"
)

type UsageAfterError struct {
	Target      string    `json:"target"`
	At          time.Time `json:"at"`
	NotRead     string    `json:"notRead,omitempty"`
	Window      string    `json:"window,omitempty"`
	UsedPercent float64   `json:"usedPercent,omitempty"`
	ResetsAt    time.Time `json:"resetsAt,omitzero"`
}

type LimitAnswer struct {
	Question string    `json:"question"`
	Target   string    `json:"target"`
	Turn     string    `json:"turn,omitempty"`
	At       time.Time `json:"at"`
	ResetsAt time.Time `json:"resetsAt,omitzero"`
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
