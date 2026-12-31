package main

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"testing"

	"github.com/looptender/looptender/internal/ask"
)

func TestStudioAskPassesOnTheTicksAPersonChanged(t *testing.T) {
	w, _ := studioAskWorld(t, true)
	stub := &studioAskScriptStub{text: `{"parts":[],"cites":[],"setup":{"setup":"fallbacks","coordinators":{"which":"active"},"steps":[{"model":"opus 5.6"}]}}`}
	attachStudioAskStub(t, &w, true, stub)
	var got []string
	w.h.studio.ask.svc.WithSetup(func(_ context.Context, form ask.SetupForm) (ask.Setup, error) {
		got = form.Ticked
		return ask.Setup{}, nil
	})
	form := studioAskInfoOf(t, w).Form
	conv := ""
	for _, tc := range []struct {
		body map[string]any
		want []string
	}{
		{map[string]any{"question": "active ones go to opus 5.6"}, nil},
		{map[string]any{"question": "the same again", "ticked": []string{"example-key"}}, []string{"example-key"}},
		{map[string]any{"question": "the same again", "ticked": []string{}}, []string{}},
		{map[string]any{"question": "the same again"}, nil},
	} {
		tc.body["conversation"] = conv
		raw, _ := json.Marshal(tc.body)
		rec := w.request(http.MethodPost, studioAskPath, string(raw), func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var started struct{ Conversation string }
		if rec.Code != http.StatusAccepted || json.Unmarshal(rec.Body.Bytes(), &started) != nil {
			t.Fatalf("%s: %d %s", raw, rec.Code, rec.Body)
		}
		conv = started.Conversation
		w.h.studio.ask.svc.Wait(conv)
		if !slices.Equal(got, tc.want) || (got == nil) != (tc.want == nil) {
			t.Fatalf("%s: ticked = %#v, want %#v", raw, got, tc.want)
		}
	}
}
