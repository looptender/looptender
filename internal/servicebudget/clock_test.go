package servicebudget

import (
	"errors"
	"math"
	"testing"
)

const fictional = "00112233-4455-6677-8899-aabbccddeeff"

func TestCheckedConversion(t *testing.T) {
	for _, tc := range []struct {
		s, n, w int64
		ok      bool
	}{{0, 0, 0, true}, {1, 1, 1000000001, true}, {math.MaxInt64 / 1000000000, math.MaxInt64 % 1000000000, math.MaxInt64, true}, {math.MaxInt64 / 1000000000, math.MaxInt64%1000000000 + 1, 0, false}, {math.MaxInt64/1000000000 + 1, 0, 0, false}, {-1, 0, 0, false}, {0, -1, 0, false}, {0, 1000000000, 0, false}} {
		v, e := nanos(tc.s, tc.n)
		if (e == nil) != tc.ok || v != tc.w {
			t.Fatalf("%+v -> %d %v", tc, v, e)
		}
	}
}
func TestUnknownHasNoUsableSample(t *testing.T) {
	for _, kind := range []string{"first_id_error", "bad_id", "zero_id", "wall_time_id", "clock_error", "negative", "overflow", "changed_id", "last_id_error"} {
		t.Run(kind, func(t *testing.T) {
			calls := 0
			ids := func() (string, error) {
				calls++
				if kind == "first_id_error" || kind == "last_id_error" && calls == 2 {
					return fictional, errors.New("fictional error")
				}
				if kind == "bad_id" {
					return "invalid", nil
				}
				if kind == "zero_id" {
					return "00000000-0000-0000-0000-000000000000", nil
				}
				if kind == "wall_time_id" {
					return "2026-12-04T00:00:00Z", nil
				}
				if kind == "changed_id" && calls == 2 {
					return "11223344-5566-7788-99aa-bbccddeeff00", nil
				}
				return fictional, nil
			}
			ticks := func() (int64, int64, error) {
				switch kind {
				case "clock_error":
					return 1, 2, errors.New("fictional error")
				case "negative":
					return -1, 0, nil
				case "overflow":
					return math.MaxInt64, 0, nil
				}
				return 1, 2, nil
			}
			s, e := sample(ids, ticks, "fictional-scheme")
			if e == nil || s.Known || s.Domain != "" || s.NS != 0 {
				t.Fatalf("failure produced usable sample %+v %v", s, e)
			}
		})
	}
}
func TestFictionalDomainCanonicalization(t *testing.T) {
	ids := func() (string, error) { return "00112233-4455-6677-8899-AABBCCDDEEFF", nil }
	a, e := sample(ids, func() (int64, int64, error) { return 1, 0, nil }, "a")
	if e != nil || !a.Known {
		t.Fatal(e)
	}
	b, _ := sample(ids, func() (int64, int64, error) { return 1, 0, nil }, "b")
	if a.Domain == b.Domain {
		t.Fatal("different clock schemes compared")
	}
}

func TestZeroNamespaceOffsets(t *testing.T) {
	if zeroOffsets("monotonic 0 0\nboottime 0 0\n") != nil {
		t.Fatal("canonical zero refused")
	}
	for _, s := range []string{"", "monotonic 0 0", "boottime 0 0\nboottime 0 0", "monotonic 0 0\nboottime 1 0", "monotonic 0 0\nboottime 0 1", "monotonic -1 0\nboottime 0 0", "monotonic 0 0\nboottime +0 0", "wall 0 0\nboottime 0 0"} {
		if zeroOffsets(s) == nil {
			t.Fatalf("unsafe offsets %q", s)
		}
	}
}
