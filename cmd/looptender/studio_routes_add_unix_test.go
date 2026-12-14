//go:build unix

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func studioLoopAddRequest(t *testing.T, w panelAddWorld, body string, prepare bool) studioRouteActionRequest {
	t.Helper()
	req, ok := decodeStudioRouteRequest(bytes.NewReader([]byte(body)), prepare)
	if !ok {
		t.Fatalf("decode %s", body)
	}
	return req
}

func TestStudioRoutesAddToLoopOwnList(t *testing.T) {
	for _, existing := range []bool{false, true} {
		t.Run(map[bool]string{false: "new_list", true: "existing_list"}[existing], func(t *testing.T) {
			w := newPanelAddWorld(t, "claude-code", "explicit_directory", existing)
			f, err := accounts.Load(w.c.routeCatalog)
			if err != nil {
				t.Fatal(err)
			}
			handle := f.Handle(w.a.ID)
			body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, handle)
			reply, status := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
			if status != http.StatusOK || reply.Preview == nil || reply.Preview.Form == "" {
				t.Fatalf("prepare = %d %+v", status, reply.Result)
			}
			before := w.f.files(t)
			confirm := studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false)
			if out, _ := w.c.confirmStudioRoute("another-page", confirm, reply.Preview.Form); out.Result == nil || out.Result.Outcome != "review_again" || w.f.files(t) != before {
				t.Fatalf("another session confirmed: %+v", out.Result)
			}
			reply, _ = w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
			out, _ := w.c.confirmStudioRoute("page", confirm, reply.Preview.Form)
			if out.Result == nil || out.Result.Outcome != "done" {
				t.Fatalf("confirm = %+v", out.Result)
			}
			cfg := loadFixture(t, w.f.cfg)
			if cfg.FallbackSet == nil {
				t.Fatal("no fallbacks after add")
			}
			last := cfg.FallbackSet.Candidates[len(cfg.FallbackSet.Candidates)-1]
			if last.Claude == nil || last.Claude.Model != "example-added-model" || last.Group != "pool-added" {
				t.Fatalf("added candidate = %+v", last)
			}
		})
	}
}

func TestStudioRoutesAddToLoopRefusedForAgentCaller(t *testing.T) {
	w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
	f, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	w.c.caller = "thr_example_agent"
	before, err := os.ReadFile(w.f.cfg)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("agent caller prepared an add: %+v", reply)
	}
	after, _ := os.ReadFile(w.f.cfg)
	if string(after) != string(before) {
		t.Fatal("configuration changed")
	}
	standard := `{"action":"add","account":"` + f.Handle(w.a.ID) + `","model":"m","limit":"grp-x","behavior":"headless"}`
	if reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, standard, true)); reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("agent caller prepared a standard add: %+v", reply)
	}
}
