package control

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"maps"
	"strings"
	"time"
	"unicode"
)

const LocalEnrollDir = "local-enrollment"

const LocalEnrollPendingLimit = 16

const (
	LocalEnroll   = "enroll"
	LocalAdvance  = "advance"
	LocalReenroll = "reenroll"
	LocalWithdraw = "withdraw"
)

var ErrLocalEnroll = errors.New("local enrollment refused; nothing written")

type LocalEnrollRequest struct {
	Version       int              `json:"version"`
	ID            string           `json:"id"`
	Action        string           `json:"action"`
	Principal     string           `json:"principal,omitempty"`
	EnrollmentRef string           `json:"enrollmentRef,omitempty"`
	Incarnation   string           `json:"incarnation,omitempty"`
	Generation    uint64           `json:"generation,omitempty"`
	Coordinator   LocalCoordinator `json:"coordinator"`
	Control       string           `json:"control"`
	RequestedAt   time.Time        `json:"requestedAt"`
}

func ControlDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validRef(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 2048 && strings.IndexFunc(s, unicode.IsControl) < 0
}

func (q LocalEnrollRequest) Digest() string {
	raw, err := json.Marshal(q)
	if err != nil {
		return ""
	}
	return ControlDigest(raw)
}

func (q LocalEnrollRequest) Valid() bool {
	c := q.Coordinator
	if q.Version != 1 || !ValidLocalIncarnation(q.ID) || q.RequestedAt.IsZero() || len(q.Control) != 64 ||
		!localPath(c.SelectedConfig) || !localPath(c.CanonicalConfig) || !localPath(c.Runtime) || c.Target != "primary" || !digest.MatchString(c.Sources) {
		return false
	}
	if _, err := hex.DecodeString(q.Control); err != nil {
		return false
	}
	claim := ValidLocalIncarnation(q.Incarnation) && q.Generation > 0
	switch q.Action {
	case LocalEnroll:
		return localPrincipal.MatchString(q.Principal) && validRef(q.EnrollmentRef) && q.Incarnation == "" && q.Generation == 0
	case LocalAdvance:
		return claim && q.Principal == "" && (q.EnrollmentRef == "" || validRef(q.EnrollmentRef))
	case LocalReenroll:
		return claim && localPrincipal.MatchString(q.Principal) && validRef(q.EnrollmentRef)
	case LocalWithdraw:
		return claim && q.Principal == "" && q.EnrollmentRef == ""
	}
	return false
}

func DecodeLocalEnrollRequest(raw []byte) (LocalEnrollRequest, error) {
	var q LocalEnrollRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.More() || !q.Valid() {
		return LocalEnrollRequest{}, ErrLocalEnroll
	}
	return q, nil
}

func controlFields(raw []byte) (map[string]json.RawMessage, error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, ErrLocalEnroll
	}
	fields := map[string]json.RawMessage{}
	seen := map[string]bool{}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || seen[strings.ToLower(name)] {
			return nil, ErrLocalEnroll
		}
		seen[strings.ToLower(name)] = true
		var v json.RawMessage
		if d.Decode(&v) != nil {
			return nil, ErrLocalEnroll
		}
		fields[name] = v
	}
	if _, e := d.Token(); e != nil || d.More() {
		return nil, ErrLocalEnroll
	}
	return fields, nil
}

func stamp(fields map[string]json.RawMessage, prev, now time.Time) error {
	if !now.After(prev) {
		now = prev.Add(time.Nanosecond)
	}
	at, err := json.Marshal(now.UTC())
	fields["updatedAt"] = at
	return err
}

func EnrollLocal(raw []byte, owner LocalOwner, now time.Time) ([]byte, error) {
	if !owner.valid() || owner.Generation != 1 {
		return nil, ErrLocalEnroll
	}
	var f File
	if decodeLegacyControl(raw, &f) != nil || f.Enabled || f.Ownership != nil || f.BBTarget != "" || f.PendingTransfer != nil || f.SupersededBy != "" {
		return nil, ErrLocalEnroll
	}
	fields, err := controlFields(raw)
	if err != nil {
		return nil, err
	}
	for k, v := range fields {
		switch strings.ToLower(k) {
		case "ownership", "bbtarget", "pendingtransfer", "supersededby":
			if s := string(bytes.TrimSpace(v)); s != "null" && s != `""` {
				return nil, ErrLocalEnroll
			}
			delete(fields, k)
		}
	}
	for k, v := range map[string]bool{"enabled": f.Enabled, "paused": f.Paused, "stop": f.Stop, "awaitingUser": f.AwaitingUser} {
		if fields[k] == nil {
			fields[k], _ = json.Marshal(v)
		}
	}
	own, err := json.Marshal(owner)
	if err != nil {
		return nil, ErrLocalEnroll
	}
	fields["ownership"] = own
	if err := stamp(fields, f.UpdatedAt, now); err != nil {
		return nil, ErrLocalEnroll
	}
	return tagged(fields)
}

func tagged(fields map[string]json.RawMessage) ([]byte, error) {
	out, err := json.Marshal([]any{LocalControlTag, fields})
	if err != nil || len(out)+1 > LocalControlLimit {
		return nil, ErrLocalEnroll
	}
	out = append(out, '\n')
	if _, err := DecodeLocalControl(out); err != nil {
		return nil, ErrLocalEnroll
	}
	return out, nil
}

func (r *LocalControl) Reown(owner LocalOwner, now time.Time) ([]byte, error) {
	if !owner.valid() || owner.Generation <= r.Owner.Generation || owner.Coordinator.Runtime != r.Owner.Coordinator.Runtime {
		return nil, ErrLocalEnroll
	}
	own, err := json.Marshal(owner)
	if err != nil {
		return nil, ErrLocalEnroll
	}
	fields := maps.Clone(r.fields)
	fields["ownership"] = own
	if err := stamp(fields, r.updated, now); err != nil {
		return nil, ErrLocalEnroll
	}
	return tagged(fields)
}

func (r *LocalControl) Withdraw(now time.Time) ([]byte, error) {
	fields := maps.Clone(r.fields)
	delete(fields, "ownership")
	if err := stamp(fields, r.updated, now); err != nil {
		return nil, ErrLocalEnroll
	}
	out, err := json.Marshal(fields)
	if err != nil {
		return nil, ErrLocalEnroll
	}
	out = append(out, '\n')
	var f File
	if decodeLegacyControl(out, &f) != nil || f.Ownership != nil {
		return nil, ErrLocalEnroll
	}
	return out, nil
}
