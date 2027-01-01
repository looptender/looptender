package sessionopen

import (
	"reflect"
	"strings"
	"testing"
)

const fictionalSession = "00000000-0000-4000-8000-00000000c0de"

const home = "/home/example"

func waysOf(t *testing.T, in Input) map[string]Way {
	t.Helper()
	r := Ways(in)
	if r.Unsupported != "" {
		t.Fatalf("unsupported: %+v", r)
	}
	out := map[string]Way{}
	for _, w := range r.Ways {
		out[w.ID] = w
	}
	return out
}

func TestWaysPerProvider(t *testing.T) {
	for _, tc := range []struct {
		name     string
		in       Input
		provider string
		ways     map[string]string
	}{
		{
			name:     "claude default folder on record",
			in:       Input{Adapter: "claude", Workdir: "/work/example repo", Home: Home{Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"},
			provider: "claude-code",
			ways: map[string]string{
				"claude-code-terminal": "cd '/work/example repo' && env -u CLAUDE_CONFIG_DIR claude --resume " + fictionalSession,
				"claude-desktop":       "cd '/work/example repo' && env -u CLAUDE_CONFIG_DIR claude --desktop --resume " + fictionalSession,
			},
		},
		{
			name:     "codex default home on record",
			in:       Input{Adapter: "codex", CLI: "/opt/example/codex", Workdir: "/work/example", Home: Home{Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"},
			provider: "codex",
			ways: map[string]string{
				"codex-app":      "open codex://threads/" + fictionalSession,
				"codex-terminal": "cd /work/example && env -u CODEX_HOME /opt/example/codex resume " + fictionalSession,
			},
		},
		{
			name:     "antigravity",
			in:       Input{Adapter: "antigravity", Workdir: "/work/example", Session: fictionalSession, UserHome: home, GOOS: "linux"},
			provider: "antigravity",
			ways:     map[string]string{"antigravity-terminal": "cd /work/example && agy --conversation " + fictionalSession},
		},
		{
			name:     "grok build on ACP with its recorded home",
			in:       Input{Adapter: "cursor", ACP: true, Workdir: "/work/example", Env: map[string]string{"GROK_HOME": "/accounts/example/configured"}, Home: Home{Value: "/accounts/example/grok", Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"},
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
				if !strings.HasPrefix(w.Doc, "https://") || w.Evidence == "" {
					t.Errorf("%s lacks a doc link or evidence", w.ID)
				}
				if w.Unavailable != "" {
					t.Errorf("%s unavailable: %s", w.ID, w.Unavailable)
				}
				got[w.ID] = w.Command
			}
			if !reflect.DeepEqual(got, tc.ways) {
				t.Fatalf("ways\n got %v\nwant %v", got, tc.ways)
			}
		})
	}
}

func TestOnlyPersonTestedWaysAreMarkedTried(t *testing.T) {
	tried := map[string]bool{}
	for _, in := range []Input{
		{Adapter: "claude"}, {Adapter: "codex"}, {Adapter: "antigravity"}, {Adapter: "cursor", ACP: true}, {Adapter: "cursor"},
	} {
		in.Session, in.Home = fictionalSession, Home{Recorded: true}
		for _, w := range Ways(in).Ways {
			name := w.ID
			if in.Adapter == "cursor" && !in.ACP {
				name += " print"
			}
			tried[name] = w.Tried
			if !w.Tried && !strings.Contains(w.Evidence, "ocumented") {
				t.Errorf("%s untried without saying so: %q", w.ID, w.Evidence)
			}
		}
	}
	want := map[string]bool{"claude-code-terminal": true, "claude-desktop": true, "codex-app": true, "codex-terminal": false, "antigravity-terminal": false, "grok-build-terminal": true, "grok-build-terminal print": false}
	if !reflect.DeepEqual(tried, want) {
		t.Fatalf("tried %v", tried)
	}
}

func TestTheRecordedFolderDecidesAndTheTerminalSetsOrClearsIt(t *testing.T) {
	for _, tc := range []struct {
		adapter, env, terminal, app string
	}{
		{"claude", "CLAUDE_CONFIG_DIR", "claude-code-terminal", "claude-desktop"},
		{"codex", "CODEX_HOME", "codex-terminal", "codex-app"},
	} {
		t.Run(tc.adapter, func(t *testing.T) {
			own := waysOf(t, Input{Adapter: tc.adapter, Workdir: "/work/example", Home: Home{Value: "/accounts/example-b", Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"})
			if w := own[tc.terminal]; w.Unavailable != "" || !reflect.DeepEqual(w.Env, []EnvVar{{tc.env, "/accounts/example-b"}}) || !strings.Contains(w.Command, tc.env+"=/accounts/example-b ") {
				t.Errorf("terminal on a recorded account folder: %+v", w)
			}
			if w := own[tc.app]; w.Unavailable == "" || !w.DefaultLoginOnly || len(w.Env) != 0 {
				t.Errorf("app on a recorded account folder: %+v", w)
			}
			if tc.adapter == "claude" && own[tc.app].Unavailable != DesktopOtherFolder {
				t.Errorf("desktop reason: %q", own[tc.app].Unavailable)
			}
			daemon := waysOf(t, Input{Adapter: tc.adapter, Home: Home{Value: "/accounts/example-daemon", Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"})
			if w := daemon[tc.app]; w.Unavailable == "" {
				t.Errorf("app offered for a session the supervisor saved under its own folder, with no folder in the route: %+v", w)
			}
			unrecorded := waysOf(t, Input{Adapter: tc.adapter, Session: fictionalSession, UserHome: home, GOOS: "darwin"})
			if w := unrecorded[tc.app]; w.Unavailable != FolderNotOnRecord {
				t.Errorf("app without a record: %+v", w)
			}
			if w := unrecorded[tc.terminal]; w.Unavailable != "" || !reflect.DeepEqual(w.Unset, []string{tc.env}) || !strings.Contains(w.Command, "env -u "+tc.env+" ") {
				t.Errorf("terminal with no folder must clear the person's own: %+v", w)
			}
			named := waysOf(t, Input{Adapter: tc.adapter, Home: Home{Value: home + "/." + tc.adapter, Recorded: true}, Session: fictionalSession, UserHome: home, GOOS: "darwin"})
			if w := named[tc.app]; w.Unavailable != "" {
				t.Errorf("the default folder named explicitly was refused: %+v", w)
			}
		})
	}
}

func TestClaudeSetupNoteOnlyForAnAccountFolder(t *testing.T) {
	own := waysOf(t, Input{Adapter: "claude", Home: Home{Value: "/accounts/example-b", Recorded: true}, Session: fictionalSession, UserHome: home})
	if own["claude-code-terminal"].Setup != ClaudeSetupNote {
		t.Errorf("no setup note for an account folder: %+v", own["claude-code-terminal"])
	}
	def := waysOf(t, Input{Adapter: "claude", Home: Home{Recorded: true}, Session: fictionalSession, UserHome: home})
	for id, w := range def {
		if w.Setup != "" {
			t.Errorf("%s: setup note on the default folder", id)
		}
	}
}

func TestUnsupportedSaysSoPlainly(t *testing.T) {
	for _, adapter := range []string{"bb", "process", "sessionpipe", "custom", "fictional-agent"} {
		r := Ways(Input{Adapter: adapter, Session: fictionalSession})
		if r.Unsupported == "" || len(r.Ways) != 0 {
			t.Errorf("%s: %+v", adapter, r)
		}
	}
}

func TestAnObservedSessionpipeSessionGetsNoWayAndTheReason(t *testing.T) {
	for _, session := range []string{fictionalSession, "0aaaaaaa-1111-4222-8333-444444444444", ""} {
		for _, goos := range []string{"darwin", "linux", "windows"} {
			r := Ways(Input{Adapter: "sessionpipe", Session: session, GOOS: goos, CLI: "claude", Workdir: "/fictional/project", UserHome: "/fictional/home",
				Env: map[string]string{"CLAUDE_CONFIG_DIR": "/fictional/account"}, Home: Home{Value: "/fictional/account", Recorded: true}})
			if len(r.Ways) != 0 || r.Provider != "" || r.Unsupported != SessionpipeObserved {
				t.Errorf("%q on %s: %+v", session, goos, r)
			}
		}
	}
	for _, reason := range []string{"never ran the session", "folder or account folder", "still open where it runs", "Open it where it runs."} {
		if !strings.Contains(SessionpipeObserved, reason) {
			t.Errorf("the text lacks %q: %s", reason, SessionpipeObserved)
		}
	}
	for _, e := range table {
		if e.adapter == "sessionpipe" {
			t.Errorf("way %s is offered for an observed sessionpipe session", e.id)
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

func TestQuotingCoversALeadingEquals(t *testing.T) {
	if got := quote("=example"); got != "'=example'" {
		t.Fatalf("%q", got)
	}
}

func TestEveryWayWaitsForAHoldAndNoRunningTurn(t *testing.T) {
	for _, tc := range []struct {
		turn Turn
		held bool
		ok   bool
		text string
	}{
		{TurnRunning, true, false, ReasonRunning},
		{TurnRunning, false, false, ReasonRunning},
		{TurnUnknown, true, false, ReasonTurnUnknown},
		{TurnNotRunning, false, false, ReasonNotHeld},
		{TurnNotRunning, true, true, ""},
		{TurnNeverRun, true, true, ""},
	} {
		ok, text := Allowed(Way{}, tc.turn, tc.held)
		if ok != tc.ok || text != tc.text {
			t.Errorf("%s held=%v: %v %q", tc.turn, tc.held, ok, text)
		}
	}
	if ok, text := Allowed(Way{Unavailable: "example"}, TurnNotRunning, true); ok || text != "example" {
		t.Errorf("unavailable: %v %q", ok, text)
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
