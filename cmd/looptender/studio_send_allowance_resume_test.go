package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/state"
)

func TestStudioResumeRenewsASpentSendAllowanceForAPersonOnly(t *testing.T) {
	w, d := newStudioWorld(t, "")
	f, err := registry.Load(d.directory)
	if err != nil {
		t.Fatal(err)
	}
	var held registry.Entry
	for _, e := range f.Entries {
		if e.Loop == "search-indexer" {
			held = e
		}
	}
	if held.ID == "" {
		t.Fatal("fixture loop missing")
	}
	spend := func() {
		t.Helper()
		if err := os.WriteFile(filepath.Join(held.StateDir, state.SendsName), []byte(`{"version":1,"used":60}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := control.Update(held.StateDir, func(c *control.File) {
			c.Paused, c.Stop, c.Completed, c.Note, c.AwaitingOrigin = false, false, false, "", nil
			c.AwaitingUser = true
		}); err != nil {
			t.Fatal(err)
		}
	}
	spend()
	key := dockKey(held.ID)
	person, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	agent := w.session
	form := func(session string) string {
		w.session = session
		rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
		var info studioInfo
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &info) != nil {
			t.Fatalf("info: %d %s", rec.Code, rec.Body)
		}
		return info.Form
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	agentForm, personForm := form(agent), form(person)
	w.session = agent
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, withForm(agentForm)); rec.Code != http.StatusForbidden {
		t.Fatalf("a session no person opened reviewed a resume: %d %s", rec.Code, rec.Body)
	}
	w.session = person
	rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", `{"action":"resume"}`, withForm(personForm))
	var reply panelChangeReply
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Preview == nil {
		t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), "Send allowance spent (60 of 60). Resume renews it") {
		t.Fatalf("the review does not say resume renews the allowance: %s", rec.Body)
	}
	w.session = agent
	if rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"resume"}`, withForm(reply.Preview.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("a session no person opened confirmed a person's review: %d %s", rec.Code, rec.Body)
	}
	if used, _ := state.LoadSends(held.StateDir); used != 60 {
		t.Fatalf("an agent's confirmation renewed the allowance: %d", used)
	}
	w.session = person
	rec = w.request(http.MethodPost, studioLoopsPrefix+key+"/confirm", `{"action":"resume"}`, withForm(reply.Preview.Form))
	reply = panelChangeReply{}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil || reply.Result.Outcome != "done" {
		t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
	}
	used, _ := state.LoadSends(held.StateDir)
	win, err := state.LoadSendWindow(held.StateDir)
	if err != nil || win == nil || used != 0 || win.Cause != decide.SendWindowResume || win.Number != 1 || win.Lifetime(used) != 60 || controlOf(t, held).AwaitingUser {
		t.Fatalf("resume did not renew the allowance: used %d, %+v, %v", used, win, err)
	}

	spend()
	prepared, _ := clientResume(context.Background(), d.directory, held.ID, "prepare-resume", "", false, "", "", "", time.Now, nil, false)
	if prepared.Ticket == "" {
		t.Fatalf("prepare: %+v", prepared)
	}
	if done, code := clientResume(context.Background(), d.directory, held.ID, "resume", prepared.Ticket, false, "", "", "", time.Now, nil, false); code != exitOK || done.ControlSave != "confirmed" {
		t.Fatalf("resume: %d %+v", code, done)
	}
	if used, _ := state.LoadSends(held.StateDir); used != 60 {
		t.Fatalf("a resume outside Studio's person session renewed the allowance: %d", used)
	}
}
