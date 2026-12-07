package cortexrecords

import (
	"bytes"
	"encoding/json"
	"time"
)

const (
	DeferralFileName       = "cortex-deferrals.v1.jsonl"
	DeferralVersion        = 1
	MaxDeferralFileBytes   = 1 << 20
	MaxDeferralReasonBytes = 256
	MaxDeferralsInARow     = 2
	MaxDeferralSpan        = 30 * 24 * time.Hour
	UntilNextWake          = "next_wake"

	RefusalDeferLimit       RefusalCode = "defer_limit_reached"
	RefusalInvalidUntil     RefusalCode = "invalid_until"
	RefusalInvalidReason    RefusalCode = "invalid_reason"
	RefusalDeferralFile     RefusalCode = "deferral_file_invalid"
	RefusalDeferralFileSize RefusalCode = "deferral_file_bound_exceeded"
)

type Deferral struct {
	V      int       `json:"v"`
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Until  string    `json:"until"`
	Reason string    `json:"reason"`
}

func ParseDeferrals(data []byte) ([]Deferral, error) {
	if len(data) > MaxDeferralFileBytes {
		return nil, failure(RefusalDeferralFileSize)
	}
	var out []Deferral
	for _, line := range bytes.Split(data, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		dec := json.NewDecoder(bytes.NewReader(line))
		dec.DisallowUnknownFields()
		var d Deferral
		if dec.Decode(&d) != nil || dec.More() || d.V != DeferralVersion || !identifier(d.ID, MaxIDBytes) ||
			d.At.IsZero() || !validUntil(d.Until) || !validText(d.Reason, MaxDeferralReasonBytes, false) {
			return nil, failure(RefusalDeferralFile)
		}
		out = append(out, d)
	}
	return out, nil
}

func validUntil(u string) bool {
	if u == UntilNextWake {
		return true
	}
	_, err := time.Parse(time.RFC3339, u)
	return err == nil
}

func NewDeferral(existing []Deferral, id, until, reason string, now time.Time) ([]byte, error) {
	now = now.UTC()
	if until != UntilNextWake {
		t, err := time.Parse(time.RFC3339, until)
		if err != nil || !t.After(now) || t.Sub(now) > MaxDeferralSpan {
			return nil, failure(RefusalInvalidUntil)
		}
		until = t.UTC().Format(time.RFC3339)
	}
	if !validText(reason, MaxDeferralReasonBytes, false) {
		return nil, failure(RefusalInvalidReason)
	}
	n := 0
	for _, d := range existing {
		if d.ID == id {
			n++
		}
	}
	if n >= MaxDeferralsInARow {
		return nil, recordFailure(RefusalDeferLimit, id)
	}
	line, err := json.Marshal(Deferral{V: DeferralVersion, ID: id, At: now, Until: until, Reason: reason})
	if err != nil {
		return nil, failure(RefusalDeferralFile)
	}
	return append(line, '\n'), nil
}

func DeferredIDs(ds []Deferral, now, lastWake time.Time) map[string]bool {
	latest := map[string]Deferral{}
	for _, d := range ds {
		if prev, ok := latest[d.ID]; !ok || !d.At.Before(prev.At) {
			latest[d.ID] = d
		}
	}
	out := map[string]bool{}
	for id, d := range latest {
		if d.Until == UntilNextWake {
			if !lastWake.IsZero() && !lastWake.After(d.At) {
				out[id] = true
			}
			continue
		}
		if t, err := time.Parse(time.RFC3339, d.Until); err == nil && now.Before(t) {
			out[id] = true
		}
	}
	return out
}
