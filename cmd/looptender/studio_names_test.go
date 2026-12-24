package main

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/state"
)

func studioNamesDecode(t *testing.T, body string) studioNamesReply {
	t.Helper()
	var r studioNamesReply
	if err := json.Unmarshal([]byte(body), &r); err != nil {
		t.Fatalf("%v: %s", err, body)
	}
	return r
}

func TestCoordinatorRenameUnsupported(t *testing.T) {
	was := nameTidySupported
	nameTidySupported = false
	t.Cleanup(func() { nameTidySupported = was })
	x := newCoordinatorLaunchTest(t)
	x.handler.changes.controlsOnly = true
	const name = "Example API · Coordinator (Codex)"
	if err := state.SaveDisplayName(x.entry.StateDir, name, state.DisplayNameSet, x.now); err != nil {
		t.Fatal(err)
	}
	list := studioNamesDecode(t, x.get(studioCoordinatorNames, x.session).Body.String())
	if len(list.Rows) != 1 || list.Rows[0].Proposed != "" || !strings.Contains(list.Rows[0].Blocked, "not supported on Windows") {
		t.Fatalf("list %+v", list)
	}
	key := list.Rows[0].Key
	for path, body := range map[string]studioNamesRequest{
		studioCoordinatorNamesRename: {Key: key, From: name, To: "Example API · Coordinator (Claude Code)"},
		studioCoordinatorNamesUndo:   {Key: key, Rename: "r0123456789abcdef"},
	} {
		got := studioNamesDecode(t, x.post(path, body, x.formToken(), x.session).Body.String())
		if got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, "not supported on Windows") {
			t.Fatalf("%s: %+v", path, got.Result)
		}
	}
	if dn, err := state.LoadDisplayName(x.entry.StateDir); err != nil || dn == nil || dn.Name != name {
		t.Fatalf("name %+v %v", dn, err)
	}
}

func TestStudioNamesListRenameAndUndo(t *testing.T) {
	if !nameTidySupported {
		t.Skip("documented in docs/operations.md: renaming a coordinator from the list is not supported on Windows")
	}
	x := newCoordinatorLaunchTest(t)
	x.handler.changes.controlsOnly = true
	if err := state.SaveDisplayName(x.entry.StateDir, "Example API · Coordinator (Codex)", state.DisplayNameSet, x.now); err != nil {
		t.Fatal(err)
	}
	w := x.get(studioCoordinatorNames, x.session)
	if w.Code != http.StatusOK {
		t.Fatalf("list: %d %s", w.Code, w.Body.String())
	}
	list := studioNamesDecode(t, w.Body.String())
	if len(list.Rows) != 1 || list.Rows[0].Current != "Example API · Coordinator (Codex)" || list.Rows[0].Proposed == "" || !list.Rows[0].Chosen || list.Rows[0].Undo != "" {
		t.Fatalf("list %+v", list)
	}
	row := list.Rows[0]
	if w := x.post(studioCoordinatorNamesRename, studioNamesRequest{Key: row.Key, From: row.Current, To: row.Proposed}, "", x.session); w.Code != http.StatusForbidden {
		t.Fatalf("rename without a form token: %d", w.Code)
	}
	if w := x.post(studioCoordinatorNamesRename, map[string]any{"key": row.Key, "from": row.Current, "to": row.Proposed, "all": true}, x.formToken(), x.session); w.Code != http.StatusBadRequest {
		t.Fatalf("an unknown field: %d", w.Code)
	}
	stale := studioNamesDecode(t, x.post(studioCoordinatorNamesRename, studioNamesRequest{Key: row.Key, From: "Example API", To: row.Proposed}, x.formToken(), x.session).Body.String())
	if stale.Result == nil || stale.Result.Outcome != "refused" || !strings.Contains(stale.Result.Text, "changed since") {
		t.Fatalf("stale rename %+v", stale.Result)
	}
	done := studioNamesDecode(t, x.post(studioCoordinatorNamesRename, studioNamesRequest{Key: row.Key, From: row.Current, To: row.Proposed}, x.formToken(), x.session).Body.String())
	if done.Result == nil || done.Result.Outcome != "done" || len(done.Rows) != 1 || done.Rows[0].Undo != "Example API · Coordinator (Codex)" || done.Rows[0].Current != row.Proposed {
		t.Fatalf("rename %+v %+v", done.Result, done.Rows)
	}
	if w := x.post(studioCoordinatorNamesUndo, studioNamesRequest{Key: row.Key, From: row.Proposed}, x.formToken(), x.session); w.Code != http.StatusBadRequest {
		t.Fatalf("an undo naming a name instead of a rename: %d", w.Code)
	}
	undone := studioNamesDecode(t, x.post(studioCoordinatorNamesUndo, studioNamesRequest{Key: row.Key, Rename: done.Rows[0].RenameID}, x.formToken(), x.session).Body.String())
	if undone.Result == nil || undone.Result.Outcome != "done" || len(undone.Rows) != 1 || undone.Rows[0].Current != "Example API · Coordinator (Codex)" || undone.Rows[0].Undo != "" {
		t.Fatalf("undo %+v %+v", undone.Result, undone.Rows)
	}
	dn, err := state.LoadDisplayName(x.entry.StateDir)
	if err != nil || dn == nil || dn.Name != "Example API · Coordinator (Codex)" || dn.Source != state.DisplayNameSet {
		t.Fatalf("restored %+v %v", dn, err)
	}
}

func TestStudioNamesRefusesNonPersonSessionsAndRemoteDevices(t *testing.T) {
	x := newCoordinatorLaunchTest(t)
	if err := state.SaveDisplayName(x.entry.StateDir, "Example API · Coordinator (Codex)", state.DisplayNameSet, x.now); err != nil {
		t.Fatal(err)
	}
	row := studioNamesDecode(t, x.get(studioCoordinatorNames, x.session).Body.String()).Rows[0]
	req := studioNamesRequest{Key: row.Key, From: row.Current, To: row.Proposed}
	form := x.formToken()
	x.handler.changes.caller = "thr_example"
	if w := x.get(studioCoordinatorNames, x.session); w.Code != http.StatusForbidden {
		t.Fatalf("list from a BB thread's Studio: %d", w.Code)
	}
	if w := x.post(studioCoordinatorNamesRename, req, form, x.session); w.Code != http.StatusForbidden {
		t.Fatalf("rename from a BB thread's Studio: %d", w.Code)
	}
	x.handler.changes.caller, x.handler.changes.supervised = "", true
	if w := x.post(studioCoordinatorNamesRename, req, form, x.session); w.Code != http.StatusForbidden {
		t.Fatalf("rename from a supervised session's Studio: %d", w.Code)
	}
	if dn, _ := state.LoadDisplayName(x.entry.StateDir); dn == nil || dn.Name != "Example API · Coordinator (Codex)" {
		t.Fatalf("a refused rename wrote %+v", dn)
	}
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	if w := h.do(http.MethodGet, "/"+studioCoordinatorNames, nil, nil); w.Code == http.StatusOK {
		t.Fatalf("remote list: %d %s", w.Code, w.Body.String())
	}
	for _, p := range []string{studioCoordinatorNamesRename, studioCoordinatorNamesUndo} {
		if w := h.do(http.MethodPost, "/"+p, strings.NewReader(`{"key":"l000000000000","rename":"r0000000000000000"}`), nil); w.Code == http.StatusOK {
			t.Fatalf("remote %s: %d %s", p, w.Code, w.Body.String())
		}
	}
}
