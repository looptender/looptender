package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/looptender/looptender/internal/schedule"
)

func (x *scheduleAddTest) served(t *testing.T, path, sent, reply string, body any, form string, into any) {
	t.Helper()
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	studioValidateServed(t, sent, raw)
	rec := x.w.request(http.MethodPost, path, string(raw), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), into) != nil {
		t.Fatalf("%s: %d %s", path, rec.Code, rec.Body)
	}
	studioValidateServed(t, reply, rec.Body.Bytes())
}

func (x *scheduleAddTest) terminalList(t *testing.T) map[string]map[string]any {
	t.Helper()
	var out, errs bytes.Buffer
	if code := scheduleCommand(env{ctx: t.Context(), stdout: &out, stderr: &errs}, []string{"list", "--json"}); code != exitOK {
		t.Fatalf("schedule list: %d %s", code, errs.String())
	}
	var doc struct {
		Schedules []map[string]any `json:"schedules"`
	}
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
		t.Fatalf("%v: %s", err, out.String())
	}
	byID := map[string]map[string]any{}
	for _, s := range doc.Schedules {
		byID[fmt.Sprint(s["id"])] = s
	}
	return byID
}

func TestStudioScheduleAddMatchesThePinnedStudioAndTheTerminal(t *testing.T) {
	x := newScheduleAddTest(t)
	t.Setenv("LOOPTENDER_SCHEDULES_DIR", x.dir)
	x.w.h.changes.scheduleRoutes = func(id string) (schedule.Route, error) {
		if r, err := x.routes(id); err == nil {
			return r, nil
		}
		return schedule.StandardRoutes(id)
	}

	options := x.w.request(http.MethodGet, studioScheduleAddOptions, "", nil)
	studioValidateServed(t, "scheduleAddOptions", options.Body.Bytes())

	for _, route := range []string{"example-off", "example-metered"} {
		req := x.request()
		req.Route = route
		var refused studioScheduleAddReply
		x.served(t, studioScheduleAddPrepare, "scheduleAddPrepareRequest", "scheduleAddReply", req, x.form, &refused)
		if refused.Preview != nil || refused.Result == nil || refused.Result.Outcome != "refused" {
			t.Fatalf("%s: %+v", route, refused)
		}
	}
	x.wantNothingAdded(t)

	var review studioScheduleAddReply
	x.served(t, studioScheduleAddPrepare, "scheduleAddPrepareRequest", "scheduleAddReply", x.request(), x.form, &review)
	if review.Preview == nil {
		t.Fatalf("no preview: %+v", review.Result)
	}
	p := review.Preview
	var saved studioScheduleAddReply
	x.served(t, studioScheduleAddConfirm, "scheduleAddConfirmRequest", "scheduleAddReply", studioScheduleAddConfirmRequest{Action: studioScheduleAddAction, ID: p.ID}, p.Form, &saved)
	if saved.Result == nil || saved.Result.Outcome != "done" {
		t.Fatalf("confirm: %+v", saved.Result)
	}

	for _, enabled := range []bool{false, true} {
		if enabled {
			body := map[string]string{"action": "enable", "id": p.ID}
			var reply panelChangeReply
			x.served(t, studioSchedulesPrefix+"prepare", "scheduleActionRequest", "changeReply", body, x.form, &reply)
			if reply.Preview == nil {
				t.Fatalf("no enable preview: %+v", reply.Result)
			}
			form := reply.Preview.Form
			reply = panelChangeReply{}
			x.served(t, studioSchedulesPrefix+"confirm", "scheduleActionRequest", "changeReply", body, form, &reply)
			if reply.Result == nil || reply.Result.Outcome != "done" {
				t.Fatalf("enable: %+v", reply.Result)
			}
		}
		listed := x.w.request(http.MethodGet, studioAPIPrefix+"schedules", "", nil)
		studioValidateServed(t, "schedulesDoc", listed.Body.Bytes())
		got := x.terminalList(t)[p.ID]
		if got == nil || got["name"] != p.Name || got["revision"] != p.Revision || got["enabled"] != enabled {
			t.Fatalf("the terminal shows %v, want revision %s enabled %v", got, p.Revision, enabled)
		}
	}
}
