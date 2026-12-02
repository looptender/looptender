//go:build unix

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func routePanelFixture(t *testing.T) (*routesFixture, *panelChanges, accounts.Entry) {
	t.Helper()
	r := newRoutesFixture(t)
	// newRoutesFixture calls registry.Add directly; the CLI canonicalizes
	// runtime paths first. Match that contract for exact panel bindings on
	// macOS, where the temporary directory can have a /var alias.
	registered, err := registry.Load(r.registry)
	if err != nil {
		t.Fatal(err)
	}
	for i := range registered.Entries {
		registered.Entries[i].StateDir, err = canonicalFuturePath(registered.Entries[i].StateDir)
		if err != nil {
			t.Fatal(err)
		}
	}
	raw, err := json.Marshal(registered)
	if err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(r.registry, registry.FileName), string(raw), 0600)
	dir, a := accountFixture(t, "claude-code")
	c, err := newPanelChanges(context.Background(), r.registry, &dockReader{}, time.Now(), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	c.caller = ""
	c.routeCatalog = dir
	return r, c, a
}
func TestPanelRoutePreviewSaveAndSingleUse(t *testing.T) {
	r, c, a := routePanelFixture(t)
	before, _ := os.ReadFile(r.own.cfg)
	p := c.prepareRoutes("page", panelRouteInput{Op: "add", Account: a.ID, Model: "example-large", Limit: "owner-selected-limit", Behavior: config.EnterHeadless})
	if p.Outcome != "preview" || p.Form == "" || p.AccountLabels[p.Changes[0].Route] != a.Label {
		t.Fatalf("preview: %+v", p)
	}
	if _, err := os.Stat(r.list); !os.IsNotExist(err) {
		t.Fatal("preview wrote route list")
	}
	out := c.confirmRoutes("page", p.Form, "add", "")
	if out.Outcome != "changed" || out.AccountLabels[out.Changes[0].Route] != a.Label {
		t.Fatalf("save: %+v", out)
	}
	saved := r.read()
	if !strings.Contains(saved, "account: "+a.ID) || !strings.Contains(saved, "group: owner-selected-limit") {
		t.Fatal(saved)
	}
	if again := c.confirmRoutes("page", p.Form, "add", ""); again.Outcome != "review_again" || r.read() != saved {
		t.Fatalf("replay: %+v", again)
	}
	after, _ := os.ReadFile(r.own.cfg)
	if string(before) != string(after) {
		t.Fatal("route save enrolled a loop or changed its settings")
	}
}
func TestPanelRouteCallerStaleAccountAndListRefuseWrites(t *testing.T) {
	for _, change := range []string{"caller", "account", "list", "session", "expiry"} {
		t.Run(change, func(t *testing.T) {
			r, c, a := routePanelFixture(t)
			input := panelRouteInput{Op: "add", Account: a.ID, Model: "example-large", Limit: "declared-limit", Behavior: config.EnterHeadless}
			if change == "caller" {
				c.caller = "thr_fictional_owner"
				p := c.prepareRoutes("page", input)
				if p.Outcome != "refused" {
					t.Fatalf("caller gained authority: %+v", p)
				}
				return
			}
			p := c.prepareRoutes("page", input)
			if p.Form == "" {
				t.Fatalf("preview %+v", p)
			}
			page := "page"
			switch change {
			case "account":
				if err := accounts.Update(c.routeCatalog, func(f *accounts.File) error {
					f.Entries[0] = accounts.Revise(*f, f.Entries[0], f.Entries[0], "", time.Now(), os.Environ())
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			case "list":
				write(t, r.list, routesStandardList, 0600)
			case "session":
				page = "other-page"
			case "expiry":
				c.now = func() time.Time { return time.Now().Add(3 * time.Minute) }
			}
			old, _ := os.ReadFile(r.list)
			out := c.confirmRoutes(page, p.Form, "add", "")
			if out.Outcome != "review_again" {
				t.Fatalf("%s: %+v", change, out)
			}
			after, _ := os.ReadFile(r.list)
			if string(after) != string(old) {
				t.Fatal("stale review wrote")
			}
		})
	}
}
func TestPanelRouteMoveReviewBindsFollowingLoopConfiguration(t *testing.T) {
	r, c, _ := routePanelFixture(t)
	write(t, r.list, routesStandardList, 0600)
	p := c.prepareRoutes("page", panelRouteInput{Op: "move", ID: "codex-new", To: 1})
	if p.Form == "" {
		t.Fatalf("preview %+v", p)
	}
	b, err := os.ReadFile(r.follower)
	if err != nil {
		t.Fatal(err)
	}
	write(t, r.follower, string(b)+"# concurrent edit\n", 0600)
	out := c.confirmRoutes("page", p.Form, "move", "")
	if out.Outcome != "review_again" || r.read() != routesStandardList {
		t.Fatalf("stale loop: %+v", out)
	}
}
func TestPanelRouteStrictRequestsAndForgery(t *testing.T) {
	_, c, _ := routePanelFixture(t)
	for _, raw := range []string{`{"op":"read","op":"add"}`, `{"Op":"read"}`, `{"op":"read","caller":""}`, `{"op":"read"} {}`, `{"op":"add","to":"1"}`} {
		if _, ok := panelReadRoute(strings.NewReader(raw)); ok {
			t.Fatalf("accepted %s", raw)
		}
	}
	for _, step := range []string{"read", "models", "prepare"} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"op":"read"}`))
		req.Header.Set(panelFormHeader, "wrong")
		rec := httptest.NewRecorder()
		c.serveRoutes(rec, req, panelRoutesPrefix+step, "page")
		if rec.Code != http.StatusForbidden {
			t.Fatalf("forgery %s: %d", step, rec.Code)
		}
	}
}
func TestPanelRouteInvalidSemanticsAndPathsStayPrivate(t *testing.T) {
	_, c, a := routePanelFixture(t)
	for _, input := range []panelRouteInput{
		{Op: "add", Account: a.ID, Model: "example-large", Limit: "limit", Behavior: config.EnterNewConversation},
		{Op: "add", Account: a.ID, Model: "example-large", Limit: "", Behavior: config.EnterHeadless},
		{Op: "add", Account: "not-an-account", Model: "example-large", Limit: "limit", Behavior: config.EnterHeadless},
		{Op: "add", Account: a.ID, Model: "example-large; run", Limit: "limit", Behavior: config.EnterHeadless},
	} {
		p := c.prepareRoutes("page", input)
		if p.Outcome != "refused" || p.Form != "" {
			t.Fatalf("accepted %+v: %+v", input, p)
		}
	}
	ed := c.routeEditor()
	b, _ := json.Marshal(ed)
	if strings.Contains(string(b), filepath.Dir(c.routeCatalog)) || strings.Contains(string(b), "accountDirectory") || strings.Contains(string(b), "configPath") {
		t.Fatal("private path in editor")
	}
}

func TestPanelRoutePartialFollowReportsEveryLoopAndStops(t *testing.T) {
	requests := []routeChangeRequest{{op: "follow_standard", loop: "example-one"}, {op: "follow_standard", loop: "example-two"}, {op: "follow_standard", loop: "example-three"}}
	calls := 0
	reply := panelApplyReviewedRoutes(requests, func(i int, req routeChangeRequest) routeChangeOut {
		calls++
		out := newRouteChangeOut(req)
		if i == 0 {
			out.Outcome = "changed"
		} else {
			out.Outcome = "review_again"
		}
		return out
	})
	if calls != 2 || reply.Outcome != "partial" || len(reply.Changes) != 3 || reply.Changes[0].Outcome != "changed" || reply.Changes[1].Outcome != "review_again" || reply.Changes[2].Outcome != "not_attempted" || reply.Changes[2].Loop != "example-three" {
		t.Fatalf("partial report: calls=%d %+v", calls, reply)
	}
}
func TestPanelRouteFollowPreservesSettingsAndConcurrentChange(t *testing.T) {
	for _, stale := range []bool{false, true} {
		t.Run(map[bool]string{false: "save", true: "stale"}[stale], func(t *testing.T) {
			r, c, _ := routePanelFixture(t)
			write(t, r.list, routesStandardList, 0600)
			e := c.routeEditor()
			key := ""
			for _, l := range e.Loops {
				if l.View.Loop == "example-loop" {
					key = l.Key
				}
			}
			stateDir := filepath.Join(r.own.dir, "state")
			if err := control.Save(stateDir, control.File{Enabled: true, Paused: true, AwaitingUser: true, EpisodeHold: true, Note: "Example allowance hold"}); err != nil {
				t.Fatal(err)
			}
			heldBefore, _ := os.ReadFile(filepath.Join(stateDir, control.FileName))
			before, _ := os.ReadFile(r.own.cfg)
			p := c.prepareRoutes("page", panelRouteInput{Op: "follow_standard", Loops: []string{key}})
			if p.Form == "" {
				t.Fatalf("preview %+v", p)
			}
			if stale {
				write(t, r.own.cfg, string(before)+"# concurrent configuration edit\n", 0600)
			}
			out := c.confirmRoutes("page", p.Form, "follow_standard", "")
			if stale {
				if out.Outcome != "review_again" {
					t.Fatalf("stale %+v", out)
				}
				return
			}
			if out.Outcome != "changed" {
				t.Fatalf("save %+v", out)
			}
			heldAfter, _ := os.ReadFile(filepath.Join(stateDir, control.FileName))
			if string(heldAfter) != string(heldBefore) {
				t.Fatal("route enrollment changed a hold or control record")
			}
			after, _ := os.ReadFile(r.own.cfg)
			want := strings.Replace(string(before), "  fallbacks: fallbacks.yaml\n", "  routes: standard\n", 1)
			if string(after) != want {
				t.Fatalf("unreviewed setting changed: %s", after)
			}
		})
	}
}

func TestPanelRouteEndpointUsesExistingNetworkAndSessionGuards(t *testing.T) {
	for _, changes := range []bool{false, true} {
		t.Run(map[bool]string{false: "read-only", true: "changes-on"}[changes], func(t *testing.T) {
			w := newPanelChangeWorld(t, changes)
			resp, body := dockRequest(t, http.MethodGet, w.page+"routes-help.html", withCookie(w.cookie))
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("local route help status=%d want=%d", resp.StatusCode, http.StatusOK)
			}
			for _, want := range []string{
				"<h2>Panel modes and full-mode entry</h2>",
				"looptender panel --allow-changes",
				"Run these commands in an ordinary terminal outside BB.",
				"<h2>Edit one loop's Preferred routes</h2>",
			} {
				if !strings.Contains(body, want) {
					t.Fatalf("local route help missing %q", want)
				}
			}
			for _, bad := range []string{"none", "origin", "session", "form", "content"} {
				resp, _ := w.post(t, "ignored", "prepare", w.form, `{"op":"own","loop":"l000000000000"}`, func(req *http.Request) {
					req.URL.Path = strings.Replace(req.URL.Path, "api/v1/loops/ignored/prepare", panelRoutesPrefix+"prepare", 1)
					switch bad {
					case "origin":
						req.Header.Set("Origin", "https://example.com")
					case "session":
						req.Header.Del("Cookie")
					case "form":
						req.Header.Set(panelFormHeader, "wrong")
					case "content":
						req.Header.Set("Content-Type", "text/plain")
					}
				})
				want := http.StatusForbidden
				if changes && bad == "none" {
					want = http.StatusOK
				}
				if resp.StatusCode != want {
					t.Fatalf("%s status=%d want=%d", bad, resp.StatusCode, want)
				}
			}
		})
	}
}

// A feature integration must advertise both capabilities and preserve the
// complete authority statement consumed by the native confirmation.
func TestPanelRoutesAndQuotaServedTogether(t *testing.T) {
	for _, caller := range []string{"", "thr_example_owner"} {
		t.Run(caller, func(t *testing.T) {
			_, c, _ := routePanelFixture(t)
			c.caller = caller
			s, err := newPanelState(54321, time.Hour, time.Now)
			if err != nil {
				t.Fatal(err)
			}
			h := &panelHandler{state: s, page: newDockServer(54321, s, &dockReader{}), changes: c}
			w := httptest.NewRecorder()
			h.served(w)("fictional-session")
			var out dockServed
			if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
				t.Fatal(err)
			}
			want := "person"
			if caller != "" {
				want = "bb_caller"
			}
			if out.RouteChanges != want || !out.AccountQuota || out.Changes != "on" {
				t.Fatalf("combined capabilities or caller changed: %+v", out)
			}
			text, err := json.Marshal(out.ChangesText)
			if err != nil {
				t.Fatal(err)
			}
			for _, capability := range []string{"pause", "stop", "resume", "this panel's build", "edit routes", "startup caller's authority", "Codex subscription quota", "Claude usage", "provider freshness unknown"} {
				if !strings.Contains(string(text), capability) {
					t.Fatalf("missing disclosure %q: %s", capability, text)
				}
			}
		})
	}
}

func TestPanelRouteLadderBatchPrepareConfirmUndoAndConflict(t *testing.T) {
	r, c, _ := routePanelFixture(t)
	write(t, r.list, routesStandardList, 0600)

	initRev, ok := c.currentRouteRevision("")
	if !ok || initRev == "" {
		t.Fatalf("expected non-empty standard revision, got ok=%v rev=%q", ok, initRev)
	}

	// Prepare atomic batch reorder + enable/disable (move codex-new to #1, enable switched-off, disable large-same) without removing yet.
	prep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Order:            []string{"codex-new", "switched-off", "large-same", "codex-headless"},
		Disabled:         []string{"large-same"},
		ExpectedRevision: initRev,
		supplied:         map[string]bool{"op": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if prep.Outcome != "preview" || prep.Form == "" || len(prep.Changes) != 1 {
		t.Fatalf("unexpected ladder prepare: %+v", prep)
	}
	// Prepare must not write routes.yaml.
	if r.read() != routesStandardList {
		t.Fatalf("prepare wrote standard routes")
	}

	// Apply via confirmRoutes and verify atomic update + new revision.
	done := c.confirmRoutes("page", prep.Form, "ladder", "")
	if done.Outcome != "changed" || done.Revision == "" || done.Revision == initRev {
		t.Fatalf("unexpected ladder confirm: %+v (initRev=%s)", done, initRev)
	}
	parsed, err := config.LoadRoutes(r.list)
	if err != nil {
		t.Fatal(err)
	}
	wantOrder := []string{"codex-new", "switched-off", "large-same", "codex-headless"}
	if len(parsed.Routes) != len(wantOrder) {
		t.Fatalf("routes count=%d want=%d", len(parsed.Routes), len(wantOrder))
	}
	for i, id := range wantOrder {
		if parsed.Routes[i].ID != id {
			t.Fatalf("rank %d got %q want %q", i, parsed.Routes[i].ID, id)
		}
		if parsed.Routes[i].Disabled != (id == "large-same") {
			t.Fatalf("disabled mismatch on %q: got %v", id, parsed.Routes[i].Disabled)
		}
	}

	// Undo restoration: restore prior saved order + disabled flags bound to new revision.
	undoPrep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Order:            []string{"large-same", "codex-new", "codex-headless", "switched-off"},
		Disabled:         []string{"switched-off"},
		ExpectedRevision: done.Revision,
		supplied:         map[string]bool{"op": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if undoPrep.Outcome != "preview" || undoPrep.Form == "" {
		t.Fatalf("undo prepare failed: %+v", undoPrep)
	}
	undoDone := c.confirmRoutes("page", undoPrep.Form, "ladder", "")
	if undoDone.Outcome != "changed" || undoDone.Revision != initRev {
		t.Fatalf("undo confirm did not restore initial revision: %+v want=%s", undoDone, initRev)
	}

	// Batch remove in HTTP prepare+confirm removes omitted route and updates revision.
	remPrep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Order:            []string{"codex-new", "large-same"},
		Disabled:         []string{},
		ExpectedRevision: initRev,
		supplied:         map[string]bool{"op": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if remPrep.Outcome != "preview" || remPrep.Form == "" {
		t.Fatalf("remove batch prepare failed: %+v", remPrep)
	}
	remDone := c.confirmRoutes("page", remPrep.Form, "ladder", "")
	if remDone.Outcome != "changed" {
		t.Fatalf("remove batch confirm failed: %+v", remDone)
	}
	afterRem, err := config.LoadRoutes(r.list)
	if err != nil || len(afterRem.Routes) != 2 || afterRem.Routes[0].ID != "codex-new" || afterRem.Routes[1].ID != "large-same" {
		t.Fatalf("unexpected routes after batch remove: %+v err=%v", afterRem, err)
	}

	// Optimistic concurrency: stale expectedRevision returns HTTP 409 conflict on prepare and between prepare/confirm.
	prepareBody := `{"op":"ladder","order":["large-same","codex-new"],"disabled":[],"expectedRevision":"r-stale-0000"}`
	req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(prepareBody))
	req.Header.Set(panelFormHeader, c.prepareValue("page"))
	rec := httptest.NewRecorder()
	c.serveRoutes(rec, req, panelRoutesPrefix+"prepare", "page")
	if rec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on stale prepare revision, got %d body=%s", rec.Code, rec.Body.String())
	}
	var conflictReply panelRouteReply
	if err := json.Unmarshal(rec.Body.Bytes(), &conflictReply); err != nil || conflictReply.Outcome != "conflict" || conflictReply.CurrentRevision != remDone.Revision {
		t.Fatalf("unexpected 409 reply: %+v err=%v", conflictReply, err)
	}

	// Prepare at current revision, mutate disk, then HTTP confirm returns 409 Conflict.
	midPrep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Order:            []string{"large-same", "codex-new"},
		Disabled:         []string{},
		ExpectedRevision: remDone.Revision,
		supplied:         map[string]bool{"op": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if midPrep.Form == "" {
		t.Fatalf("midPrep failed: %+v", midPrep)
	}
	write(t, r.list, routesStandardList, 0600)
	confReq := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(`{"op":"ladder"}`))
	confReq.Header.Set(panelFormHeader, midPrep.Form)
	confRec := httptest.NewRecorder()
	c.serveRoutes(confRec, confReq, panelRoutesPrefix+"confirm", "page")
	if confRec.Code != http.StatusConflict {
		t.Fatalf("expected 409 Conflict on concurrent disk edit before confirm, got %d body=%s", confRec.Code, confRec.Body.String())
	}
}

func TestPanelRouteLadderValidationLoopPrimaryPinAndCallerRefusal(t *testing.T) {
	r, c, _ := routePanelFixture(t)
	write(t, r.list, routesStandardList, 0600)

	// BB thread caller cannot prepare standard ladder edits.
	c.caller = "thr_fictional_owner"
	callerRef := c.prepareRoutes("page", panelRouteInput{
		Op:       "ladder",
		Order:    []string{"codex-new", "large-same"},
		supplied: map[string]bool{"op": true, "order": true},
	})
	if callerRef.Outcome != "refused" || callerRef.Form != "" {
		t.Fatalf("expected caller refusal on standard ladder, got %+v", callerRef)
	}
	c.caller = ""

	// Unknown, duplicate, empty, and extra-field batch inputs are rejected without writing.
	for _, bad := range []panelRouteInput{
		{Op: "ladder", Order: []string{}, supplied: map[string]bool{"op": true, "order": true}},
		{Op: "ladder", Order: []string{"does-not-exist"}, supplied: map[string]bool{"op": true, "order": true}},
		{Op: "ladder", Order: []string{"large-same", "large-same"}, supplied: map[string]bool{"op": true, "order": true}},
		{Op: "ladder", Order: []string{"large-same"}, Disabled: []string{"codex-new"}, supplied: map[string]bool{"op": true, "order": true, "disabled": true}},
		{Op: "ladder", ID: "large-same", Order: []string{"large-same"}, supplied: map[string]bool{"op": true, "id": true, "order": true}},
	} {
		out := c.prepareRoutes("page", bad)
		if out.Outcome != "refused" || out.Form != "" {
			t.Fatalf("expected refusal for invalid ladder input %+v, got %+v", bad, out)
		}
	}

	// Unexpected zero-valued keys in JSON (e.g. "to":0, "newConversation":false, "at":0, "id":"") must be rejected.
	for _, rawZero := range []string{
		`{"op":"ladder","order":["large-same"],"to":0}`,
		`{"op":"ladder","order":["large-same"],"at":0}`,
		`{"op":"ladder","order":["large-same"],"newConversation":false}`,
		`{"op":"ladder","order":["large-same"],"id":""}`,
	} {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(rawZero))
		req.Header.Set(panelFormHeader, c.prepareValue("page"))
		rec := httptest.NewRecorder()
		c.serveRoutes(rec, req, panelRoutesPrefix+"prepare", "page")
		var reply panelRouteReply
		if err := json.Unmarshal(rec.Body.Bytes(), &reply); err != nil || reply.Outcome != "refused" || reply.Form != "" {
			t.Fatalf("expected refusal for zero-valued unexpected field %s, got code=%d reply=%+v err=%v", rawZero, rec.Code, reply, err)
		}
	}

	// Custom loop ladder keeps "primary" pinned at rank 1 and non-disableable/non-removable.
	ed := c.routeEditor()
	ownKey := ""
	var ownCands []string
	for _, lp := range ed.Loops {
		if lp.View.Loop == "example-loop" {
			ownKey = lp.Key
			for _, rt := range lp.View.Routes {
				ownCands = append(ownCands, rt.ID)
			}
		}
	}
	if ownKey == "" || len(ownCands) < 2 {
		t.Fatalf("expected own loop fixture with >=2 candidates, got key=%q cands=%v", ownKey, ownCands)
	}
	for _, badLoop := range []panelRouteInput{
		{Op: "ladder", Loop: ownKey, Order: []string{ownCands[0], "primary"}, supplied: map[string]bool{"op": true, "loop": true, "order": true}},
		{Op: "ladder", Loop: ownKey, Order: []string{"primary"}, supplied: map[string]bool{"op": true, "loop": true, "order": true}},
		{Op: "ladder", Loop: ownKey, Order: append([]string{"primary"}, ownCands...), Disabled: []string{"primary"}, supplied: map[string]bool{"op": true, "loop": true, "order": true, "disabled": true}},
	} {
		out := c.prepareRoutes("page", badLoop)
		if out.Outcome != "refused" || out.Form != "" {
			t.Fatalf("expected loop primary pin refusal for %+v, got %+v", badLoop, out)
		}
	}

	// Valid loop custom ladder reorder + disable (preserving primary at rank 1).
	reversed := []string{"primary"}
	for i := len(ownCands) - 1; i >= 0; i-- {
		reversed = append(reversed, ownCands[i])
	}
	ownRev, ok := c.currentRouteRevision(ownKey)
	if !ok || ownRev == "" {
		t.Fatalf("expected loop custom revision, got ok=%v rev=%q", ok, ownRev)
	}
	ownPrep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Loop:             ownKey,
		Order:            reversed,
		Disabled:         []string{ownCands[0]},
		ExpectedRevision: ownRev,
		supplied:         map[string]bool{"op": true, "loop": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if ownPrep.Outcome != "preview" || ownPrep.Form == "" {
		t.Fatalf("expected valid loop ladder preview, got %+v", ownPrep)
	}
	ownDone := c.confirmRoutes("page", ownPrep.Form, "ladder", ownKey)
	if ownDone.Outcome != "changed" {
		t.Fatalf("expected valid loop ladder confirm, got %+v", ownDone)
	}
	updatedCfg, err := config.Load(r.own.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if updatedCfg.FallbackSet.Candidates[0].ID != ownCands[len(ownCands)-1] {
		t.Fatalf("expected reordered first backup candidate %q, got %+v", ownCands[len(ownCands)-1], updatedCfg.FallbackSet.Candidates)
	}
}

func TestPanelRouteLadderSwitchAtBatchAndValidation(t *testing.T) {
	r, c, _ := routePanelFixture(t)
	// Block-style standard routes with a comment we must preserve.
	blockRoutes := `# preserved standard header comment
version: 1
routes:
  # preserved route comment
  - id: large-same
    provider: claude-code
    model: claude-opus-4-6
    group: claude-work
    enter: same_conversation
  - {id: codex-new, provider: codex, model: gpt-5.4, group: codex-work, enter: new_conversation, switch_at: 0.9}
`
	write(t, r.list, blockRoutes, 0600)

	rev0, ok := c.currentRouteRevision("")
	if !ok || rev0 == "" {
		t.Fatalf("expected initial revision, got ok=%v rev=%q", ok, rev0)
	}

	// 1. Omitting switchAt entirely preserves existing switch_at (0.9 on codex-new).
	prepReorderOnly := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Order:            []string{"codex-new", "large-same"},
		Disabled:         []string{},
		ExpectedRevision: rev0,
		supplied:         map[string]bool{"op": true, "order": true, "disabled": true, "expectedRevision": true},
	})
	if prepReorderOnly.Outcome != "preview" {
		t.Fatalf("reorder-only prepare failed: %+v", prepReorderOnly)
	}
	doneReorder := c.confirmRoutes("page", prepReorderOnly.Form, "ladder", "")
	if doneReorder.Outcome != "changed" {
		t.Fatalf("reorder-only confirm failed: %+v", doneReorder)
	}
	afterReorder, err := config.LoadRoutes(r.list)
	if err != nil {
		t.Fatal(err)
	}
	if afterReorder.Routes[0].ID != "codex-new" || afterReorder.Routes[0].SwitchAt != 0.9 || afterReorder.Routes[1].SwitchAt != 0 {
		t.Fatalf("omitting switchAt must preserve existing values: %+v", afterReorder.Routes)
	}

	// 2. Atomically set switch_at on block entry (0.85) and update flow entry (0.9 -> 0.75) via HTTP JSON.
	rev1, _ := c.currentRouteRevision("")
	prepHTTP := func(body string) (*httptest.ResponseRecorder, panelRouteReply) {
		req := httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body))
		req.Header.Set(panelFormHeader, c.prepareValue("page"))
		rec := httptest.NewRecorder()
		c.serveRoutes(rec, req, panelRoutesPrefix+"prepare", "page")
		var reply panelRouteReply
		_ = json.Unmarshal(rec.Body.Bytes(), &reply)
		return rec, reply
	}
	recSet, setPrep := prepHTTP(`{"op":"ladder","order":["codex-new","large-same"],"disabled":[],"switchAt":{"codex-new":0.75,"large-same":0.85},"expectedRevision":"` + rev1 + `"}`)
	if recSet.Code != http.StatusOK || setPrep.Outcome != "preview" || setPrep.Form == "" {
		t.Fatalf("switchAt set prepare failed: code=%d reply=%+v", recSet.Code, setPrep)
	}
	setDone := c.confirmRoutes("page", setPrep.Form, "ladder", "")
	if setDone.Outcome != "changed" || setDone.Revision == "" || setDone.Revision == rev1 {
		t.Fatalf("switchAt set confirm failed: %+v (rev1=%s)", setDone, rev1)
	}
	rawAfterSet := r.read()
	if !strings.Contains(rawAfterSet, "# preserved standard header comment") || !strings.Contains(rawAfterSet, "# preserved route comment") {
		t.Fatalf("comments were stripped:\n%s", rawAfterSet)
	}
	parsedSet, err := config.LoadRoutes(r.list)
	if err != nil {
		t.Fatal(err)
	}
	if parsedSet.Routes[0].SwitchAt != 0.75 || parsedSet.Routes[1].SwitchAt != 0.85 {
		t.Fatalf("unexpected saved switch_at values: %+v", parsedSet.Routes)
	}

	// 3. Clear switch_at via 1.0 (flow entry) and 0 (block entry), verifying switch_at is removed cleanly.
	rev2 := setDone.Revision
	recClear, clearPrep := prepHTTP(`{"op":"ladder","order":["codex-new","large-same"],"disabled":[],"switchAt":{"codex-new":1.0,"large-same":0},"expectedRevision":"` + rev2 + `"}`)
	if recClear.Code != http.StatusOK || clearPrep.Outcome != "preview" || clearPrep.Form == "" {
		t.Fatalf("switchAt clear prepare failed: code=%d reply=%+v", recClear.Code, clearPrep)
	}
	clearDone := c.confirmRoutes("page", clearPrep.Form, "ladder", "")
	if clearDone.Outcome != "changed" {
		t.Fatalf("switchAt clear confirm failed: %+v", clearDone)
	}
	rawAfterClear := r.read()
	if strings.Contains(rawAfterClear, "switch_at") {
		t.Fatalf("expected switch_at removed on 0/1.0, still present:\n%s", rawAfterClear)
	}
	parsedClear, err := config.LoadRoutes(r.list)
	if err != nil {
		t.Fatal(err)
	}
	if parsedClear.Routes[0].SwitchAt != 0 || parsedClear.Routes[1].SwitchAt != 0 {
		t.Fatalf("expected 0 switch_at after clear, got %+v", parsedClear.Routes)
	}

	// 4. Stale expectedRevision returns 409 Conflict.
	recStale, staleReply := prepHTTP(`{"op":"ladder","order":["codex-new","large-same"],"disabled":[],"switchAt":{"large-same":0.8},"expectedRevision":"` + rev1 + `"}`)
	if recStale.Code != http.StatusConflict || staleReply.Outcome != "conflict" {
		t.Fatalf("expected 409 conflict for stale revision, got code=%d reply=%+v", recStale.Code, staleReply)
	}

	// 5. Reject malformed/invalid switchAt payloads (400 or refused), including null and non-numeric values.
	for _, badBody := range []string{
		`{"op":"move","id":"large-same","to":1,"switchAt":{"large-same":0.8}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":null}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":null}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":"0.85"}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":true}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":[]}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":{}}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":0.8,"large-same":0.9}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"unknown":0.8}}`,
		`{"op":"ladder","order":["codex-new"],"switchAt":{"large-same":0.8}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":-0.1}}`,
		`{"op":"ladder","order":["codex-new","large-same"],"switchAt":{"large-same":1.5}}`,
	} {
		rec, reply := prepHTTP(badBody)
		if rec.Code == http.StatusOK && reply.Outcome != "refused" {
			t.Fatalf("expected 400 or refused for %s, got code=%d reply=%+v", badBody, rec.Code, reply)
		}
		if reply.Form != "" {
			t.Fatalf("invalid switchAt must never return a confirm token: %s", badBody)
		}
	}

	// 6. Custom loop fallbacks.yaml: set/update/clear candidate switch_at, accept unchanged primary, refuse changing primary.
	ed := c.routeEditor()
	ownKey := ""
	var ownCands []string
	for _, lp := range ed.Loops {
		if lp.View.Loop == "example-loop" {
			ownKey = lp.Key
			for _, rt := range lp.View.Routes {
				ownCands = append(ownCands, rt.ID)
			}
		}
	}
	ownOrder := append([]string{"primary"}, ownCands...)
	// Refuses attempting to change primary's switch_at via fallbacks ladder edit.
	refPrimary := c.prepareRoutes("page", panelRouteInput{
		Op:       "ladder",
		Loop:     ownKey,
		Order:    ownOrder,
		SwitchAt: map[string]float64{"primary": 0.85, ownCands[0]: 0.8},
		supplied: map[string]bool{"op": true, "loop": true, "order": true, "switchAt": true},
	})
	if refPrimary.Outcome != "refused" || refPrimary.Form != "" {
		t.Fatalf("expected refusal when trying to modify primary switch_at in fallbacks ladder, got %+v", refPrimary)
	}
	// Accepts unchanged primary (0) + sets candidate switch_at.
	ownRev, _ := c.currentRouteRevision(ownKey)
	ownPrep := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Loop:             ownKey,
		Order:            ownOrder,
		SwitchAt:         map[string]float64{"primary": 0, ownCands[0]: 0.82},
		ExpectedRevision: ownRev,
		supplied:         map[string]bool{"op": true, "loop": true, "order": true, "switchAt": true, "expectedRevision": true},
	})
	if ownPrep.Outcome != "preview" || ownPrep.Form == "" {
		t.Fatalf("expected valid loop switchAt preview, got %+v", ownPrep)
	}
	ownDone := c.confirmRoutes("page", ownPrep.Form, "ladder", ownKey)
	if ownDone.Outcome != "changed" || ownDone.Revision == ownRev {
		t.Fatalf("expected valid loop switchAt confirm with updated revision, got %+v", ownDone)
	}
	ownCfg, err := config.Load(r.own.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if ownCfg.FallbackSet.Candidates[0].SwitchAt != 0.82 {
		t.Fatalf("expected candidate[0].SwitchAt == 0.82, got %+v", ownCfg.FallbackSet.Candidates[0])
	}
	// Clearing via omitted key in supplied switchAt map removes switch_at cleanly.
	ownPrepClear := c.prepareRoutes("page", panelRouteInput{
		Op:               "ladder",
		Loop:             ownKey,
		Order:            ownOrder,
		SwitchAt:         map[string]float64{},
		ExpectedRevision: ownDone.Revision,
		supplied:         map[string]bool{"op": true, "loop": true, "order": true, "switchAt": true, "expectedRevision": true},
	})
	if ownPrepClear.Outcome != "preview" || ownPrepClear.Form == "" {
		t.Fatalf("expected valid loop switchAt clear preview, got %+v", ownPrepClear)
	}
	ownDoneClear := c.confirmRoutes("page", ownPrepClear.Form, "ladder", ownKey)
	if ownDoneClear.Outcome != "changed" {
		t.Fatalf("expected valid loop switchAt clear confirm, got %+v", ownDoneClear)
	}
	ownCfgCleared, err := config.Load(r.own.cfg)
	if err != nil {
		t.Fatal(err)
	}
	if ownCfgCleared.FallbackSet.Candidates[0].SwitchAt != 0 {
		t.Fatalf("expected candidate[0].SwitchAt == 0 after clear, got %+v", ownCfgCleared.FallbackSet.Candidates[0])
	}

	// 7. yamlListFile.setSwitchAt skips a multi-line block scalar as the first field and inserts cleanly after a plain scalar.
	multilineYAML := `version: 1
routes:
  - model: |
      claude-opus-4
    id: multi-first
    provider: claude-code
    group: claude-work
    enter: same_conversation
`
	ylf, err := listSpans([]byte(multilineYAML), "routes", "by-hand", "invalid")
	if err != nil {
		t.Fatalf("listSpans: %v", err)
	}
	editedLines, ok := ylf.setSwitchAt(0, 0.85)
	if !ok {
		t.Fatal("expected setSwitchAt to skip multi-line block scalar and insert below plain scalar")
	}
	editedRaw := strings.Join(editedLines, "")
	if !strings.Contains(editedRaw, "    id: multi-first\n    switch_at: 0.85\n") {
		t.Fatalf("unexpected insertion after skipping multi-line scalar:\n%s", editedRaw)
	}
	// Verify block scalar remains intact and valid YAML.
	ylf2, err := listSpans([]byte(editedRaw), "routes", "by-hand", "invalid")
	if err != nil || len(ylf2.items) != 1 {
		t.Fatalf("edited YAML with block scalar failed to re-parse: err=%v\n%s", err, editedRaw)
	}
}
