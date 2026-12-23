//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
)

type studioAwayRow struct {
	Main string `json:"main"`
	Meta string `json:"meta"`
	Note string `json:"note"`
}

type studioAwayShown struct {
	Title    string          `json:"title"`
	Heading  string          `json:"heading"`
	Notices  []studioAwayRow `json:"notices"`
	Telegram []studioAwayRow `json:"telegram"`
	Errors   []string        `json:"errors"`
}

func studioPageTools(t *testing.T) (string, string) {
	t.Helper()
	missing := t.Skipf
	if os.Getenv("DOCK_PAGE_REQUIRED") != "" {
		missing = t.Fatalf
	}
	node, err := exec.LookPath("node")
	if err != nil {
		missing("node unavailable: the pinned Studio page was not run")
	}
	jsdom := os.Getenv("DOCK_JSDOM_DIR")
	if jsdom == "" {
		jsdom = filepath.Join("..", "..", "integrations", "bb-plugin-keepgoing", "node_modules", "jsdom")
	}
	if info, err := os.Stat(jsdom); err != nil || !info.IsDir() {
		missing("jsdom not found at %s: the pinned Studio page was not run", jsdom)
	}
	abs, err := filepath.Abs(jsdom)
	if err != nil {
		t.Fatal(err)
	}
	return node, abs
}

func (s studioAwayWorld) servedLoopTitle(t *testing.T, name string) string {
	t.Helper()
	rec := s.w.request(http.MethodGet, studioPagePrefix+"loops", "", nil)
	var list struct {
		Loops []struct{ Name, Title string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatalf("loops = %d %v", rec.Code, err)
	}
	for _, l := range list.Loops {
		if l.Name == name && l.Title != "" && l.Title != name {
			t.Logf("%s is titled %q", name, l.Title)
			return l.Title
		}
	}
	t.Fatalf("no title for %s: %s", name, rec.Body.String())
	return ""
}

func runStudioPage(t *testing.T, node, jsdom, script string, fixture any, into any, args ...string) {
	t.Helper()
	raw, err := json.Marshal(fixture)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "fixture.json")
	if err := os.WriteFile(file, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, append([]string{filepath.Join("testdata", script), file}, args...)...)
	cmd.Env = append(os.Environ(), "DOCK_JSDOM_DIR="+jsdom, "TZ=UTC")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("the pinned Studio page: %v\n%s%s", err, out, stderr.String())
	}
	if err := json.Unmarshal(out, into); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func (w studioWorld) mustGet(t *testing.T, path string) []byte {
	t.Helper()
	rec := w.request(http.MethodGet, path, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s = %d %s", path, rec.Code, rec.Body.String())
	}
	return rec.Body.Bytes()
}

func (w studioWorld) pageFixture(t *testing.T, page string, now time.Time, replies map[string]json.RawMessage) map[string]any {
	t.Helper()
	return map[string]any{
		"page":    string(w.mustGet(t, studioPagePrefix+page)),
		"script":  string(w.mustGet(t, studioPagePrefix+"assets/studio.js")),
		"url":     "http://127.0.0.1:54329" + w.h.state.pagePath() + studioPagePrefix + page,
		"now":     now,
		"replies": replies,
	}
}

func (s studioAwayWorld) shownSummary(t *testing.T, node, jsdom string) studioAwayShown {
	t.Helper()
	served := s.w.mustGet(t, studioAwayPath)
	studioValidateServed(t, "awayDoc", served)
	base := s.w.h.state.pagePath()
	var shown studioAwayShown
	runStudioPage(t, node, jsdom, "studio_away_notices.mjs", s.w.pageFixture(t, "", awayNow(), map[string]json.RawMessage{
		base + studioAwayPath:             served,
		base + studioPagePrefix + "loops": s.w.mustGet(t, studioPagePrefix+"loops"),
	}), &shown)
	if len(shown.Errors) != 0 {
		t.Fatalf("the pinned Studio page threw: %v", shown.Errors)
	}
	return shown
}

func TestPinnedStudioShowsPermissionNoticesThatDidNotArrive(t *testing.T) {
	node, jsdom := studioPageTools(t)
	s := newStudioAwayWorld(t, true, true, studioFakePresence{})
	s.afk(t, "--level", "routine", "--for", "4h")
	awayNow = func() time.Time { return awayT0.Add(4 * time.Minute) }
	if shown := s.shownSummary(t, node, jsdom); shown.Title != "So far" || shown.Heading != "" || len(shown.Notices) != 0 {
		t.Fatalf("an absence with nothing undelivered shows %+v", shown)
	}

	minute := func(n int) time.Time { return awayT0.Add(time.Duration(n) * time.Minute) }
	s.settleExample(t, "int_failed", away.NoticeFailed, minute(3))
	s.settleExample(t, "int_unknown", away.NoticeUnknown, minute(3))
	retried := s.settleExample(t, "int_retried", away.NoticeFailed, minute(1))
	retry := func(event string, at time.Time) {
		t.Helper()
		if err := away.StartNoticeRetry(s.awayDir, retried.Absence, retried.Ref, at); err != nil {
			t.Fatal(err)
		}
		if err := away.SettleNotice(s.awayDir, retried, event, time.Time{}, at); err != nil {
			t.Fatal(err)
		}
	}
	retry(away.NoticeFailed, minute(2))

	title := s.servedLoopTitle(t, "example-loop")
	const again = " It is sent again only if the prompt still waits. It is not in the Telegram count yet. Loop name: example-loop"
	const ended = " It is already in the Telegram count. If the prompt still waits, answer it in BB. Loop name: example-loop"
	want := []studioAwayRow{
		{title, "Not delivered · tries again from 09:04", "The notice did not reach Telegram. Sent 1 time, last at 09:03." + again},
		{title, "Delivery unknown · tries again from 09:04", "Telegram did not confirm the notice, so it may or may not have arrived. Sent 1 time, last at 09:03." + again},
		{title, "Not delivered · tries again from 09:07", "The notice did not reach Telegram. Sent 2 times, last at 09:02." + again},
	}
	shown := s.shownSummary(t, node, jsdom)
	if shown.Heading != "Permission notices" || !reflect.DeepEqual(shown.Notices, want) || len(shown.Telegram) != 0 {
		t.Fatalf("while away:\n%+v\nwant\n%+v", shown, want)
	}

	awayNow = func() time.Time { return minute(8) }
	retry(away.NoticeSent, minute(8))
	if shown := s.shownSummary(t, node, jsdom); !reflect.DeepEqual(shown.Notices, want[:2]) {
		t.Fatalf("after the retried notice arrived: %+v", shown.Notices)
	}

	if code, _, errs := s.cmd("back"); code != exitOK {
		t.Fatalf("back = %d %s", code, errs)
	}
	want = []studioAwayRow{
		{title, "Not delivered · not sent again", "The notice did not reach Telegram. Sent 1 time, last at 09:03." + ended},
		{title, "Delivery unknown · not sent again", "Telegram did not confirm the notice, so it may or may not have arrived. Sent 1 time, last at 09:03." + ended},
	}
	shown = s.shownSummary(t, node, jsdom)
	if shown.Title != "While you were away" || !reflect.DeepEqual(shown.Notices, want) {
		t.Fatalf("after the return:\n%+v\nwant\n%+v", shown, want)
	}
	if len(shown.Telegram) != 1 || shown.Telegram[0].Main != "Telegram did not confirm 2 notices" {
		t.Fatalf("Telegram rows: %+v", shown.Telegram)
	}
}
