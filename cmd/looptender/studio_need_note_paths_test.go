package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender-studio/studio"
	"github.com/looptender/looptender/internal/ask"
	"github.com/looptender/looptender/internal/registry"
)

type noteCaptureEngine struct{ turns *[]ask.EngineTurn }

func (noteCaptureEngine) Provider() string { return "claude-code" }
func (c noteCaptureEngine) Run(_ context.Context, t ask.EngineTurn) ask.EngineResult {
	*c.turns = append(*c.turns, t)
	return ask.EngineResult{Outcome: ask.Answered, Text: `{"parts":[{"t":"ok"}],"cites":[]}`}
}

const holdNoteMarker = "PRIVNOTE"

func writeHoldNote(t *testing.T, d *dockReader, loop, note string) string {
	t.Helper()
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Entries {
		if e.Loop != loop {
			continue
		}
		p := filepath.Join(e.StateDir, "control.json")
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		m["note"] = note
		out, _ := json.Marshal(m)
		if err := os.WriteFile(p, out, 0o600); err != nil {
			t.Fatal(err)
		}
		return dockKey(e.ID)
	}
	t.Fatalf("no loop %s", loop)
	return ""
}

func TestStudioHoldNoteReachesOnlyReadsWithIdentifiers(t *testing.T) {
	w, d := newStudioWorld(t, "")
	note := holdNoteMarker + " ask thr_example9999 about /Users/example/repo, token hunter2 " + strings.Repeat("x ", 200)
	key := writeHoldNote(t, d, "billing-api-migration", note)

	var snap studioSnapshot
	if err := json.Unmarshal(w.request(http.MethodGet, studioSnapshotPath+"?identifiers=1", "", nil).Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, n := range snap.NeedsYou {
		if n.Key != key {
			continue
		}
		found = true
		if !strings.HasPrefix(n.Note, holdNoteMarker) || !n.NoteMasked || !strings.Contains(n.MaskedNote, "[hidden]") || n.NoteWithheld {
			t.Errorf("identifiers read: %+v", n)
		}
		if utf8.RuneCountInString(n.Note) > dockMaxNote || utf8.RuneCountInString(n.MaskedNote) > dockMaxNote {
			t.Errorf("note not clipped: %d runes", utf8.RuneCountInString(n.Note))
		}
	}
	if !found {
		t.Fatalf("no need for %s", key)
	}

	clean := func(name, body string, marker string) {
		t.Helper()
		for _, leak := range []string{holdNoteMarker, "hunter2", "[hidden]", "thr_example9999"} {
			if strings.Contains(body, leak) {
				t.Errorf("%s leaked %q", name, leak)
			}
		}
		if marker != "" && !strings.Contains(body, marker) {
			t.Errorf("%s: no %q", name, marker)
		}
	}
	withheld := `"noteWithheld":true`
	clean("default snapshot", w.request(http.MethodGet, studioSnapshotPath, "", nil).Body.String(), withheld)

	rs, err := remoteStudioBackend{api: w.h.studio}.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clean("remote snapshot", string(rs), withheld)

	fast, err := newStudioAPI(w.h.studio.reader, 5*time.Millisecond, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(fast.close)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	ch, err := remoteStudioBackend{api: fast}.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case msg := <-ch:
		clean("remote live update", string(msg), withheld)
	case <-ctx.Done():
		t.Error("remote live update timed out")
	}
	cancel()

	events := func(query string) string {
		ectx, ecancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer ecancel()
		rec := httptest.NewRecorder()
		r := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:54329"+w.h.state.pagePath()+studioEventsPath+query, nil).WithContext(ectx)
		w.h.studio.serveEvents(rec, r, func() {})
		return rec.Body.String()
	}
	clean("default live update", events(""), withheld)
	if !strings.Contains(events("?identifiers=1"), holdNoteMarker) {
		t.Error("live update with identifiers lacks the note")
	}

	as, err := studioAskReader{api: w.h.studio}.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	clean("ask reader", string(as), withheld)

	tb := ask.NewToolbox(studioAskReader{api: w.h.studio}, 10, func() time.Time { return dockNow })
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"snapshot","arguments":{}}}` + "\n" +
		`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"loop","arguments":{"key":"` + key + `"}}}` + "\n"
	var tout strings.Builder
	if err := tb.Serve(context.Background(), strings.NewReader(in), &tout); err != nil {
		t.Fatal(err)
	}
	if tout.Len() == 0 {
		t.Fatal("ask tools returned nothing")
	}
	clean("ask tools", tout.String(), "")

	var turns []ask.EngineTurn
	account := func(id string) (ask.Account, error) {
		return ask.Account{ID: id, Label: "Example A", Provider: "claude-code"}, nil
	}
	svc := ask.NewService(filepath.Join(t.TempDir(), "ask"), ask.Engines{"claude-code": noteCaptureEngine{&turns}}, studioAskReader{api: w.h.studio}, account, "/example/looptender", func() time.Time { return dockNow })
	cfg := ask.DefaultConfig()
	cfg.Routes = []ask.Route{{Account: "acct-example", Model: "claude-haiku-5-5", Effort: "low"}}
	if err := svc.SetConfig(cfg); err != nil {
		t.Fatal(err)
	}
	conv, _, err := svc.Ask("What is the held loop waiting for?", "", "")
	if err != nil {
		t.Fatal(err)
	}
	svc.Wait(conv)
	if len(turns) == 0 {
		t.Fatal("ask ran no turn")
	}
	for _, turn := range turns {
		clean("ask turn", turn.SystemPrompt+turn.Prompt, "")
	}

	remote := studio.New(remoteStudioBackend{studioMemory: w.h.studio.memory, api: w.h.studio})
	for _, path := range []string{"/?loop=" + key, "/work?loop=" + key, "/work?filter=needs"} {
		rr := httptest.NewRecorder()
		remote.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://127.0.0.1"+path, nil))
		clean("remote page "+path, rr.Body.String(), "Note withheld")
	}
}
