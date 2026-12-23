//go:build unix

package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"strings"
	"testing"
)

type studioAtLimitRow struct {
	Loop    string `json:"loop"`
	Line    string `json:"line"`
	Note    string `json:"note"`
	Problem string `json:"problem"`
}

type studioRouteAddShown struct {
	Heading string             `json:"heading"`
	Hidden  bool               `json:"hidden"`
	Rows    []studioAtLimitRow `json:"rows"`
	Posted  []struct {
		Path string          `json:"path"`
		Body json.RawMessage `json:"body"`
	} `json:"posted"`
	Errors []string `json:"errors"`
}

func shownRouteAdd(t *testing.T, fx studioRoutesFixture, node, jsdom string) (studioRouteAddShown, map[string]studioReviewAtLimit) {
	t.Helper()
	values := map[string]string{"account": studioRoutesHandle(t, fx, "codex"), "model": "example-codex-model", "limit": "grp-codex-added", "at": "1"}
	body := fmt.Sprintf(`{"action":"add","account":%q,"model":%q,"limit":%q,"behavior":"headless","at":1}`, values["account"], values["model"], values["limit"])
	code, prep, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
	if code != http.StatusOK || prep.Preview == nil {
		t.Fatalf("prepare = %d %s", code, raw)
	}
	studioValidateServed(t, "changeReply", []byte(raw))
	served := map[string]studioReviewAtLimit{}
	for _, r := range prep.Preview.LoopsAtLimit {
		served[r.Key] = r
	}
	base := fx.w.h.state.pagePath()
	form, err := json.Marshal(values)
	if err != nil {
		t.Fatal(err)
	}
	var shown studioRouteAddShown
	runStudioPage(t, node, jsdom, "studio_route_add_at_limit.mjs", fx.w.pageFixture(t, "routes", fx.now, map[string]json.RawMessage{
		base + studioAPIPrefix:                          fx.w.mustGet(t, studioAPIPrefix),
		base + studioRoutesPath:                         fx.w.mustGet(t, studioRoutesPath+"?identifiers=1"),
		base + studioPagePrefix + "loops":               fx.w.mustGet(t, studioPagePrefix+"loops"),
		"POST " + base + studioRoutesPrefix + "prepare": json.RawMessage(raw),
	}), &shown, string(form))
	if len(shown.Errors) != 0 {
		t.Fatalf("the pinned Studio page threw: %v", shown.Errors)
	}
	if len(shown.Posted) != 1 || shown.Posted[0].Path != base+studioRoutesPrefix+"prepare" || !sameJSON(t, shown.Posted[0].Body, []byte(body)) {
		t.Fatalf("the page asked for another review than Core prepared: %+v, want %s", shown.Posted, body)
	}
	return shown, served
}

func sameJSON(t *testing.T, a, b []byte) bool {
	t.Helper()
	var x, y map[string]any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatal(err)
	}
	return fmt.Sprint(x) == fmt.Sprint(y)
}

func TestPinnedStudioShowsWhatLoopsDoAtALimitInTheAddRouteReview(t *testing.T) {
	node, jsdom := studioPageTools(t)
	fx := setupStudioRoutesFixture(t, true, false, true)
	if shown, served := shownRouteAdd(t, fx, node, jsdom); len(served) != 0 || !shown.Hidden || len(shown.Rows) != 0 {
		t.Fatalf("no loop gains the route, yet the review shows %+v for %+v", shown, served)
	}
	moves := addReviewAtLimitLoop(t, fx, "example-moves", reviewClaudeLoop)
	off := addReviewAtLimitLoop(t, fx, "example-handoff-off", strings.Replace(reviewClaudeLoop, "[rate_limit]", "[]", 1))
	unread := addReviewAtLimitLoop(t, fx, "example-unread", reviewClaudeLoop)
	addCheckedHeadlessRoute(t, fx, "grp-checked", moves, off)
	if err := os.WriteFile(unread.cfgPath, []byte("version: 1\nloop: ["), 0o600); err != nil {
		t.Fatal(err)
	}
	shown, served := shownRouteAdd(t, fx, node, jsdom)
	if shown.Hidden || shown.Heading != "At a limit, with this route added" || len(served) != 3 || len(shown.Rows) != 3 {
		t.Fatalf("shown %+v, served %+v", shown, served)
	}
	rows := map[string]studioAtLimitRow{}
	for _, r := range shown.Rows {
		rows[r.Loop] = r
	}
	for name, l := range map[string]reviewAtLimitLoop{"Example moves": moves, "Example handoff off": off} {
		want := served[l.key].AtLimit
		if got := rows[name]; want == nil || got.Line != want.Text || got.Note != want.Detail || got.Problem != "" {
			t.Errorf("%s: shown %+v, served %+v; all rows %+v", name, got, want, shown.Rows)
		}
	}
	if got := rows["Example unread"]; got.Line != "" || got.Problem != studioReviewAtLimitProblems[studioReviewLoopUnread] {
		t.Errorf("a loop that cannot be read: %+v; all rows %+v", got, shown.Rows)
	}
}
