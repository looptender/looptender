package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/ask"
)

func TestStudioAskPausesOnlyTheLoopsARequestNames(t *testing.T) {
	w, _ := newStudioWorld(t, "")
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &w, true, stub)
	info := studioAskInfoOf(t, w)
	pausable := func() []string {
		t.Helper()
		var snap studioSnapshot
		if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
			t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
		}
		var keys []string
		for _, l := range snap.Loops {
			if slices.Contains(l.Can, "pause") && !l.Archived {
				keys = append(keys, l.Key)
			}
		}
		return keys
	}
	open := pausable()
	if len(open) < 3 {
		t.Fatalf("the fixture has %d loops that can be paused, want three", len(open))
	}
	named, left := open[:2], open[2:]
	list := func(keys ...string) string {
		raw, _ := json.Marshal(keys)
		return string(raw)
	}
	answer := func(request string) *ask.Proposal {
		t.Helper()
		stub.text = `{"parts":[{"t":"example"}],"cites":[],"prepare":` + request + `}`
		return runStudioAsk(t, w, info.Form, "pause "+strings.Join(named, " and ")+" and l0000000000ff").Answer.Prepare
	}
	post := func(path, body, form string) (int, panelChangeReply) {
		t.Helper()
		rec := w.request(http.MethodPost, path, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		_ = json.Unmarshal(rec.Body.Bytes(), &reply)
		return rec.Code, reply
	}
	var seventeen []string
	for i := range 17 {
		seventeen = append(seventeen, fmt.Sprintf("l%012d", i))
	}
	all := studioLoopsPrefix + "all/"
	for name, body := range map[string]string{
		"stop a list":               `{"action":"stop","only":` + list(named...) + `}`,
		"a loop twice":              `{"action":"pause","only":` + list(named[0], named[0]) + `}`,
		"an empty list":             `{"action":"pause","only":[]}`,
		"a list that is not a list": `{"action":"pause","only":"` + named[0] + `"}`,
		"a key that is not a key":   `{"action":"pause","only":["../example"]}`,
		"seventeen loops":           `{"action":"pause","only":` + list(seventeen...) + `}`,
	} {
		if code, _ := post(all+"prepare", body, info.Form); code != http.StatusBadRequest {
			t.Errorf("%s: %d, want 400", name, code)
		}
	}
	if code, _ := post(studioLoopsPrefix+named[0]+"/prepare", `{"action":"pause","only":`+list(named...)+`}`, info.Form); code != http.StatusBadRequest {
		t.Errorf("a list on one loop's review: %d, want 400", code)
	}
	if code, reply := post(all+"prepare", `{"action":"pause","only":`+list(named[0], "l0000000000ff")+`}`, info.Form); code != http.StatusOK || reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Errorf("a loop nobody has: %d %+v", code, reply)
	}
	for _, refused := range []string{
		`{"kind":"loops","action":"pause","keys":` + list(named[0]) + `}`,
		`{"kind":"loops","action":"stop","keys":` + list(named...) + `}`,
		`{"kind":"loops","action":"pause","keys":` + list(named[0], "l0000000000ff") + `}`,
		`{"kind":"loops","action":"pause","keys":` + list(named[0], named[0]) + `}`,
	} {
		if p := answer(refused); p != nil {
			t.Fatalf("%s became a card: %+v", refused, p)
		}
	}
	for _, question := range []string{"a fictional question", "pause every loop", "pause " + named[0]} {
		stub.text = `{"parts":[{"t":"example"}],"cites":[],"prepare":{"kind":"loops","action":"pause","keys":` + list(named...) + `}}`
		if p := runStudioAsk(t, w, info.Form, question).Answer.Prepare; p != nil {
			t.Fatalf("%q does not name the two loops and became a card: %+v", question, p)
		}
	}
	if got := pausable(); !slices.Equal(got, open) {
		t.Fatalf("a refused request changed the loops: %v, was %v", got, open)
	}

	p := answer(`{"kind":"loops","action":"pause","keys":` + list(named...) + `}`)
	if p == nil || len(p.Loops) != 2 || p.Loops[0].Key != named[0] || p.Loops[1].Key != named[1] {
		t.Fatalf("proposal %+v", p)
	}
	prepareBody, _ := json.Marshal(p.PrepareBody)
	confirmBody, _ := json.Marshal(p.ConfirmBody)
	code, review := post(p.PreparePath, string(prepareBody), info.Form)
	if code != http.StatusOK || review.Preview == nil || review.Preview.Title != "Pause 2 loops?" || review.Preview.Confirm != "Pause 2 Loops" {
		t.Fatalf("review: %d %+v %+v", code, review.Preview, review.Result)
	}
	if got := pausable(); !slices.Equal(got, open) {
		t.Fatalf("the review changed the loops: %v", got)
	}
	if code, _ := post(p.ConfirmPath, fmt.Sprintf(`{"action":"pause","only":%s}`, list(named[0])), review.Preview.Form); code != http.StatusBadRequest {
		t.Fatalf("a list on the confirm: %d, want 400", code)
	}
	code, done := post(p.ConfirmPath, string(confirmBody), review.Preview.Form)
	if code != http.StatusOK || done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("confirm: %d %+v", code, done.Result)
	}
	if got := pausable(); !slices.Equal(got, left) {
		t.Fatalf("after the confirm %v can be paused, want only %v", got, left)
	}
	if _, again := post(p.ConfirmPath, string(confirmBody), review.Preview.Form); again.Result == nil || again.Result.Outcome != "review_again" {
		t.Fatalf("a used review was taken again: %+v", again.Result)
	}
	if p := answer(`{"kind":"loops","action":"pause","keys":` + list(named...) + `}`); p != nil {
		t.Fatalf("loops that are paused became a card: %+v", p)
	}
}
