package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

func studioMoveFixture(t *testing.T) (studioWorld, string, string, string, string) {
	t.Helper()
	w, _, _, _, _, cfgPath := setupStudioAccountsFixture(t, true, true)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	fb, _ := supervise.EffectiveRoutes(cfg, st)
	route := ""
	for _, c := range fb.Candidates {
		if !c.Disabled && c.ID != st.Target() {
			route = c.ID
			break
		}
	}
	if route == "" {
		t.Fatal("the fixture has no route to move to")
	}
	var info studioInfo
	_ = json.Unmarshal(w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info)
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	return w, cfg.Loop.StateDir, snap.Loops[0].Key, route, info.Form
}

func studioMoveCall(t *testing.T, w studioWorld, key, step, body, form string) panelChangeReply {
	t.Helper()
	rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/"+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		t.Fatalf("%s: %d %s", step, rec.Code, rec.Body)
	}
	return reply
}

func TestStudioMoveReviewsThenRecordsOneRequest(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Move" || !strings.Contains(prep.Preview.Title, route) {
		t.Fatalf("prepare = %+v", prep)
	}
	text := ""
	for _, l := range prep.Preview.Lines {
		b, _ := json.Marshal(l)
		text += string(b)
	}
	for _, want := range []string{"Moves from primary to " + route, "not stopped, archived or messaged", "30 minutes", "Switch-back rules are unchanged"} {
		if !strings.Contains(text, want) {
			t.Errorf("review lacks %q: %s", want, text)
		}
	}
	if m, _ := control.LoadMove(stateDir); m != nil {
		t.Fatal("the review recorded a move")
	}
	other := studioMoveCall(t, w, key, "confirm", `{"action":"move","route":"another-route"}`, prep.Preview.Form)
	if other.Result == nil || other.Result.Outcome != "review_again" {
		t.Fatalf("a confirm for another route = %+v", other)
	}
	prep = studioMoveCall(t, w, key, "prepare", body, form)
	conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form)
	if conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm = %+v", conf)
	}
	m, err := control.LoadMove(stateDir)
	if err != nil || m == nil || m.Route != route || m.From != "primary" || m.ID == "" || m.RequestedAt.IsZero() {
		t.Fatalf("move request = %+v, %v", m, err)
	}
	again := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form)
	if again.Result == nil || again.Result.Outcome != "review_again" {
		t.Fatalf("a used review = %+v", again)
	}
}

func TestStudioMoveRefusesWhatTheCheckWouldDrop(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	for _, tc := range []struct {
		name string
		body string
		ctl  control.File
		st   state.File
		want string
	}{
		{"paused", body, control.File{Enabled: true, Paused: true}, state.File{ActiveTarget: "primary"}, "paused"},
		{"stop", body, control.File{Enabled: true, Stop: true}, state.File{ActiveTarget: "primary"}, "Stop was requested"},
		{"unknown route", `{"action":"move","route":"example-missing"}`, control.File{Enabled: true}, state.File{ActiveTarget: "primary"}, "not an enabled route"},
		{"already there", body, control.File{Enabled: true}, state.File{ActiveTarget: route}, "already on"},
		{"declined", body, control.File{Enabled: true}, state.File{ActiveTarget: "primary", DeclineHeldTarget: "primary"}, "refused or restricted"},
		{"unknown outcome", body, control.File{Enabled: true}, state.File{ActiveTarget: "primary", NewThreadIntent: &state.NewThreadIntent{}}, "unknown outcome"},
	} {
		if err := control.Save(stateDir, tc.ctl); err != nil {
			t.Fatal(err)
		}
		if err := state.Save(stateDir, tc.st); err != nil {
			t.Fatal(err)
		}
		reply := studioMoveCall(t, w, key, "prepare", tc.body, form)
		if reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" || !strings.Contains(reply.Result.Text, tc.want) || !strings.HasSuffix(reply.Result.Text, "Nothing was asked.") {
			t.Errorf("%s: %+v", tc.name, reply.Result)
		}
	}
	if m, _ := control.LoadMove(stateDir); m != nil {
		t.Fatal("a refused review recorded a move")
	}
}

func TestStudioMoveConfirmChecksAgain(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	if err := control.Save(stateDir, control.File{Enabled: true, Paused: true}); err != nil {
		t.Fatal(err)
	}
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || conf.Result.Outcome != "refused" {
		t.Fatalf("confirm after a pause = %+v", conf)
	}
	if err := control.Save(stateDir, control.File{Enabled: true}); err != nil {
		t.Fatal(err)
	}
	prep = studioMoveCall(t, w, key, "prepare", body, form)
	other := ""
	st, _ := state.Load(stateDir)
	for _, id := range []string{"codex-headless", "claude-headless", "unbound-route"} {
		if id != route {
			other = id
			break
		}
	}
	st.ActiveTarget = other
	if err := state.Save(stateDir, st); err != nil {
		t.Fatal(err)
	}
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || (conf.Result.Outcome != "review_again" && conf.Result.Outcome != "refused") {
		t.Fatalf("confirm after the route changed = %+v", conf)
	}
	if m, _ := control.LoadMove(stateDir); m != nil {
		t.Fatal("a stale review recorded a move")
	}
}

func TestStudioMoveIsAPersonsAndStrict(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	for _, bad := range []string{
		`{"action":"move"}`,
		`{"action":"move","route":"primary"}`,
		`{"action":"move","route":"a b"}`,
		fmt.Sprintf(`{"action":"move","route":%q,"extra":1}`, route),
		fmt.Sprintf(`{"action":"move","route":%q}`, strings.Repeat("r", 129)),
	} {
		rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", bad, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		if rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", bad, rec.Code, rec.Body)
		}
	}
	w.h.changes.personSession = func(string) bool { return false }
	if reply := studioMoveCall(t, w, key, "prepare", body, form); reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("a session no person opened = %+v", reply)
	}
	w.h.changes.personSession = func(string) bool { return true }
	w.h.changes.supervised = true
	w.h.changes.caller = ""
	if reply := studioMoveCall(t, w, key, "prepare", body, form); reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("a supervised session = %+v", reply)
	}
	w.h.changes.supervised = false
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	if prep.Preview == nil {
		t.Fatalf("person prepare = %+v", prep)
	}
	w.h.changes.caller = "thr_example_owner"
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || conf.Result.Outcome != "refused" {
		t.Fatalf("a BB thread confirm = %+v", conf)
	}
	if m, _ := control.LoadMove(stateDir); m != nil {
		t.Fatal("a refused confirm recorded a move")
	}
	if remoteActionAllowed(studioMoveAction) {
		t.Fatal("move must not be a remote action")
	}
}

func TestStudioMoveConfirmSeesThreadsAndWaitingMoves(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	st, err := state.Load(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	st.NewThreadsCreated++
	if err := state.Save(stateDir, st); err != nil {
		t.Fatal(err)
	}
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("confirm after a thread was started = %+v", conf)
	}
	prep = studioMoveCall(t, w, key, "prepare", body, form)
	if err := control.SaveMove(stateDir, control.MoveRequest{ID: "move-example", Route: "example-waiting", From: "primary", RequestedAt: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)}); err != nil {
		t.Fatal(err)
	}
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || conf.Result.Outcome != "review_again" {
		t.Fatalf("confirm after another move was asked = %+v", conf)
	}
	prep = studioMoveCall(t, w, key, "prepare", body, form)
	text := ""
	for _, l := range prep.Preview.Lines {
		b, _ := json.Marshal(l)
		text += string(b)
	}
	if !strings.Contains(text, "Replaces the move to example-waiting already waiting.") {
		t.Fatalf("review does not say it replaces the waiting move: %s", text)
	}
	if conf := studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form); conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("confirm = %+v", conf)
	}
	if m, err := control.LoadMove(stateDir); err != nil || m == nil || m.Route != route {
		t.Fatalf("move request = %+v, %v", m, err)
	}
}

func TestStudioMoveRefusesAnObservedOnlyRoute(t *testing.T) {
	w, _, _, _, _, cfgPath := setupStudioAccountsFixture(t, true, true)
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	stateDir := cfg.Loop.StateDir
	body := fmt.Sprintf("version: 1\nloop:\n  name: example-follower\n  state_dir: %s\n  adapter: sessionpipe\n  sessionpipe:\n    session: codex:01a10860-a43f-7ce2-b12f-a7911ae8a880\n    events_file: events.jsonl\n", stateDir)
	if err := os.WriteFile(cfgPath, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := config.Load(cfgPath); err != nil {
		t.Fatal(err)
	}
	w.h.changes.reader.forget()
	var info studioInfo
	_ = json.Unmarshal(w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info)
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	reply := studioMoveCall(t, w, snap.Loops[0].Key, "prepare", `{"action":"move","route":"codex-headless"}`, info.Form)
	want := "This loop's route is observed only; looptender does not send on it, so a move is not offered yet. Nothing was asked."
	if reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" || reply.Result.Text != want {
		t.Fatalf("prepare = %+v", reply.Result)
	}
	if m, _ := control.LoadMove(stateDir); m != nil {
		t.Fatal("a refused review recorded a move")
	}
}

func TestStudioSnapshotShowsMoveTargetsWaitingAndOutcome(t *testing.T) {
	w, stateDir, key, route, form := studioMoveFixture(t)
	loop := func() studioLoop {
		t.Helper()
		w.h.changes.reader.forget()
		w.h.studio.forget()
		var snap studioSnapshot
		if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
			t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
		}
		return snap.Loops[0]
	}
	cfg, err := config.Load(filepath.Join(filepath.Dir(stateDir), "looptender.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	m := studioLoopMoveOf(cfg, time.Now())
	found := false
	for _, target := range m.to {
		if target.ID == "primary" || target.ID == "" || (target.Mode != "new_thread" && target.Mode != "in_place" && target.Mode != "own_session") {
			t.Errorf("bad move target %+v", target)
		}
		found = found || target.ID == route
	}
	if !found {
		t.Fatalf("targets %+v lack %s", m.to, route)
	}
	active := studioLoop{}
	active.setMove(m)
	if len(active.MoveTo) != len(m.to) {
		t.Fatalf("an active loop does not offer its targets: %+v", active.MoveTo)
	}
	l := loop()
	if !l.Inactive || len(l.MoveTo) != 0 || l.MoveWaiting != nil || l.MoveOutcome != nil {
		t.Fatalf("a loop no check has read offers a move or shows one: inactive=%v to=%+v waiting=%+v outcome=%+v", l.Inactive, l.MoveTo, l.MoveWaiting, l.MoveOutcome)
	}
	body := fmt.Sprintf(`{"action":"move","route":%q}`, route)
	prep := studioMoveCall(t, w, key, "prepare", body, form)
	if l := loop(); l.MoveWaiting != nil {
		t.Fatal("a review alone shows a waiting move")
	}
	studioMoveCall(t, w, key, "confirm", body, prep.Preview.Form)
	l = loop()
	if l.MoveWaiting == nil || l.MoveWaiting.Route != route || l.MoveWaiting.From != "primary" || l.MoveWaiting.RequestedAt.IsZero() {
		t.Fatalf("waiting = %+v", l.MoveWaiting)
	}
	if _, err := control.TakeMove(stateDir); err != nil {
		t.Fatal(err)
	}
	at := l.MoveWaiting.RequestedAt.Add(-time.Minute)
	if err := control.SaveMoveOutcome(stateDir, control.MoveOutcome{ID: "move-example", Route: route, From: "primary", Outcome: "failed", Text: "the move to " + route + " failed: open /Users/example/private/state/brief.json: permission denied", At: at}); err != nil {
		t.Fatal(err)
	}
	l = loop()
	if l.MoveWaiting != nil || l.MoveOutcome == nil || l.MoveOutcome.Outcome != "failed" || l.MoveOutcome.Route != route || !l.MoveOutcome.At.Equal(at) {
		t.Fatalf("outcome = %+v waiting = %+v", l.MoveOutcome, l.MoveWaiting)
	}
	if strings.Contains(l.MoveOutcome.Text, "/Users/example") || !strings.Contains(l.MoveOutcome.Text, "permission denied") {
		t.Fatalf("outcome text carries a local path or lost its reason: %q", l.MoveOutcome.Text)
	}
	if err := control.SaveMoveOutcome(stateDir, control.MoveOutcome{Route: route, Outcome: "moved", Text: "old", At: at.Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if l := loop(); l.MoveOutcome != nil {
		t.Fatalf("an outcome older than a day is still shown: %+v", l.MoveOutcome)
	}
}
