package main

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func TestStudioResumesAMovedLoopFromNeedsYouForAPersonOnly(t *testing.T) {
	w, d := newStudioWorld(t, "")
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	var moved registry.Entry
	for _, e := range f.Entries {
		if e.Loop == "billing-api-migration" {
			moved = e
		}
	}
	if moved.ID == "" {
		t.Fatal("fixture loop missing")
	}
	if _, err := control.Update(moved.StateDir, func(c *control.File) {
		c.Paused, c.Stop, c.Completed, c.Note = false, false, false, ""
		c.AwaitingUser = true
		c.Ownership = &control.Ownership{ThreadID: "thr_example_successor", Generation: 2,
			Previous: &control.Handoff{ThreadID: "thr_example_predecessor", Status: "handed_off", At: dockNow.Add(-time.Minute)}}
	}); err != nil {
		t.Fatal(err)
	}
	markMoved(moved.StateDir)
	key := dockKey(moved.ID)
	person, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	agent := w.session
	w.session = person
	rec := w.request(http.MethodGet, studioSnapshotPath, "", nil)
	var snap studioSnapshot
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	listed := false
	for _, n := range snap.NeedsYou {
		if n.Key == key && slices.Contains(n.Actions, "resume") {
			listed = true
		}
	}
	if !listed {
		t.Fatalf("the moved loop is not in Needs you with resume: %+v", snap.NeedsYou)
	}
	if strings.Contains(rec.Body.String(), "thr_example_") {
		t.Fatal("the snapshot exposed a thread id")
	}
	rec = w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	w.session = agent
	rec = w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var agentInfo studioInfo
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &agentInfo) != nil {
		t.Fatalf("info: %d %s", rec.Code, rec.Body)
	}
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, withForm(agentInfo.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("a session no person opened reviewed a resume: %d %s", rec.Code, rec.Body)
	}
	w.session = person
	rec = w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, withForm(info.Form))
	var reply panelChangeReply
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	w.session = agent
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"resume"}`, withForm(reply.Preview.Form)); rec.Code != http.StatusForbidden || !controlOf(t, moved).AwaitingUser {
		t.Fatalf("a session no person opened confirmed a person's review: %d %s", rec.Code, rec.Body)
	}
	w.session = person
	rec = w.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"resume"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	after := controlOf(t, moved)
	if after.AwaitingUser || after.Ownership == nil || after.Ownership.ThreadID != "thr_example_successor" {
		t.Fatalf("resume did not clear only the hold: %+v", after)
	}
}

func TestStudioRefusesResumeOnAPanelABBThreadStarted(t *testing.T) {
	w, d := newStudioWorld(t, "")
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	var held registry.Entry
	for _, e := range f.Entries {
		if e.Loop == "billing-api-migration" {
			held = e
		}
	}
	if _, err := control.Update(held.StateDir, func(c *control.File) {
		c.Paused, c.Stop, c.Completed, c.Note, c.Ownership = false, false, false, "", nil
		c.AwaitingUser = true
	}); err != nil {
		t.Fatal(err)
	}
	served := func() dockServed {
		t.Helper()
		rec := w.request(http.MethodGet, dockServerPath, "", nil)
		var s dockServed
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &s) != nil {
			t.Fatalf("server: %d %s", rec.Code, rec.Body)
		}
		return s
	}
	person, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	w.session = person
	if s := served(); !s.PersonActions {
		t.Fatalf("a person's session on a panel a person started cannot resume: %+v", s)
	}
	w.h.changes.caller = "thr_example_agent"
	s := served()
	if s.PersonActions || s.Form == "" {
		t.Fatalf("a panel a BB thread started offers resume: %+v", s)
	}
	rec := w.request(http.MethodPost, studioLoopsPrefix+dockKey(held.ID)+"/prepare", `{"action":"resume"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, s.Form) })
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "not opened by a person") || !controlOf(t, held).AwaitingUser {
		t.Fatalf("a panel a BB thread started reviewed a resume: %d %s", rec.Code, rec.Body)
	}
	if _, err := control.Update(held.StateDir, func(c *control.File) {
		c.Ownership = &control.Ownership{ThreadID: "thr_example_agent", Generation: 1}
	}); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{panelChangesPrefix, studioLoopsPrefix} {
		for _, action := range []string{"resume", "archive", "unarchive"} {
			rec := w.request(http.MethodPost, path+dockKey(held.ID)+"/prepare", `{"action":"`+action+`"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, s.Form) })
			if rec.Code != http.StatusForbidden || strings.Contains(rec.Body.String(), "preview") {
				t.Fatalf("a panel a BB thread started reviewed %s of its own loop at %s: %d %s", action, path, rec.Code, rec.Body)
			}
		}
	}
	rec = w.request(http.MethodPost, panelChangesPrefix+dockKey(held.ID)+"/prepare", `{"action":"pause"}`, func(r *http.Request) { r.Header.Set(panelFormHeader, s.Form) })
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"preview"`) {
		t.Fatalf("a panel a BB thread started cannot pause: %d %s", rec.Code, rec.Body)
	}
}
