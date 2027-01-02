package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/looptender/looptender/internal/ask"
)

func TestStudioAskKeepsTheOutcomeOfAPreparedChange(t *testing.T) {
	w, _, _, _, _, _ := setupStudioAccountsFixture(t, true, true)
	stub := &studioAskScriptStub{}
	attachStudioAskStub(t, &w, true, stub)
	info := studioAskInfoOf(t, w)
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	stub.text = fmt.Sprintf(`{"parts":[{"t":"Ready to pause."}],"cites":[],"prepare":{"kind":"loop","action":"pause","key":%q}}`, snap.Loops[0].Key)
	rec := w.request(http.MethodPost, studioAskPath, fmt.Sprintf(`{"question":"pause the loop %s"}`, snap.Loops[0].Key), withForm(info.Form))
	var started struct{ Conversation, Exchange string }
	if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &started) != nil {
		t.Fatalf("ask: %d %s", rec.Code, rec.Body)
	}
	w.h.studio.ask.svc.Wait(started.Conversation)
	path := studioAskPrefix + started.Conversation + "/outcome"
	body := func(exchange, outcome string) string {
		return fmt.Sprintf(`{"exchange":%q,"outcome":%q}`, exchange, outcome)
	}
	prepared := func() *ask.PreparedOutcome {
		t.Helper()
		var conv ask.Conversation
		rec := w.request(http.MethodGet, studioAskPrefix+started.Conversation, "", nil)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &conv) != nil || len(conv.Exchanges) != 1 {
			t.Fatalf("conversation: %d %s", rec.Code, rec.Body)
		}
		return conv.Exchanges[0].Prepared
	}

	refused := []struct {
		name, path, body, form string
		want                   int
	}{
		{"no form value", path, body(started.Exchange, ask.PreparedConfirmed), "", http.StatusForbidden},
		{"another form value", path, body(started.Exchange, ask.PreparedConfirmed), "example-form", http.StatusForbidden},
		{"an outcome that is not listed", path, body(started.Exchange, "done"), info.Form, http.StatusBadRequest},
		{"a sentence as the outcome", path, body(started.Exchange, "Paused by a person"), info.Form, http.StatusBadRequest},
		{"an unknown field", path, `{"exchange":"` + started.Exchange + `","outcome":"confirmed","text":"example"}`, info.Form, http.StatusBadRequest},
		{"an unknown answer", path, body("0000000000000000", ask.PreparedConfirmed), info.Form, http.StatusNotFound},
		{"an unknown conversation", studioAskPrefix + "0000000000000000/outcome", body(started.Exchange, ask.PreparedConfirmed), info.Form, http.StatusNotFound},
	}
	for _, tc := range refused {
		if rec := w.request(http.MethodPost, tc.path, tc.body, withForm(tc.form)); rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", tc.name, rec.Code, rec.Body, tc.want)
		}
	}
	if got := prepared(); got != nil {
		t.Fatalf("a refused request stored an outcome: %+v", got)
	}

	agent, _ := studioAskWorld(t, false)
	agentInfo := studioAskInfoOf(t, agent)
	if rec := agent.request(http.MethodPost, path, body(started.Exchange, ask.PreparedConfirmed), withForm(agentInfo.Form)); rec.Code != http.StatusForbidden {
		t.Fatalf("a session no person opened: %d %s, want 403", rec.Code, rec.Body)
	}

	if rec := w.request(http.MethodPost, path, body(started.Exchange, ask.PreparedConfirmed), withForm(info.Form)); rec.Code != http.StatusOK {
		t.Fatalf("a person's session: %d %s", rec.Code, rec.Body)
	}
	if got := prepared(); got == nil || got.Outcome != ask.PreparedConfirmed || !got.At.Equal(dockNow) {
		t.Fatalf("stored outcome: %+v", got)
	}
}
