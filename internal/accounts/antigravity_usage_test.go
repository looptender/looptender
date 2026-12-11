package accounts

import "testing"

func TestAntigravityUsageRemainingRejectsAPartialReading(t *testing.T) {
	whole := []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2030-01-02T03:04:05Z"}]}]}}}`)
	partial := []byte(`{"status":"SUCCESS","num_turns":0,"command":{"name":"usage","data":{"groups":[{"buckets":[{"id":"gemini-5h","window":"5h","remaining_fraction":0,"reset_time":"2030-01-02T03:04:05Z"},{"id":"gemini-daily","window":"daily","remaining_fraction":0,"reset_time":"2030-01-02T03:04:05Z"}]}]}}}`)
	if got, ok := AntigravityUsageRemaining(whole); !ok || len(got) != 1 || got[0].ID != "gemini-5h" || got[0].Remaining != 0 {
		t.Fatalf("whole reading: %+v %v", got, ok)
	}
	if got, ok := AntigravityUsageRemaining(partial); ok || got != nil {
		t.Fatalf("a reading with an unknown extra bucket was used: %+v", got)
	}
}
