// Package servicebudget limits opt-in recognized service entries, not OS spawns
// or provider sends. Decisions are pure; callers serialize durable publication.
package servicebudget

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"math"
	"reflect"
	"strings"
)

var ErrUnavailable = errors.New("service budget unavailable")

type Policy struct {
	Max           int
	WindowSeconds int64
}

func (p Policy) Valid() bool {
	return p.Max >= 1 && p.Max <= 20 && p.WindowSeconds >= 60 && p.WindowSeconds <= 86400
}

type Record struct {
	Schema     int     `json:"schema"`
	Binding    string  `json:"binding"`
	Domain     string  `json:"domain"`
	Last       int64   `json:"last"`
	Held       bool    `json:"held"`
	Generation uint64  `json:"generation"`
	Entries    []int64 `json:"entries"`
}

func ValidDigest(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func (r Record) Valid(p Policy, binding string) bool {
	if !p.Valid() || !ValidDigest(binding) || r.Schema != 1 || r.Binding != binding || !ValidDigest(r.Domain) || r.Last < 0 || r.Generation == 0 || len(r.Entries) > p.Max || r.Entries == nil {
		return false
	}
	prev := int64(-1)
	for _, n := range r.Entries {
		if n < 0 || n < prev || n > r.Last {
			return false
		}
		prev = n
	}
	return true
}
func Seed(p Policy, binding string, s Sample) (Record, error) {
	r := Record{Schema: 1, Binding: binding, Domain: s.Domain, Last: s.NS, Generation: 1, Entries: []int64{}}
	if !s.Known || !r.Valid(p, binding) {
		return Record{}, ErrUnavailable
	}
	return r, nil
}

// Enter reserves one attempt, or commits a sticky exhaustion latch. A failed
// publication authorizes no work; it cannot create persistence not on disk.
func Enter(p Policy, r Record, binding string, s Sample) (next Record, admit bool, err error) {
	if !r.Valid(p, binding) || !s.Known || s.Domain != r.Domain || s.NS < r.Last || r.Generation == math.MaxUint64 {
		return Record{}, false, ErrUnavailable
	}
	if r.Held {
		return r, false, nil
	}
	next = r
	next.Last = s.NS
	next.Generation++
	next.Entries = []int64{}
	cutoff := s.NS - p.WindowSeconds*1000000000
	for _, v := range r.Entries {
		if v > cutoff {
			next.Entries = append(next.Entries, v)
		}
	}
	if len(next.Entries) >= p.Max {
		next.Held = true
		return next, false, nil
	}
	next.Entries = append(next.Entries, s.NS)
	return next, true, nil
}

// Reset requires command-layer person, identity, digest and lock checks. It
// explicitly accepts a fresh clock domain, never clears any loop control.
func Reset(p Policy, r Record, binding string, s Sample) (Record, error) {
	if !r.Valid(p, binding) || !s.Known || !ValidDigest(s.Domain) || s.NS < 0 || r.Generation == math.MaxUint64 {
		return Record{}, ErrUnavailable
	}
	next, e := Seed(p, binding, s)
	next.Generation = r.Generation + 1
	return next, e
}

// DecodeStrict accepts only exact declared JSON field names, no nulls, aliases,
// duplicates, trailing data or unknown fields. required applies to journal rows.
func DecodeStrict(b []byte, out any, required bool) error {
	if len(b) > 65536 {
		return ErrUnavailable
	}
	fields := map[string]bool{}
	typ := reflect.TypeOf(out).Elem()
	for i := 0; i < typ.NumField(); i++ {
		name := strings.Split(typ.Field(i).Tag.Get("json"), ",")[0]
		if name != "" && name != "-" {
			fields[name] = false
		}
	}
	d := json.NewDecoder(bytes.NewReader(b))
	t, e := d.Token()
	if e != nil || t != json.Delim('{') {
		return ErrUnavailable
	}
	for d.More() {
		t, e = d.Token()
		if e != nil {
			return ErrUnavailable
		}
		k, ok := t.(string)
		if !ok {
			return ErrUnavailable
		}
		seen, ok := fields[k]
		if !ok || seen {
			return ErrUnavailable
		}
		fields[k] = true
		var v json.RawMessage
		if d.Decode(&v) != nil || bytes.Equal(bytes.TrimSpace(v), []byte("null")) {
			return ErrUnavailable
		}
	}
	if _, e = d.Token(); e != nil {
		return ErrUnavailable
	}
	if d.Decode(new(any)) != io.EOF {
		return ErrUnavailable
	}
	if required {
		for _, seen := range fields {
			if !seen {
				return ErrUnavailable
			}
		}
	}
	if json.Unmarshal(b, out) != nil {
		return ErrUnavailable
	}
	return nil
}

// UnmarshalJSON preserves the distinction between an integer zero timestamp
// and JSON null. encoding/json otherwise converts null slice elements to zero.
// This is specific to journal entries; DecodeStrict's other callers are unchanged.
func (r *Record) UnmarshalJSON(b []byte) error {
	var elements struct {
		Entries []json.RawMessage `json:"entries"`
	}
	if json.Unmarshal(b, &elements) != nil {
		return ErrUnavailable
	}
	for _, element := range elements.Entries {
		var n int64
		if bytes.Equal(bytes.TrimSpace(element), []byte("null")) || json.Unmarshal(element, &n) != nil {
			return ErrUnavailable
		}
	}
	type wire Record
	var next wire
	if json.Unmarshal(b, &next) != nil {
		return ErrUnavailable
	}
	*r = Record(next)
	return nil
}
