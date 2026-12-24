package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/remote"
	"github.com/looptender/looptender/internal/remote/remotetest"
	"github.com/looptender/looptender/internal/testpath"
	"github.com/looptender/looptender/internal/workcheckpoint"
	"github.com/looptender/looptender/internal/worklog"
)

func setupStudioCheckpointPanel(t *testing.T, person bool, lane nativelane.Lane) (*panelHandler, string, string, string, string, string) {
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
	if lane.ID == "" {
		lane.ID = "slice3-lane"
	}
	if lane.Loop == "" {
		lane.Loop = entry.Loop
	}
	if lane.Route == "" {
		lane.Route = "primary"
	}
	if lane.Adapter == "" {
		lane.Adapter = "claude"
	}
	if lane.Backend == "" {
		lane.Backend = nativelane.BackendHeadless
	}
	if lane.Repo == "" {
		lane.Repo = testpath.Abs("/private/example/app")
	}
	if lane.Base == "" {
		lane.Base = "origin/main"
	}
	if lane.Branch == "" {
		lane.Branch = "lt/" + lane.ID
	}
	if lane.Worktree == "" {
		lane.Worktree = filepath.Join(nativelane.LaneDir(entry.StateDir, lane.ID), "worktree")
	}
	if lane.SpawnedAt.IsZero() {
		lane.SpawnedAt = dockNow.Add(-15 * time.Minute)
	}
	if lane.State == "" {
		lane.State = nativelane.Running
	}
	writeStudioLanes(t, entry.StateDir, []nativelane.Lane{lane})

	memDir := filepath.Join(root, "example-cortex-memory")
	if err := os.MkdirAll(memDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := control.SaveMemoryDir(entry.StateDir, control.MemoryDir{
		Version:  1,
		Path:     memDir,
		By:       "person",
		NamedAt:  dockNow,
		Baseline: control.MemoryDirStamp{ModTime: dockNow},
	}); err != nil {
		t.Fatal(err)
	}

	st, err := newPanelState(47612, time.Minute, func() time.Time { return dockNow })
	if err != nil {
		t.Fatal(err)
	}
	sess, err := st.newSessionFor(person)
	if err != nil {
		t.Fatal(err)
	}
	accountsDir := filepath.Join(root, "accounts")
	reader := &dockReader{ctx: context.Background(), directory: registryDir, accountsDir: accountsDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
	api, err := newStudioAPI(reader, dockDefaultRefresh, "")
	if err != nil {
		t.Fatal(err)
	}
	changes, err := newPanelChanges(context.Background(), registryDir, reader, dockNow, func() time.Time { return dockNow })
	if err != nil {
		t.Fatal(err)
	}
	changes.caller = ""
	changes.supervised = false
	changes.personSession = st.personSession
	h := &panelHandler{state: st, guard: newDockGuard(47612), studio: api, changes: changes}
	api.mount(h)
	return h, sess, key, lane.ID, entry.StateDir, accountsDir
}

func TestStudioWorkCheckpointMidTurnAndDeclinedRefusal(t *testing.T) {
	h, sess, key, laneID, stateDir, _ := setupStudioCheckpointPanel(t, true, nativelane.Lane{
		ID:    "midturn-lane",
		State: nativelane.Running,
	})
	base := "api/v2/work/" + key + "/lanes/" + laneID

	wEmpty := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
	})
	if wEmpty.Code != http.StatusConflict {
		t.Fatalf("running lane with no turn.ended must be 409, got %d: %s", wEmpty.Code, wEmpty.Body.String())
	}

	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	_, _ = store.Append(worklog.Event{Provider: "claude", Kind: worklog.KindTurnStarted})
	_, _ = store.Append(worklog.Event{Provider: "claude", Kind: worklog.KindToolCall, ToolCallID: "tc-1", ToolName: "bash"})

	wTool := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
	})
	if wTool.Code != http.StatusConflict {
		t.Fatalf("mid-tool-call must be 409, got %d: %s", wTool.Code, wTool.Body.String())
	}

	_, _ = store.Append(worklog.Event{Provider: "claude", Kind: worklog.KindToolResult, ToolCallID: "tc-1"})
	_, _ = store.Append(worklog.Event{Provider: "claude", Kind: worklog.KindTurnEnded, StopReason: "end_turn"})
	_, _ = store.Append(worklog.Event{
		Provider:  "claude",
		Kind:      worklog.KindPermissionRequested,
		RequestID: "perm-open",
		Summary:   "execute: rm -rf",
		Risk:      worklog.RiskElevated,
	})
	wPend := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
	})
	if wPend.Code != http.StatusConflict {
		t.Fatalf("pending permission must be 409, got %d: %s", wPend.Code, wPend.Body.String())
	}

	_, _ = store.Append(worklog.Event{
		Provider:  "claude",
		Kind:      worklog.KindPermissionResolved,
		RequestID: "perm-open",
		Decision:  worklog.DecisionDeny,
	})
	wPrep := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
		Note:  "Hand off cleanly at turn boundary",
	})
	if wPrep.Code != http.StatusOK {
		t.Fatalf("clean turn boundary prepare failed: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep studioWorkCheckpointReply
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || prep.Preview == nil || !prep.Preview.Elevated {
		t.Fatalf("prepare reply: %v %s", err, wPrep.Body.String())
	}
	if !prep.Preview.Packet.Cortex.Configured || strings.Contains(wPrep.Body.String(), os.TempDir()) {
		t.Fatalf("cortex pointer missing or leaked host path: %s", wPrep.Body.String())
	}

	_, _ = store.Append(worklog.Event{Provider: "claude", Kind: worklog.KindTurnStarted})
	wRace := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: prep.Form,
	})
	if wRace.Code != http.StatusOK {
		t.Fatalf("race confirm status: %d %s", wRace.Code, wRace.Body.String())
	}
	var raceReply studioWorkCheckpointReply
	if json.Unmarshal(wRace.Body.Bytes(), &raceReply) != nil || raceReply.Result == nil || raceReply.Result.Outcome != "review_again" {
		t.Fatalf("expected review_again when turn starts after prepare, got %s", wRace.Body.String())
	}
	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	if recs, err := chkStore.ReadAll(); err != nil || len(recs) != 0 {
		t.Fatalf("expected zero checkpoint artifacts on refused confirm, got err=%v len=%d", err, len(recs))
	}

	hRef, sessRef, keyRef, laneRef, _, _ := setupStudioCheckpointPanel(t, true, nativelane.Lane{
		ID:         "refused-lane",
		State:      nativelane.Errored,
		ErrorClass: "refused",
	})
	wRef := studioLocalRequest(hRef, sessRef, http.MethodPost, "api/v2/work/"+keyRef+"/lanes/"+laneRef+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
	})
	if wRef.Code != http.StatusConflict {
		t.Fatalf("declined/refused lane must return 409, got %d: %s", wRef.Code, wRef.Body.String())
	}
}

func TestStudioWorkCheckpointLocalAuthCSRFAndHappyPath(t *testing.T) {
	hNonPerson, sessNonPerson, keyNP, laneNP, _, _ := setupStudioCheckpointPanel(t, false, nativelane.Lane{
		ID:    "nonperson-lane",
		State: nativelane.Settled,
	})
	wNP := studioLocalRequest(hNonPerson, sessNonPerson, http.MethodPost, "api/v2/work/"+keyNP+"/lanes/"+laneNP+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
	})
	if wNP.Code != http.StatusForbidden {
		t.Fatalf("non-person checkpoint prepare must be 403, got %d: %s", wNP.Code, wNP.Body.String())
	}

	h, sess, key, laneID, stateDir, _ := setupStudioCheckpointPanel(t, true, nativelane.Lane{
		ID:    "happy-lane",
		State: nativelane.Settled,
	})
	base := "api/v2/work/" + key + "/lanes/" + laneID

	rawBody, _ := json.Marshal(studioWorkCheckpointPrepareRequest{Route: "primary"})
	badCSRF := httptest.NewRequest(http.MethodPost, "http://127.0.0.1:47612"+h.state.pagePath()+base+"/checkpoint/prepare", bytes.NewReader(rawBody))
	badCSRF.Host = "127.0.0.1:47612"
	badCSRF.ContentLength = int64(len(rawBody))
	badCSRF.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	badCSRF.Header.Set("Origin", "http://127.0.0.1:47612")
	badCSRF.Header.Set("Sec-Fetch-Site", "same-origin")
	badCSRF.Header.Set("Content-Type", "application/json")
	badCSRF.Header.Set(panelFormHeader, "wrong-csrf-token")
	wBadCSRF := httptest.NewRecorder()
	h.ServeHTTP(wBadCSRF, badCSRF)
	if wBadCSRF.Code != http.StatusForbidden {
		t.Fatalf("CSRF mismatch must be 403, got %d: %s", wBadCSRF.Code, wBadCSRF.Body.String())
	}

	wBadRoute := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "nonexistent-route",
	})
	if wBadRoute.Code != http.StatusBadRequest {
		t.Fatalf("unknown route must be 400, got %d: %s", wBadRoute.Code, wBadRoute.Body.String())
	}

	secretNote := "continue-slice-3-unique-note-77331"
	wPrep := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
		Note:  secretNote,
	})
	if wPrep.Code != http.StatusOK {
		t.Fatalf("prepare: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep studioWorkCheckpointReply
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || prep.Preview == nil {
		t.Fatalf("decode prepare: %v %s", err, wPrep.Body.String())
	}

	wBadToken := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: "not-a-valid-token",
	})
	var badTokReply studioWorkCheckpointReply
	if wBadToken.Code != http.StatusOK || json.Unmarshal(wBadToken.Body.Bytes(), &badTokReply) != nil || badTokReply.Result == nil || badTokReply.Result.Outcome != "review_again" {
		t.Fatalf("bad form token must return review_again: %d %s", wBadToken.Code, wBadToken.Body.String())
	}

	wConf := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: prep.Form,
	})
	if wConf.Code != http.StatusOK {
		t.Fatalf("confirm: %d %s", wConf.Code, wConf.Body.String())
	}
	var conf studioWorkCheckpointReply
	if err := json.Unmarshal(wConf.Body.Bytes(), &conf); err != nil || conf.Result == nil || conf.Result.Outcome != "done" || !strings.HasPrefix(conf.Result.CheckpointID, "chk-") {
		t.Fatalf("confirm reply: %v %s", err, wConf.Body.String())
	}

	wReplay := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: prep.Form,
	})
	var replay studioWorkCheckpointReply
	if wReplay.Code != http.StatusOK || json.Unmarshal(wReplay.Body.Bytes(), &replay) != nil || replay.Result == nil || replay.Result.Outcome != "review_again" {
		t.Fatalf("reused token must return review_again: %d %s", wReplay.Code, wReplay.Body.String())
	}

	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	recs, err := chkStore.ReadAll()
	if err != nil || len(recs) != 1 || recs[0].ID != conf.Result.CheckpointID {
		t.Fatalf("stored checkpoints: err=%v recs=%+v", err, recs)
	}
	if runtime.GOOS != "windows" {
		fi, err := os.Stat(chkStore.Path())
		if err != nil || fi.Mode().Perm() != 0o600 {
			t.Fatalf("checkpoint artifact mode: err=%v perm=%o", err, fi.Mode().Perm())
		}
	}

	wLane := studioLocalRequest(h, sess, http.MethodGet, base, nil)
	if wLane.Code != http.StatusOK {
		t.Fatalf("get lane: %d %s", wLane.Code, wLane.Body.String())
	}
	var laneDoc studioLaneDoc
	if err := json.Unmarshal(wLane.Body.Bytes(), &laneDoc); err != nil || laneDoc.Checkpoint == nil || !laneDoc.Checkpoint.AtTurnBoundary || laneDoc.Checkpoint.LastCheckpointID != conf.Result.CheckpointID {
		t.Fatalf("lane doc checkpoint meta: %v %s", err, wLane.Body.String())
	}

	wSnap := studioLocalRequest(h, sess, http.MethodGet, studioSnapshotPath, nil)
	if strings.Contains(wSnap.Body.String(), secretNote) {
		t.Fatalf("snapshot leaked checkpoint note prose")
	}
}

func TestStudioWorkCheckpointRemotePasskeyStepUpAndNoProseAudit(t *testing.T) {
	h, key, laneID, stateDir, remoteDir := setupRemoteWorkHarness(t)
	base := "/api/v2/work/" + key + "/lanes/" + laneID

	wMid := h.do(http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{Route: "primary"}, nil)
	if wMid.Code != http.StatusConflict {
		t.Fatalf("remote mid-turn/pending checkpoint must be 409, got %d: %s", wMid.Code, wMid.Body.String())
	}

	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	_, _ = store.Append(worklog.Event{
		Provider:  "acp",
		Kind:      worklog.KindPermissionResolved,
		RequestID: "perm-remote-1",
		Decision:  worklog.DecisionDeny,
	})
	_, _ = store.Append(worklog.Event{
		Provider:   "acp",
		Kind:       worklog.KindTurnEnded,
		StopReason: "end_turn",
	})

	noteProse := "private-remote-checkpoint-note-991122"
	wPrep := h.do(http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
		Note:  noteProse,
	}, nil)
	if wPrep.Code != http.StatusOK {
		t.Fatalf("remote checkpoint prepare: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep struct {
		Preview   *studioWorkCheckpointPreview  `json:"preview"`
		Form      string                        `json:"form"`
		Passkey   bool                          `json:"passkey"`
		Challenge string                        `json:"challenge"`
		Options   *protocol.CredentialAssertion `json:"options"`
	}
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prep); err != nil || !prep.Passkey || prep.Challenge == "" || prep.Preview == nil || !prep.Preview.Elevated {
		t.Fatalf("remote checkpoint prepare body: %v %s", err, wPrep.Body.String())
	}

	wNoCred := h.do(http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form:      prep.Form,
		Challenge: prep.Challenge,
	}, nil)
	if wNoCred.Code != http.StatusForbidden {
		t.Fatalf("remote checkpoint without passkey must be 403, got %d: %s", wNoCred.Code, wNoCred.Body.String())
	}

	wPrep2 := h.do(http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route: "primary",
		Note:  noteProse,
	}, nil)
	if wPrep2.Code != http.StatusOK || json.Unmarshal(wPrep2.Body.Bytes(), &prep) != nil {
		t.Fatalf("remote checkpoint prepare 2: %d %s", wPrep2.Code, wPrep2.Body.String())
	}

	wConf := h.do(http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form:       prep.Form,
		Challenge:  prep.Challenge,
		Credential: json.RawMessage(h.key.Get(prep.Options)),
	}, nil)
	if wConf.Code != http.StatusOK {
		t.Fatalf("remote checkpoint confirm: %d %s", wConf.Code, wConf.Body.String())
	}
	var conf studioWorkCheckpointReply
	if json.Unmarshal(wConf.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" {
		t.Fatalf("remote checkpoint confirm reply: %s", wConf.Body.String())
	}

	auditBytes, err := os.ReadFile(filepath.Join(remoteDir, "remote-audit.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(auditBytes), noteProse) {
		t.Fatalf("remote audit leaked checkpoint note prose: %s", auditBytes)
	}
	if !strings.Contains(string(auditBytes), `"work-checkpoint"`) {
		t.Fatalf("remote audit missing work-checkpoint entry: %s", auditBytes)
	}

	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	if recs, err := chkStore.ReadAll(); err != nil || len(recs) != 1 {
		t.Fatalf("expected 1 checkpoint record, got err=%v len=%d", err, len(recs))
	}
}

func TestStudioWorkCheckpointSpawnSuccessorAndUnknownHold(t *testing.T) {
	origDeps := lanesNativeDeps
	t.Cleanup(func() { lanesNativeDeps = origDeps })

	h, sess, key, laneID, stateDir, _ := setupStudioCheckpointPanel(t, true, nativelane.Lane{
		ID:    "spawn-src",
		State: nativelane.Settled,
	})
	routesPath, err := config.StandardRoutesPath()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(routesPath), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(routesPath, []byte("version: 1\nredundancy: {min_healthy: 1, span: provider}\nprobe: {every: 4h, ttl: 6h}\nroutes:\n  - id: claude-cont\n    provider: claude-code\n    model: example-sonnet\n    effort: medium\n    group: claude-cont-limit\n    enter: headless\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	base := "api/v2/work/" + key + "/lanes/" + laneID

	lanesNativeDeps = nativelane.Deps{
		Now: func() time.Time { return dockNow },
		Git: func(_ context.Context, _ string, _ ...string) error { return nil },
		Start: func(_ context.Context, _ config.Agent, _, prompt string) error {
			if !strings.Contains(prompt, "# Checkpoint handoff for lane spawn-src") {
				t.Errorf("successor prompt missing checkpoint header: %s", prompt)
			}
			return nil
		},
	}

	wPrep := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route:           "claude-cont",
		SpawnSuccessor:  true,
		SuccessorID:     "spawn-dst",
		SuccessorBranch: "lt/spawn-dst",
	})
	if wPrep.Code != http.StatusOK {
		t.Fatalf("spawn prepare: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prep studioWorkCheckpointReply
	if json.Unmarshal(wPrep.Body.Bytes(), &prep) != nil || prep.Preview == nil || !prep.Preview.SpawnSuccessor || prep.Preview.SuccessorID != "spawn-dst" {
		t.Fatalf("spawn preview: %s", wPrep.Body.String())
	}

	wConf := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: prep.Form,
	})
	var conf studioWorkCheckpointReply
	if wConf.Code != http.StatusOK || json.Unmarshal(wConf.Body.Bytes(), &conf) != nil || conf.Result == nil || conf.Result.Outcome != "done" || conf.Result.Status != workcheckpoint.StatusHandedOff || conf.Result.SuccessorLane == nil || conf.Result.SuccessorLane.ID != "spawn-dst" {
		t.Fatalf("spawn confirm: %d %s", wConf.Code, wConf.Body.String())
	}

	lanesNativeDeps.Start = func(_ context.Context, _ config.Agent, _, _ string) error {
		return errors.New("start timed out")
	}
	wPrep2 := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/prepare", studioWorkCheckpointPrepareRequest{
		Route:           "claude-cont",
		SpawnSuccessor:  true,
		SuccessorID:     "spawn-unknown",
		SuccessorBranch: "lt/spawn-unknown",
	})
	if wPrep2.Code != http.StatusOK {
		t.Fatalf("spawn prepare 2: %d %s", wPrep2.Code, wPrep2.Body.String())
	}
	var prep2 studioWorkCheckpointReply
	_ = json.Unmarshal(wPrep2.Body.Bytes(), &prep2)

	wConf2 := studioLocalRequest(h, sess, http.MethodPost, base+"/checkpoint/confirm", studioWorkCheckpointConfirmRequest{
		Form: prep2.Form,
	})
	var conf2 studioWorkCheckpointReply
	if wConf2.Code != http.StatusOK || json.Unmarshal(wConf2.Body.Bytes(), &conf2) != nil || conf2.Result == nil || conf2.Result.Outcome != "uncertain" || conf2.Result.Status != workcheckpoint.StatusUncertain {
		t.Fatalf("unknown start must return uncertain: %d %s", wConf2.Code, wConf2.Body.String())
	}
	lf, _, err := nativelane.Load(stateDir)
	if err != nil {
		t.Fatal(err)
	}
	if unk, ok := lf.Find("spawn-unknown"); !ok || unk.State != nativelane.Unknown {
		t.Fatalf("expected unknown successor lane held in lanes.json, got ok=%v lane=%+v", ok, unk)
	}
}

func TestStudioWorkReserveBurnSuggestionBanner(t *testing.T) {
	if ok, _ := studioCheckpointSuggestion(0, "at_reserve", ""); ok {
		t.Fatal("reservePercent=0 must never suggest checkpoint")
	}
	if ok, _ := studioCheckpointSuggestion(20, "ok", ""); ok {
		t.Fatal("reserveStatus=ok must not suggest checkpoint")
	}
	if ok, _ := studioCheckpointSuggestion(20, "at_reserve", "refused"); ok {
		t.Fatal("refused lane must not suggest checkpoint")
	}
	if ok, reason := studioCheckpointSuggestion(20, "at_reserve", ""); !ok || !strings.Contains(reason, "20%") {
		t.Fatalf("expected suggestion banner at reserve, got ok=%v reason=%q", ok, reason)
	}

	h, sess, key, laneID, stateDir, accountsDir := setupStudioCheckpointPanel(t, true, nativelane.Lane{
		ID:      "reserve-lane",
		Route:   "codex-a",
		State:   nativelane.Settled,
		Adapter: "codex",
	})
	if err := os.MkdirAll(accountsDir, 0o700); err != nil {
		t.Fatal(err)
	}
	acctDir := filepath.Join(t.TempDir(), "codex-a")
	if err := os.MkdirAll(acctDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cliStub := filepath.Join(t.TempDir(), "codex")
	if err := os.WriteFile(cliStub, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := os.Environ()
	var entry accounts.Entry
	if err := accounts.Update(accountsDir, func(f *accounts.File) error {
		entry = accounts.NewEntry(*f, accounts.Entry{
			Label:     "Example A",
			Provider:  "codex",
			Mode:      "explicit_directory",
			Directory: acctDir,
			CLI:       cliStub,
			Workdir:   acctDir,
		}, "person", dockNow, env)
		entry.Context = accounts.Context(*f, entry, env)
		f.Entries = append(f.Entries, entry)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := accounts.SetReserve(accountsDir, entry.ID, 20, true, accounts.ReserveChanger{By: "person", Caller: "person", Via: "panel"}, dockNow); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	resetAt := now.Add(3 * time.Hour)
	cat, err := accounts.Load(accountsDir)
	if err != nil {
		t.Fatal(err)
	}
	bound, ok := accounts.Bound(cat, entry, env)
	if !ok {
		t.Fatal("accounts.Bound returned false")
	}
	if err := accounts.PublishQuota(accountsDir, entry, bound, accounts.QuotaAttempt{
		At: now,
		Windows: []accounts.QuotaWindow{
			{Name: "primary", UsedPercent: 85, ResetsAt: &resetAt},
		},
	}, env, func() error { return nil }); err != nil {
		t.Fatal(err)
	}
	h.studio.reader.forget()

	base := "api/v2/work/" + key + "/lanes/" + laneID
	wLane := studioLocalRequest(h, sess, http.MethodGet, base, nil)
	if wLane.Code != http.StatusOK {
		t.Fatalf("get lane: %d %s", wLane.Code, wLane.Body.String())
	}
	var laneDoc studioLaneDoc
	if err := json.Unmarshal(wLane.Body.Bytes(), &laneDoc); err != nil || laneDoc.Checkpoint == nil {
		t.Fatalf("lane doc: %v %s", err, wLane.Body.String())
	}
	if !laneDoc.Checkpoint.SuggestCheckpoint || laneDoc.Checkpoint.ReserveStatus != "at_reserve" || laneDoc.Checkpoint.ReservePercent != 20 {
		t.Fatalf("expected reserve-burn suggestion banner in lane doc, got %+v", laneDoc.Checkpoint)
	}

	wDiff := studioLocalRequest(h, sess, http.MethodGet, base+"/diff", nil)
	if wDiff.Code != http.StatusOK {
		t.Fatalf("get diff: %d %s", wDiff.Code, wDiff.Body.String())
	}
	var diffDoc studioLaneDiffDoc
	if err := json.Unmarshal(wDiff.Body.Bytes(), &diffDoc); err != nil {
		t.Fatalf("diff doc: %v %s", err, wDiff.Body.String())
	}
	if !diffDoc.Header.SuggestCheckpoint || diffDoc.Header.ReserveStatus != "at_reserve" || !strings.Contains(diffDoc.Header.SuggestReason, "20%") {
		t.Fatalf("expected reserve-burn suggestion banner in diff header, got %+v", diffDoc.Header)
	}

	chkStore := workcheckpoint.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	if recs, err := chkStore.ReadAll(); err != nil || len(recs) != 0 {
		t.Fatalf("reserve-burn banner must never auto-checkpoint, got err=%v len=%d", err, len(recs))
	}
	if remote.NeedFor("work-checkpoint") != remote.NeedPasskey {
		t.Fatal("work-checkpoint must require remote passkey step-up")
	}
	_ = remotetest.New
}
