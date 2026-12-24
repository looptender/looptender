package main

import (
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/registry"
)

func removedPageModes(t *testing.T) map[string]studioWorld {
	t.Helper()
	modes := map[string]studioWorld{}
	for name, full := range map[string]bool{"full": true, "controls": false} {
		w, _, _, _, _, _ := setupStudioAccountsFixture(t, full, true)
		modes[name] = w
	}
	agent, _, _, _, _, _ := setupStudioAccountsFixture(t, true, false)
	modes["agent"] = agent
	readOnly, _, _, _, _, _ := setupStudioAccountsFixture(t, false, true)
	readOnly.h.changes = nil
	modes["read-only"] = readOnly
	return modes
}

func TestPanelNoLongerServesTheOldPage(t *testing.T) {
	reads := []string{"dock.css", "dock.js", "index.html", "routes-help.html", dockAPIPath, dockServerPath, dockUsagePath, dockRoutePlanPath, dockRoutePlanV1Path, dockPRDeliveryPath, "api/v1/dock?identifiers=1"}
	writes := []string{
		panelChangesPrefix + "l0123456789ab/prepare", panelChangesPrefix + "l0123456789ab/confirm", panelRoutesPrefix + "prepare", panelRoutesPrefix + "read",
		"api/v1/timing/l0123456789ab/prepare", "api/v1/send-allowance/l0123456789ab/prepare", "api/v1/handoff-requests/hreq_0123456789abcdef0123456789abcdef/prepare",
		"api/v1/local-enrollment/l0123456789ab/prepare", "api/v1/account-connect/0123456789abcdef0123456789abcdef/prepare", "api/v1/account-remove/0123456789abcdef0123456789abcdef/prepare",
		"api/v1/account-selections/0123456789abcdef0123456789abcdef/prepare", "api/v1/account-usage-updates/0123456789abcdef0123456789abcdef/prepare", "api/v1/accounts/0123456789abcdef0123456789abcdef/prepare",
		"api/v1/account-checks/0123456789abcdef0123456789abcdef/prepare", "api/v1/account-order", "api/v1/notify", dockRoutePlanPath, dockRoutePlanV1Path, "",
	}
	for mode, w := range removedPageModes(t) {
		form := ""
		if w.h.changes != nil {
			form = w.h.changes.prepareValue(w.session)
		}
		root := w.request(http.MethodGet, "", "", nil)
		if at := root.Header().Get("Location"); root.Code != http.StatusFound || at != w.h.state.pagePath()+studioPagePrefix {
			t.Errorf("%s: the session root answers %d and leads to %q", mode, root.Code, at)
		}
		if page := w.request(http.MethodGet, studioPagePrefix, "", nil); page.Code != http.StatusOK {
			t.Errorf("%s: Studio answers %d", mode, page.Code)
		}
		for _, path := range reads {
			if rec := w.request(http.MethodGet, path, "", nil); rec.Code != http.StatusNotFound {
				t.Errorf("%s: GET %s answers %d", mode, path, rec.Code)
			}
		}
		for _, path := range writes {
			if rec := w.request(http.MethodPost, path, `{"action":"pause"}`, sendingForm(form)); rec.Code != http.StatusForbidden || strings.TrimSpace(rec.Body.String()) != "refused" {
				t.Errorf("%s: POST %s answers %d %s", mode, path, rec.Code, rec.Body)
			}
		}
	}
}

func TestStudioChangesKeepEveryRequestCheck(t *testing.T) {
	w, _, _, handle, _, _ := setupStudioAccountsFixture(t, true, true)
	withoutAgentMarkers(t)
	f, err := registry.Load(w.h.changes.registry)
	if err != nil || len(f.Entries) == 0 {
		t.Fatalf("no fictional loop: %v", err)
	}
	loop := studioLoopsPrefix + dockKey(f.Entries[0].ID) + "/"
	account := `"account":"` + handle + `"`
	type change struct{ name, path, body string }
	changes := []change{
		{"pause", loop + "prepare", `{"action":"pause"}`},
		{"stop", loop + "prepare", `{"action":"stop"}`},
		{"resume", loop + "prepare", `{"action":"resume"}`},
		{"archive", loop + "prepare", `{"action":"archive"}`},
		{"unarchive", loop + "prepare", `{"action":"unarchive"}`},
		{"handoff approval", studioApprovalsPrefix + "prepare", `{"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"approve"}`},
		{"handoff rejection", studioApprovalsPrefix + "prepare", `{"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"reject"}`},
		{"timing switch", studioRoutesPrefix + "prepare", `{"action":"timing_off"}`},
		{"route order", studioRoutesPrefix + "prepare", `{"action":"follow_standard","loop":"` + dockKey(f.Entries[0].ID) + `"}`},
		{"send allowance", studioRoutesPrefix + "prepare", `{"action":"set_send_allowance","loop":"` + dockKey(f.Entries[0].ID) + `","allowance":5}`},
		{"account selection", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountReview + `",` + account + `}`},
		{"account sign-in", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountConnect + `","provider":"codex","label":"Example"}`},
		{"account quota", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountRefreshQuota + `",` + account + `}`},
		{"account usage updates", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountKeepUpdated + `",` + account + `}`},
		{"account removal", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountRemove + `",` + account + `}`},
		{"account order", studioAccountsPrefix + "prepare", `{"action":"` + studioActionAccountOrder + `","ids":["` + handle + `"]}`},
		{"notifications", studioSettingsPrefix + "prepare", `{"action":"set_notification_kind","kind":"disk","enabled":true}`},
	}
	person := w.h.changes.prepareValue(w.session)
	header := func(name, value string) func(*http.Request) {
		return func(r *http.Request) {
			r.Header.Set(panelFormHeader, person)
			if value == "" {
				r.Header.Del(name)
			} else {
				r.Header.Set(name, value)
			}
		}
	}
	refused := map[string]func(*http.Request){
		"foreign origin":           header("Origin", "https://evil.example.com"),
		"null origin":              header("Origin", "null"),
		"no origin":                header("Origin", ""),
		"another port":             header("Origin", "http://127.0.0.1:1"),
		"foreign host":             func(r *http.Request) { r.Header.Set(panelFormHeader, person); r.Host = "evil.example.com" },
		"cross-site":               header("Sec-Fetch-Site", "cross-site"),
		"same-site":                header("Sec-Fetch-Site", "same-site"),
		"no fetch metadata":        header("Sec-Fetch-Site", ""),
		"navigation":               header("Sec-Fetch-Mode", "navigate"),
		"form post":                header("Content-Type", "application/x-www-form-urlencoded"),
		"plain text":               header("Content-Type", "text/plain"),
		"no session cookie":        header("Cookie", ""),
		"another session's cookie": header("Cookie", panelCookieName+"="+strings.Repeat("a", 64)),
		"no form value":            sendingForm(""),
		"wrong form value":         sendingForm(strings.Repeat("0", len(person))),
	}
	for _, c := range changes {
		if rec := w.request(http.MethodPost, c.path, c.body, sendingForm(person)); rec.Code != http.StatusOK {
			t.Errorf("%s: the control request answers %d %s", c.name, rec.Code, rec.Body)
		}
		for name, edit := range refused {
			if rec := w.request(http.MethodPost, c.path, c.body, edit); rec.Code != http.StatusForbidden {
				t.Errorf("%s, %s: %d %s", c.name, name, rec.Code, rec.Body)
			}
		}
	}

	w.h.changes.controlsOnly = true
	for _, c := range changes {
		allowed := slices.Contains([]string{"pause", "stop", "resume"}, c.name)
		if rec := w.request(http.MethodPost, c.path, c.body, sendingForm(person)); (rec.Code == http.StatusForbidden) == allowed {
			t.Errorf("controls only, %s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
	w.h.changes.controlsOnly = false

	w.h.changes.caller = "thr_example_agent"
	w.h.changes.personSession = func(string) bool { return false }
	agent := w.h.changes.prepareValue(w.session)
	for _, c := range changes {
		allowed := slices.Contains([]string{"pause", "stop"}, c.name)
		rec := w.request(http.MethodPost, c.path, c.body, sendingForm(agent))
		offered := rec.Code == http.StatusOK && strings.Contains(rec.Body.String(), `"preview"`)
		if offered != allowed {
			t.Errorf("agent session, %s: %d %s", c.name, rec.Code, rec.Body)
		}
	}

	w.h.changes = nil
	for _, c := range changes {
		if rec := w.request(http.MethodPost, c.path, c.body, sendingForm(person)); rec.Code != http.StatusForbidden {
			t.Errorf("read-only, %s: %d %s", c.name, rec.Code, rec.Body)
		}
	}
}

func TestOnlyWindowsCarriesTheOldPageFiles(t *testing.T) {
	tool, err := exec.LookPath("go")
	if err != nil {
		t.Skip("the go command is not available")
	}
	for _, goos := range []string{"darwin", "linux", "windows"} {
		cmd := exec.Command(tool, "list", "-f", "{{range .EmbedFiles}}{{.}}\n{{end}}", ".")
		cmd.Env = append(os.Environ(), "GOOS="+goos)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v %s", goos, err, out)
		}
		files := strings.Fields(string(out))
		for name, want := range map[string]bool{
			"dockui/dock.css": true, "dockui/expired.js": true,
			"dockui/index.html": goos == "windows", "dockui/dock.js": goos == "windows", "dockui/routes-help.html": goos == "windows",
		} {
			if slices.Contains(files, name) != want {
				t.Errorf("%s: %s embedded %v, want %v", goos, name, !want, want)
			}
		}
	}
}

func sendingForm(value string) func(*http.Request) {
	return func(r *http.Request) { r.Header.Set(panelFormHeader, value) }
}

func TestStudioApprovalsRefuseRepeatedAndUnknownKeys(t *testing.T) {
	const good = `"kind":"handoff","id":"hreq_0123456789abcdef0123456789abcdef","action":"reject"`
	if _, ok := decodeStudioApprovalRequest(strings.NewReader(`{` + good + `}`)); !ok {
		t.Fatal("the control request was refused")
	}
	for _, extra := range []string{`"action":"approve"`, `"Action":"approve"`, `"id":"hreq_fedcba9876543210fedcba9876543210"`, `"resume":true`} {
		if _, ok := decodeStudioApprovalRequest(strings.NewReader(`{` + good + `,` + extra + `}`)); ok {
			t.Errorf("accepted %s", extra)
		}
	}
}

func withoutAgentMarkers(t *testing.T) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
}
