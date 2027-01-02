package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/control"
)

func menuOriginOnly(t *testing.T, value string) {
	t.Helper()
	for _, name := range completionMarkers {
		t.Setenv(name, "")
		os.Unsetenv(name)
	}
	t.Setenv(menuOriginVar, value)
}

func TestMenuOriginMarkerCountsAtEachSharedPersonCheck(t *testing.T) {
	for _, value := range []string{menuOriginAgent, ""} {
		t.Run("value "+value, func(t *testing.T) {
			menuOriginOnly(t, value)
			lookup := os.LookupEnv
			checks := map[string]bool{
				"enrollByPerson":     !enrollByPerson(),
				"fromAgentSession":   fromAgentSession(),
				"supervisedSession":  supervisedSession(),
				"overrideByPerson":   overrideByPerson() != nil,
				"cloudPersonRefusal": cloudPersonRefusal() != "",
				"panelCallerKind":    panelCallerKind() == "agent",
				"panelCallerHash":    panelCallerHash() != "",
				"studioTerminal":     studioTerminalCaller(lookup, func() bool { return false }) == "a menu an agent asked for",
				"cortexAgentMarker":  slices.Contains(cortexAgentMarker, menuOriginVar),
				"panelEnvironment":   slices.Contains(panelServerEnvironment(), menuOriginVar+"="+value),
				"panelWantedMode":    panelWantedMode(false, false) == panelControlsMode,
			}
			if _, person := timingCaller(lookup); !person {
				checks["timingCaller"] = true
			}
			if _, err := completionOrigin(lookup, completionDirectory, t.TempDir(), true); err != nil {
				checks["completionIssuer"] = true
			}
			procs := menuLoginProcs{
				100: {parent: 50, uid: 501, env: []string{"HOME=/Users/example"}},
				50:  {parent: 1, uid: 501, env: []string{menuOriginVar + "=" + value}},
			}
			checks["parentChain"] = peerChainAgent(procs, 100, 501)
			c, err := newPanelChanges(context.Background(), t.TempDir(), nil, dockNow, nil)
			if err != nil {
				t.Fatal(err)
			}
			c.personSession = func(string) bool { return true }
			checks["panelPersonCaller"] = !c.isPersonCaller() && !c.isPersonStudioSession("s") && c.nonPersonSessionReason("s") == menuOriginSession
			for _, name := range []string{"enrollByPerson", "fromAgentSession", "supervisedSession", "overrideByPerson", "cloudPersonRefusal", "panelCallerKind", "panelCallerHash", "studioTerminal", "cortexAgentMarker", "panelEnvironment", "panelWantedMode", "timingCaller", "completionIssuer", "parentChain", "panelPersonCaller"} {
				if !checks[name] {
					t.Errorf("%s does not treat %s as an agent's", name, menuOriginVar)
				}
			}
		})
	}
	t.Run("recorded caller", func(t *testing.T) {
		menuOriginOnly(t, menuOriginAgent)
		if got := recordedCaller(control.File{}); got != "unavailable" {
			t.Fatalf("a control change under the marker must not be recorded as a terminal's: %q", got)
		}
	})
	t.Run("without the marker", func(t *testing.T) {
		menuOriginOnly(t, "")
		os.Unsetenv(menuOriginVar)
		if !enrollByPerson() || fromAgentSession() || panelCallerKind() != "person" || panelCallerHash() != "" {
			t.Fatal("a session with no marker must stay a person's")
		}
	})
}

func TestMenuOriginClosedCommandList(t *testing.T) {
	allowed := [][]string{
		{"panel"}, {"panel", "list", "--json"}, {"panel", "status", "--json"}, {"panel", "stop"}, {"panel", "--allow-changes", "--studio"},
		{"panel", "--loop", "l000000000001", "--work"}, {"panel", "--account", "0123456789abcdef0123456789abcdef"},
		{"panel", "notify", "heartbeat", "--notifying=true", "--pid=4242"},
		{"__panel-server", "--panel-directory", "/private/example"}, {"registry", "list", "--json"}, {"accounts", "usage-worker", "--owner-stdin"},
		{"client", "status", "--id", "example", "--json"}, {"client", "review", "pause", "--loop", "l000000000001", "--json"},
		{"client", "review", "stop", "--all", "--json"}, {"client", "apply", "pause", "--loop", "l000000000001", "--expect", "abc", "--json"},
		{"client", "apply", "stop", "--all", "--expect", "l000000000001=abc", "--json"},
		{"menu", "status"}, {"menu", "quit-recorded", "--pid", "4242"}, {"menu", "login", "status"}, {"menu", "login", "off", "--from", "menu"}, {"menu", "login", "off", "--from", "system"},
		{"menu", "login", "registered", "--from", "system"}, {"menu", "login", "register-unconfirmed", "--from", "system"},
		{"menu", "login", "register-failed", "--from", "system", "--error", "other:1"},
	}
	refused := [][]string{
		{}, {"start"}, {"resume"}, {"reply", "hello"}, {"away", "start"}, {"init"}, {"menu", "open"}, {"menu"}, {"accounts", "connect"}, {"accounts"},
		{"registry", "remove"}, {"client", "resume", "example"}, {"client", "hold"}, {"client"}, {"client", "review"}, {"client", "apply"},
		{"client", "apply", "resume", "--loop", "l000000000001", "--expect", "abc", "--json"}, {"client", "review", "resume", "--loop", "l000000000001", "--json"},
		{"client", "apply", "archive", "--loop", "l000000000001", "--expect", "abc", "--json"}, {"client", "review", "archive", "--loop", "l000000000001", "--json"},
		{"client", "apply", "unarchive", "--loop", "l000000000001", "--expect", "abc", "--json"}, {"client", "review", "unarchive", "--loop", "l000000000001", "--json"},
		{"client", "apply", "--loop", "l000000000001", "pause"}, {"studio"}, {"studio", "--allow-changes"},
		{"panel", "notify", "set", "--kind", "limit", "--off"}, {"panel", "notify", "set", "--kind", "limit", "--on"}, {"panel", "notify"}, {"panel", "takeover"},
		{"menu", "agents", "on"}, {"menu", "agents", "off"}, {"menu", "agents", "status"}, {"menu", "login"}, {"menu", "login", "on", "--from", "menu"}, {"menu", "login", "not-now", "--from", "menu"}, {"menu", "login", "on"},
		{"lanes", "spawn"}, {"schedule", "enable"}, {"router", "service", "install"}, {"service", "install"}, {"cortex", "pack", "apply"}, {"no-such-command"},
	}
	for _, args := range allowed {
		if !menuOriginAllows(args) {
			t.Errorf("a limited menu runs %v", args)
		}
	}
	for _, args := range refused {
		if menuOriginAllows(args) {
			t.Errorf("a limited menu must not run %v", args)
		}
	}
	menuOriginOnly(t, menuOriginAgent)
	for _, args := range refused[1:] {
		var stderr strings.Builder
		if code := run(context.Background(), args, io.Discard, &stderr); code != exitFailed || strings.TrimSpace(stderr.String()) != menuOriginRefusal {
			t.Errorf("%v under the marker: exit %d, %q", args, code, stderr.String())
		}
	}
	for action := range panelActions {
		allowed := action == "pause" || action == "stop"
		if panelPersonOnlyActions[action] && allowed {
			t.Fatalf("%s is a person's action and a limited menu may not take it", action)
		}
		for _, command := range []string{"review", "apply"} {
			args := []string{"client", command, action, "--loop", "l000000000001"}
			if menuOriginAllows(args) != allowed {
				t.Errorf("%v under the marker: allowed %v, want %v", args, !allowed, allowed)
			}
			if allowed {
				continue
			}
			var out, stderr strings.Builder
			if code := clientCommand(env{context.Background(), &out, &stderr}, args[1:]); code != exitFailed || strings.TrimSpace(stderr.String()) != menuOriginRefusal {
				t.Errorf("the client command itself, %v under the marker: exit %d, %q", args, code, stderr.String())
			}
		}
		if menuOriginClientAction(action) != allowed {
			t.Errorf("menuOriginClientAction(%q) = %v", action, !allowed)
		}
	}
	menuLoginWorld(t, "darwin", true)
	menuLoginByPerson = enrollByPerson
	menuLoginInstall(t, true)
	dir := t.TempDir()
	for _, verb := range []string{"on", "not-now"} {
		var out bytes.Buffer
		if code := menuCommand(env{context.Background(), &out, &out}, []string{"login", verb, "--from", "menu", "--panel-directory", dir}); code == exitOK {
			t.Fatalf("the person check let menu login %s through under the marker: %q", verb, out.String())
		}
		if st := readMenuLoginState(dir); st.StartAtLogin || st.Asked {
			t.Fatalf("menu login %s changed the setting under the marker: %+v", verb, st)
		}
	}
	os.Unsetenv(menuOriginVar)
	for action := range panelActions {
		if !menuOriginClientAction(action) {
			t.Errorf("without the marker the client path must not refuse %s here", action)
		}
	}
}

func TestMenuOriginDecidesEveryTopLevelCommand(t *testing.T) {
	file, err := parser.ParseFile(token.NewFileSet(), "main.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	commands := map[string]bool{}
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != "run" {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			sw, ok := n.(*ast.SwitchStmt)
			if !ok {
				return true
			}
			if tag, ok := sw.Tag.(*ast.Ident); !ok || tag.Name != "cmd" {
				return true
			}
			for _, stmt := range sw.Body.List {
				for _, expr := range stmt.(*ast.CaseClause).List {
					if id, ok := expr.(*ast.Ident); ok && id.Name == "adoptCommandName" {
						commands[adoptCommandName] = true
						continue
					}
					lit, ok := expr.(*ast.BasicLit)
					if !ok {
						t.Errorf("a command case in run is not a plain word")
						continue
					}
					name, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatal(err)
					}
					commands[name] = true
				}
			}
			return true
		})
	}
	if len(commands) < 100 {
		t.Fatalf("read only %d commands from run; the test no longer sees the command switch", len(commands))
	}
	for name := range commands {
		_, allowed := menuOriginAllowed[name]
		refused := slices.Contains(menuOriginRefused, name)
		switch {
		case !allowed && !refused:
			t.Errorf("command %q has no decision for a limited menu: add it to menuOriginRefused, or to menuOriginAllowed with a rule", name)
		case allowed && refused:
			t.Errorf("command %q is both allowed and refused for a limited menu", name)
		}
	}
	for name := range menuOriginAllowed {
		if !commands[name] {
			t.Errorf("menuOriginAllowed names %q, which is not a command", name)
		}
	}
	seen := map[string]bool{}
	for _, name := range menuOriginRefused {
		if !commands[name] || seen[name] {
			t.Errorf("menuOriginRefused names %q, which is not a command or is listed twice", name)
		}
		seen[name] = true
		if menuOriginAllows([]string{name}) {
			t.Errorf("a limited menu must not run %q", name)
		}
	}
	want := []string{"__panel-server", "accounts", "client", "menu", "panel", "registry"}
	got := make([]string, 0, len(menuOriginAllowed))
	for name := range menuOriginAllowed {
		got = append(got, name)
	}
	slices.Sort(got)
	if !slices.Equal(got, want) {
		t.Errorf("the commands a limited menu may run changed to %v; change this list and the documents with it", got)
	}
}

func TestMenuOriginPanelServerNeverServesFullManagement(t *testing.T) {
	for _, tc := range []struct{ changes, controls, marked, full, loopControls bool }{
		{true, false, true, false, true},
		{true, true, true, false, true},
		{false, true, true, false, true},
		{false, false, true, false, false},
		{true, false, false, true, false},
		{true, true, false, true, false},
		{false, true, false, false, true},
		{false, false, false, false, false},
	} {
		if full, loopControls := panelServerAccess(tc.changes, tc.controls, tc.marked); full != tc.full || loopControls != tc.loopControls {
			t.Errorf("%+v: full %v, loop controls %v", tc, full, loopControls)
		}
	}
	src, err := os.ReadFile("panel_server.go")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(src), "panelServerAccess(*changes, *controls, menuOriginMarked())") || strings.Contains(string(src), "changes: *changes") {
		t.Fatal("the panel's background process must take its access from panelServerAccess and the marker")
	}
}

func TestMenuOriginStudioSessionIsNotAPersons(t *testing.T) {
	menuLoginWorld(t, "darwin", false)
	menuLoginInstall(t, true)
	w, d := newStudioWorld(t, "")
	t.Setenv(menuOriginVar, menuOriginAgent)
	w.h.changes.menuOrigin = menuOriginMarked()
	d.panelDir = t.TempDir()
	w.h.studio.telegramDir = t.TempDir()
	w.h.changes.controlsOnly = false
	person, err := w.h.state.newSessionFor(true)
	if err != nil {
		t.Fatal(err)
	}
	m := &studioMenuLoginWorld{t: t, w: w, dir: panelClientsDir(d.panelDir), person: person}
	for _, body := range []string{studioMenuLoginOnBody, studioMenuLoginNotNowBody, `{"action":"set_quiet_notifications","enabled":true}`} {
		if got := m.prepare(person, body); got.Code != http.StatusForbidden || !strings.Contains(got.Body.String(), menuOriginSession) {
			t.Fatalf("prepare %s must be refused with the menu's origin: %d %s", body, got.Code, got.Body)
		}
	}
	if doc := m.document(person); doc.CanEdit || doc.MenuLogin == nil || !doc.MenuLogin.CanTurnOff {
		t.Fatalf("the session may only turn Start at login off: %+v", doc.MenuLogin)
	}
	if panelPersonOnlyActions["resume"] != true || w.h.changes.isPersonStudioSession(person) {
		t.Fatal("resume must stay a person's, and this session is not one")
	}
}
