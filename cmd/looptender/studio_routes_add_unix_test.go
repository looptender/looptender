//go:build unix

package main

import (
	"bytes"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/control"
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
	cfg := loadFixture(t, w.f.cfg)
	if err := control.Save(cfg.Loop.StateDir, control.File{Enabled: true, Ownership: &control.Ownership{ThreadID: "thr_example_agent", Generation: 1}}); err != nil {
		t.Fatal(err)
	}
	if ownListAuthority(cfg.Loop.StateDir, "thr_example_agent") != nil {
		t.Fatal("the owning thread should pass the own-list check, so only Studio's person check can refuse it")
	}
	w.c.caller = "thr_example_agent"
	before := w.f.files(t)
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview != nil || reply.Result == nil || reply.Result.Text != studioAddRefusalAgent {
		t.Fatalf("the owning agent thread prepared an add: %+v", reply.Result)
	}
	if w.f.files(t) != before {
		t.Fatal("configuration changed")
	}
	standard := `{"action":"add","account":"` + f.Handle(w.a.ID) + `","model":"m","limit":"grp-x","behavior":"headless"}`
	if reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, standard, true)); reply.Preview != nil || reply.Result == nil || reply.Result.Outcome != "refused" {
		t.Fatalf("agent caller prepared a standard add: %+v", reply)
	}
}

func TestStudioRoutesAddToLoopRefusalsAreEachChecked(t *testing.T) {
	w := newPanelAddWorld(t, "codex", "explicit_directory", true)
	f, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	handle := f.Handle(w.a.ID)
	for name, tc := range map[string]struct{ body, want string }{
		"effort":                                 {fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"m","effort":"high","limit":"pool-x","behavior":"headless"}`, w.key, handle), studioAddRefusalLoopEffort},
		"new conversation":                       {fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"m","limit":"pool-x","behavior":"new_conversation","newConversation":true}`, w.key, handle), studioAddRefusalLoopHeadless},
		"headless with new conversation consent": {fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"m","limit":"pool-x","behavior":"headless","newConversation":true}`, w.key, handle), studioAddRefusalLoopHeadless},
	} {
		reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, tc.body, true))
		if reply.Preview != nil || reply.Result == nil || reply.Result.Text != tc.want {
			t.Fatalf("%s: %+v", name, reply.Result)
		}
	}
}

func TestStudioRoutesAddToLoopRefusesMeteredAndLocalAccounts(t *testing.T) {
	for _, settings := range []string{"key", "missing"} {
		t.Run(settings, func(t *testing.T) {
			w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
			dir := t.TempDir()
			if settings == "key" {
				writeAccountSettings(t, dir, keyedGatewaySettings)
			}
			var metered accounts.Entry
			if err := accounts.Update(w.c.routeCatalog, func(f *accounts.File) error {
				metered = accounts.NewEntry(*f, accounts.Entry{Label: "Example metered", Provider: "claude-code", Mode: "explicit_directory", Directory: dir, CLI: w.a.CLI, Workdir: w.a.Workdir}, "", time.Now().UTC(), os.Environ())
				metered.Billing, metered.KeySource = "metered", accounts.KeySourceToolStore
				f.Entries = append(f.Entries, metered)
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			f, err := accounts.Load(w.c.routeCatalog)
			if err != nil {
				t.Fatal(err)
			}
			before := w.f.files(t)
			body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(metered.ID))
			reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
			if reply.Preview != nil || reply.Result == nil || reply.Result.Text != studioAddRefusalBilling || w.f.files(t) != before {
				t.Fatalf("metered account on a loop's own list: %+v", reply.Result)
			}
		})
	}
}

func TestStudioRoutesAddToLoopReviewNamesAccountsAndWarnsOnTheLimitLabel(t *testing.T) {
	w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
	f, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	handle := f.Handle(w.a.ID)
	first := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, handle)
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, first, true))
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	if out, _ := w.c.confirmStudioRoute("page", studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false), reply.Preview.Form); out.Result == nil || out.Result.Outcome != "done" {
		t.Fatalf("confirm = %+v", out.Result)
	}
	second := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-second-model","limit":"pool-other","behavior":"headless"}`, w.key, handle)
	reply, _ = w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, second, true))
	if reply.Preview == nil {
		t.Fatalf("second prepare: %+v", reply.Result)
	}
	joined := strings.Join(append(studioAddLines(reply), reply.Preview.Summary), "\n")
	for _, want := range []string{
		"Order before: 1. Claude Code · the CLI's default model, 2. Claude Code · example-added-model on " + w.a.Label + ".",
		"Warning: routes already on " + w.a.Label + " use the limit label pool-added, not pool-other.",
	} {
		if !strings.Contains(joined, want) {
			t.Fatalf("loop review lacks %q:\n%s", want, joined)
		}
	}
}

func TestStudioRoutesAddToLoopConfirmChecksTheAccount(t *testing.T) {
	w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
	f, err := accounts.Load(w.c.routeCatalog)
	if err != nil {
		t.Fatal(err)
	}
	body := fmt.Sprintf(`{"action":"add","loop":%q,"account":%q,"model":"example-added-model","limit":"pool-added","behavior":"headless"}`, w.key, f.Handle(w.a.ID))
	reply, _ := w.c.prepareStudioRoute("page", studioLoopAddRequest(t, w, body, true))
	if reply.Preview == nil {
		t.Fatalf("prepare: %+v", reply.Result)
	}
	if lines := studioAddLines(reply); len(lines) == 0 || !strings.HasPrefix(lines[0], "Adds Claude Code · example-added-model on "+w.a.Label+" at #") {
		t.Fatalf("loop review does not name the account: %q", lines)
	}
	if err := accounts.Update(w.c.routeCatalog, func(all *accounts.File) error {
		for i, e := range all.Entries {
			if e.ID == w.a.ID {
				revised := e
				revised.Label = "Example selected context renamed"
				all.Entries[i] = accounts.Revise(*all, e, revised, "", time.Now().UTC(), os.Environ())
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	before := w.f.files(t)
	confirm := studioLoopAddRequest(t, w, fmt.Sprintf(`{"action":"add","loop":%q}`, w.key), false)
	out, _ := w.c.confirmStudioRoute("page", confirm, reply.Preview.Form)
	if out.Result == nil || out.Result.Outcome != "review_again" || w.f.files(t) != before {
		t.Fatalf("confirm after the account changed: %+v", out.Result)
	}
}

func TestStudioLoopAddReasonNamesAnOwnershipProblem(t *testing.T) {
	w := newPanelAddWorld(t, "claude-code", "explicit_directory", true)
	cfg := loadFixture(t, w.f.cfg)
	if got := studioLoopAddReason(cfg); got != "" {
		t.Fatalf("a headless loop with its own list: reason %q", got)
	}
	raw := []byte(`{"enabled":true,"ownership":{"threadId":"thr_example_owner","generation":0}}`)
	if err := os.MkdirAll(cfg.Loop.StateDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg.Loop.StateDir, control.FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
	if got := studioLoopAddReason(cfg); got != studioAddReasonOwnership {
		t.Fatalf("invalid ownership: reason %q, want %q", got, studioAddReasonOwnership)
	}
}
