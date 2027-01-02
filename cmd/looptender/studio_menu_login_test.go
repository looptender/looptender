package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const (
	studioMenuLoginOnBody     = `{"action":"set_menu_start_at_login","enabled":true}`
	studioMenuLoginOffBody    = `{"action":"set_menu_start_at_login","enabled":false}`
	studioMenuLoginNotNowBody = `{"action":"answer_menu_start_at_login_not_now"}`
)

type studioMenuLoginWorld struct {
	t      *testing.T
	w      studioWorld
	dir    string
	person string
}

func newStudioMenuLoginWorld(t *testing.T, withApp bool) *studioMenuLoginWorld {
	t.Helper()
	menuLoginWorld(t, "darwin", false)
	menuLoginInstall(t, withApp)
	w, d := newStudioWorld(t, "")
	d.panelDir = t.TempDir()
	w.h.studio.telegramDir = t.TempDir()
	w.h.changes.controlsOnly = false
	person, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	return &studioMenuLoginWorld{t: t, w: w, dir: panelClientsDir(d.panelDir), person: person}
}

func (m *studioMenuLoginWorld) send(session, method, rest, body, form string) *httptest.ResponseRecorder {
	return m.w.request(method, rest, body, func(r *http.Request) {
		r.Header.Del("Cookie")
		r.AddCookie(&http.Cookie{Name: panelCookieName, Value: session})
		if form != "" {
			r.Header.Set(panelFormHeader, form)
		}
	})
}

func (m *studioMenuLoginWorld) prepare(session, body string) *httptest.ResponseRecorder {
	return m.send(session, http.MethodPost, studioSettingsPrefix+"prepare", body, m.w.h.changes.prepareValue(session))
}

func (m *studioMenuLoginWorld) confirm(session, action, form string) *httptest.ResponseRecorder {
	return m.send(session, http.MethodPost, studioSettingsPrefix+"confirm", `{"action":"`+action+`"}`, form)
}

func (m *studioMenuLoginWorld) review(session, body string) string {
	m.t.Helper()
	got := m.prepare(session, body)
	var reply panelChangeReply
	if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil || reply.Preview == nil || reply.Preview.Form == "" {
		m.t.Fatalf("prepare %s: %d %s", body, got.Code, got.Body)
	}
	return reply.Preview.Form
}

func (m *studioMenuLoginWorld) result(got *httptest.ResponseRecorder) *panelResult {
	m.t.Helper()
	var reply panelChangeReply
	if err := json.Unmarshal(got.Body.Bytes(), &reply); err != nil || reply.Result == nil {
		m.t.Fatalf("no result: %d %s", got.Code, got.Body)
	}
	return reply.Result
}

func (m *studioMenuLoginWorld) document(session string) studioSettingsDocument {
	m.t.Helper()
	got := m.send(session, http.MethodGet, studioSettingsPath, "", "")
	studioValidateServed(m.t, "settingsDoc", got.Body.Bytes())
	var doc studioSettingsDocument
	if err := json.Unmarshal(got.Body.Bytes(), &doc); err != nil {
		m.t.Fatalf("settings: %d %s", got.Code, got.Body)
	}
	return doc
}

func (m *studioMenuLoginWorld) state() menuLoginState {
	return *readMenuLoginState(m.dir)
}

func TestStudioSettingsStartAtLoginReviewAndConfirm(t *testing.T) {
	m := newStudioMenuLoginWorld(t, true)
	login := m.document(m.person).MenuLogin
	if login == nil || !login.Offered || login.StartAtLogin || login.Asked || login.Problem != "" || !login.CanTurnOff {
		t.Fatalf("settings must carry the switch, off and not asked: %+v", login)
	}
	if got := m.prepare(m.person, `{"action":"answer_menu_start_at_login_not_now","enabled":false}`); got.Code != http.StatusBadRequest {
		t.Fatalf("not-now takes no fields: %d %s", got.Code, got.Body)
	}
	if got := m.prepare(m.person, `{"action":"set_menu_start_at_login"}`); got.Code != http.StatusBadRequest {
		t.Fatalf("the switch needs a value: %d %s", got.Code, got.Body)
	}
	if got := m.send(m.person, http.MethodPost, studioSettingsPrefix+"prepare", studioMenuLoginOnBody, "wrong"); got.Code != http.StatusForbidden {
		t.Fatalf("prepare needs the session's form value: %d %s", got.Code, got.Body)
	}

	var preview panelChangeReply
	if err := json.Unmarshal(m.prepare(m.person, studioMenuLoginOnBody).Body.Bytes(), &preview); err != nil || preview.Preview == nil {
		t.Fatalf("prepare: %v %+v", err, preview)
	}
	if lines, _ := json.Marshal(preview.Preview.Lines); !strings.Contains(string(lines), menuLoginQuestion) {
		t.Fatalf("the review must ask the setup question: %s", lines)
	}
	stale := preview.Preview.Form
	if st := m.state(); st.StartAtLogin || st.Asked {
		t.Fatalf("prepare changed the setting: %+v", st)
	}
	if _, err := setMenuLogin(m.dir, menuLoginChange{answer: true, from: menuLoginFromTerminal}, true, time.Now()); err != nil {
		t.Fatal(err)
	}
	if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, stale)); got.Outcome != "review_again" || m.state().StartAtLogin {
		t.Fatalf("a review made before the setting changed must not apply: %+v", got)
	}

	fresh := m.review(m.person, studioMenuLoginOnBody)
	if got := m.result(m.confirm(m.person, studioActionMenuLoginNotNow, fresh)); got.Outcome != "review_again" || m.state().StartAtLogin {
		t.Fatalf("a review must not confirm as another action: %+v", got)
	}
	fresh = m.review(m.person, studioMenuLoginOnBody)
	if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, fresh)); got.Outcome != "done" || !strings.HasPrefix(got.Text, "Start at login: on") {
		t.Fatalf("confirm: %+v", got)
	}
	if st := m.state(); !st.StartAtLogin || !st.Asked || st.Register != menuLoginRegisterPending {
		t.Fatalf("after confirm: %+v", st)
	}
	if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, fresh)); got.Outcome != "review_again" {
		t.Fatalf("a used review must not apply again: %+v", got)
	}
	if login := m.document(m.person).MenuLogin; login == nil || !login.StartAtLogin || !login.Asked {
		t.Fatalf("settings after turning on: %+v", login)
	}
	off := m.review(m.person, studioMenuLoginOffBody)
	if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, off)); got.Outcome != "done" || m.state().StartAtLogin {
		t.Fatalf("turning off: %+v", got)
	}
}

func TestStudioSettingsStartAtLoginNotNow(t *testing.T) {
	m := newStudioMenuLoginWorld(t, true)
	form := m.review(m.person, studioMenuLoginNotNowBody)
	if st := m.state(); st.Asked {
		t.Fatalf("prepare answered the question: %+v", st)
	}
	if got := m.result(m.confirm(m.person, studioActionMenuLoginNotNow, form)); got.Outcome != "done" {
		t.Fatalf("confirm: %+v", got)
	}
	if st := m.state(); st.StartAtLogin || !st.Asked {
		t.Fatalf("not-now must leave it off and asked: %+v", st)
	}
}

func TestStudioSettingsStartAtLoginOnAndNotNowNeedAPersonAtPrepareAndConfirm(t *testing.T) {
	kinds := []struct {
		name  string
		enter func(m *studioMenuLoginWorld) string
	}{
		{"an agent's session", func(m *studioMenuLoginWorld) string { return m.w.session }},
		{"a BB thread", func(m *studioMenuLoginWorld) string { m.w.h.changes.caller = "thr_example123"; return m.person }},
		{"a supervised session", func(m *studioMenuLoginWorld) string { m.w.h.changes.supervised = true; return m.person }},
		{"loop controls only", func(m *studioMenuLoginWorld) string { m.w.h.changes.controlsOnly = true; return m.person }},
	}
	actions := []struct{ action, body string }{
		{studioActionSetMenuLogin, studioMenuLoginOnBody},
		{studioActionMenuLoginNotNow, studioMenuLoginNotNowBody},
	}
	for _, k := range kinds {
		for _, a := range actions {
			t.Run(k.name+" "+a.action, func(t *testing.T) {
				m := newStudioMenuLoginWorld(t, true)
				form := m.review(m.person, a.body)
				session := k.enter(m)
				if got := m.prepare(session, a.body); got.Code != http.StatusForbidden {
					t.Fatalf("prepare must be refused: %d %s", got.Code, got.Body)
				}
				if got := m.confirm(session, a.action, form); got.Code != http.StatusForbidden {
					t.Fatalf("confirm must be refused: %d %s", got.Code, got.Body)
				}
				if st := m.state(); st.StartAtLogin || st.Asked {
					t.Fatalf("a refused request changed the setting: %+v", st)
				}
				if login := m.document(session).MenuLogin; login == nil || !login.CanTurnOff || m.document(session).CanEdit {
					t.Fatalf("the session may only turn it off: %+v", login)
				}
			})
		}
	}
	t.Run("a read-only session", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, true)
		form := m.review(m.person, studioMenuLoginOnBody)
		value := m.w.h.changes.prepareValue(m.person)
		m.w.h.changes = nil
		for _, body := range []string{studioMenuLoginOnBody, studioMenuLoginNotNowBody, studioMenuLoginOffBody} {
			if got := m.send(m.person, http.MethodPost, studioSettingsPrefix+"prepare", body, value); got.Code != http.StatusForbidden {
				t.Fatalf("prepare %s must be refused: %d %s", body, got.Code, got.Body)
			}
		}
		if got := m.confirm(m.person, studioActionSetMenuLogin, form); got.Code != http.StatusForbidden {
			t.Fatalf("confirm must be refused: %d %s", got.Code, got.Body)
		}
		if login := m.document(m.person).MenuLogin; login == nil || login.CanTurnOff || login.StartAtLogin {
			t.Fatalf("a read-only session changes nothing: %+v", login)
		}
	})
}

func TestStudioSettingsControlsOnlyRefusalTextForANonPerson(t *testing.T) {
	m := newStudioMenuLoginWorld(t, true)
	m.w.h.changes.controlsOnly = true
	generic := "refused: " + m.w.h.changes.nonPersonSessionReason(m.w.session) + "\n"
	if strings.Contains(generic, "Settings changes require") || len(generic) < 40 {
		t.Fatalf("unexpected reason %q", generic)
	}
	for _, body := range []string{studioMenuLoginOnBody, studioMenuLoginNotNowBody, `{"action":"set_quiet_notifications","enabled":true}`, `{"action":"no_such_action"}`} {
		if got := m.prepare(m.w.session, body); got.Code != http.StatusForbidden || got.Body.String() != generic {
			t.Fatalf("prepare %s from a session without person authority: %d %q", body, got.Code, got.Body)
		}
	}
	m.w.h.changes.caller = "thr_example123"
	if got := m.prepare(m.person, studioMenuLoginOnBody); got.Code != http.StatusForbidden || got.Body.String() != "refused: "+m.w.h.changes.nonPersonSessionReason(m.person)+"\n" || strings.Contains(got.Body.String(), "Settings changes require") {
		t.Fatalf("prepare from a BB thread's controls-only Studio: %d %q", got.Code, got.Body)
	}
	m.w.h.changes.caller = ""
	if got := m.prepare(m.person, studioMenuLoginOnBody); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), "--allow-changes --studio for settings changes") {
		t.Fatalf("prepare from a person's controls-only Studio: %d %q", got.Code, got.Body)
	}
}

func TestStudioSettingsStartAtLoginIsRefusedRemotely(t *testing.T) {
	menuLoginWorld(t, "darwin", false)
	menuLoginInstall(t, true)
	h := newRemoteHarness(t)
	h.rs.studio.telegramDir = t.TempDir()
	h.pairAndSignIn()
	got := h.do(http.MethodGet, "/api/v2/settings", nil, nil)
	studioValidateServed(t, "settingsDoc", got.Body.Bytes())
	var doc studioSettingsDocument
	if err := json.Unmarshal(got.Body.Bytes(), &doc); err != nil || !doc.Remote || doc.MenuLogin != nil {
		t.Fatalf("a remote session is not shown the setting: %v %+v", err, doc.MenuLogin)
	}
	bodies := []map[string]any{
		{"action": studioActionSetMenuLogin, "enabled": true},
		{"action": studioActionSetMenuLogin, "enabled": false},
		{"action": studioActionMenuLoginNotNow},
		{"action": studioActionSetMenuLogin},
	}
	for _, path := range []string{"/api/v2/settings/prepare", "/api/v2/settings/confirm"} {
		for _, body := range bodies {
			if got := h.do(http.MethodPost, path, body, nil); got.Code != http.StatusForbidden {
				t.Fatalf("remote POST %s %v must be refused: %d %s", path, body, got.Code, got.Body)
			}
		}
	}
}

func TestStudioSettingsStartAtLoginOffFromAnyLocalSessionLeavesTheQuestion(t *testing.T) {
	kinds := []struct {
		name  string
		enter func(m *studioMenuLoginWorld) string
	}{
		{"an agent's session", func(m *studioMenuLoginWorld) string { return m.w.session }},
		{"a BB thread", func(m *studioMenuLoginWorld) string { m.w.h.changes.caller = "thr_example123"; return m.person }},
		{"a supervised session", func(m *studioMenuLoginWorld) string { m.w.h.changes.supervised = true; return m.person }},
	}
	for _, k := range kinds {
		t.Run(k.name, func(t *testing.T) {
			m := newStudioMenuLoginWorld(t, true)
			if err := notifyWrite(m.dir, menuLoginFile, menuLoginRecord{Version: menuLoginVersion, StartAtLogin: true}); err != nil {
				t.Fatal(err)
			}
			session := k.enter(m)
			form := m.review(session, studioMenuLoginOffBody)
			if !m.state().StartAtLogin {
				t.Fatal("prepare changed the setting")
			}
			if got := m.confirm(session, studioActionMenuLoginNotNow, form); got.Code != http.StatusForbidden {
				t.Fatalf("an off review must not answer the question: %d %s", got.Code, got.Body)
			}
			if got := m.result(m.confirm(session, studioActionSetMenuLogin, form)); got.Outcome != "done" {
				t.Fatalf("confirm: %+v", got)
			}
			if st := m.state(); st.StartAtLogin || st.Asked {
				t.Fatalf("off from a session that is not a person's must turn it off and leave the question unanswered: %+v", st)
			}
			if got := m.confirm(session, studioActionSetMenuLogin, form); got.Code != http.StatusForbidden {
				t.Fatalf("a used off review opens nothing: %d %s", got.Code, got.Body)
			}
		})
	}
	t.Run("a person with loop controls only", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, true)
		on := true
		if _, err := setMenuLogin(m.dir, menuLoginChange{on: &on, from: menuLoginFromTerminal}, true, time.Now()); err != nil {
			t.Fatal(err)
		}
		m.w.h.changes.controlsOnly = true
		other, err := m.w.h.state.newSessionFor(true)
		if err != nil {
			t.Fatal(err)
		}
		form := m.review(m.person, studioMenuLoginOffBody)
		if got := m.confirm(other, studioActionSetMenuLogin, form); got.Code != http.StatusForbidden || !m.state().StartAtLogin {
			t.Fatalf("another session must not use the review: %d %s", got.Code, got.Body)
		}
		if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, form)); got.Outcome != "done" || m.state().StartAtLogin {
			t.Fatalf("confirm: %+v", got)
		}
	})
}

func TestStudioSettingsStartAtLoginProblemsAndMissingParts(t *testing.T) {
	t.Run("a record this build cannot read", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, true)
		if err := os.MkdirAll(m.dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(m.dir, menuLoginFile), []byte(`{"version":99,"startAtLogin":true}`), 0o600); err != nil {
			t.Fatal(err)
		}
		login := m.document(m.person).MenuLogin
		if login == nil || login.Problem != studioMenuLoginNewer || login.CanTurnOff {
			t.Fatalf("settings must say the problem and offer no switch: %+v", login)
		}
		for _, body := range []string{studioMenuLoginOnBody, studioMenuLoginOffBody, studioMenuLoginNotNowBody} {
			if got := m.result(m.prepare(m.person, body)); got.Outcome != "refused" || !strings.Contains(got.Text, "looptender menu login off") {
				t.Fatalf("prepare %s: %+v", body, got)
			}
		}
		off := false
		if _, err := setMenuLogin(m.dir, menuLoginChange{on: &off, from: menuLoginFromTerminal}, false, time.Now()); err != nil {
			t.Fatal(err)
		}
		if login := m.document(m.person).MenuLogin; login == nil || login.Problem != studioMenuLoginOffAsked {
			t.Fatalf("settings must say off was asked for: %+v", login)
		}
	})
	t.Run("no menu app in the install", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, false)
		if got := m.result(m.prepare(m.person, studioMenuLoginOnBody)); got.Outcome != "refused" || got.Text != menuLoginNoApp {
			t.Fatalf("prepare: %+v", got)
		}
		if got := m.review(m.person, studioMenuLoginOffBody); got == "" {
			t.Fatal("off needs no menu app")
		}
	})
	t.Run("the menu app removed after the review", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, true)
		form := m.review(m.person, studioMenuLoginOnBody)
		menuLoginInstall(t, false)
		if got := m.result(m.confirm(m.person, studioActionSetMenuLogin, form)); got.Outcome != "refused" || got.Text != menuLoginNoApp || m.state().StartAtLogin {
			t.Fatalf("confirm: %+v", got)
		}
	})
	t.Run("a system with no menu app", func(t *testing.T) {
		m := newStudioMenuLoginWorld(t, true)
		menuLoginOS = "linux"
		if login := m.document(m.person).MenuLogin; login != nil {
			t.Fatalf("settings must leave the setting out: %+v", login)
		}
		for _, body := range []string{studioMenuLoginOnBody, studioMenuLoginOffBody, studioMenuLoginNotNowBody} {
			if got := m.result(m.prepare(m.person, body)); got.Outcome != "refused" {
				t.Fatalf("prepare %s: %+v", body, got)
			}
		}
	})
}
