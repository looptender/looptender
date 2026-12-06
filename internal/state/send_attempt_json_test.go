package state

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// LastSendAttemptAt keeps its original JSON name, so state files written by
// earlier builds load into it and earlier builds read what this one writes.
func TestLastSendAttemptKeepsTheLastWakeAtJSONName(t *testing.T) {
	at := time.Date(2030, 1, 1, 9, 0, 0, 0, time.UTC)
	b, err := json.Marshal(File{LastSendAttemptAt: at})
	if err != nil || !strings.Contains(string(b), `"lastWakeAt":"2030-01-01T09:00:00Z"`) || strings.Contains(string(b), "lastSendAttempt") {
		t.Fatalf("%s %v", b, err)
	}
	var f File
	if err := json.Unmarshal([]byte(`{"lastWakeAt":"2030-01-01T09:00:00Z"}`), &f); err != nil || !f.LastSendAttemptAt.Equal(at) {
		t.Fatalf("%+v %v", f.LastSendAttemptAt, err)
	}
}
