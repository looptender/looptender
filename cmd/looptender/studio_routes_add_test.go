package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
)

func studioRoutesInfoForm(t *testing.T, fx studioRoutesFixture) string {
	t.Helper()
	rec := fx.w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &info) != nil || info.Form == "" {
		t.Fatalf("info: %d %s", rec.Code, rec.Body.String())
	}
	return info.Form
}

func studioRoutesDoc(t *testing.T, fx studioRoutesFixture) studioRoutes {
	t.Helper()
	rec := fx.w.request(http.MethodGet, studioRoutesPath, "", nil)
	var doc studioRoutes
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &doc) != nil {
		t.Fatalf("routes: %d %s", rec.Code, rec.Body.String())
	}
	return doc
}

func studioRoutesHandle(t *testing.T, fx studioRoutesFixture, provider string) string {
	t.Helper()
	f, err := accounts.Load(fx.acctDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Entries {
		if e.Provider == provider {
			return f.Handle(e.ID)
		}
	}
	t.Fatalf("no %s account", provider)
	return ""
}

func studioRoutesPost(fx studioRoutesFixture, step, body, form string) (int, panelChangeReply, string) {
	rec := fx.w.request(http.MethodPost, studioRoutesPrefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	_ = json.Unmarshal(rec.Body.Bytes(), &reply)
	return rec.Code, reply, rec.Body.String()
}

func TestStudioRoutesAddAccountsAndLoopAddReasons(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	doc := studioRoutesDoc(t, fx)
	if len(doc.AddAccounts) != 2 {
		t.Fatalf("addAccounts = %+v", doc.AddAccounts)
	}
	for _, a := range doc.AddAccounts {
		if a.Account == "" || strings.Contains(a.Account, fx.acctClaudeID) || a.Selection != "explicit_directory" || !slices.Equal(a.Enter, []string{config.EnterHeadless}) {
			t.Fatalf("add account %+v", a)
		}
	}
	if !slices.Contains(doc.Standard.Can, "add") {
		t.Fatalf("standard can = %v", doc.Standard.Can)
	}
	reasons := map[string]string{}
	for _, l := range doc.Loops {
		reasons[l.Key] = l.AddReason
		if slices.Contains(l.Can, "add") {
			t.Fatalf("conversation loop %s offers add: %v", l.Name, l.Can)
		}
	}
	if reasons[fx.stdLoopKey] != studioAddReasonFollowsStandard || reasons[fx.ownLoopKey] != studioAddReasonConversation {
		t.Fatalf("add reasons = %v", reasons)
	}
}

func TestStudioRoutesAddToStandardList(t *testing.T) {
	for _, missing := range []bool{false, true} {
		t.Run(map[bool]string{false: "existing", true: "missing"}[missing], func(t *testing.T) {
			fx := setupStudioRoutesFixture(t, true, false, true)
			if missing {
				if err := os.Remove(fx.routesPath); err != nil {
					t.Fatal(err)
				}
			}
			form := studioRoutesInfoForm(t, fx)
			handle := studioRoutesHandle(t, fx, "codex")
			body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless"}`, handle)
			code, prep, raw := studioRoutesPost(fx, "prepare", body, form)
			if code != http.StatusOK || prep.Preview == nil || prep.Preview.Form == "" || prep.Preview.Action != "add" {
				t.Fatalf("prepare add = %d %s", code, raw)
			}
			if strings.Contains(raw, fx.acctClaudeID) {
				t.Fatalf("preview carries a catalog id: %s", raw)
			}
			code, conf, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, prep.Preview.Form)
			if code != http.StatusOK || conf.Result == nil || conf.Result.Outcome != "done" {
				t.Fatalf("confirm add = %d %s", code, raw)
			}
			loaded, err := config.LoadRoutes(fx.routesPath)
			if err != nil {
				t.Fatal(err)
			}
			want := 3
			if missing {
				want = 1
			}
			if len(loaded.Routes) != want {
				t.Fatalf("routes = %+v", loaded.Routes)
			}
			added := loaded.Routes[len(loaded.Routes)-1]
			if added.Provider != "codex" || added.Model != "example-codex-model" || added.Group != "grp-codex-added" || added.Enter != config.EnterHeadless || added.Account == "" || added.AccountDir == "" || !strings.HasPrefix(added.ID, "route-") {
				t.Fatalf("added route = %+v", added)
			}
			code, replay, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, prep.Preview.Form)
			if code != http.StatusOK || replay.Result == nil || replay.Result.Outcome != "review_again" {
				t.Fatalf("replay = %d %s", code, raw)
			}
		})
	}
}

func TestStudioRoutesAddRefusals(t *testing.T) {
	fx := setupStudioRoutesFixture(t, true, false, true)
	form := studioRoutesInfoForm(t, fx)
	handle := studioRoutesHandle(t, fx, "claude-code")
	before, err := os.ReadFile(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"unknown_account":       `{"action":"add","account":"0000","model":"example-model","limit":"grp-x","behavior":"headless"}`,
		"catalog_id_not_handle": fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"grp-x","behavior":"headless"}`, fx.acctClaudeID),
		"conversation_route":    fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"grp-x","behavior":"same_conversation"}`, handle),
		"new_without_consent":   fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"grp-x","behavior":"new_conversation"}`, handle),
		"bad_limit":             fmt.Sprintf(`{"action":"add","account":%q,"model":"example-model","limit":"has space","behavior":"headless"}`, handle),
		"conversation_loop":     fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-model","limit":"grp-x","behavior":"headless"}`, fx.ownLoopKey, handle),
		"following_loop":        fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-model","limit":"grp-x","behavior":"headless"}`, fx.stdLoopKey, handle),
	} {
		code, reply, raw := studioRoutesPost(fx, "prepare", body, form)
		if code != http.StatusOK || reply.Result == nil || reply.Result.Outcome != "refused" || reply.Preview != nil {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}
	for name, body := range map[string]string{
		"missing_model":   fmt.Sprintf(`{"action":"add","account":%q,"limit":"grp-x","behavior":"headless"}`, handle),
		"foreign_field":   fmt.Sprintf(`{"action":"add","account":%q,"model":"m","limit":"grp-x","behavior":"headless","id":"chosen"}`, handle),
		"negative_at":     fmt.Sprintf(`{"action":"add","account":%q,"model":"m","limit":"grp-x","behavior":"headless","at":-1}`, handle),
		"confirm_payload": fmt.Sprintf(`{"action":"add","account":%q}`, handle),
	} {
		step := "prepare"
		if name == "confirm_payload" {
			step = "confirm"
		}
		if code, _, raw := studioRoutesPost(fx, step, body, form); code != http.StatusBadRequest {
			t.Fatalf("%s: %d %s", name, code, raw)
		}
	}
	after, err := os.ReadFile(fx.routesPath)
	if err != nil || string(after) != string(before) {
		t.Fatalf("routes.yaml changed: %v", err)
	}
}

func TestStudioRoutesAddRefusedToAgentSessions(t *testing.T) {
	for _, tc := range []struct {
		name       string
		caller     string
		supervised bool
		person     bool
	}{
		{name: "bb_thread", caller: "thr_example_agent", person: false},
		{name: "supervised_session", supervised: true, person: true},
		{name: "not_a_person", person: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fx := setupStudioRoutesFixture(t, true, false, true)
			form := studioRoutesInfoForm(t, fx)
			handle := studioRoutesHandle(t, fx, "codex")
			fx.w.h.changes.caller = tc.caller
			fx.w.h.changes.supervised = tc.supervised
			fx.w.h.changes.personSession = func(string) bool { return tc.person }
			before, err := os.ReadFile(fx.routesPath)
			if err != nil {
				t.Fatal(err)
			}
			body := fmt.Sprintf(`{"action":"add","account":%q,"model":"example-codex-model","limit":"grp-codex-added","behavior":"headless"}`, handle)
			for _, step := range []string{"prepare", "confirm"} {
				b := body
				if step == "confirm" {
					b = `{"action":"add"}`
				}
				code, _, raw := studioRoutesPost(fx, step, b, form)
				if code != http.StatusForbidden || strings.Contains(raw, "thr_example_agent") {
					t.Fatalf("%s: %d %s", step, code, raw)
				}
			}
			after, err := os.ReadFile(fx.routesPath)
			if err != nil || string(after) != string(before) {
				t.Fatalf("routes.yaml changed for an agent session: %v", err)
			}
		})
	}
}

func TestStandardRouteAddNewConversation(t *testing.T) {
	for _, provider := range []string{"claude-code", "codex"} {
		for name, flag := range map[string]string{"conflict": `,"newConversation":true`, "omitted": "", "false": `,"newConversation":false`} {
			fields := `,"model":"example-added","limit":"grp-x","behavior":"headless"` + flag
			t.Run(provider+"/classic/"+name, func(t *testing.T) {
				fx := setupStudioRoutesFixture(t, true, false, true)
				catalog, err := accounts.Load(fx.acctDir)
				if err != nil {
					t.Fatal(err)
				}
				id, ok := catalog.ByHandle(studioRoutesHandle(t, fx, provider))
				if !ok {
					t.Fatal("missing fixture account")
				}
				body := fmt.Sprintf(`{"op":"add","account":%q%s}`, id, fields)
				in, ok := panelReadRoute(strings.NewReader(body))
				if !ok {
					t.Fatal("classic decode failed")
				}
				before := mustRead(t, fx.routesPath)
				c := fx.w.h.changes
				p := c.prepareRoutes("page", in)
				if !bytes.Equal(before, mustRead(t, fx.routesPath)) {
					t.Fatal("prepare changed routes.yaml")
				}
				if name == "conflict" {
					if p.Outcome != "refused" || p.Form != "" || p.Text != studioAddRefusalConversation {
						t.Fatalf("prepare = %+v", p)
					}
					return
				}
				if p.Outcome != "preview" || p.Form == "" {
					t.Fatalf("prepare = %+v", p)
				}
				if out := c.confirmRoutes("page", p.Form, "add", ""); out.Outcome != "changed" {
					t.Fatalf("confirm = %+v", out)
				}
				checkAddedHeadlessRoute(t, fx, provider, 2)
			})
			t.Run(provider+"/studio/"+name, func(t *testing.T) {
				fx := setupStudioRoutesFixture(t, true, false, true)
				handle := studioRoutesHandle(t, fx, provider)
				body := fmt.Sprintf(`{"action":"add","account":%q,"at":1%s}`, handle, fields)
				before := mustRead(t, fx.routesPath)
				code, p, raw := studioRoutesPost(fx, "prepare", body, studioRoutesInfoForm(t, fx))
				if !bytes.Equal(before, mustRead(t, fx.routesPath)) {
					t.Fatal("prepare changed routes.yaml")
				}
				if name == "conflict" {
					if code != http.StatusOK || p.Preview != nil || p.Result == nil || p.Result.Outcome != "refused" || p.Result.Text != studioAddRefusalConversation {
						t.Fatalf("prepare = %d %s", code, raw)
					}
					return
				}
				if code != http.StatusOK || p.Preview == nil || p.Preview.Form == "" {
					t.Fatalf("prepare = %d %s", code, raw)
				}
				code, out, raw := studioRoutesPost(fx, "confirm", `{"action":"add"}`, p.Preview.Form)
				if code != http.StatusOK || out.Result == nil || out.Result.Outcome != "done" {
					t.Fatalf("confirm = %d %s", code, raw)
				}
				checkAddedHeadlessRoute(t, fx, provider, 0)
			})
		}
	}
}

func checkAddedHeadlessRoute(t *testing.T, fx studioRoutesFixture, provider string, index int) {
	t.Helper()
	list, err := config.LoadRoutes(fx.routesPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(list.Routes) != 3 {
		t.Fatalf("routes = %+v", list.Routes)
	}
	if r := list.Routes[index]; r.Model != "example-added" || r.Provider != provider || r.Enter != config.EnterHeadless {
		t.Fatalf("added route = %+v", r)
	}
}
