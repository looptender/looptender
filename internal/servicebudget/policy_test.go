package servicebudget

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func policyFixture(t *testing.T) (Policy, Record, Sample, string) {
	t.Helper()
	p := Policy{5, 1800}
	binding := strings.Repeat("a", 64)
	s := Sample{true, strings.Repeat("b", 64), 2000000000000}
	r, e := Seed(p, binding, s)
	if e != nil {
		t.Fatal(e)
	}
	return p, r, s, binding
}
func TestBudgetReservationAndLatch(t *testing.T) {
	p, r, s, b := policyFixture(t)
	for i := 0; i < 5; i++ {
		next, ok, e := Enter(p, r, b, s)
		if e != nil || !ok || len(next.Entries) != i+1 {
			t.Fatalf("entry%d %+v %v", i, next, e)
		}
		r = next
	}
	next, ok, e := Enter(p, r, b, s)
	if e != nil || ok || !next.Held || len(next.Entries) != 5 {
		t.Fatal(next, ok, e)
	}
	s.NS += 1801000000000
	later, ok, e := Enter(p, next, b, s)
	if e != nil || ok || !reflect.DeepEqual(later, next) {
		t.Fatal("latch expired", later, e)
	}
	// A failed prepublication latch cannot persist knowledge: exact old unlatched
	// record can age on a later explicit entry; a consumed-error latch cannot.
	aged, ok, e := Enter(p, r, b, s)
	if e != nil || !ok || len(aged.Entries) != 1 {
		t.Fatal("invented failed-write durability", aged, e)
	}
}
func TestBudgetBoundaryAndUnknown(t *testing.T) {
	p, r, s, b := policyFixture(t)
	r, _, _ = Enter(p, r, b, s)
	s.NS += p.WindowSeconds * 1000000000
	next, ok, e := Enter(p, r, b, s)
	if e != nil || !ok || len(next.Entries) != 1 {
		t.Fatal(next, e)
	}
	for _, kind := range []string{"unknown", "rollback", "domain", "binding", "schema", "nilentries", "generation", "policy"} {
		t.Run(kind, func(t *testing.T) {
			p, r, s, b := policyFixture(t)
			switch kind {
			case "unknown":
				s.Known = false
			case "rollback":
				s.NS--
			case "domain":
				s.Domain = strings.Repeat("c", 64)
			case "binding":
				b = strings.Repeat("c", 64)
			case "schema":
				r.Schema++
			case "nilentries":
				r.Entries = nil
			case "generation":
				r.Generation = ^uint64(0)
			case "policy":
				p.Max = 0
			}
			if _, ok, e := Enter(p, r, b, s); e == nil || ok {
				t.Fatal("unknown admitted")
			}
		})
	}
}
func TestBudgetStrictRecordAndReset(t *testing.T) {
	p, r, s, b := policyFixture(t)
	raw, _ := json.Marshal(r)
	var decoded Record
	if DecodeStrict(raw, &decoded, true) != nil {
		t.Fatal("valid refused")
	}
	for _, bad := range []string{`null`, `{}`, string(raw) + `{}`, strings.Replace(string(raw), `"held":false`, `"held":false,"held":true`, 1), strings.Replace(string(raw), `"held":false`, `"Held":false`, 1), strings.Replace(string(raw), `"held":false`, `"held":null`, 1), strings.Replace(string(raw), `"held":false`, `"held":false,"alien":1`, 1)} {
		if DecodeStrict([]byte(bad), &decoded, true) == nil {
			t.Fatal("invalid accepted", bad)
		}
	}
	r.Held = true
	s.Domain = strings.Repeat("c", 64)
	s.NS = 1
	reset, e := Reset(p, r, b, s)
	if e != nil || reset.Held || len(reset.Entries) != 0 || reset.Generation != r.Generation+1 || reset.Domain != s.Domain {
		t.Fatal(reset, e)
	}
}

func TestBudgetEntryElementsRejectNullAndMalformed(t *testing.T) {
	p, r, _, binding := policyFixture(t)
	raw, _ := json.Marshal(r)
	for _, entries := range []string{`[null]`, `[null,1]`, `[0,null]`, `[0,null,1]`, `[null,null]`, `["0"]`, `[true]`, `[{}]`, `[[]]`, `[0.0]`, `[1e0]`, `[9223372036854775808]`, `[-9223372036854775809]`, `[NaN]`, `[0,]`, `{"0":0}`} {
		t.Run(entries, func(t *testing.T) {
			b := bytes.Replace(raw, []byte(`"entries":[]`), []byte(`"entries":`+entries), 1)
			var decoded Record
			if DecodeStrict(b, &decoded, true) == nil {
				t.Fatalf("invalid timestamp elements accepted: %s; valid=%t entries=%v", entries, decoded.Valid(p, binding), decoded.Entries)
			}
		})
	}
}

func TestBudgetEntryElementsZeroAndWindowEdges(t *testing.T) {
	p, r, _, binding := policyFixture(t)
	p.Max, p.WindowSeconds = 1, 60
	now := int64(60000000000)
	r.Last = now
	for _, tc := range []struct {
		entries string
		admit   bool
	}{{`[]`, true}, {`[0]`, true}, {`[1]`, false}, {`[60000000000]`, false}} {
		raw, _ := json.Marshal(r)
		raw = bytes.Replace(raw, []byte(`"entries":[]`), []byte(`"entries":`+tc.entries), 1)
		var decoded Record
		if err := DecodeStrict(raw, &decoded, true); err != nil || !decoded.Valid(p, binding) {
			t.Fatal("valid integer entries refused", tc.entries, err)
		}
		next, admit, err := Enter(p, decoded, binding, Sample{Known: true, Domain: r.Domain, NS: now})
		if err != nil || admit != tc.admit || next.Held == tc.admit {
			t.Fatal("window boundary changed", tc.entries, next, admit, err)
		}
	}
	// Mixed valid integers retain exact zero; no null-to-zero coercion needed.
	r.Entries = []int64{0, 1, now}
	p.Max = 5
	raw, _ := json.Marshal(r)
	var decoded Record
	if DecodeStrict(raw, &decoded, true) != nil || !reflect.DeepEqual(decoded.Entries, r.Entries) || !decoded.Valid(p, binding) {
		t.Fatal("valid mixed integer entries changed", decoded.Entries)
	}
}
