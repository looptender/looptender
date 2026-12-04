package servicebudget

import (
	"errors"
	"testing"
)

func namespaceFixture(t *testing.T, kind string) (namespaceOps, *int, *int, *int, *bool) {
	t.Helper()
	pairs, clockCalls, openHandles := 0, 0, 0
	locked := false
	offsets := 0
	checkPinned := func() {
		if !locked {
			t.Fatal("namespace access before thread pin")
		}
	}
	ops := namespaceOps{
		pin: func() func() {
			if locked {
				t.Fatal("double pin")
			}
			locked = true
			return func() {
				if openHandles != 0 {
					t.Errorf("unpin before handle release: %d", openHandles)
				}
				locked = false
			}
		},
		pair: func() (namespacePair, error) {
			checkPinned()
			pairs++
			n := pairs
			if kind == "pair_error_anchor" && n == 1 || kind == "pair_error_before" && n == 2 || kind == "pair_error_clock" && n == 3 || kind == "pair_error_after" && n == 4 {
				return namespacePair{}, errors.New("fictional pair unavailable")
			}
			a, b := namespaceID{1, 101}, namespaceID{1, 101}
			if kind == "mismatch_anchor" && n == 1 || kind == "mismatch_before" && n == 2 || kind == "mismatch_clock" && n == 3 || kind == "mismatch_after" && n == 4 {
				b = namespaceID{1, 202}
			}
			if kind == "identity_change_before" && n == 2 || kind == "identity_change_clock" && n == 3 || kind == "identity_change_after" && n == 4 {
				a, b = namespaceID{1, 202}, namespaceID{1, 202}
			}
			if kind == "missing_identity" && n == 1 {
				a.Ino = 0
			}
			openHandles += 2
			closed := false
			return namespacePair{a, b, func() error {
				checkPinned()
				if closed {
					t.Fatal("double close")
				}
				closed = true
				openHandles -= 2
				if kind == "close_anchor" && n == 1 || kind == "close_bracket" && n == 2 {
					return errors.New("fictional release uncertain")
				}
				return nil
			}}, nil
		},
		offsets: func() (string, error) {
			checkPinned()
			offsets++
			if kind == "offset_error_before" && offsets == 1 || kind == "offset_error_after" && offsets == 2 {
				return "monotonic 0 0\nboottime 0 0\n", errors.New("fictional offset error")
			}
			if kind == "nonzero_before" && offsets == 1 || kind == "nonzero_after" && offsets == 2 {
				return "monotonic 0 0\nboottime 1 0\n", nil
			}
			return "monotonic 0 0\nboottime 0 0\n", nil
		},
		clock: func() (Sample, error) {
			checkPinned()
			clockCalls++
			s := Sample{true, "fictional-domain", 42}
			if kind == "clock_error" {
				return s, errors.New("fictional clock error")
			}
			if kind == "clock_unknown" {
				return Sample{}, nil
			}
			return s, nil
		},
	}
	return ops, &pairs, &clockCalls, &openHandles, &locked
}
func TestNamespaceStableZeroPositive(t *testing.T) {
	ops, pairs, clocks, handles, locked := namespaceFixture(t, "")
	s, e := namespaceSample(ops)
	if e != nil || !s.Known || s.NS != 42 || *pairs != 4 || *clocks != 1 || *handles != 0 || *locked {
		t.Fatalf("sample %+v err %v pairs=%d clocks=%d handles=%d locked=%v", s, e, *pairs, *clocks, *handles, *locked)
	}
}
func TestNamespaceRefuses(t *testing.T) {
	kinds := []string{"mismatch_anchor", "mismatch_before", "mismatch_clock", "mismatch_after", "identity_change_before", "identity_change_clock", "identity_change_after", "missing_identity", "pair_error_anchor", "pair_error_before", "pair_error_clock", "pair_error_after", "offset_error_before", "offset_error_after", "nonzero_before", "nonzero_after", "clock_error", "clock_unknown", "close_anchor", "close_bracket"}
	for _, kind := range kinds {
		t.Run(kind, func(t *testing.T) {
			ops, _, clocks, handles, locked := namespaceFixture(t, kind)
			s, e := namespaceSample(ops)
			if e == nil || s.Known || s.Domain != "" || s.NS != 0 {
				t.Fatalf("failure produced usable sample %+v err %v", s, e)
			}
			if *handles != 0 || *locked {
				t.Fatalf("unsettled handles/thread %d %v", *handles, *locked)
			}
			if kind == "mismatch_anchor" || kind == "mismatch_before" || kind == "identity_change_before" {
				if *clocks != 0 {
					t.Fatal("mismatch reached BOOTTIME")
				}
			}
		})
	}
}

func TestNamespaceOffsetsPath(t *testing.T) {
	for _, v := range []struct{ link, want string }{{"111/task/222", "/proc/222/timens_offsets"}, {"111/task/111", "/proc/111/timens_offsets"}} {
		got, e := offsetsPath(v.link)
		if e != nil || got != v.want {
			t.Fatalf("%q => %q %v", v.link, got, e)
		}
	}
	for _, v := range []string{"", "1/task", "1/tasks/2", "1/task/2/extra", "0/task/2", "1/task/0", "01/task/2", "1/task/02", "1/task/-2", "1/task/+2", "../task/2", "1/task/4294967296", "1/task/2\n", "111111111111111111111111111111111111111111111111111111111111111111111111/task/2"} {
		got, e := offsetsPath(v)
		if e == nil || got != "" {
			t.Fatalf("unsafe link accepted %q => %q", v, got)
		}
	}
}
