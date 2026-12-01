package bb

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
)

const (
	concurrencyLimitMaxOutput = 64 << 10
	concurrencyLimitMaxValue  = 100_000
)

var safeHostToken = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// IsSafeHostToken reports whether s is a safe, bounded host identifier or
// status token suitable for display and command hints.
func IsSafeHostToken(s string) bool {
	return safeHostToken.MatchString(s)
}

// errConcurrencyLimitUnavailable carries no command output so raw BB stdout
// never reaches logs, state records, or user-facing reports.
var errConcurrencyLimitUnavailable = errors.New("bb concurrency limit unavailable")

// ErrConcurrencyHostAmbiguous reports that `bb concurrency-limit status --json`
// listed multiple hosts and no hostID matched or stood alone cleanly.
var ErrConcurrencyHostAmbiguous = errors.New("bb concurrency limit host ambiguous")

// ConcurrencyLimit is the read-only BB host concurrency status parsed from
// `bb concurrency-limit status --json`. Human host names are intentionally
// omitted.
type ConcurrencyLimit struct {
	CheckedAt            *time.Time `json:"checkedAt,omitempty"`
	HostID               string     `json:"hostId,omitempty"`
	HostStatus           string     `json:"hostStatus,omitempty"`
	EffectiveLimit       int        `json:"effectiveLimit"`
	AutomaticLimit       int        `json:"automaticLimit,omitempty"`
	AvailableParallelism int        `json:"availableParallelism,omitempty"`
	Override             *int       `json:"override,omitempty"`
	GlobalLimit          *int       `json:"globalLimit,omitempty"`
}

// ObservedHostID returns the environment hostId seen during the adapter's last
// Observe call when it matches IsSafeHostToken, or "".
func (a *Adapter) ObservedHostID() string { return a.hostID }

// ReadConcurrencyLimit queries `bb concurrency-limit status --json` (read-only)
// and resolves the host entry matching hostID (or the unambiguous host when
// hostID is empty).
func (a *Adapter) ReadConcurrencyLimit(ctx context.Context, hostID string) (ConcurrencyLimit, error) {
	out, err := a.run(ctx, "", "concurrency-limit", "status", "--json")
	if err != nil || len(out) == 0 || len(out) > concurrencyLimitMaxOutput {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	return ParseConcurrencyLimit(out, hostID)
}

// ReadThreadHostID queries `bb thread show <thread> --json` (read-only) and
// returns the thread environment's hostId when present.
func (a *Adapter) ReadThreadHostID(ctx context.Context, thread string) (string, error) {
	if thread == "" {
		return "", errConcurrencyLimitUnavailable
	}
	out, err := a.run(ctx, "", "thread", "show", thread, "--json")
	if err != nil || len(out) == 0 || len(out) > concurrencyLimitMaxOutput {
		return "", errConcurrencyLimitUnavailable
	}
	if _, failed := envelopeError(out); failed {
		return "", errConcurrencyLimitUnavailable
	}
	return ParseThreadHostID(out), nil
}

// ParseThreadHostID extracts environment.hostId from `bb thread show --json`
// stdout, returning "" if absent or malformed.
func ParseThreadHostID(out []byte) string {
	if len(out) == 0 || len(out) > concurrencyLimitMaxOutput {
		return ""
	}
	var resp struct {
		Environment *struct {
			HostID string `json:"hostId"`
		} `json:"environment"`
	}
	if json.Unmarshal(out, &resp) != nil || resp.Environment == nil {
		return ""
	}
	if !IsSafeHostToken(resp.Environment.HostID) {
		return ""
	}
	return resp.Environment.HostID
}

// ParseConcurrencyLimit decodes stdout from `bb concurrency-limit status --json`
// for hostID (or the single unambiguous host when hostID is empty). Error
// envelopes, truncated/oversized payloads, unknown shapes, ambiguous multiple
// hosts without hostID, and out-of-range integers return errConcurrencyLimitUnavailable.
func ParseConcurrencyLimit(out []byte, hostID string) (ConcurrencyLimit, error) {
	if len(out) == 0 || len(out) > concurrencyLimitMaxOutput {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	if _, failed := envelopeError(out); failed {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	var body struct {
		GlobalLimit json.RawMessage `json:"globalLimit"`
		Hosts       []struct {
			ID                   string          `json:"id"`
			Status               string          `json:"status"`
			AvailableParallelism json.RawMessage `json:"availableParallelism"`
			AutomaticLimit       json.RawMessage `json:"automaticLimit"`
			EffectiveLimit       json.RawMessage `json:"effectiveLimit"`
			Override             json.RawMessage `json:"override"`
		} `json:"hosts"`
	}
	if json.Unmarshal(out, &body) != nil || body.Hosts == nil {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	globalLimit, ok := optionalLimitInt(body.GlobalLimit, 1, concurrencyLimitMaxValue)
	if !ok {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	selectedIdx := -1
	if hostID != "" {
		for i, h := range body.Hosts {
			if h.ID == hostID {
				selectedIdx = i
				break
			}
		}
	} else {
		switch len(body.Hosts) {
		case 1:
			selectedIdx = 0
		default:
			connectedIdx := -1
			connected := 0
			for i, h := range body.Hosts {
				if h.Status == "connected" {
					connectedIdx = i
					connected++
				}
			}
			if connected == 1 {
				selectedIdx = connectedIdx
			}
		}
	}
	if selectedIdx < 0 {
		if hostID == "" && len(body.Hosts) > 1 {
			return ConcurrencyLimit{}, ErrConcurrencyHostAmbiguous
		}
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	h := body.Hosts[selectedIdx]
	eff, ok := saneInt(h.EffectiveLimit, 1, concurrencyLimitMaxValue)
	if !ok {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	autoPtr, ok := optionalLimitInt(h.AutomaticLimit, 1, concurrencyLimitMaxValue)
	if !ok {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	parPtr, ok := optionalLimitInt(h.AvailableParallelism, 0, concurrencyLimitMaxValue)
	if !ok {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	ovrPtr, ok := optionalLimitInt(h.Override, 1, concurrencyLimitMaxValue)
	if !ok {
		return ConcurrencyLimit{}, errConcurrencyLimitUnavailable
	}
	outID := ""
	if IsSafeHostToken(h.ID) {
		outID = h.ID
	}
	outStatus := ""
	if IsSafeHostToken(h.Status) {
		outStatus = h.Status
	}
	res := ConcurrencyLimit{
		HostID:         outID,
		HostStatus:     outStatus,
		EffectiveLimit: int(eff),
		Override:       ovrPtr,
		GlobalLimit:    globalLimit,
	}
	if autoPtr != nil {
		res.AutomaticLimit = *autoPtr
	}
	if parPtr != nil {
		res.AvailableParallelism = *parPtr
	}
	return res, nil
}

// optionalLimitInt accepts absent/null JSON values as (nil, true) or an exact
// integer within [lo, hi] via saneInt.
func optionalLimitInt(raw json.RawMessage, lo, hi int64) (*int, bool) {
	s := strings.TrimSpace(string(raw))
	if s == "" || s == "null" {
		return nil, true
	}
	v, ok := saneInt(json.RawMessage(s), lo, hi)
	if !ok {
		return nil, false
	}
	n := int(v)
	return &n, true
}
