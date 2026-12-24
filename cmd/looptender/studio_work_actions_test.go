package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/testpath"
	"github.com/looptender/looptender/internal/worklog"
)

func setupStudioWorkTestPanel(t *testing.T, person bool) (*panelHandler, string, string, string, string) {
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
	laneID := "acp-lane"
	writeStudioLanes(t, entry.StateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      entry.Loop,
		Route:     "acp-a",
		Adapter:   "acp",
		Backend:   nativelane.BackendHeadless,
		Repo:      testpath.Abs("/private/example/app"),
		Base:      "origin/main",
		Branch:    "lt/acp-lane",
		Worktree:  "/private/example/wt",
		SpawnedAt: dockNow.Add(-15 * time.Minute),
		State:     nativelane.Running,
	}})

	store := worklog.NewStore(nativelane.LaneDir(entry.StateDir, laneID), func() time.Time { return dockNow })
	if _, err := store.Append(worklog.Event{
		Provider: "acp",
		Kind:     worklog.KindAssistantMessage,
		Text:     "Ready to run tests.",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Append(worklog.Event{
		Provider:   "acp",
		Kind:       worklog.KindPermissionRequested,
		RequestID:  "perm-1",
		ToolCallID: "tc-1",
		ToolName:   "Run tests",
		ToolKind:   "execute",
		Summary:    "execute: go test ./...",
		Risk:       worklog.RiskElevated,
		Options: []worklog.PermissionOption{
			{ID: "allow_once", Name: "Allow once", Kind: "allow_once"},
			{ID: "reject_once", Name: "Reject", Kind: "reject_once"},
		},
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
	reader := &dockReader{ctx: context.Background(), directory: registryDir, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, query: inspectDaemon}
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
	return h, sess, key, laneID, entry.StateDir
}

func studioLocalRequest(h *panelHandler, sess, method, subPath string, body any) *httptest.ResponseRecorder {
	var rd *bytes.Reader
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
		rd = bytes.NewReader(raw)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, "http://127.0.0.1:47612"+h.state.pagePath()+subPath, rd)
	req.Host = "127.0.0.1:47612"
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	if method == http.MethodPost {
		req.ContentLength = int64(len(raw))
		req.Header.Set("Origin", "http://127.0.0.1:47612")
		req.Header.Set("Sec-Fetch-Site", "same-origin")
		req.Header.Set("Sec-Fetch-Dest", "empty")
		req.Header.Set("Sec-Fetch-Mode", "cors")
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set(panelFormHeader, h.changes.prepareValue(sess))
	}
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	return w
}

func TestStudioWorkEventsReadStreamAndExcludedFromSnapshot(t *testing.T) {
	h, sess, key, laneID, _ := setupStudioWorkTestPanel(t, true)

	for _, path := range []string{studioSnapshotPath, studioSnapshotPath + "?identifiers=1"} {
		snap := studioLocalRequest(h, sess, http.MethodGet, path, nil)
		if snap.Code != http.StatusOK {
			t.Fatalf("%s returned %d", path, snap.Code)
		}
		if strings.Contains(snap.Body.String(), "Ready to run tests.") || strings.Contains(snap.Body.String(), "perm-1") {
			t.Fatalf("%s leaked event log contents", path)
		}
	}

	evResp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/events", nil)
	if evResp.Code != http.StatusOK {
		t.Fatalf("events %d: %s", evResp.Code, evResp.Body.String())
	}
	studioValidateServed(t, "laneEventsDoc", evResp.Body.Bytes())
	var doc studioLaneEventsDoc
	if err := json.Unmarshal(evResp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.EventsVersion != worklog.Version || len(doc.Events) != 2 || doc.Events[0].Text != "Ready to run tests." || len(doc.Pending) != 1 || doc.Pending[0].RequestID != "perm-1" {
		t.Fatalf("events doc: %+v", doc)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47612"+h.state.pagePath()+"api/v2/work/"+key+"/lanes/"+laneID+"/events/stream", nil).WithContext(ctx)
	req.Host = "127.0.0.1:47612"
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()
	time.Sleep(50 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(w.Body.String(), "event: worklog") || !strings.Contains(w.Body.String(), "Ready to run tests.") {
		t.Fatalf("stream output: %s", w.Body.String())
	}
}

func TestStudioWorkLocalPersonGuardAndPrepareConfirm(t *testing.T) {
	hNonPerson, sessNonPerson, key, laneID, _ := setupStudioWorkTestPanel(t, false)
	for _, req := range []studioWorkPrepareRequest{
		{Action: worklog.ActionApprove, RequestID: "perm-1", OptionID: "allow_once"},
		{Action: worklog.ActionReply, Text: "keep going"},
		{Action: worklog.ActionQueue, Text: "next step"},
	} {
		w := studioLocalRequest(hNonPerson, sessNonPerson, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", req)
		if w.Code != http.StatusForbidden {
			t.Fatalf("non-person %s expected 403, got %d: %s", req.Action, w.Code, w.Body.String())
		}
	}
	wDeny := studioLocalRequest(hNonPerson, sessNonPerson, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", studioWorkPrepareRequest{Action: worklog.ActionDeny, RequestID: "perm-1"})
	if wDeny.Code != http.StatusOK {
		t.Fatalf("non-person deny prepare expected 200, got %d: %s", wDeny.Code, wDeny.Body.String())
	}

	h, sess, key, laneID, stateDir := setupStudioWorkTestPanel(t, true)
	wPrep := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", studioWorkPrepareRequest{
		Action:    worklog.ActionApprove,
		RequestID: "perm-1",
		OptionID:  "allow_once",
	})
	if wPrep.Code != http.StatusOK {
		t.Fatalf("person approve prepare: %d %s", wPrep.Code, wPrep.Body.String())
	}
	var prepReply studioWorkActionReply
	if err := json.Unmarshal(wPrep.Body.Bytes(), &prepReply); err != nil || prepReply.Preview == nil || !prepReply.Preview.Elevated {
		t.Fatalf("approve preview: %v %+v", err, prepReply)
	}
	wConf := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/confirm", studioWorkConfirmRequest{
		Action: worklog.ActionApprove,
		Form:   prepReply.Form,
	})
	if wConf.Code != http.StatusOK {
		t.Fatalf("person approve confirm: %d %s", wConf.Code, wConf.Body.String())
	}
	var confReply studioWorkActionReply
	if err := json.Unmarshal(wConf.Body.Bytes(), &confReply); err != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
		t.Fatalf("approve confirm reply: %v %s", err, wConf.Body.String())
	}

	wReplay := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/confirm", studioWorkConfirmRequest{
		Action: worklog.ActionApprove,
		Form:   prepReply.Form,
	})
	var replayReply studioWorkActionReply
	if json.Unmarshal(wReplay.Body.Bytes(), &replayReply) != nil || replayReply.Result == nil || replayReply.Result.Outcome != "review_again" {
		t.Fatalf("replay should be refused: %s", wReplay.Body.String())
	}

	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	page, err := store.Read(0, 20)
	if err != nil || len(page.Pending) != 0 {
		t.Fatalf("pending after approve: err=%v pending=%+v", err, page.Pending)
	}
}

func TestStudioWorkEventsStreamDrainsMoreThanDefaultPageLimitAndNoEmptySpam(t *testing.T) {
	h, sess, key, laneID, stateDir := setupStudioWorkTestPanel(t, true)
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	batch := make([]worklog.Event, 248)
	for i := range batch {
		batch[i] = worklog.Event{
			Provider: "acp",
			Kind:     worklog.KindAssistantDelta,
			Text:     "chunk",
		}
	}
	if _, err := store.AppendBatch(batch); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47612"+h.state.pagePath()+"api/v2/work/"+key+"/lanes/"+laneID+"/events/stream", nil).WithContext(ctx)
	req.Host = "127.0.0.1:47612"
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()
	time.Sleep(150 * time.Millisecond)
	cancel()
	<-done

	var seqs []int64
	for _, line := range strings.Split(w.Body.String(), "\n") {
		raw, ok := strings.CutPrefix(line, "data: ")
		if !ok {
			continue
		}
		var doc studioLaneEventsDoc
		if err := json.Unmarshal([]byte(raw), &doc); err != nil {
			t.Fatalf("decode stream data: %v", err)
		}
		for _, ev := range doc.Events {
			seqs = append(seqs, ev.Seq)
		}
	}
	if len(seqs) != 250 {
		t.Fatalf("expected all 250 streamed events without skipping, got %d", len(seqs))
	}
	for i, seq := range seqs {
		if seq != int64(i+1) {
			t.Fatalf("expected seq %d at index %d, got %d", i+1, i, seq)
		}
	}

	emptyLane := "empty-lane"
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        emptyLane,
		Loop:      "example",
		Route:     "acp-a",
		Adapter:   "acp",
		Backend:   nativelane.BackendHeadless,
		SpawnedAt: dockNow,
		State:     nativelane.Running,
	}})
	ctx2, cancel2 := context.WithCancel(context.Background())
	req2 := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47612"+h.state.pagePath()+"api/v2/work/"+key+"/lanes/"+emptyLane+"/events/stream", nil).WithContext(ctx2)
	req2.Host = "127.0.0.1:47612"
	req2.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	w2 := httptest.NewRecorder()
	done2 := make(chan struct{})
	go func() {
		defer close(done2)
		h.ServeHTTP(w2, req2)
	}()
	time.Sleep(700 * time.Millisecond)
	cancel2()
	<-done2
	if count := strings.Count(w2.Body.String(), "event: worklog"); count != 1 {
		t.Fatalf("empty lane should emit exactly 1 initial event frame, got %d", count)
	}
}

func TestStudioWorkCodexLaneStreamAndActions(t *testing.T) {
	h, sess, key, _, stateDir := setupStudioWorkTestPanel(t, true)
	laneID := "codex-lane"
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      "example",
		Route:     "codex-a",
		Adapter:   "codex",
		Backend:   nativelane.BackendHeadless,
		Repo:      testpath.Abs("/private/example/app"),
		Base:      "origin/main",
		Branch:    "lt/codex-lane",
		Worktree:  "/private/example/wt-codex",
		SpawnedAt: dockNow.Add(-10 * time.Minute),
		State:     nativelane.Running,
	}})

	codexStream := strings.Join([]string{
		`{"type":"thread.started","thread_id":"thr_example_codex"}`,
		`{"type":"turn.started","turn_id":"turn_c1"}`,
		`{"type":"item.completed","turn_id":"turn_c1","item":{"id":"m1","type":"agent_message","text":"Running codex checks."}}`,
		`{"type":"item.started","turn_id":"turn_c1","item":{"id":"c1","type":"command_execution","command":"go test ./internal/worklog","status":"in_progress"}}`,
		`{"type":"item.completed","turn_id":"turn_c1","item":{"id":"c1","type":"command_execution","command":"go test ./internal/worklog","aggregated_output":"ok","exit_code":0,"status":"completed"}}`,
		`{"type":"exec_approval_request","turn_id":"turn_c1","request_id":"codex-ap-1","call_id":"c2","command":["git","status"],"reason":"inspect tree"}`,
		`{"type":"future.codex.frame","note":"unrecognised"}`,
	}, "\n") + "\n"

	decoded, err := worklog.DecodeStream(worklog.Lookup("codex"), strings.NewReader(codexStream), func() time.Time { return dockNow })
	if err != nil {
		t.Fatalf("DecodeStream codex: %v", err)
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	if _, err := store.AppendBatch(decoded); err != nil {
		t.Fatalf("AppendBatch codex: %v", err)
	}

	snap := studioLocalRequest(h, sess, http.MethodGet, studioSnapshotPath, nil)
	if snap.Code != http.StatusOK {
		t.Fatalf("snapshot %d: %s", snap.Code, snap.Body.String())
	}
	if strings.Contains(snap.Body.String(), "Running codex checks.") || strings.Contains(snap.Body.String(), "codex-ap-1") {
		t.Fatalf("snapshot leaked codex event log contents: %s", snap.Body.String())
	}

	evResp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/events", nil)
	if evResp.Code != http.StatusOK {
		t.Fatalf("codex events %d: %s", evResp.Code, evResp.Body.String())
	}
	var doc studioLaneEventsDoc
	if err := json.Unmarshal(evResp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 6 || len(doc.Pending) != 1 || doc.Pending[0].RequestID != "codex-ap-1" || doc.Pending[0].Risk != worklog.RiskElevated {
		t.Fatalf("codex events doc: %+v", doc)
	}
	if doc.Events[5].Kind != worklog.KindRawFallback {
		t.Fatalf("expected raw.fallback for unknown codex frame, got %+v", doc.Events[5])
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47612"+h.state.pagePath()+"api/v2/work/"+key+"/lanes/"+laneID+"/events/stream", nil).WithContext(ctx)
	req.Host = "127.0.0.1:47612"
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(w.Body.String(), "event: worklog") || !strings.Contains(w.Body.String(), "Running codex checks.") || !strings.Contains(w.Body.String(), "codex-ap-1") {
		t.Fatalf("codex stream output: %s", w.Body.String())
	}

	for _, action := range []studioWorkPrepareRequest{
		{Action: worklog.ActionApprove, RequestID: "codex-ap-1", OptionID: "approve"},
		{Action: worklog.ActionReply, Text: "Proceed with tests."},
		{Action: worklog.ActionQueue, Text: "Then check formatting."},
		{Action: worklog.ActionInterrupt},
	} {
		wPrep := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", action)
		if wPrep.Code != http.StatusOK {
			t.Fatalf("codex %s prepare %d: %s", action.Action, wPrep.Code, wPrep.Body.String())
		}
		var prepReply studioWorkActionReply
		if err := json.Unmarshal(wPrep.Body.Bytes(), &prepReply); err != nil || prepReply.Form == "" {
			t.Fatalf("codex %s prepare decode: %v %s", action.Action, err, wPrep.Body.String())
		}
		wConf := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/confirm", studioWorkConfirmRequest{
			Action: action.Action,
			Form:   prepReply.Form,
		})
		if wConf.Code != http.StatusOK {
			t.Fatalf("codex %s confirm %d: %s", action.Action, wConf.Code, wConf.Body.String())
		}
		var confReply studioWorkActionReply
		if err := json.Unmarshal(wConf.Body.Bytes(), &confReply); err != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
			t.Fatalf("codex %s confirm reply: %v %s", action.Action, err, wConf.Body.String())
		}
	}

	page, err := store.Read(0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Pending) != 0 {
		t.Fatalf("expected 0 pending after codex approval, got %+v", page.Pending)
	}
	if len(page.Events) != 10 {
		t.Fatalf("expected 10 total events (6 decoded + 4 actions), got %d", len(page.Events))
	}
	for _, ev := range page.Events[6:] {
		if ev.Provider != "codex" {
			t.Errorf("recorded action event provider = %q, want codex", ev.Provider)
		}
	}
}

func TestStudioWorkGrokBuildLaneStreamAndActions(t *testing.T) {
	h, sess, key, _, stateDir := setupStudioWorkTestPanel(t, true)
	laneID := "grok-build-lane"
	writeStudioLanes(t, stateDir, []nativelane.Lane{{
		ID:        laneID,
		Loop:      "example",
		Route:     "grok-a",
		Adapter:   "cursor",
		Backend:   nativelane.BackendHeadless,
		Repo:      testpath.Abs("/private/example/app"),
		Base:      "origin/main",
		Branch:    "lt/grok-build-lane",
		Worktree:  "/private/example/wt-grok",
		SpawnedAt: dockNow.Add(-10 * time.Minute),
		State:     nativelane.Running,
	}})

	grokStream := strings.Join([]string{
		`{"type":"system","subtype":"init","session_id":"00000000-0000-4000-8000-0000000000g2"}`,
		`{"type":"thinking","subtype":"delta","session_id":"00000000-0000-4000-8000-0000000000g2","text":"planning"}`,
		`{"type":"assistant","session_id":"00000000-0000-4000-8000-0000000000g2","message":{"role":"assistant","content":[{"type":"text","text":"Running grok build checks."}]}}`,
		`{"type":"tool_call","subtype":"started","call_id":"gc-1","session_id":"00000000-0000-4000-8000-0000000000g2","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"}}}}`,
		`{"type":"tool_call","subtype":"completed","call_id":"gc-1","session_id":"00000000-0000-4000-8000-0000000000g2","tool_call":{"shellToolCall":{"args":{"command":"go test ./internal/worklog"},"result":{"success":{"stdout":"ok\n","exitCode":0}}}}}`,
		`{"type":"permission_request","session_id":"00000000-0000-4000-8000-0000000000g2","request_id":"grok-ap-1","call_id":"gc-2","tool_name":"shell","command":["git","status"],"reason":"inspect tree"}`,
		`{"type":"future.grok.frame","note":"unrecognised"}`,
	}, "\n") + "\n"

	decoded, err := worklog.DecodeStream(worklog.Lookup("cursor"), strings.NewReader(grokStream), func() time.Time { return dockNow })
	if err != nil {
		t.Fatalf("DecodeStream grok-build: %v", err)
	}
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	if _, err := store.AppendBatch(decoded); err != nil {
		t.Fatalf("AppendBatch grok-build: %v", err)
	}

	snap := studioLocalRequest(h, sess, http.MethodGet, studioSnapshotPath, nil)
	if snap.Code != http.StatusOK {
		t.Fatalf("snapshot %d: %s", snap.Code, snap.Body.String())
	}
	if strings.Contains(snap.Body.String(), "Running grok build checks.") || strings.Contains(snap.Body.String(), "grok-ap-1") {
		t.Fatalf("snapshot leaked grok build event log contents: %s", snap.Body.String())
	}

	evResp := studioLocalRequest(h, sess, http.MethodGet, "api/v2/work/"+key+"/lanes/"+laneID+"/events", nil)
	if evResp.Code != http.StatusOK {
		t.Fatalf("grok build events %d: %s", evResp.Code, evResp.Body.String())
	}
	var doc studioLaneEventsDoc
	if err := json.Unmarshal(evResp.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Events) != 6 || len(doc.Pending) != 1 || doc.Pending[0].RequestID != "grok-ap-1" || doc.Pending[0].Risk != worklog.RiskElevated {
		t.Fatalf("grok build events doc: %+v", doc)
	}
	if doc.Events[5].Kind != worklog.KindRawFallback {
		t.Fatalf("expected raw.fallback for unknown grok build frame, got %+v", doc.Events[5])
	}

	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(http.MethodGet, "http://127.0.0.1:47612"+h.state.pagePath()+"api/v2/work/"+key+"/lanes/"+laneID+"/events/stream", nil).WithContext(ctx)
	req.Host = "127.0.0.1:47612"
	req.AddCookie(&http.Cookie{Name: panelCookieName, Value: sess})
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		h.ServeHTTP(w, req)
	}()
	time.Sleep(60 * time.Millisecond)
	cancel()
	<-done
	if !strings.Contains(w.Body.String(), "event: worklog") || !strings.Contains(w.Body.String(), "Running grok build checks.") || !strings.Contains(w.Body.String(), "grok-ap-1") {
		t.Fatalf("grok build stream output: %s", w.Body.String())
	}

	for _, action := range []studioWorkPrepareRequest{
		{Action: worklog.ActionApprove, RequestID: "grok-ap-1", OptionID: "approve"},
		{Action: worklog.ActionReply, Text: "Proceed with tests."},
		{Action: worklog.ActionQueue, Text: "Then check formatting."},
		{Action: worklog.ActionInterrupt},
	} {
		wPrep := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", action)
		if wPrep.Code != http.StatusOK {
			t.Fatalf("grok build %s prepare %d: %s", action.Action, wPrep.Code, wPrep.Body.String())
		}
		var prepReply studioWorkActionReply
		if err := json.Unmarshal(wPrep.Body.Bytes(), &prepReply); err != nil || prepReply.Form == "" {
			t.Fatalf("grok build %s prepare decode: %v %s", action.Action, err, wPrep.Body.String())
		}
		wConf := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/confirm", studioWorkConfirmRequest{
			Action: action.Action,
			Form:   prepReply.Form,
		})
		if wConf.Code != http.StatusOK {
			t.Fatalf("grok build %s confirm %d: %s", action.Action, wConf.Code, wConf.Body.String())
		}
		var confReply studioWorkActionReply
		if err := json.Unmarshal(wConf.Body.Bytes(), &confReply); err != nil || confReply.Result == nil || confReply.Result.Outcome != "done" {
			t.Fatalf("grok build %s confirm reply: %v %s", action.Action, err, wConf.Body.String())
		}
	}

	page, err := store.Read(0, 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Pending) != 0 {
		t.Fatalf("expected 0 pending after grok build approval, got %+v", page.Pending)
	}
	if len(page.Events) != 10 {
		t.Fatalf("expected 10 total events (6 decoded + 4 actions), got %d", len(page.Events))
	}
	for _, ev := range page.Events[6:] {
		if ev.Provider != "cursor" {
			t.Errorf("recorded action event provider = %q, want cursor", ev.Provider)
		}
	}
}

func TestStudioWorkRefusesActionsForALaneWithNoTranscript(t *testing.T) {
	h, sess, key, laneID, stateDir := setupStudioWorkTestPanel(t, true)
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), func() time.Time { return dockNow })
	wPrep := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", studioWorkPrepareRequest{Action: worklog.ActionReply, Text: "keep going"})
	var prepReply studioWorkActionReply
	if wPrep.Code != http.StatusOK || json.Unmarshal(wPrep.Body.Bytes(), &prepReply) != nil || prepReply.Form == "" {
		t.Fatalf("reply prepare with a transcript: %d %s", wPrep.Code, wPrep.Body.String())
	}
	if err := os.Remove(store.Path()); err != nil {
		t.Fatal(err)
	}
	for _, req := range []studioWorkPrepareRequest{
		{Action: worklog.ActionReply, Text: "keep going"},
		{Action: worklog.ActionQueue, Text: "next step"},
		{Action: worklog.ActionInterrupt},
		{Action: worklog.ActionDeny, RequestID: "perm-1"},
	} {
		w := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/prepare", req)
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "no recorded transcript") {
			t.Errorf("%s without a transcript: %d %s", req.Action, w.Code, w.Body.String())
		}
	}
	wConf := studioLocalRequest(h, sess, http.MethodPost, "api/v2/work/"+key+"/lanes/"+laneID+"/confirm", studioWorkConfirmRequest{Action: worklog.ActionReply, Form: prepReply.Form})
	if wConf.Code != http.StatusInternalServerError || !strings.Contains(wConf.Body.String(), "no recorded transcript") {
		t.Errorf("confirm after the transcript went: %d %s", wConf.Code, wConf.Body.String())
	}
	for _, name := range []string{store.Path(), store.ActionsPath()} {
		if _, err := os.Lstat(name); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("%s written: %v", name, err)
		}
	}
}
