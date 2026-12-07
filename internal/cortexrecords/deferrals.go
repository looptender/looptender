package cortexrecords

import (
	"bytes"
	"encoding/json"
	"time"
)

// The deferral file is a separate, versioned, append-only JSON Lines file in
// the loop's own storage directory. It is not a memory file, is not part of
// state.json, and older builds never open it. Deferring an obligation never
// changes its record: `due` leaves it out while its latest deferral is in
// force. A third deferral of the same obligation in a row is refused, so the
// agent has to resolve it or escalate it to a person.

const (
	DeferralFileName       = "cortex-deferrals.v1.jsonl"
	DeferralVersion        = 1
	MaxDeferralFileBytes   = 1 << 20
	MaxDeferralReasonBytes = 256
	// MaxDeferralsInARow is how many deferrals of one obligation are
	// accepted; the next is refused with defer_limit_reached. A resolved or
	// escalated obligation stops firing, so every deferral of one ID is in a row.
	MaxDeferralsInARow = 2
	// MaxDeferralSpan bounds an RFC 3339 until, so a deferral cannot stand
	// in for "never".
	MaxDeferralSpan = 30 * 24 * time.Hour
	// UntilNextWake keeps a deferral in force until the loop's next wake is
	// sent after it.
	UntilNextWake = "next_wake"

	RefusalDeferLimit       RefusalCode = "defer_limit_reached"
	RefusalInvalidUntil     RefusalCode = "invalid_until"
	RefusalInvalidReason    RefusalCode = "invalid_reason"
	RefusalDeferralFile     RefusalCode = "deferral_file_invalid"
	RefusalDeferralFileSize RefusalCode = "deferral_file_bound_exceeded"
)

// Deferral is one line of the deferral file. ID and Reason are PRIVATE
// supplied text.
type Deferral struct {
	V      int       `json:"v"`
	ID     string    `json:"id"`
	At     time.Time `json:"at"`
	Until  string    `json:"until"`
	Reason string    `json:"reason"`
}

// ParseDeferrals reads the whole file strictly: every non-empty line must
// be a version 1 deferral with known fields only. Nothing is skipped.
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

// NewDeferral returns the line to append for deferring id, or a refusal:
// defer_limit_reached once id already has MaxDeferralsInARow deferrals,
// invalid_until for anything but next_wake or an RFC 3339 time after now
// and within MaxDeferralSpan, and invalid_reason for an empty, multi-line
// or oversized reason. The caller checks that id is an open obligation.
func NewDeferral(existing []Deferral, id, until, reason string, now time.Time) ([]byte, error) {
	now = now.UTC().Truncate(time.Second)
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

// DeferredIDs returns the IDs whose latest deferral is still in force at
// now. A next_wake deferral stays in force until a wake is sent after it:
// lastWake is when the loop last sent one. Zero means unknown, and then a
// next_wake deferral is not in force: an obligation is shown rather than
// hidden on missing evidence.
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
