package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/worklog"
)

func requireHandoffOffered(t *testing.T, code int, page string) {
	t.Helper()
	if code != http.StatusOK || !strings.Contains(page, "Checkpoint &amp; handoff") {
		t.Fatalf("lane page: %d %s", code, page)
	}
	if !strings.Contains(page, `data-at-boundary="true"`) || strings.Contains(page, "Checkpoint metadata is not available") {
		t.Fatal("the lane page does not offer a checkpoint at a clean turn boundary")
	}
}

func TestStudioLanePageOffersTheCheckpoint(t *testing.T) {
	env, _ := newSuccessorAskEnv(t, "claude-opus-5-6", "high")
	env.handler.studio.mount(env.handler)
	host := "127.0.0.1:47777"
	r := httptest.NewRequest(http.MethodGet, "http://"+host+env.handler.state.pagePath()+"studio/work?loop="+env.parentKey+"&lane=example-source", nil)
	r.Host = host
	r.AddCookie(&http.Cookie{Name: panelCookieName, Value: env.session})
	w := httptest.NewRecorder()
	env.handler.ServeHTTP(w, r)
	requireHandoffOffered(t, w.Code, w.Body.String())
}

func TestRemoteLanePageOffersTheCheckpoint(t *testing.T) {
	h, key, laneID, stateDir, _ := setupRemoteWorkHarness(t)
	store := worklog.NewStore(nativelane.LaneDir(stateDir, laneID), time.Now)
	for _, event := range []worklog.Event{
		{Provider: "acp", Kind: worklog.KindPermissionResolved, RequestID: "perm-remote-1", Decision: worklog.DecisionDeny},
		{Provider: "acp", Kind: worklog.KindTurnEnded, StopReason: "end_turn"},
	} {
		if _, err := store.Append(event); err != nil {
			t.Fatal(err)
		}
	}
	w := h.do(http.MethodGet, "/studio/work?loop="+key+"&lane="+laneID, nil, nil)
	requireHandoffOffered(t, w.Code, w.Body.String())
	for _, withheld := range []string{"/private/example", "lt/acp-remote", "acp-a"} {
		if strings.Contains(w.Body.String(), withheld) {
			t.Errorf("the remote lane page carries %q", withheld)
		}
	}
}
