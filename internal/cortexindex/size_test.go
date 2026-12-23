package cortexindex

import (
	"fmt"
	"strings"
	"testing"
)

func indexOf(lines, size int, fill string) []byte {
	var b strings.Builder
	for i := 1; i <= lines; i++ {
		b.WriteString(fmt.Sprintf("- [Example %d](example-%d.md)\n", i, i))
	}
	if size == 0 {
		return []byte(b.String())
	}
	head := strings.TrimSuffix(b.String(), "\n") + " "
	room := size - len(head) - 1
	pad := strings.Repeat(fill, room/len(fill))
	return []byte(head + pad + strings.Repeat("x", room-len(pad)) + "\n")
}

func TestMeasureSizeLimits(t *testing.T) {
	for _, tc := range []struct {
		name               string
		index              []byte
		state              string
		bytes, lines       int
		first, past, entry int
	}{
		{"empty", nil, SizeOK, 0, 0, 0, 0, 0},
		{"bytes just under close", indexOf(10, 22499, "é"), SizeOK, 22499, 10, 0, 0, 0},
		{"bytes at close", indexOf(10, 22500, "é"), SizeClose, 22500, 10, 0, 0, 0},
		{"bytes just over close", indexOf(10, 22501, "é"), SizeClose, 22501, 10, 0, 0, 0},
		{"bytes just under limit", indexOf(10, 24999, "語"), SizeClose, 24999, 10, 0, 0, 0},
		{"bytes at limit", indexOf(10, 25000, "語"), SizeClose, 25000, 10, 0, 0, 0},
		{"bytes just over limit", indexOf(10, 25001, "語"), SizeOver, 25001, 10, 10, 1, 1},
		{"lines just under close", indexOf(179, 0, ""), SizeOK, 0, 179, 0, 0, 0},
		{"lines at close", indexOf(180, 0, ""), SizeClose, 0, 180, 0, 0, 0},
		{"lines just over close", indexOf(181, 0, ""), SizeClose, 0, 181, 0, 0, 0},
		{"lines just under limit", indexOf(199, 0, ""), SizeClose, 0, 199, 0, 0, 0},
		{"lines at limit", indexOf(200, 0, ""), SizeClose, 0, 200, 0, 0, 0},
		{"lines just over limit", indexOf(201, 0, ""), SizeOver, 0, 201, 201, 1, 1},
		{"no final newline at limit", []byte(strings.TrimSuffix(string(indexOf(200, 0, "")), "\n")), SizeClose, 0, 200, 0, 0, 0},
		{"no final newline over limit", []byte(strings.TrimSuffix(string(indexOf(201, 0, "")), "\n")), SizeOver, 0, 201, 201, 1, 1},
		{"blank lines count as lines, not entries", append(indexOf(199, 0, ""), "\n\n- [Last](last.md)\n"...), SizeOver, 0, 202, 201, 2, 1},
		{"both limits, bytes first", append(indexOf(10, 25001, "語"), indexOf(200, 0, "")...), SizeOver, 0, 210, 10, 201, 201},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := MeasureSize(tc.index)
			if tc.bytes == 0 {
				tc.bytes = len(tc.index)
			}
			want := Size{Bytes: tc.bytes, Lines: tc.lines, LimitBytes: 25000, LimitLines: 200, LimitSource: "claude_code", State: tc.state,
				FirstLinePast: tc.first, LinesPast: tc.past, EntriesPast: tc.entry}
			if s != want {
				t.Fatalf("size = %+v, want %+v", s, want)
			}
			if (s.Notice() == "") != (tc.state == SizeOK) {
				t.Fatalf("state %s notice %q", s.State, s.Notice())
			}
		})
	}
}

func TestMeasureSizeCountsBytesNotCharacters(t *testing.T) {
	index := indexOf(10, 25001, "語")
	if n := len([]rune(string(index))); n >= 22500 {
		t.Fatalf("fixture has %d characters", n)
	}
	if s := MeasureSize(index); s.State != SizeOver {
		t.Fatalf("state = %s", s.State)
	}
}

func TestCheckReportsEntriesPastTheLimit(t *testing.T) {
	index := indexOf(203, 0, "")
	present := func(string) string { return TargetPresent }
	r := Check(Input{Index: index, Stat: present})
	got := findings(r, FindingIndexOverLimit)
	if len(got) != 1 || len(r.Findings) != 1 || r.Counts[FindingIndexOverLimit] != 1 || r.Size.State != SizeOver {
		t.Fatalf("report = %+v", r)
	}
	f := got[0]
	if f.Action != ActionShortenIndex || f.Target != IndexName || len(f.Lines) != 3 || f.Lines[0].Number != 201 || f.Lines[2].Text != "- [Example 203](example-203.md)" {
		t.Fatalf("finding = %+v", f)
	}
	later := Check(Input{Index: indexOf(210, 0, ""), Stat: present})
	if later.Findings[0].File != f.File {
		t.Fatal("proposal file name changed as the index grew")
	}
	r = Check(Input{Index: indexOf(200, 0, ""), Stat: present})
	if len(r.Findings) != 0 || r.Size.State != SizeClose || r.Counts[FindingIndexOverLimit] != 0 {
		t.Fatalf("an index at the limit has findings: %+v", r)
	}
}
