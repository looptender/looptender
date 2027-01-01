package cortexdedupe

import "testing"

func TestDifferentVersionNumbersAreNotDuplicates(t *testing.T) {
	note := func(id, version string) Item {
		return Item{ID: id, Kind: "note:reference", Text: "build tool needs release " + version + " installed"}
	}
	for _, c := range []struct {
		a, b  string
		pairs int
	}{
		{"1.2", "2.1", 0},
		{"1.1", "1.1.1", 0},
		{"1.1", "1", 0},
		{"v1.2.3", "v1.3.2", 0},
		{"1.22.3", "3.22.1", 0},
		{"1.2", "1.2", 1},
		{"v1.2.3", "v1.2.3", 1},
	} {
		r := Find([]Item{note("a", c.a), note("b", c.b)}, DefaultThreshold)
		if len(r.Pairs) != c.pairs {
			t.Errorf("%s and %s: %d pairs, want %d", c.a, c.b, len(r.Pairs), c.pairs)
		}
	}
}
