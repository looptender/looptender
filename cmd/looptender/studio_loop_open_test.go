package main

import (
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/sessionopen"
	"github.com/looptender/looptender/internal/state"
)

const openExampleSession = "00000000-0000-4000-8000-0000000000aa"

func studioOpenFixture(t *testing.T, person bool) (studioWorld, string, string, string) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	old, oldGOOS := studioOpenStart, openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { studioOpenStart, openGOOS = old, oldGOOS })
	studioOpenStart = func(*exec.Cmd) error {
		t.Fatal("started without a stub")
		return nil
	}
	w, _, _, _, _, cfgPath := setupStudioAccountsFixture(t, true, person)
	stateDir := filepath.Join(filepath.Dir(cfgPath), "state")
	target := filepath.Join(stateDir, "targets", "primary")
	if err := os.MkdirAll(target, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(target, "session"), []byte(openExampleSession+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var info studioInfo
	_ = json.Unmarshal(w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info)
	snap := studioOpenSnapshot(t, w)
	return w, stateDir, snap.Key, info.Form
}

func studioOpenSnapshot(t *testing.T, w studioWorld) studioLoop {
	t.Helper()
	w.h.changes.reader.forget()
	var snap studioSnapshot
	if rec := w.request(http.MethodGet, studioSnapshotPath, "", nil); rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &snap) != nil || len(snap.Loops) != 1 {
		t.Fatalf("snapshot: %d %s", rec.Code, rec.Body)
	}
	return snap.Loops[0]
}

func TestStudioShowsTheSessionAndHowToOpenIt(t *testing.T) {
	w, _, _, _ := studioOpenFixture(t, true)
	s := studioOpenSnapshot(t, w).Session
	if s == nil || s.State != "saved" || s.Turn != "never_run" || s.Provider != "claude-code" || s.PersonOpen || s.Rule == "" {
		t.Fatalf("session %+v", s)
	}
	ids := map[string]studioOpenWay{}
	for _, way := range s.Ways {
		ids[way.ID] = way
	}
	term, desk := ids["claude-code-terminal"], ids["claude-desktop"]
	if term.Allowed || term.Launch || !strings.Contains(term.Note, "Pause the loop first") {
		t.Errorf("terminal before pause %+v", term)
	}
	if desk.Launch || desk.Allowed || !desk.DefaultLoginOnly || desk.Setup != openClaudeSetupText || !strings.Contains(desk.Note, "Pause the loop first") {
		t.Errorf("desktop before pause %+v", desk)
	}
}

func TestStudioPauseForAPersonThenOpen(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, true)
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-code-terminal"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "Pause the loop first") {
		t.Fatalf("open before pause: %+v", r)
	}
	prep := studioMoveCall(t, w, key, "prepare", `{"action":"open_pause"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Pause" {
		t.Fatalf("pause review %+v", prep)
	}
	if ctl, _ := control.Load(stateDir); ctl.Paused {
		t.Fatal("the review paused the loop")
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_pause"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("pause confirm %+v", done)
	}
	ctl, err := control.Load(stateDir)
	if err != nil || !ctl.Paused || ctl.Note != openPersonNote || ctl.Stop || ctl.AwaitingUser {
		t.Fatalf("not an ordinary pause for a person: %+v", ctl)
	}
	s := studioOpenSnapshot(t, w).Session
	if s == nil || !s.PersonOpen || !s.Paused {
		t.Fatalf("after pause %+v", s)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-code-terminal"}`, form); r.Result == nil || !strings.Contains(r.Result.Text, "does not open a terminal") {
		t.Fatalf("terminal from Studio: %+v", r)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(stateDir, "example-account"))
	var started []string
	var startedEnv []string
	var startedDir string
	studioOpenStart = func(c *exec.Cmd) error {
		started, startedEnv, startedDir = c.Args, c.Env, c.Dir
		return nil
	}
	prep = studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-desktop"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Open" || started != nil {
		t.Fatalf("Claude desktop review on the default folder: %+v %+v", prep, prep.Result)
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_session","way":"claude-desktop"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("Claude desktop confirm %+v", done)
	}
	if len(started) != 4 || started[1] != "--desktop" || started[2] != "--resume" || started[3] != openExampleSession || startedDir == "" {
		t.Fatalf("Claude desktop started %q in %q", started, startedDir)
	}
	for _, kv := range startedEnv {
		if strings.HasPrefix(kv, "CLAUDE_CONFIG_DIR=") {
			t.Fatalf("Claude desktop inherited %s", kv)
		}
	}
	started = nil
	claude := filepath.Join(stateDir, "targets", "claude-headless")
	if err := os.MkdirAll(claude, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claude, "session"), []byte(openExampleSession+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, state.File{ActiveTarget: "claude-headless"}); err != nil {
		t.Fatal(err)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-desktop"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, sessionopen.DesktopOtherFolder) {
		t.Fatalf("Claude desktop on an account folder: %+v", r)
	}
	codex := filepath.Join(stateDir, "targets", "codex-headless")
	if err := os.MkdirAll(codex, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(codex, "session"), []byte(openExampleSession+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, state.File{ActiveTarget: "codex-headless"}); err != nil {
		t.Fatal(err)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"codex-app"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "its own CODEX_HOME") {
		t.Fatalf("Codex app on a route with its own home: %+v", r)
	}
	cfgPath := filepath.Join(filepath.Dir(stateDir), "looptender.yaml")
	raw, err := os.ReadFile(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	cfgText := strings.Replace(strings.Replace(string(raw), "adapter: claude\n", "adapter: codex\n", 1), "  claude:\n", "  codex:\n", 1)
	cfgText = strings.Replace(strings.Replace(cfgText, "provider: claude-code\n", "provider: codex\n", 1), "    model: example-primary\n", "", 1)
	if err := os.WriteFile(cfgPath, []byte(cfgText), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := state.Save(stateDir, state.File{ActiveTarget: "primary"}); err != nil {
		t.Fatal(err)
	}
	prep = studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"codex-app"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Open" {
		t.Fatalf("open review %+v %+v", prep, prep.Result)
	}
	text, _ := json.Marshal(prep.Preview.Lines)
	for _, want := range []string{"Default login only", "Codex app"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("review lacks %q: %s", want, text)
		}
	}
	if started != nil {
		t.Fatal("the review started the app")
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_session","way":"codex-app"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("open confirm %+v", done)
	}
	if len(started) != 2 || started[1] != "codex://threads/"+openExampleSession {
		t.Fatalf("started %q", started)
	}
}

func TestStudioOpenRefusesAnAgentSession(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, false)
	for _, body := range []string{`{"action":"open_pause"}`, `{"action":"open_session","way":"claude-desktop"}`} {
		rec := w.request(http.MethodPost, studioLoopsPrefix+key+"/prepare", body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
		var reply panelChangeReply
		_ = json.Unmarshal(rec.Body.Bytes(), &reply)
		if rec.Code == 200 && reply.Preview != nil {
			t.Fatalf("%s: an agent session got a review", body)
		}
	}
	if ctl, _ := control.Load(stateDir); ctl.Paused {
		t.Fatal("an agent session paused the loop")
	}
}

func TestStudioOpenRejectsUnknownWays(t *testing.T) {
	for _, body := range []string{`{"action":"open_session","way":"example-app"}`, `{"action":"open_session"}`, `{"action":"open_pause","way":"claude-desktop"}`, `{"action":"open_session","way":"claude-desktop","extra":1}`} {
		if _, ok := decodeStudioOpenRequest(strings.NewReader(body)); ok {
			t.Errorf("accepted %s", body)
		}
	}
}
