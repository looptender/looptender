package main

import (
	"bytes"
	"context"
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
	t.Setenv("CLAUDE_CONFIG_DIR", "/accounts/example-person-shell")
	old, oldGOOS := studioOpenStart, openGOOS
	openGOOS = "darwin"
	t.Cleanup(func() { studioOpenStart, openGOOS = old, oldGOOS })
	studioOpenStart = func(*exec.Cmd) error {
		t.Fatal("started without a stub")
		return nil
	}
	w, _, _, _, _, cfgPath := setupStudioAccountsFixture(t, true, person)
	stateDir := filepath.Join(filepath.Dir(cfgPath), "state")
	studioOpenTarget(t, stateDir, "primary", "CLAUDE_CONFIG_DIR", "")
	var info studioInfo
	_ = json.Unmarshal(w.request(http.MethodGet, studioAPIPrefix, "", nil).Body.Bytes(), &info)
	snap := studioOpenSnapshot(t, w)
	return w, stateDir, snap.Key, info.Form
}

func studioOpenTarget(t *testing.T, stateDir, target, env, home string) {
	t.Helper()
	dir := filepath.Join(stateDir, "targets", target)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session"), []byte(openExampleSession+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"version": 1, "name": env, "value": home})
	if err := os.WriteFile(filepath.Join(dir, "session-home.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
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

func studioOpenSession(t *testing.T, w studioWorld, key string, identifiers bool) (studioSession, map[string]studioOpenWay) {
	t.Helper()
	raw, err := w.h.changes.studioLoopSession(key, identifiers)
	var s studioSession
	if err != nil || json.Unmarshal(raw, &s) != nil {
		t.Fatalf("session: %v %s", err, raw)
	}
	ways := map[string]studioOpenWay{}
	for _, way := range s.Ways {
		ways[way.ID] = way
	}
	return s, ways
}

func TestStudioReadsTheSessionOnlyWhenAskedAndHidesWithheldCommands(t *testing.T) {
	w, stateDir, key, _ := studioOpenFixture(t, true)
	if raw := w.request(http.MethodGet, studioSnapshotPath, "", nil).Body.String(); strings.Contains(raw, openExampleSession) || strings.Contains(raw, `"turn"`) {
		t.Fatalf("the snapshot carries the session: %s", raw)
	}
	s, ways := studioOpenSession(t, w, key, true)
	if s.Key != key || s.State != "saved" || s.ID != openExampleSession || s.Turn != "never_run" || s.Provider != "claude-code" || s.Held || !s.CanPause || s.PersonOpen || s.Rule == "" {
		t.Fatalf("session %+v", s)
	}
	term, desk := ways["claude-code-terminal"], ways["claude-desktop"]
	if term.Allowed || term.Launch || term.Note != sessionopen.ReasonNotHeld || !term.Tried || term.Command != "" {
		t.Errorf("terminal before pause %+v", term)
	}
	if desk.Allowed || desk.Launch || !desk.DefaultLoginOnly || desk.Note != sessionopen.ReasonNotHeld || desk.Withheld {
		t.Errorf("desktop before pause %+v", desk)
	}
	if err := os.Remove(filepath.Join(stateDir, "targets", "primary", "session-home.json")); err != nil {
		t.Fatal(err)
	}
	_, ways = studioOpenSession(t, w, key, true)
	if desk := ways["claude-desktop"]; !desk.Withheld || desk.Command != "" || desk.Note != sessionopen.FolderNotOnRecord {
		t.Errorf("a withheld way shows its command: %+v", desk)
	}
	s, _ = studioOpenSession(t, w, key, false)
	if s.ID != "" || s.Ways[0].Command != "" {
		t.Errorf("identifiers without asking: %+v", s)
	}
}

func TestStudioPauseOpenAndHandBack(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, true)
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-desktop"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "Pause it first") {
		t.Fatalf("open before pause: %+v", r)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_hand_back"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "nothing to hand back") {
		t.Fatalf("hand back before pause: %+v", r)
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
	if s, ways := studioOpenSession(t, w, key, true); !s.PersonOpen || !s.Held || s.CanPause || !ways["claude-code-terminal"].Allowed || !strings.Contains(ways["claude-code-terminal"].Command, "env -u CLAUDE_CONFIG_DIR ") {
		t.Fatalf("after pause %+v", s)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-code-terminal"}`, form); r.Result == nil || !strings.Contains(r.Result.Text, "does not open a terminal") {
		t.Fatalf("terminal from Studio: %+v", r)
	}
	var started, startedEnv []string
	var startedDir string
	studioOpenStart = func(c *exec.Cmd) error {
		started, startedEnv, startedDir = c.Args, c.Env, c.Dir
		return nil
	}
	prep = studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-desktop"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Open" || started != nil {
		t.Fatalf("Claude desktop review: %+v %+v", prep, prep.Result)
	}
	wantCaveats(t, prep.Preview)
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
	_, _, _, accountDir := studioOpenAccountDirs(t, stateDir)
	studioOpenTarget(t, stateDir, "claude-headless", "CLAUDE_CONFIG_DIR", accountDir)
	if err := state.Save(stateDir, state.File{ActiveTarget: "claude-headless"}); err != nil {
		t.Fatal(err)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"claude-desktop"}`, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, sessionopen.DesktopOtherFolder) {
		t.Fatalf("Claude desktop on an account folder: %+v", r)
	}
	if err := state.Save(stateDir, state.File{ActiveTarget: "primary"}); err != nil {
		t.Fatal(err)
	}
	prep = studioMoveCall(t, w, key, "prepare", `{"action":"open_hand_back"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Hand back" {
		t.Fatalf("hand back review %+v", prep)
	}
	if _, err := control.Update(stateDir, func(c *control.File) { c.AwaitingUser = true }); err != nil {
		t.Fatal(err)
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_hand_back"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "still awaiting user") {
		t.Fatalf("hand back confirm %+v", done)
	}
	if ctl, _ := control.Load(stateDir); ctl.Paused || ctl.Note != "" || !ctl.AwaitingUser {
		t.Fatalf("hand back cleared more than its own pause: %+v", ctl)
	}
	if started != nil {
		t.Fatal("something was started after the desktop open")
	}
}

func studioOpenAccountDirs(t *testing.T, stateDir string) (string, string, string, string) {
	t.Helper()
	root := filepath.Dir(filepath.Dir(stateDir))
	return root, filepath.Join(root, "codex-b"), filepath.Join(root, "work"), filepath.Join(root, "claude-a")
}

func TestStudioCodexAppWaitsLikeEveryOtherWay(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, true)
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
	studioOpenTarget(t, stateDir, "primary", "CODEX_HOME", "")
	_, ways := studioOpenSession(t, w, key, true)
	if app := ways["codex-app"]; app.Allowed || app.Launch || app.Note != sessionopen.ReasonNotHeld {
		t.Fatalf("Codex app offered while the loop can wake: %+v", app)
	}
	if r := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"codex-app"}`, form); r.Preview != nil {
		t.Fatalf("Codex app reviewed while unpaused: %+v", r)
	}
	if err := control.Save(stateDir, control.File{Enabled: true, Paused: true, Note: openPersonNote}); err != nil {
		t.Fatal(err)
	}
	if err := writeOpenMarker(stateDir); err != nil {
		t.Fatal(err)
	}
	var started []string
	studioOpenStart = func(c *exec.Cmd) error {
		started = c.Args
		return nil
	}
	prep := studioMoveCall(t, w, key, "prepare", `{"action":"open_session","way":"codex-app"}`, form)
	if prep.Preview == nil || prep.Preview.Confirm != "Open" {
		t.Fatalf("open review %+v %+v", prep, prep.Result)
	}
	wantCaveats(t, prep.Preview)
	text, _ := json.Marshal(prep.Preview.Lines)
	for _, want := range []string{"Default login only", "type into it", "Hand the session back"} {
		if !strings.Contains(string(text), want) {
			t.Errorf("review lacks %q: %s", want, text)
		}
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_session","way":"codex-app"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("open confirm %+v", done)
	}
	if len(started) != 2 || started[1] != "codex://threads/"+openExampleSession {
		t.Fatalf("started %q", started)
	}
}

func TestStudioOpenPauseNeverChangesAHoldOrNote(t *testing.T) {
	for _, ctl := range []control.File{
		{Enabled: true, AwaitingUser: true, Note: "fictional question for the person"},
		{Enabled: true, Paused: true, Note: "fictional own pause"},
		{Enabled: true, Note: "fictional note"},
	} {
		w, stateDir, key, form := studioOpenFixture(t, true)
		if err := control.Save(stateDir, ctl); err != nil {
			t.Fatal(err)
		}
		before, _ := os.ReadFile(filepath.Join(stateDir, control.FileName))
		for _, body := range []string{`{"action":"open_pause"}`, `{"action":"open_hand_back"}`} {
			if r := studioMoveCall(t, w, key, "prepare", body, form); r.Preview != nil || r.Result == nil || !strings.Contains(r.Result.Text, "Nothing was changed") && !strings.Contains(r.Result.Text, "nothing was changed") {
				t.Fatalf("%+v %s: %+v", ctl, body, r.Result)
			}
		}
		if after, _ := os.ReadFile(filepath.Join(stateDir, control.FileName)); !bytes.Equal(before, after) {
			t.Fatalf("control changed:\n%s\n%s", before, after)
		}
	}
}

func TestStudioOpenRefusesAnAgentSession(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, false)
	for _, body := range []string{`{"action":"open_pause"}`, `{"action":"open_hand_back"}`, `{"action":"open_session","way":"claude-desktop"}`} {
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
	for _, body := range []string{`{"action":"open_session","way":"example-app"}`, `{"action":"open_session"}`, `{"action":"open_pause","way":"claude-desktop"}`, `{"action":"open_hand_back","way":"claude-desktop"}`, `{"action":"open_session","way":"claude-desktop","extra":1}`} {
		if _, ok := decodeStudioOpenRequest(strings.NewReader(body)); ok {
			t.Errorf("accepted %s", body)
		}
	}
}

func TestStudioHandBackAfterANewerNoteKeepsThatHold(t *testing.T) {
	w, stateDir, key, form := studioOpenFixture(t, true)
	prep := studioMoveCall(t, w, key, "prepare", `{"action":"open_pause"}`, form)
	if prep.Preview == nil {
		t.Fatalf("pause review %+v", prep)
	}
	if done := studioMoveCall(t, w, key, "confirm", `{"action":"open_pause"}`, prep.Preview.Form); done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("pause confirm %+v", done)
	}
	if _, err := control.Update(stateDir, func(c *control.File) { c.AwaitingUser, c.Note = true, "fictional question for the person" }); err != nil {
		t.Fatal(err)
	}
	if s, _ := studioOpenSession(t, w, key, true); !s.PersonOpen {
		t.Fatalf("a newer note hid the person's pause: %+v", s)
	}
	prep = studioMoveCall(t, w, key, "prepare", `{"action":"open_hand_back"}`, form)
	if prep.Preview == nil {
		t.Fatalf("hand back review %+v", prep)
	}
	done := studioMoveCall(t, w, key, "confirm", `{"action":"open_hand_back"}`, prep.Preview.Form)
	if done.Result == nil || done.Result.Outcome != "done" || !strings.Contains(done.Result.Text, "still awaiting user") {
		t.Fatalf("hand back %+v", done.Result)
	}
	ctl, err := control.Load(stateDir)
	if err != nil || ctl.Paused || !ctl.AwaitingUser || ctl.Note != "fictional question for the person" {
		t.Fatalf("hand back changed more than its own pause: %+v", ctl)
	}
	if s, _ := studioOpenSession(t, w, key, true); s.PersonOpen {
		t.Fatalf("still open by a person: %+v", s)
	}
}

func TestStudioReadsTheSessionWithChangesOff(t *testing.T) {
	w, _, key, _ := studioOpenFixture(t, true)
	b := studioBackend{api: w.h.studio, handler: &panelHandler{}}
	raw, err := b.LoopSession(context.Background(), key)
	var s studioSession
	if err != nil || json.Unmarshal(raw, &s) != nil || s.ID != openExampleSession || s.Turn == "" {
		t.Fatalf("changes off: %v %s", err, raw)
	}
}
