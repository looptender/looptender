package sessionpipe

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	listedFirst  = "0aaaaaaa-1111-4222-8333-444444444444"
	listedSecond = "fictional-example"
	listedThird  = "ses-0FICTIONAL0003"
)

func listFile(t *testing.T, lines ...string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "events.jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "")), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func otherHarness(name, eventLine string) string {
	return strings.Replace(eventLine, `"name":"`+harness+`"`, `"name":"`+name+`"`, 1)
}

func listedLines() []string {
	return []string{
		lineFor(listedFirst, 0, "session.started", 0, t0, nil),
		lineFor(listedFirst, 0, "turn.started", 1, t0.Add(time.Minute), map[string]any{"turn_id": "turn-1"}),
		lineFor(listedFirst, 0, "attention.needed", 2, t0.Add(2*time.Minute), map[string]any{"kind": "permission", "attention_id": "call-fictional-0001", "tool": secret}),
		otherHarness("codex", lineFor(listedSecond, 0, "session.started", 0, t0.Add(3*time.Minute), nil)),
		otherHarness("codex", lineFor(listedSecond, 0, "turn.started", 1, t0.Add(4*time.Minute), nil)),
		otherHarness("codex", lineFor(listedSecond, 0, "turn.ended", 2, t0.Add(5*time.Minute), map[string]any{"reason": "stop"})),
		otherHarness("opencode", lineFor(listedThird, 0, "session.started", 0, t0.Add(-2*time.Hour), nil)),
		otherHarness("opencode", lineFor(listedThird, 0, "session.ended", 1, t0.Add(-time.Hour), nil)),
		lineFor("a session with spaces", 0, "session.started", 0, t0, nil),
		"not json\n",
	}
}

func TestListNamesEachSessionItsStateAndWhenItWasSeen(t *testing.T) {
	got, err := List(listFile(t, listedLines()...), t0.Add(6*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	want := []Listed{
		{"codex:" + listedSecond, ListedIdle, t0.Add(5 * time.Minute)},
		{harness + ":" + listedFirst, ListedWaiting, t0.Add(2 * time.Minute)},
		{"opencode:" + listedThird, ListedEnded, t0.Add(-time.Hour)},
	}
	if got.Partial || len(got.Sessions) != len(want) {
		t.Fatalf("listed %+v, want %+v", got, want)
	}
	for i, w := range want {
		g := got.Sessions[i]
		if g.Session != w.Session || g.State != w.State || !g.LastSeen.Equal(w.LastSeen) {
			t.Errorf("row %d is %+v, want %+v", i, g, w)
		}
	}
}

func TestListCallsASessionQuietWhenItsLastEventIsOld(t *testing.T) {
	got, err := List(listFile(t, listedLines()...), t0.Add(48*time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range got.Sessions {
		if want := map[bool]string{true: ListedEnded, false: ListedQuiet}[strings.HasPrefix(s.Session, "opencode:")]; s.State != want {
			t.Errorf("%s is %q two days later, want %q", s.Session, s.State, want)
		}
	}
}

func TestListKeepsNoTitleFolderOrOtherText(t *testing.T) {
	got, err := List(listFile(t, listedLines()...), t0.Add(6*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{secret, "example-machine", "example-model", "a1b2", "spaces"} {
		if strings.Contains(string(b), text) {
			t.Errorf("the listing holds %q: %s", text, b)
		}
	}
}

func TestListRefusesAFileWithALineAboveTierZero(t *testing.T) {
	for name, extra := range map[string]string{
		"a tier-1 line of a listed session": lineFor(listedFirst, 1, "session.heartbeat", 3, t0.Add(3*time.Minute), nil),
		"a tier-1 line of another session":  lineFor("another-session", 1, "session.started", 0, t0, nil),
		"a tier-2 line":                     lineFor(listedFirst, 2, "turn.ended", 3, t0.Add(3*time.Minute), map[string]any{"reason": "stop"}),
		"another protocol":                  strings.Replace(lineFor(listedFirst, 0, "session.heartbeat", 3, t0, nil), `"protocol":1`, `"protocol":2`, 1),
		"no tier":                           strings.Replace(lineFor(listedFirst, 0, "session.heartbeat", 3, t0, nil), `"tier":0`, `"level":0`, 1),
	} {
		for _, place := range []string{"first", "last"} {
			lines := append(listedLines(), extra)
			if place == "first" {
				lines = append([]string{extra}, listedLines()...)
			}
			got, err := List(listFile(t, lines...), t0.Add(6*time.Minute))
			if !errors.Is(err, ErrNotTierZero) || len(got.Sessions) != 0 || got.Partial {
				t.Errorf("%s, %s: listed %+v with error %v, want nothing and the tier-0 refusal", name, place, got, err)
			}
		}
	}
}

func TestListRefusesWhatTheReaderRefuses(t *testing.T) {
	dir := t.TempDir()
	if _, err := List(filepath.Join(dir, "missing.jsonl"), t0); err == nil || strings.Contains(err.Error(), dir) {
		t.Errorf("a missing file: %v", err)
	}
	if _, err := List(dir, t0); !errors.Is(err, ErrNotRegular) {
		t.Errorf("a folder: %v", err)
	}
	if isUnix() {
		path := listFile(t, listedLines()...)
		if err := os.Chmod(path, 0o666); err != nil {
			t.Fatal(err)
		}
		if got, err := List(path, t0); !errors.Is(err, ErrWritableByOthers) || len(got.Sessions) != 0 {
			t.Errorf("a file others can write: %+v %v", got, err)
		}
	}
}

func TestListOfALargeFileIsPartialAndBounded(t *testing.T) {
	old := lineFor("an-old-session", 0, "session.started", 0, t0.Add(-time.Hour), nil)
	filler := lineFor(listedFirst, 0, "session.heartbeat", 1, t0, nil)
	lines := []string{old}
	for size := 0; size <= MaxReadPerCheck; size += len(filler) {
		lines = append(lines, filler)
	}
	got, err := List(listFile(t, lines...), t0.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !got.Partial || len(got.Sessions) != 1 || got.Sessions[0].Session != harness+":"+listedFirst {
		t.Fatalf("a file above the read limit listed %+v", got)
	}
	var many []string
	for i := 0; i < MaxListed+5; i++ {
		many = append(many, lineFor("session-"+strings.Repeat("a", i+1), 0, "session.started", 0, t0.Add(time.Duration(i)*time.Second), nil))
	}
	got, err = List(listFile(t, many...), t0.Add(time.Minute))
	if err != nil || !got.Partial || len(got.Sessions) != MaxListed || got.Sessions[0].Session != harness+":session-"+strings.Repeat("a", MaxListed+5) {
		t.Fatalf("more sessions than the cap listed %d, partial %v, first %+v, error %v", len(got.Sessions), got.Partial, got.Sessions[:1], err)
	}
}

func TestListIgnoresALineStillBeingWritten(t *testing.T) {
	whole := lineFor(listedFirst, 0, "session.started", 0, t0, nil)
	half := strings.TrimSuffix(lineFor(listedSecond, 0, "session.started", 0, t0, nil), "\n")
	got, err := List(listFile(t, whole, half), t0.Add(time.Minute))
	if err != nil || len(got.Sessions) != 1 {
		t.Fatalf("listed %+v, %v", got, err)
	}
}
