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

// LocalEnrollDir holds pending local-enrollment requests beside the
// runtime, one file per request, named by its id and never overwritten.
// Anyone, including the coordinator, may file one; only a person approves
// it, by the content digest --show prints. Filing changes no control state.
const LocalEnrollDir = "local-enrollment"

// LocalEnrollPendingLimit bounds the pending requests in one runtime.
const LocalEnrollPendingLimit = 16

// Local enrollment actions.
const (
	LocalEnroll   = "enroll"   // ownerless control -> claim, generation 1
	LocalAdvance  = "advance"  // same principal and incarnation, generation +1
	LocalReenroll = "reenroll" // new incarnation, generation +1, old incarnation refused
	LocalWithdraw = "withdraw" // claim -> ownerless control, gates kept
)

// ErrLocalEnroll refuses an enrollment step. Nothing is written.
var ErrLocalEnroll = errors.New("local enrollment refused; nothing written")

// LocalEnrollRequest is a filed, unapproved request. Control is the SHA-256
// of control.json when it was filed, so any later control write makes the
// request stale. Incarnation and Generation name the claim an advance,
// re-enrollment or withdrawal was filed against.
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

// ControlDigest is the request's binding to the exact control bytes.
func ControlDigest(raw []byte) string {
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func validRef(s string) bool {
	return strings.TrimSpace(s) != "" && len(s) <= 2048 && strings.IndexFunc(s, unicode.IsControl) < 0
}

// Digest is what a person approves: the SHA-256 of the request's whole
// canonical content (operation, principal, claim incarnation and
// generation, loop binding, reference, control digest and id). Any edit to
// the file after it was shown changes it.
func (q LocalEnrollRequest) Digest() string {
	raw, err := json.Marshal(q)
	if err != nil {
		return ""
	}
	return ControlDigest(raw)
}

// Valid checks the request's own shape. It does not say the request is
// current; approval re-derives every binding.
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

// DecodeLocalEnrollRequest reads exactly one valid request.
func DecodeLocalEnrollRequest(raw []byte) (LocalEnrollRequest, error) {
	var q LocalEnrollRequest
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&q) != nil || d.More() || !q.Valid() {
		return LocalEnrollRequest{}, ErrLocalEnroll
	}
	return q, nil
}

// controlFields splits a one-object control file into its raw members,
// refusing duplicate or case-variant names.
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

// EnrollLocal turns an ownerless, disabled control file into a tagged local
// claim. Every existing gate and note is copied verbatim; only ownership and
// updatedAt are set. A BB owner, BB target, pending transfer, succession
// declaration or enabled loop is refused.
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
	// Required gates are written explicitly even when an older file left
	// them out, with the value the file already meant.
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

// Reown replaces the claim's owner for an advance or re-enrollment. It is
// the only owner rewrite, and it never keeps both incarnation and generation:
// the control-lock owner check compares only those two. The new
// generation must be above the current one, so an acknowledgement bound to
// any earlier generation or incarnation stops counting. Gates are unchanged.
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

// Withdraw returns the claim to the existing ownerless control object,
// keeping every gate. No assignment or goal write binds to it afterwards.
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
