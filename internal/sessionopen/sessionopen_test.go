package sessionopen

import (
	"reflect"
	"strings"
	"testing"
)

const fictionalSession = "00000000-0000-4000-8000-00000000c0de"

func TestWaysPerProvider(t *testing.T) {
	home := "/home/example"
	for _, tc := range []struct {
		name     string
		in       Input
		provider string
		ways     map[string]string
	}{
		{
			name:     "claude default login",
			in:       Input{Adapter: "claude", Workdir: "/work/example repo", Session: fictionalSession, UserHome: home, GOOS: "darwin"},
			provider: "claude-code",
			ways: map[string]string{
				"claude-code-terminal": "cd '/work/example repo' && claude --resume " + fictionalSession,
				"claude-desktop":       "cd '/work/example repo' && claude --desktop --resume " + fictionalSession,
			},
		},
		{
			name:     "codex default login",
			in:       Input{Adapter: "codex", CLI: "/opt/example/codex", Workdir: "/work/example", Session: fictionalSession, UserHome: home, GOOS: "darwin"},
			provider: "codex",
			ways: map[string]string{
				"codex-app":      "open codex://threads/" + fictionalSession,
				"codex-terminal": "cd /work/example && /opt/example/codex resume " + fictionalSession,
			},
		},
		{
			name:     "antigravity",
			in:       Input{Adapter: "antigravity", Workdir: "/work/example", Session: fictionalSession, UserHome: home, GOOS: "linux"},
			provider: "antigravity",
			ways:     map[string]string{"antigravity-terminal": "cd /work/example && agy --conversation " + fictionalSession},
		},
		{
			name:     "grok build on ACP",
			in:       Input{Adapter: "cursor", ACP: true, Workdir: "/work/example", Env: map[string]string{"GROK_HOME": "/accounts/example/grok"}, Session: fictionalSession, UserHome: home, GOOS: "darwin"},
			provider: "grok-build",
			ways:     map[string]string{"grok-build-terminal": "cd /work/example && GROK_HOME=/accounts/example/grok grok --resume " + fictionalSession},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := Ways(tc.in)
			if r.Unsupported != "" || r.Provider != tc.provider {
				t.Fatalf("result %+v", r)
			}
			got := map[string]string{}
			for _, w := range r.Ways {
				if w.Doc == "" || !strings.HasPrefix(w.Doc, "https://") {
					t.Errorf("%s has no doc link", w.ID)
				}
				if w.Unavailable != "" {
					t.Errorf("%s unavailable on the default login: %s", w.ID, w.Unavailable)
				}
				if w.ID == "claude-desktop" && (w.Clear != "CLAUDE_CONFIG_DIR" || len(w.Env) != 0) {
					t.Errorf("Claude desktop would inherit a config folder: %+v", w)
				}
				got[w.ID] = w.Command
			}
			if !reflect.DeepEqual(got, tc.ways) {
				t.Fatalf("ways\n got %v\nwant %v", got, tc.ways)
			}
		})
	}
}

func TestNonDefaultConfigDirectoryKeepsTheTerminalAndWithholdsTheApp(t *testing.T) {
	for _, tc := range []struct {
		adapter, env, terminal, app string
	}{
		{"claude", "CLAUDE_CONFIG_DIR", "claude-code-terminal", "claude-desktop"},
		{"codex", "CODEX_HOME", "codex-terminal", "codex-app"},
	} {
		r := Ways(Input{Adapter: tc.adapter, Workdir: "/work/example", Env: map[string]string{tc.env: "/accounts/example-b"}, Session: fictionalSession, UserHome: "/home/example", GOOS: "darwin"})
		for _, w := range r.Ways {
			switch w.ID {
			case tc.terminal:
				if w.Unavailable != "" || !strings.Contains(w.Command, tc.env+"=/accounts/example-b ") {
					t.Errorf("%s: terminal way %+v", tc.adapter, w)
				}
			case tc.app:
				if !w.DefaultLoginOnly || w.Unavailable == "" || len(w.Env) != 0 || (w.ID == "claude-desktop" && w.Unavailable != DesktopOtherFolder) {
					t.Errorf("%s: app way on another login %+v", tc.adapter, w)
				}
			}
		}
		same := Ways(Input{Adapter: tc.adapter, Env: map[string]string{tc.env: "/home/example/." + map[string]string{"claude": "claude", "codex": "codex"}[tc.adapter]}, Session: fictionalSession, UserHome: "/home/example", GOOS: "darwin"})
		for _, w := range same.Ways {
			if w.Unavailable != "" {
				t.Errorf("%s: the default directory named explicitly was refused: %+v", tc.adapter, w)
			}
		}
	}
}

func TestUnsupportedSaysSoPlainly(t *testing.T) {
	for _, in := range []Input{
		{Adapter: "bb"},
		{Adapter: "process"},
		{Adapter: "sessionpipe"},
		{Adapter: "custom"},
		{Adapter: "cursor"},
		{Adapter: "fictional-agent"},
	} {
		r := Ways(Input{Adapter: in.Adapter, Session: fictionalSession})
		if r.Unsupported == "" || len(r.Ways) != 0 {
			t.Errorf("%s: %+v", in.Adapter, r)
		}
	}
}

func TestNoWaysWithoutAUsableSession(t *testing.T) {
	for _, s := range []string{"", "-rf", "a b", "x;rm", strings.Repeat("a", 200), "$(id)"} {
		r := Ways(Input{Adapter: "claude", Session: s})
		if r.Unsupported != "" || len(r.Ways) != 0 || r.Provider != "claude-code" {
			t.Errorf("session %q: %+v", s, r)
		}
	}
}

func TestOtherEnvironmentIsNotShown(t *testing.T) {
	r := Ways(Input{Adapter: "claude", Env: map[string]string{"EXAMPLE_TOKEN": "fictional-secret"}, Session: fictionalSession})
	if !r.OtherEnv {
		t.Fatal("other environment not flagged")
	}
	for _, w := range r.Ways {
		if strings.Contains(w.Command, "fictional-secret") || len(w.Env) != 0 {
			t.Fatalf("other environment shown: %+v", w)
		}
	}
}

func TestOnlyViewingWhileATurnRuns(t *testing.T) {
	view := Way{Use: View}
	cont := Way{Use: Continue}
	for _, tc := range []struct {
		w      Way
		turn   Turn
		paused bool
		ok     bool
		text   string
	}{
		{view, TurnRunning, false, true, NoteViewWhileTurn},
		{view, TurnRunning, true, true, NoteViewWhileTurn},
		{view, TurnNotRunning, false, true, NoteViewNotPaused},
		{view, TurnNotRunning, true, true, ""},
		{cont, TurnRunning, true, false, ReasonRunning},
		{cont, TurnRunning, false, false, ReasonRunning},
		{cont, TurnUnknown, true, false, ReasonTurnUnknown},
		{cont, TurnNotRunning, false, false, ReasonNotPaused},
		{cont, TurnNotRunning, true, true, ""},
		{cont, TurnNeverRun, true, true, ""},
		{Way{Use: View, Unavailable: "example"}, TurnNotRunning, true, false, "example"},
	} {
		ok, text := Allowed(tc.w, tc.turn, tc.paused)
		if ok != tc.ok || text != tc.text {
			t.Errorf("%s %s paused=%v: %v %q", tc.w.Use, tc.turn, tc.paused, ok, text)
		}
	}
}

func TestEveryEntryHasADocLink(t *testing.T) {
	docs := Docs()
	if len(docs) != len(IDs()) {
		t.Fatal("duplicate way ids")
	}
	for id, doc := range docs {
		if !strings.HasPrefix(doc, "https://") {
			t.Errorf("%s: %q", id, doc)
		}
	}
}
