//go:build unix

package main

import (
	"encoding/json"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/pointer"
)

func TestStudioSubscriptionSwitching(t *testing.T) {
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, main, spare)
	main, spare = h.subs[0], h.subs[1]
	userHome := t.TempDir()
	if err := os.Symlink(main.dir, filepath.Join(userHome, ".claude")); err != nil {
		t.Fatal(err)
	}

	w, _ := newStudioWorld(t, "")
	w.h.changes.controlsOnly = false
	w.h.changes.caller = ""
	w.h.changes.supervised = false
	w.h.changes.personSession = func(string) bool { return true }
	w.h.changes.reader.routerDir = h.routerDir
	t.Setenv("HOME", userHome)

	infoRec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
	var info studioInfo
	if infoRec.Code != 200 || json.Unmarshal(infoRec.Body.Bytes(), &info) != nil || !info.Person {
		t.Fatalf("info: %d %s", infoRec.Code, infoRec.Body)
	}
	withForm := func(v string) func(*http.Request) {
		return func(r *http.Request) { r.Header.Set(panelFormHeader, v) }
	}
	prepare := func(enabled bool) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"prepare", `{"action":"set_subscription_switching","enabled":`+strconv.FormatBool(enabled)+`}`, withForm(info.Form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
			t.Fatalf("prepare: %d %s", rec.Code, rec.Body)
		}
		return reply
	}
	confirm := func(form string) panelChangeReply {
		t.Helper()
		rec := w.request(http.MethodPost, studioAccountsPrefix+"confirm", `{"action":"set_subscription_switching"}`, withForm(form))
		var reply panelChangeReply
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &reply) != nil || reply.Result == nil {
			t.Fatalf("confirm: %d %s", rec.Code, rec.Body)
		}
		return reply
	}

	if r := prepare(true); r.Result == nil || r.Result.Outcome != "refused" || !strings.Contains(r.Result.Text, "`looptender router service install`") {
		t.Fatalf("prepare without a service: %+v", r.Result)
	}
	sw := routerSwitchingSummary(t.Context(), h.routerDir)
	if sw == nil || sw.On || !strings.Contains(sw.Text, "router service install") {
		t.Fatalf("summary without a service: %+v", sw)
	}

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	writeTestServiceRecord(t, h.routerDir, h.accountsDir, port)
	h.startRouter()
	h.startFront(strconv.Itoa(port))
	h.up.Script(main.token, limitStep(time.Now().Add(time.Hour)))

	w.h.changes.personSession = func(string) bool { return false }
	w.h.changes.caller = "thr_example_agent"
	if r := prepare(true); r.Result == nil || r.Result.Outcome != "refused" {
		t.Fatalf("a non-person session was not refused: %+v", r)
	}
	w.h.changes.caller = ""
	w.h.changes.personSession = func(string) bool { return true }

	stale := prepare(true)
	if stale.Preview == nil {
		t.Fatalf("prepare on: %+v", stale.Result)
	}
	if err := writePrivateJSON(filepath.Join(h.routerDir, routerStateFileName), routerStateFile{Accounts: []string{main.id}}); err != nil {
		t.Fatal(err)
	}
	if c := confirm(stale.Preview.Form); c.Result.Outcome != "review_again" {
		t.Fatalf("confirm after the order changed: %+v", c.Result)
	}
	if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("a stale review changed a settings file")
	}
	if err := writePrivateJSON(filepath.Join(h.routerDir, routerStateFileName), routerStateFile{}); err != nil {
		t.Fatal(err)
	}

	r := prepare(true)
	if r.Preview == nil || !strings.Contains(strings.Join(dockLineTexts(r.Preview.Lines), " "), routerPlanTermsLine) {
		t.Fatalf("prepare on: %+v %+v", r.Preview, r.Result)
	}
	if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("prepare changed a settings file")
	}
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" {
		t.Fatalf("confirm on: %+v", c.Result)
	}
	env := readPointedSettingsEnv(t, filepath.Join(main.dir, "settings.json"))
	secret := extractClientSecret(t, env[pointer.KeyHeaders])
	if code, _ := sendTurn(t, env[pointer.KeyBaseURL], secret, main.token, main.account, "13131313-2222-4333-8444-555555555555"); code != http.StatusOK || h.up.Served(spare.token) != 1 {
		t.Fatalf("turn after Studio on: %d spare=%d", code, h.up.Served(spare.token))
	}
	sw = routerSwitchingSummary(t.Context(), h.routerDir)
	if sw == nil || !sw.On || !sw.Available || !strings.Contains(sw.Text, "Order: main, spare.") || len(sw.Problems) != 0 {
		t.Fatalf("summary on: %+v", sw)
	}
	snap := buildStudioSnapshot(dockReport{routerSwitching: sw}, "test")
	raw, _ := json.Marshal(snap.Accounts)
	if !strings.Contains(string(raw), `"switching":{"on":true,"available":true`) {
		t.Fatalf("snapshot accounts: %s", raw)
	}

	if r := prepare(true); r.Result == nil || r.Result.Outcome != "unchanged" {
		t.Fatalf("prepare on while on: %+v", r.Result)
	}
	r = prepare(false)
	if r.Preview == nil {
		t.Fatalf("prepare off: %+v", r.Result)
	}
	if c := confirm(r.Preview.Form); c.Result.Outcome != "done" || !strings.Contains(c.Result.Text, "off") {
		t.Fatalf("confirm off: %+v", c.Result)
	}
	if _, err := os.Stat(filepath.Join(main.dir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("off left the pointer")
	}
	if sw = routerSwitchingSummary(t.Context(), h.routerDir); sw == nil || sw.On || !strings.Contains(sw.Text, "Ready to turn on") {
		t.Fatalf("summary off: %+v", sw)
	}
}

func dockLineTexts(lines []dockText) []string {
	out := []string{}
	for _, l := range lines {
		b, _ := json.Marshal(l)
		out = append(out, string(b))
	}
	return out
}
