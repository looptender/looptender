//go:build darwin || linux

package main

import (
	"context"
	"encoding/json"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
)

func postEnrollPanel(t *testing.T, w panelChangeWorld, key, digest, step, form, action string) (*http.Response, panelChangeReply) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, w.page+panelLocalEnrollPrefix+key+"/"+digest+"/"+step, strings.NewReader(`{"action":"`+action+`"}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", w.origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "cors")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelFormHeader, form)
	req.AddCookie(w.cookie)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var reply panelChangeReply
	_ = json.NewDecoder(resp.Body).Decode(&reply)
	return resp, reply
}

// enrollPanel registers the fictional coordinator and starts a panel the
// way a person does: outside BB, no supervisor marker.
func enrollPanel(t *testing.T, c localCoordinator) (panelChangeWorld, string) {
	t.Helper()
	regDir := filepath.Join(t.TempDir(), "registry")
	e, err := registry.Add(regDir, "example-coordinator", c.cfg, c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	panelDir := filepath.Join(panelShortDir(t), "panel")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "local enrollment fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if !served.LocalEnrollApprovals {
		t.Fatalf("person-started panel does not offer local enrollment approvals: %+v", served)
	}
	return panelChangeWorld{dir: panelDir, page: page, rec: rec, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}, dockKey(e.ID)
}

func TestPanelLocalEnrollGrantIsAPersonClick(t *testing.T) {
	c := unenrolledCoordinator(t)
	withPresence(t, noPresence{}) // a machine without the OS check: the click alone grants
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	w, key := enrollPanel(t, c)

	// The agent's command line cannot grant: there is no presence check.
	if code, _, _ := c.run(t, "local", "enroll", "--approve", digest); code == exitOK {
		t.Fatal("command line granted without the dock")
	}

	// The dock lists the request without paths or incarnations.
	_, dockBody := dockRequest(t, http.MethodGet, w.page+dockAPIPath, withCookie(w.cookie))
	var report dockReport
	if err := json.Unmarshal([]byte(dockBody), &report); err != nil {
		t.Fatal(err)
	}
	if len(report.LocalEnrollRequests) != 1 || report.LocalEnrollRequests[0].Digest != digest || !report.LocalEnrollRequests[0].Grants || strings.Contains(dockBody, c.runtime) {
		t.Fatalf("dock projection: %+v", report.LocalEnrollRequests)
	}

	// A prepare without the session's prepare value is refused.
	if resp, _ := postEnrollPanel(t, w, key, digest, "prepare", "forged", "approve"); resp.StatusCode != http.StatusForbidden {
		t.Fatal("prepare with a forged value", resp.StatusCode)
	}
	before := c.control(t)
	// A foreign token: one prepared for another action does not confirm this one.
	_, rej := postEnrollPanel(t, w, key, digest, "prepare", w.form, "reject")
	if rej.Preview == nil {
		t.Fatalf("prepare reject: %+v", rej.Result)
	}
	if _, r := postEnrollPanel(t, w, key, digest, "confirm", rej.Preview.Form, "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("foreign token confirmed: %+v", r.Result)
	}
	// A guessed token is refused.
	if _, r := postEnrollPanel(t, w, key, digest, "confirm", strings.Repeat("a", 64), "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("guessed token confirmed: %+v", r.Result)
	}
	if string(c.control(t)) != string(before) {
		t.Fatal("refused confirmations changed control")
	}

	_, prep := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	if prep.Preview == nil || prep.Preview.Form == "" {
		t.Fatalf("prepare approve: %+v", prep.Result)
	}
	_, conf := postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "Incarnation") {
		t.Fatalf("confirm approve: %+v", conf.Result)
	}
	o := c.owner(t)
	if o.Generation != 1 || !strings.Contains(conf.Result.Text, o.Incarnation) {
		t.Fatalf("enrolled claim %+v", o)
	}
	// A stale (spent) token cannot be replayed.
	adv := c.file(t, "--advance")
	if _, r := postEnrollPanel(t, w, key, adv, "confirm", prep.Preview.Form, "approve"); r.Result == nil || r.Result.Outcome != "review_again" {
		t.Fatalf("spent token reused: %+v", r.Result)
	}
	if c.owner(t).Generation != 1 {
		t.Fatal("spent token advanced the claim")
	}
}

func TestPanelLocalEnrollAsksPresenceWhereAvailable(t *testing.T) {
	c := unenrolledCoordinator(t)
	asked := 0
	withPresence(t, fakePresence{available: true, ok: false, asked: &asked})
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	w, key := enrollPanel(t, c)
	before := c.control(t)
	_, prep := postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep.Result)
	}
	_, conf := postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "refused" || asked != 1 || string(c.control(t)) != string(before) {
		t.Fatalf("denied presence check granted: %+v asked=%d", conf.Result, asked)
	}
	withPresence(t, fakePresence{available: true, ok: true, asked: &asked})
	_, prep = postEnrollPanel(t, w, key, digest, "prepare", w.form, "approve")
	_, conf = postEnrollPanel(t, w, key, digest, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || asked != 2 {
		t.Fatalf("confirmed presence check: %+v asked=%d", conf.Result, asked)
	}
	// Withdrawal in the dock asks nothing.
	withPresence(t, fakePresence{available: true, ok: false, asked: &asked})
	wd := c.file(t, "--withdraw")
	_, prep = postEnrollPanel(t, w, key, wd, "prepare", w.form, "approve")
	_, conf = postEnrollPanel(t, w, key, wd, "confirm", prep.Preview.Form, "approve")
	if conf.Result == nil || conf.Result.Outcome != "done" || asked != 2 {
		t.Fatalf("dock withdrawal: %+v asked=%d", conf.Result, asked)
	}
}

func TestPanelLocalEnrollRefusedFromBB(t *testing.T) {
	c := unenrolledCoordinator(t)
	digest := c.file(t, "--principal", "example-coordinator", "--enrollment-ref", "example:decision")
	regDir := filepath.Join(t.TempDir(), "registry")
	e, err := registry.Add(regDir, "example-coordinator", c.cfg, c.runtime)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("BB_THREAD_ID", "thr_example_coordinator")
	panelDir := filepath.Join(panelShortDir(t), "panel")
	done := panelServeAt(t, panelDir, regDir, true)
	t.Cleanup(func() {
		_, _ = panelControl(context.Background(), panelDir, panelRequest{Op: "stop"})
		panelStoppedWithin(t, done, "local enrollment BB fixture")
	})
	rec, ok := panelLive(context.Background(), panelDir)
	if !ok {
		t.Fatal("panel unavailable")
	}
	page, cookie := panelSession(t, panelDir, rec)
	_, body := dockRequest(t, http.MethodGet, page+dockServerPath, withCookie(cookie))
	var served dockServed
	if err := json.Unmarshal([]byte(body), &served); err != nil {
		t.Fatal(err)
	}
	if served.LocalEnrollApprovals {
		t.Fatal("BB-started panel offers local enrollment approvals")
	}
	w := panelChangeWorld{page: page, cookie: cookie, origin: "http://127.0.0.1:" + strconv.Itoa(rec.Port), form: served.Form}
	if _, r := postEnrollPanel(t, w, dockKey(e.ID), digest, "prepare", w.form, "approve"); r.Preview != nil {
		t.Fatal("BB-started panel prepared a grant")
	}
	if _, err := control.DecodeLocalControl(c.control(t)); err == nil {
		t.Fatal("claim written")
	}

}
