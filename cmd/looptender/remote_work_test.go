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
		Repo:      "/private/example/app",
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
	svc, err := remote.New(remote.Options{Dir: remoteDir, Settings: remote.Settings{Version: 1, Enabled: true, Transport: remote.TransportNode, Host: remoteTestHost, AllowedLogins: []string{"person@example.com"}}})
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
