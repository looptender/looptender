package control

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const LocalControlTag = "looptender-control-local-v1"
const LocalControlLimit = 1 << 20

var ErrLocalControl = errors.New("local control binding unavailable; hold save refused")
var localPrincipal = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$`)
var localIncarnation = regexp.MustCompile(`^[0-9a-f]{32}$`)

type LocalCoordinator struct {
	SelectedConfig  string `json:"selectedConfig"`
	CanonicalConfig string `json:"canonicalConfig"`
	Runtime         string `json:"runtime"`
	Target          string `json:"target"`
	Sources         string `json:"sources"`
}
type LocalOwner struct {
	Kind          string           `json:"kind"`
	Principal     string           `json:"principal"`
	Incarnation   string           `json:"incarnation"`
	Generation    uint64           `json:"generation"`
	Coordinator   LocalCoordinator `json:"coordinator"`
	EnrollmentRef string           `json:"enrollmentRef"`
}

func ValidLocalIncarnation(s string) bool { return localIncarnation.MatchString(s) }

func localPath(s string) bool {
	return filepath.IsAbs(s) && s != filepath.Dir(s) && filepath.Clean(s) == s && len(s) <= 4096 && strings.IndexFunc(s, unicode.IsControl) < 0
}
func (o LocalOwner) valid() bool {
	c := o.Coordinator
	return o.Kind == "local" && localPrincipal.MatchString(o.Principal) && ValidLocalIncarnation(o.Incarnation) && o.Generation > 0 &&
		localPath(c.SelectedConfig) && localPath(c.CanonicalConfig) && localPath(c.Runtime) && c.Target == "primary" && digest.MatchString(c.Sources) &&
		strings.TrimSpace(o.EnrollmentRef) != "" && len(o.EnrollmentRef) <= 2048 && strings.IndexFunc(o.EnrollmentRef, unicode.IsControl) < 0
}

type LocalControl struct {
	Owner   LocalOwner
	fields  map[string]json.RawMessage
	updated time.Time
}

func DecodeLocalControl(raw []byte) (*LocalControl, error) {
	if len(raw) > LocalControlLimit || !utf8.Valid(raw) {
		return nil, ErrLocalControl
	}
	var env []json.RawMessage
	var tag string
	if json.Unmarshal(raw, &env) != nil || len(env) != 2 || json.Unmarshal(env[0], &tag) != nil || tag != LocalControlTag {
		return nil, ErrLocalControl
	}
	d := json.NewDecoder(bytes.NewReader(env[1]))
	if t, e := d.Token(); e != nil || t != json.Delim('{') {
		return nil, ErrLocalControl
	}
	r := &LocalControl{fields: map[string]json.RawMessage{}}
	for d.More() {
		k, e := d.Token()
		name, ok := k.(string)
		if e != nil || !ok || r.fields[name] != nil {
			return nil, ErrLocalControl
		}
		var value json.RawMessage
		if d.Decode(&value) != nil {
			return nil, ErrLocalControl
		}
		r.fields[name] = value
	}
	if _, e := d.Token(); e != nil {
		return nil, ErrLocalControl
	}
	for _, key := range []string{"enabled", "paused", "stop", "awaitingUser", "updatedAt", "ownership"} {
		if r.fields[key] == nil {
			return nil, ErrLocalControl
		}
	}
	for _, key := range []string{"bbTarget", "pendingTransfer", "supersededBy"} {
		if r.fields[key] != nil {
			return nil, ErrLocalControl
		}
	}
	own := r.fields["ownership"]
	if !exactJSONShape(json.NewDecoder(bytes.NewReader(own)), reflect.TypeOf(LocalOwner{}), 0, true) || json.Unmarshal(own, &r.Owner) != nil || !r.Owner.valid() {
		return nil, ErrLocalControl
	}
	delete(r.fields, "ownership")
	gates, err := json.Marshal(r.fields)
	r.fields["ownership"] = own
	var f File
	if err != nil || !exactJSONShape(json.NewDecoder(bytes.NewReader(gates)), reflect.TypeOf(f), 0, true) || json.Unmarshal(gates, &f) != nil || f.UpdatedAt.IsZero() {
		return nil, ErrLocalControl
	}
	r.updated = f.UpdatedAt
	return r, nil
}

func (r *LocalControl) Restrict(gate string, now time.Time) ([]byte, error) {
	if gate != "paused" && gate != "stop" {
		return nil, ErrLocalControl
	}
	if !now.After(r.updated) {
		now = r.updated.Add(time.Nanosecond)
	}
	at, err := json.Marshal(now.UTC())
	if err != nil {
		return nil, ErrLocalControl
	}
	fields := maps.Clone(r.fields)
	fields[gate] = json.RawMessage("true")
	fields["updatedAt"] = at
	raw, err := json.Marshal([]any{LocalControlTag, fields})
	if err != nil || len(raw)+1 > LocalControlLimit {
		return nil, ErrLocalControl
	}
	return append(raw, '\n'), nil
}

type invalidLegacyControl struct {
	class error
}

func (invalidLegacyControl) Error() string { return "invalid control record" }

func (e invalidLegacyControl) Unwrap() error { return e.class }

func legacyDecodeError(err error) error {
	switch e := err.(type) {
	case *json.SyntaxError:
		return invalidLegacyControl{&json.SyntaxError{Offset: e.Offset}}
	case *json.UnmarshalTypeError:
		return invalidLegacyControl{&json.UnmarshalTypeError{Type: e.Type, Offset: e.Offset}}
	default:
		return invalidLegacyControl{}
	}
}

func decodeLegacyControl(raw []byte, f *File) error {
	if err := json.Unmarshal(raw, f); err != nil {
		return legacyDecodeError(err)
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	if t, _ := d.Token(); t != json.Delim('{') {
		return nil
	}
	for d.More() {
		k, err := d.Token()
		if err != nil {
			return legacyDecodeError(err)
		}
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return legacyDecodeError(err)
		}
		if !strings.EqualFold(k.(string), "ownership") {
			continue
		}
		var fields map[string]json.RawMessage
		if json.Unmarshal(v, &fields) != nil {
			return ErrLocalControl
		}
		for key := range fields {
			switch strings.ToLower(key) {
			case "kind", "principal", "incarnation", "coordinator", "enrollmentref":
				return ErrLocalControl
			}
		}
	}
	return nil
}
