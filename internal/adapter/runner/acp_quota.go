package runner

import (
	"encoding/json"
	"time"
)

const (
	acpQuotaExceededCode = -32003
	acpResetHorizon      = 35 * 24 * time.Hour
)

func acpQuotaReset(errorBody map[string]json.RawMessage) (time.Time, bool) {
	data, err := cursorObject(errorBody["data"])
	if err != nil {
		return time.Time{}, false
	}
	raw, ok := data["resetsAt"]
	if !ok {
		return time.Time{}, false
	}
	var text string
	if json.Unmarshal(raw, &text) != nil || len(text) > 64 {
		return time.Time{}, false
	}
	at, err := time.Parse(time.RFC3339, text)
	if err != nil || at.Year() < 2000 || at.Year() > 9999 {
		return time.Time{}, false
	}
	return at.UTC(), true
}

func acpFutureReset(at time.Time, now time.Time) (time.Time, bool) {
	if at.IsZero() || !at.After(now) || at.Sub(now) > acpResetHorizon {
		return time.Time{}, false
	}
	return at, true
}
