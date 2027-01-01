package state

import (
	"time"

	"github.com/looptender/looptender/internal/decide"
)

const ModelLimitName = "model-limit.json"

type ModelLadder struct {
	Model  string    `json:"model"`
	Tries  int       `json:"tries"`
	BackAt time.Time `json:"backAt,omitzero"`
}

type ModelLimit struct {
	Strike *decide.LimitStrike `json:"strike,omitempty"`
	Ladder *ModelLadder        `json:"ladder,omitempty"`
}

func LoadModelLimit(dir string) (ModelLimit, error) {
	var l ModelLimit
	if _, err := loadSmallRecord(dir, ModelLimitName, &l); err != nil {
		return ModelLimit{}, err
	}
	return l, nil
}

func SaveModelLimit(dir string, l ModelLimit) error {
	if l.Strike == nil && l.Ladder == nil {
		return removeRecord(dir, ModelLimitName)
	}
	return saveSmallRecord(dir, ModelLimitName, l)
}
