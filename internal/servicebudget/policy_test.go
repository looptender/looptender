package servicebudget

import (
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
