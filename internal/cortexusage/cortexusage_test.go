package cortexusage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

var t0 = time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)

func TestAppendReadIsPrivateAndVersioned(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	ev := Event{At: t0, Session: "s1", Kind: KindRecall, Via: ViaCLI, Query: "invoice rounding", Hits: 0}
	if err := Append(dir, ev, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "extra"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(dir, LogFileName), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	f.WriteString("not json\n{\"v\":9,\"at\":\"2026-03-02T09:00:00Z\",\"kind\":\"recall\",\"hits\":0}\n")
	f.Close()
	got, st, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Version != FormatVersion || got[0].Query != "invoice rounding" || st.Malformed != 1 || st.Newer != 1 {
		t.Fatalf("got %+v stats %+v", got, st)
	}
	if runtime.GOOS != "windows" {
		for p, want := range map[string]os.FileMode{dir: 0o700, filepath.Join(dir, LogFileName): 0o600} {
			fi, err := os.Stat(p)
			if err != nil || fi.Mode().Perm() != want {
				t.Fatalf("%s mode %v, want %v", p, fi.Mode().Perm(), want)
			}
		}
	}
	if err := Append(dir, Event{At: t0, Kind: "bogus"}, DefaultLimits()); err == nil {
		t.Fatal("unknown kind accepted")
	}
}

func TestAppendRefusesSymlinkedLog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks need privileges on Windows")
	}
	dir := filepath.Join(t.TempDir(), DirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.jsonl")
	if err := os.WriteFile(target, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, LogFileName)); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Event{At: t0, Kind: KindIndexRead}, DefaultLimits()); err != ErrUnsafePath {
		t.Fatalf("err = %v, want ErrUnsafePath", err)
	}
	if b, _ := os.ReadFile(target); len(b) != 0 {
		t.Fatal("wrote through a symbolic link")
	}
}

func TestAppendPrunesByAgeAndSize(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	lim := Limits{MaxBytes: 4096, MaxAge: 10 * 24 * time.Hour}
	old := Event{At: t0.Add(-30 * 24 * time.Hour), Kind: KindIndexRead, Session: "old"}
	if err := Append(dir, old, Limits{}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 80; i++ {
		if err := Append(dir, Event{At: t0.Add(time.Duration(i) * time.Minute), Kind: KindOpen, IDs: []string{"notes/example.md"}, Hits: 1}, lim); err != nil {
			t.Fatal(err)
		}
	}
	got, _, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := os.Stat(filepath.Join(dir, LogFileName))
	if fi.Size() > lim.MaxBytes {
		t.Fatalf("log is %d bytes, limit %d", fi.Size(), lim.MaxBytes)
	}
	for _, ev := range got {
		if ev.Session == "old" {
			t.Fatal("event older than MaxAge kept")
		}
	}
	if len(got) == 0 || !got[len(got)-1].At.Equal(t0.Add(79*time.Minute)) {
		t.Fatalf("newest event not kept: %d events", len(got))
	}
}

func TestSettingsOptIn(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	if Enabled(dir) {
		t.Fatal("enabled without opt-in")
	}
	if err := WriteSettings(dir, true, t0); err != nil {
		t.Fatal(err)
	}
	if !Enabled(dir) {
		t.Fatal("opt-in not recorded")
	}
	if err := WriteSettings(dir, false, t0); err != nil || Enabled(dir) {
		t.Fatalf("opt-out not recorded: %v", err)
	}
}

func hookPayload(t *testing.T, tool string, input, response any) []byte {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"session_id": "fictional-session", "hook_event_name": "PostToolUse",
		"tool_name": tool, "tool_input": input, "tool_response": response,
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseClaudeCodeHook(t *testing.T) {
	mem := "/private/example/projects/example-svc/memory"
	linked := "/private/example/agent-home/projects/example/memory"
	resolve := func(p string) string {
		if rest, ok := strings.CutPrefix(filepath.ToSlash(p), linked); ok {
			return mem + rest
		}
		return p
	}
	recallOut := `{"recallVersion":1,"query":"invoice rounding","matchedFiles":2,"records":[{"path":"decisions.md"}],"omittedPaths":["notes/rounding.md"]}`
	cases := []struct {
		name    string
		payload []byte
		want    *Event
	}{
		{"index read", hookPayload(t, "Read", map[string]string{"file_path": mem + "/MEMORY.md"}, nil),
			&Event{Kind: KindIndexRead, Via: ViaRead}},
		{"record read through a linked path", hookPayload(t, "Read", map[string]string{"file_path": linked + "/notes/rounding.md"}, nil),
			&Event{Kind: KindOpen, Via: ViaRead, IDs: []string{"notes/rounding.md"}, Hits: 1}},
		{"read outside memory", hookPayload(t, "Read", map[string]string{"file_path": "/private/example/repo/main.go"}, nil), nil},
		{"read of a sibling directory", hookPayload(t, "Read", map[string]string{"file_path": mem + "-old/MEMORY.md"}, nil), nil},
		{"cli recall", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex recall -c /private/example/looptender.yaml --query 'invoice rounding'"}, map[string]any{"stdout": recallOut, "stderr": ""}),
			&Event{Kind: KindRecall, Via: ViaCLI, Query: "invoice rounding", Hits: 2, IDs: []string{"decisions.md", "notes/rounding.md"}}},
		{"cli digest is an index read", hookPayload(t, "Bash", map[string]string{"command": "/usr/local/bin/looptender cortex recall"}, map[string]any{"stdout": `{"recallVersion":1,"matchedFiles":0,"records":[]}`}),
			&Event{Kind: KindIndexRead, Via: ViaCLI}},
		{"recall failure", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex recall --query x"}, map[string]any{"stdout": `{"code":"memory_dir_not_named"}`}),
			&Event{Kind: KindRecall, Via: ViaCLI, Unparsed: true}},
		{"mcp recall zero hits", hookPayload(t, "mcp__looptender-cortex__cortex_recall", map[string]string{"query": "nothing here"}, []map[string]string{{"type": "text", "text": `{"recallVersion":1,"query":"nothing here","matchedFiles":0,"records":[]}`}}),
			&Event{Kind: KindRecall, Via: ViaMCP, Query: "nothing here"}},
		{"cli due at wake, json", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex due -c x.yaml --at wake --json"}, map[string]any{"stdout": `{"cue":"wake","trustBoundary":"t","items":[{"id":"obl-1"},{"id":"obl-2"}],"more":0,"deferredHidden":0}`}),
			&Event{Kind: KindDue, Via: ViaCLI, Cue: CueWake, Hits: 2, IDs: []string{"obl-1", "obl-2"}}},
		{"cli due at wake, json, more than listed", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex due --at wake --json --limit 1"}, map[string]any{"stdout": `{"cue":"wake","items":[{"id":"obl-1"}],"more":2}`}),
			&Event{Kind: KindDue, Via: ViaCLI, Cue: CueWakePartial, Hits: 3, IDs: []string{"obl-1"}}},
		{"mcp due at wake, text", hookPayload(t, "mcp__lt__cortex_due", map[string]string{"at": "wake"}, []map[string]string{{"type": "text", "text": "Open obligations due (wake): 2. Act on each before your next step: resolve it, escalate it to a person, or defer it.\n\n1. obl-1 (lane_obligation, scope release, observed 2026-03-01T00:00:00Z, matched wake)\n   2. tag only after review\n   Resolve:  looptender cortex obligation resolve --id obl-1\n\n2. obl-2 (person_decision, scope docs, observed 2026-03-01T00:00:00Z, matched wake)\n   Claim.\n"}}),
			&Event{Kind: KindDue, Via: ViaMCP, Cue: CueWake, Hits: 2, IDs: []string{"obl-1", "obl-2"}}},
		{"cli due by path, none", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex due --path a.go"}, map[string]any{"stdout": "No open obligations match (path a.go).\n"}),
			&Event{Kind: KindDue, Via: ViaCLI}},
		{"due failure", hookPayload(t, "Bash", map[string]string{"command": "looptender cortex due --at wake"}, map[string]any{"stdout": `{"code":"memory_dir_not_named"}`}),
			&Event{Kind: KindDue, Via: ViaCLI, Unparsed: true}},
		{"due unknown text", hookPayload(t, "mcp__lt__cortex_due", map[string]string{"path": "a.go"}, "something else"),
			&Event{Kind: KindDue, Via: ViaMCP, Unparsed: true}},
		{"history read", hookPayload(t, "Bash", map[string]string{"command": "bb thread messages thr_example_a --limit 20"}, map[string]any{"stdout": "..."}),
			&Event{Kind: KindHistoryRead, Via: ViaCLI}},
		{"history write is not a read", hookPayload(t, "Bash", map[string]string{"command": "bb thread tell thr_example_a 'done'"}, nil), nil},
		{"unrelated command", hookPayload(t, "Bash", map[string]string{"command": "go test ./..."}, map[string]any{"stdout": "ok"}), nil},
		{"other hook event", []byte(`{"hook_event_name":"PreToolUse","tool_name":"Read","tool_input":{"file_path":"` + mem + `/MEMORY.md"}}`), nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ParseClaudeCodeHook(tc.payload, mem, resolve, t0)
			if err != nil {
				t.Fatal(err)
			}
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("got %+v, want none", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d events", len(got))
			}
			g, w := got[0], *tc.want
			if g.Session != SessionKey("fictional-session") || g.Host != HostClaudeCode || !g.At.Equal(t0) {
				t.Fatalf("base fields %+v", g)
			}
			if g.Kind != w.Kind || g.Via != w.Via || g.Query != w.Query || g.Hits != w.Hits || g.Cue != w.Cue || g.Unparsed != w.Unparsed || strings.Join(g.IDs, ",") != strings.Join(w.IDs, ",") {
				t.Fatalf("got %+v\nwant %+v", g, w)
			}
		})
	}
	if strings.Contains(SessionKey("fictional-session"), "fictional") {
		t.Fatal("session id stored in clear")
	}
}

func at(min int) time.Time { return t0.Add(time.Duration(min) * time.Minute) }

func TestBuildReport(t *testing.T) {
	events := []Event{
		{At: at(0), Session: "a", Kind: KindIndexRead},
		{At: at(1), Session: "a", Kind: KindRecall, Query: "release steps", Hits: 1, IDs: []string{"release.md"}},
		{At: at(2), Session: "a", Kind: KindOpen, Hits: 1, IDs: []string{"release.md"}},
		{At: at(3), Session: "b", Kind: KindHistoryRead},
		{At: at(4), Session: "b", Kind: KindRecall, Query: "billing owner", Hits: 0},
		{At: at(5), Session: "c", Kind: KindRecall, Query: "billing owner", Hits: 0},
		{At: at(6), Session: "d", Kind: KindRecall, Unparsed: true},
		{At: at(7), Session: "c", Kind: KindRecall, Query: "rounding", Hits: 2, IDs: []string{"rounding.md", "release.md"}},
		{At: at(8), Kind: KindDue, Cue: CueWake, Hits: 2, IDs: []string{"obl-1", "obl-2"}},
		{At: at(9), Kind: KindDue, Hits: 1, IDs: []string{"obl-3"}},
		{At: at(10), Kind: KindDue, Cue: CueWakePartial, Hits: 3, IDs: []string{"obl-4"}},
		{At: at(10), Kind: KindDue, Cue: CueWake, Hits: 1, IDs: []string{"obl-2"}},
		{At: at(11), Kind: KindDue, Unparsed: true},
	}
	records := []string{"MEMORY.md", "release.md", "rounding.md", "stale.md"}
	r := BuildReport(events, records, at(20), ReportOptions{Top: 2})
	if r.Sessions != (SessionSummary{Total: 4, CortexFirst: 3, HistoryFirst: 1}) {
		t.Fatalf("sessions %+v", r.Sessions)
	}
	if r.Recall.Queries != 4 || r.Recall.ZeroHit != 2 || r.Recall.Unparsed != 1 || r.Recall.ZeroHitQueries != nil {
		t.Fatalf("recall %+v", r.Recall)
	}
	if len(r.MostRetrieved) != 2 || r.MostRetrieved[0] != (RecordCount{ID: "release.md", Returned: 2, Opened: 1}) {
		t.Fatalf("most %+v", r.MostRetrieved)
	}
	if r.LeastRetrieved[0].ID != "rounding.md" {
		t.Fatalf("least %+v", r.LeastRetrieved)
	}
	if strings.Join(r.NeverRetrieved.Records, ",") != "stale.md" {
		t.Fatalf("never %+v", r.NeverRetrieved)
	}
	if r.NeverRetrieved.WindowCovered {
		t.Fatal("twenty minutes of log cannot cover thirty days")
	}
	if r.Obligations != (ObligationSummary{DueCalls: 5, Unparsed: 1, Surfaced: 4, Resolved: 2, StillOpen: 2}) {
		t.Fatalf("obligations %+v", r.Obligations)
	}

	private := BuildReport(events, records, at(20), ReportOptions{Private: true})
	if len(private.Recall.ZeroHitQueries) != 1 || private.Recall.ZeroHitQueries[0] != (QueryCount{Query: "billing owner", Count: 2}) {
		t.Fatalf("private zero-hit queries %+v", private.Recall.ZeroHitQueries)
	}

	since := BuildReport(events, records, at(20), ReportOptions{Since: at(3)})
	if since.Sessions.Total != 3 || since.Sessions.HistoryFirst != 1 || since.IndexReads != 0 {
		t.Fatalf("since %+v", since.Sessions)
	}
}

func TestNeverRetrievedUsesItsOwnWindow(t *testing.T) {
	now := t0.Add(60 * 24 * time.Hour)
	events := []Event{
		{At: t0, Kind: KindRecall, Query: "q", Hits: 1, IDs: []string{"old.md"}},
		{At: now.Add(-time.Hour), Kind: KindOpen, Hits: 1, IDs: []string{"fresh.md"}},
	}
	r := BuildReport(events, []string{"fresh.md", "old.md"}, now, ReportOptions{NeverDays: 30, Since: now.Add(-2 * time.Hour)})
	if !r.NeverRetrieved.WindowCovered || strings.Join(r.NeverRetrieved.Records, ",") != "old.md" {
		t.Fatalf("never %+v", r.NeverRetrieved)
	}
}

func TestAppendPrunesOldEventsInASmallLog(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	old := Event{At: t0.Add(-120 * 24 * time.Hour), Kind: KindRecall, Query: "fictional old query", Session: "old"}
	if err := Append(dir, old, Limits{}); err != nil {
		t.Fatal(err)
	}
	if err := Append(dir, Event{At: t0, Kind: KindIndexRead, Session: "new"}, DefaultLimits()); err != nil {
		t.Fatal(err)
	}
	got, _, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].Session != "new" {
		t.Fatalf("got %+v, want only the new event", got)
	}
	raw, _ := os.ReadFile(filepath.Join(dir, LogFileName))
	if strings.Contains(string(raw), "fictional old query") {
		t.Fatal("expired query text kept")
	}
}

func TestConcurrentAppendsSurvivePrunes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), DirName)
	keepAll := Limits{MaxBytes: 1 << 30}
	const writers, each = 6, 40
	var wg sync.WaitGroup
	errs := make(chan error, writers*each+each)
	for w := 0; w < writers; w++ {
		wg.Add(1)
		go func(w int) {
			defer wg.Done()
			for i := 0; i < each; i++ {
				if err := Append(dir, Event{At: t0, Kind: KindOpen, IDs: []string{fmt.Sprintf("w%d-%d.md", w, i)}, Hits: 1}, keepAll); err != nil {
					errs <- err
				}
			}
		}(w)
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for i := 0; i < each; i++ {
			if err := Prune(dir, t0, keepAll); err != nil && !os.IsNotExist(err) {
				errs <- err
			}
		}
	}()
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	got, _, err := Read(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != writers*each {
		t.Fatalf("kept %d of %d events", len(got), writers*each)
	}
}
