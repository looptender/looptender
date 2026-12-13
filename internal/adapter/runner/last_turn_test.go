package runner

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestLastTurnIdentifiesTheRecordedTurn(t *testing.T) {
	record := func(stopKey, startedAt string) string {
		return `{"stopKey":"` + stopKey + `","pid":4242,"startedAt":"` + startedAt + `","argv0":"absent"}`
	}
	base := record("stop_example_a", "2026-01-01T12:00:00Z")
	id := func(t *testing.T, content string, dir bool) (string, bool) {
		t.Helper()
		d := t.TempDir()
		switch {
		case dir:
			if err := os.Mkdir(filepath.Join(d, "run.json"), 0o700); err != nil {
				t.Fatal(err)
			}
		case content != "":
			if err := os.WriteFile(filepath.Join(d, "run.json"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		return NewClaude(config.Claude{CLI: "absent"}, d).LastTurn()
	}
	want, ok := id(t, base, false)
	if !ok || want == "" {
		t.Fatalf("a recorded turn: %q %v", want, ok)
	}
	if strings.Contains(want, "stop_example_a") {
		t.Fatalf("the identity carries the stop key: %q", want)
	}
	for _, c := range []struct {
		name    string
		content string
		dir     bool
		id      string
		ok      bool
		same    bool
	}{
		{name: "no turn yet: known, empty", ok: true},
		{name: "a truncated record: unreadable", content: base[:len(base)/2]},
		{name: "a zero start time: unreadable", content: record("stop_example_a", "0001-01-01T00:00:00Z")},
		{name: "a directory where the record belongs: unreadable", dir: true},
		{name: "the same turn written in another zone: the same identity", content: record("stop_example_a", "2026-01-01T13:00:00+01:00"), ok: true, same: true},
		{name: "the same turn with a different process: the same identity", content: strings.Replace(base, "4242", "4343", 1), ok: true, same: true},
		{name: "another stop key: another turn", content: record("stop_example_b", "2026-01-01T12:00:00Z"), ok: true},
		{name: "a start one nanosecond later: another turn", content: record("stop_example_a", "2026-01-01T12:00:00.000000001Z"), ok: true},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, ok := id(t, c.content, c.dir)
			if ok != c.ok {
				t.Fatalf("ok %v, want %v (%q)", ok, c.ok, got)
			}
			switch {
			case !ok || c.content == "" && !c.dir:
				if got != "" {
					t.Fatalf("identity %q, want none", got)
				}
			case c.same && got != want:
				t.Fatalf("identity %q, want %q", got, want)
			case !c.same && (got == want || got == ""):
				t.Fatalf("identity %q should differ from %q", got, want)
			}
		})
	}
}
