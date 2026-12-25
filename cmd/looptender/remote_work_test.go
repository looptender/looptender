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

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/remote/remotetest"
	"github.com/looptender/looptender/internal/testpath"
	"github.com/looptender/looptender/internal/worklog"
)

func setupRemoteWorkHarness(t *testing.T) (*remoteHarness, string, string, string, string) {
	t.Helper()
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	registryDir := dockScratch(t, root, dockNow)
	f, err := registry.Load(registryDir)
	if err != nil || len(f.Entries) == 0 {
		t.Fatalf("registry: %v", err)
	}
	entry := f.Entries[0]
	key := dockKey(entry.ID)
	laneID := "acp-remote"
	writeStudioLanes(t, entry.StateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      entry.Loop,
		Route:     "acp-a",
		Adapter:   "acp",
		Backend:   nativelane.BackendHeadless,
		Repo:      testpath.Abs("/private/example/app"),
		Base:      "origin/main",
		Branch:    "lt/acp-remote",
		Worktree:  "/private/example/wt",
		SpawnedAt: dockNow.Add(-15 * time.Minute),
		State:     nativelane.Running,
	}})
	store := worklog.NewStore(nativelane.LaneDir(entry.StateDir, laneID), time.Now)
	if _, err := store.Append(worklog.Event{
		Provider:   "acp",
		Kind:       worklog.KindPermissionRequested,
		RequestID:  "perm-remote-1",
		ToolCallID: "tc-9",
		ToolName:   "Run deploy",
		ToolKind:   "execute",
		Summary:    "execute: make deploy",
		Risk:       worklog.RiskElevated,
		Options:    []worklog.PermissionOption{{ID: "allow_once", Name: "Allow once", Kind: "allow_once"}},
	}); err != nil {
		t.Fatal(err)
	}

	remoteDir := t.TempDir()
	svc, err := remote.New(remote.Options{Dir: remoteDir, Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}, CanPair: true})
	if err != nil {
		t.Fatal(err)
	}
	tr := &fakeRemoteTransport{login: "person@example.com"}
	reader := &dockReader{ctx: context.Background(), directory: registryDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	rs, err := newRemoteServer(context.Background(), svc, tr, registryDir, reader, dockDefaultRefresh, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	h := &remoteHarness{t: t, svc: svc, rs: rs, tr: tr, key: remotetest.New(t, remoteTestHost)}
	h.pairAndSignIn()
	return h, key, laneID, entry.StateDir, remoteDir
}

func TestRemoteWorkPasskeyStepUpAndAuditNoProse(t *testing.T) {
	h, key, laneID, stateDir, remoteDir := setupRemoteWorkHarness(t)
	base := "/api/v2/work/" + key + "/lanes/" + laneID

	wGet := h.do(http.MethodGet, base+"/events", nil, nil)
	if wGet.Code != http.StatusOK {
		t.Fatalf("remote get events: %d %s", wGet.Code, wGet.Body.String())
	}

	wPrep := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{
		Action:    worklog.ActionApprove,
		RequestID: "perm-remote-1",
		OptionID:  "allow_once",
	}, nil)
	if wPrep.Code != http.StatusOK {
		t.Fatalf("remote approve prepare: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep struct {
		Preview   *studioWorkPreview            `json:"preview"`
		Form      string                        `json:"form"`
		Passkey   bool                          `json:"passkey"`
		Challenge string                        `json:"challenge"`
		Options   *protocol.CredentialAssertion `json:"options"`
	}
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || !prep.Passkey || prep.Challenge == "" || prep.Preview == nil || !prep.Preview.Elevated {
		t.Fatalf("remote approve prepare body: %v %s", err, wPrep.Body.String())
	}

	wNoCred := h.do(http.MethodPost, base+"/confirm", studioWorkConfirmRequest{
		Action:    worklog.ActionApprove,
		Form:      prep.Form,
		Challenge: prep.Challenge,
	}, nil)
	if wNoCred.Code != http.StatusForbidden {
		t.Fatalf("approve without passkey must be 403, got %d: %s", wNoCred.Code, wNoCred.Body.String())
	}

	wPrep2 := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{
		Action:    worklog.ActionApprove,
		RequestID: "perm-remote-1",
		OptionID:  "allow_once",
	}, nil)
	if wPrep2.Code != http.StatusOK {
		t.Fatalf("remote approve prepare 2: %d %s", wPrep2.Code, wPrep2.Body.String())
	}
	if err := json.Unmarshal(wPrep2.Body.Bytes(), &prep); err != nil {
		t.Fatal(err)
	}
	wConf := h.do(http.MethodPost, base+"/confirm", studioWorkConfirmRequest{
		Action:     worklog.ActionApprove,
		Form:       prep.Form,
		Challenge:  prep.Challenge,
		Credential: json.RawMessage(h.key.Get(prep.Options)),
	}, nil)
	if wConf.Code != http.StatusOK {
		t.Fatalf("remote approve confirm: %d %s", wConf.Code, wConf.Body.String())
	}
	var confReply studioWorkActionReply
	if json.Unmarshal(wConf.Body.Bytes(), &confReply) != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("remote approve result: %s", wConf.Body.String())
	}

	wIntPrep := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{Action: worklog.ActionInterrupt}, nil)
	var intPrep studioWorkActionReply
	if wIntPrep.Code != http.StatusOK || json.Unmarshal(wIntPrep.Body.Bytes(), &intPrep) != nil || intPrep.Passkey {
		t.Fatalf("remote interrupt should not need passkey: %d %s", wIntPrep.Code, wIntPrep.Body.String())
	}
	wIntConf := h.do(http.MethodPost, base+"/confirm", studioWorkConfirmRequest{Action: worklog.ActionInterrupt, Form: intPrep.Form}, nil)
	if wIntConf.Code != http.StatusOK {
		t.Fatalf("remote interrupt confirm: %d %s", wIntConf.Code, wIntConf.Body.String())
	}

	replyProse := "private-reply-body-never-in-audit-98765"
	wRepPrep := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{Action: worklog.ActionReply, Text: replyProse}, nil)
	var repPrep struct {
		Form      string                        `json:"form"`
		Passkey   bool                          `json:"passkey"`
		Challenge string                        `json:"challenge"`
		Options   *protocol.CredentialAssertion `json:"options"`
	}
	if wRepPrep.Code != http.StatusOK || json.Unmarshal(wRepPrep.Body.Bytes(), &repPrep) != nil || !repPrep.Passkey {
		t.Fatalf("remote reply prepare must require passkey: %d %s", wRepPrep.Code, wRepPrep.Body.String())
	}
	wRepConf := h.do(http.MethodPost, base+"/confirm", studioWorkConfirmRequest{
		Action:     worklog.ActionReply,
		Form:       repPrep.Form,
		Challenge:  repPrep.Challenge,
		Credential: json.RawMessage(h.key.Get(repPrep.Options)),
	}, nil)
	if wRepConf.Code != http.StatusOK {
		t.Fatalf("remote reply confirm: %d %s", wRepConf.Code, wRepConf.Body.String())
	}

	auditBytes, err := os.ReadFile(filepath.Join(remoteDir, "remote-audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(auditBytes), replyProse) {
		t.Fatalf("remote audit leaked reply prose: %s", auditBytes)
	}
	if !strings.Contains(string(auditBytes), `"work-approve"`) || !strings.Contains(string(auditBytes), `"work-interrupt"`) {
		t.Fatalf("remote audit missing work actions: %s", auditBytes)
	}

	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	acts, err := store.ReadActions()
	if err != nil || len(acts) != 3 {
		t.Fatalf("recorded actions: err=%v len=%d", err, len(acts))
	}
}

func TestRemoteStudioInfoFormToken(t *testing.T) {
	h, key, laneID, _, _ := setupRemoteWorkHarness(t)
	expectedToken := h.token
	if expectedToken == "" {
		t.Fatal("expected non-empty session token")
	}
	h.token = ""

	for _, path := range []string{"/api/v2/", "/api/v2"} {
		w := h.do(http.MethodGet, path, nil, nil)
		var info studioInfo
		if w.Code != http.StatusOK || json.Unmarshal(w.Body.Bytes(), &info) != nil {
			t.Fatalf("GET %s: %d %s", path, w.Code, w.Body.String())
		}
		if info.Changes != "remote" || info.Form != expectedToken {
			t.Fatalf("GET %s: got changes=%q form=%q want remote and %q", path, info.Changes, info.Form, expectedToken)
		}
	}

	wInfo := h.do(http.MethodGet, "/api/v2/", nil, nil)
	var info studioInfo
	if err := json.Unmarshal(wInfo.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}

	base := "/api/v2/work/" + key + "/lanes/" + laneID
	if wNoToken := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{
		Action:    worklog.ActionApprove,
		RequestID: "perm-remote-1",
		OptionID:  "allow_once",
	}, nil); wNoToken.Code != http.StatusForbidden {
		t.Fatalf("prepare without form token: got %d, want 403", wNoToken.Code)
	}

	formHeaders := map[string]string{remoteFormHeader: info.Form}
	wPrep := h.do(http.MethodPost, base+"/prepare", studioWorkPrepareRequest{
		Action:    worklog.ActionApprove,
		RequestID: "perm-remote-1",
		OptionID:  "allow_once",
	}, formHeaders)
	if wPrep.Code != http.StatusOK {
		t.Fatalf("prepare with /api/v2/ form token: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep struct {
		Form      string                        `json:"form"`
		Passkey   bool                          `json:"passkey"`
		Challenge string                        `json:"challenge"`
		Options   *protocol.CredentialAssertion `json:"options"`
	}
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || !prep.Passkey || prep.Challenge == "" || prep.Form == "" || prep.Options == nil {
		t.Fatalf("prepare reply: %v %s", err, wPrep.Body.String())
	}

	wConf := h.do(http.MethodPost, base+"/confirm", studioWorkConfirmRequest{
		Action:     worklog.ActionApprove,
		Form:       prep.Form,
		Challenge:  prep.Challenge,
		Credential: json.RawMessage(h.key.Get(prep.Options)),
	}, formHeaders)
	if wConf.Code != http.StatusOK {
		t.Fatalf("confirm with /api/v2/ form token and passkey: %d %s", wConf.Code, wConf.Body.String())
	}
	var confReply studioWorkActionReply
	if err := json.Unmarshal(wConf.Body.Bytes(), &confReply); err != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("confirm result: %v %s", err, wConf.Body.String())
	}

	h.cookie = ""
	if w := h.do(http.MethodGet, "/api/v2/", nil, nil); w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), expectedToken) || strings.Contains(w.Body.String(), `"form"`) {
		t.Fatalf("unauthenticated GET /api/v2/ without cookie: %d %s", w.Code, w.Body.String())
	}

	h.cookie = "invalid-session-cookie"
	if w := h.do(http.MethodGet, "/api/v2/", nil, nil); w.Code != http.StatusSeeOther || strings.Contains(w.Body.String(), expectedToken) || strings.Contains(w.Body.String(), `"form"`) {
		t.Fatalf("unauthenticated GET /api/v2/ with invalid cookie: %d %s", w.Code, w.Body.String())
	}

	h.cookie = ""
	h.tr.login = "someone@example.com"
	if w := h.do(http.MethodGet, "/api/v2/", nil, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), expectedToken) || strings.Contains(w.Body.String(), `"form"`) {
		t.Fatalf("unauthenticated GET /api/v2/ disallowed peer: %d %s", w.Code, w.Body.String())
	}

	h.tr.login = ""
	if w := h.do(http.MethodGet, "/api/v2/", nil, nil); w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), expectedToken) || strings.Contains(w.Body.String(), `"form"`) {
		t.Fatalf("unauthenticated GET /api/v2/ unknown peer: %d %s", w.Code, w.Body.String())
	}
}

func TestRemoteWorkLaneEventsAndSnapshotPrivacy(t *testing.T) {
	h, key, laneID, stateDir, _ := setupRemoteWorkHarness(t)
	h.rs.reader.accountsDir = t.TempDir()
	h.rs.reader.routerDir = t.TempDir()
	h.rs.reader.routerOffline = true
	h.rs.reader.query = func(ctx context.Context, dir, current string, _ bool) daemonStatus {
		return inspectDaemon(ctx, dir, current, true)
	}

	const prose = "Fictional orchard checks passed."
	const token = "fictionalOrchardToken"
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	if _, err := store.Append(worklog.Event{
		Provider: "acp",
		Kind:     worklog.KindAssistantMessage,
		Text:     prose + " Bearer " + token,
	}); err != nil {
		t.Fatal(err)
	}

	path := "/api/v2/work/" + key + "/lanes/" + laneID + "/events"
	signedOut := h.do(http.MethodGet, path, nil, map[string]string{"Cookie": ""})
	if signedOut.Code != http.StatusSeeOther || signedOut.Header().Get("Location") != "/sign-in" || strings.Contains(signedOut.Body.String(), prose) {
		t.Fatal("lane events must require sign-in")
	}

	resp := h.do(http.MethodGet, path, nil, nil)
	if resp.Code != http.StatusOK || strings.Contains(resp.Body.String(), token) || strings.Contains(resp.Body.String(), "/private/example/wt") {
		t.Fatalf("expected redacted lane events, status %d", resp.Code)
	}
	var doc studioLaneEventsDoc
	if err := json.Unmarshal(resp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.Loop != key || doc.Lane != laneID || len(doc.Events) != 2 || len(doc.Pending) != 1 {
		t.Fatal("expected the selected lane's two events and pending permission")
	}
	if ev := doc.Events[0]; ev.Kind != worklog.KindPermissionRequested || ev.RequestID != "perm-remote-1" || ev.Summary != "execute: make deploy" || doc.Pending[0].RequestID != ev.RequestID {
		t.Error("remote permission details missing")
	}
	if ev := doc.Events[1]; ev.Kind != worklog.KindAssistantMessage || ev.Text != prose+" Bearer [REDACTED]" {
		t.Error("expected assistant prose with the bearer token redacted")
	}

	page := h.do(http.MethodGet, "/studio/work", nil, nil)
	if page.Code != http.StatusOK || !strings.Contains(page.Body.String(), laneID) {
		t.Fatalf("expected remote Work page with the selected lane, status %d", page.Code)
	}
	raw, err := (remoteStudioBackend{api: h.rs.studio}).Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var snapshot studioSnapshot
	if err := json.Unmarshal(raw, &snapshot); err != nil {
		t.Fatal(err)
	}
	found := false
	for _, item := range snapshot.Work.Items {
		if item.Loop != key {
			continue
		}
		for _, lane := range item.Lanes {
			if lane.ID == laneID && lane.Kind == "native" {
				found = true
				if lane.Route != "" {
					t.Error("snapshot exposed the lane route")
				}
			}
		}
	}
	if !found {
		t.Fatal("selected lane missing from snapshot")
	}
	for _, value := range []string{prose, token, "perm-remote-1", "execute: make deploy", "Run deploy", "tc-9", "/private/example/wt"} {
		if strings.Contains(string(raw), value) || strings.Contains(page.Body.String(), value) {
			t.Errorf("snapshot or Work page exposed %q", value)
		}
	}
}
