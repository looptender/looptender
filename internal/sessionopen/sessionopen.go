package sessionopen

import (
	"path/filepath"
	"regexp"
	"sort"
	"strings"
)

type Use string

const (
	View     Use = "view"
	Continue Use = "continue"
)

type Kind string

const (
	Terminal Kind = "terminal"
	App      Kind = "app"
)

type EnvVar struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Way struct {
	ID               string   `json:"id"`
	Provider         string   `json:"provider"`
	Label            string   `json:"label"`
	Kind             Kind     `json:"kind"`
	Use              Use      `json:"use"`
	Argv             []string `json:"argv,omitempty"`
	URL              string   `json:"url,omitempty"`
	Env              []EnvVar `json:"env,omitempty"`
	Dir              string   `json:"dir,omitempty"`
	Command          string   `json:"command"`
	DefaultLoginOnly bool     `json:"defaultLoginOnly,omitempty"`
	Clear            string   `json:"-"`
	Unavailable      string   `json:"unavailable,omitempty"`
	Doc              string   `json:"doc"`
}

type Input struct {
	Adapter  string
	ACP      bool
	CLI      string
	Workdir  string
	Env      map[string]string
	Session  string
	UserHome string
	GOOS     string
}

type Result struct {
	Provider    string `json:"provider,omitempty"`
	Unsupported string `json:"unsupported,omitempty"`
	OtherEnv    bool   `json:"otherEnv,omitempty"`
	Ways        []Way  `json:"ways"`
}

type entry struct {
	id          string
	adapter     string
	acp         bool
	provider    string
	label       string
	kind        Kind
	use         Use
	defaultCLI  string
	accountEnv  string
	defaultHome string
	url         func(session string) string
	argv        func(cli, session string) []string
	defaultOnly bool
	otherHome   string
	doc         string
}

const DesktopOtherFolder = "Withheld: this route keeps its sessions in its own CLAUDE_CONFIG_DIR, and Claude desktop reads one config folder for the whole app. In a person's test on 2026-12-12 it opened a different conversation for such a session; a session in the default folder opened correctly. Use the terminal command."

var table = []entry{
	{
		id: "claude-code-terminal", adapter: "claude", provider: "claude-code", label: "Claude Code in a terminal",
		kind: Terminal, use: Continue, defaultCLI: "claude", accountEnv: "CLAUDE_CONFIG_DIR",
		argv: func(cli, s string) []string { return []string{cli, "--resume", s} },
		doc:  "https://code.claude.com/docs/en/sessions",
	},
	{
		id: "claude-desktop", adapter: "claude", provider: "claude-code", label: "Claude desktop",
		kind: App, use: Continue, defaultCLI: "claude", accountEnv: "CLAUDE_CONFIG_DIR", defaultHome: ".claude",
		argv:        func(cli, s string) []string { return []string{cli, "--desktop", "--resume", s} },
		defaultOnly: true,
		otherHome:   DesktopOtherFolder,
		doc:         "https://code.claude.com/docs/en/desktop#coming-from-the-cli",
	},
	{
		id: "codex-app", adapter: "codex", provider: "codex", label: "Codex app",
		kind: App, use: View, accountEnv: "CODEX_HOME", defaultHome: ".codex",
		url:         func(s string) string { return "codex://threads/" + s },
		defaultOnly: true,
		doc:         "https://learn.chatgpt.com/docs/reference/commands",
	},
	{
		id: "codex-terminal", adapter: "codex", provider: "codex", label: "Codex in a terminal",
		kind: Terminal, use: Continue, defaultCLI: "codex", accountEnv: "CODEX_HOME",
		argv: func(cli, s string) []string { return []string{cli, "resume", s} },
		doc:  "https://learn.chatgpt.com/docs/developer-commands?surface=cli",
	},
	{
		id: "antigravity-terminal", adapter: "antigravity", provider: "antigravity", label: "Antigravity CLI",
		kind: Terminal, use: Continue, defaultCLI: "agy",
		argv: func(cli, s string) []string { return []string{cli, "--conversation", s} },
		doc:  "https://antigravity.google/docs/cli/reference/",
	},
	{
		id: "grok-build-terminal", adapter: "cursor", acp: true, provider: "grok-build", label: "Grok Build CLI",
		kind: Terminal, use: Continue, defaultCLI: "grok", accountEnv: "GROK_HOME",
		argv: func(cli, s string) []string { return []string{cli, "--resume", s} },
		doc:  "https://docs.grok.com/build/cli/headless-scripting",
	},
}

var unsupported = map[string]string{
	"bb":          "This loop's session is a BB thread; open it in BB.",
	"process":     "This loop runs a session through its own commands; Looptender has no way to open it.",
	"sessionpipe": "This loop only observes a session through Sessionpipe; open it where it runs.",
	"custom":      "This loop runs an agent defined in its configuration; Looptender has no way to open its session.",
	"cursor":      "Grok Build on the print transport keeps no session that can be opened by ID; only the ACP transport can.",
}

var sessionPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

func Docs() map[string]string {
	out := map[string]string{}
	for _, e := range table {
		out[e.id] = e.doc
	}
	return out
}

func IDs() []string {
	out := make([]string, 0, len(table))
	for _, e := range table {
		out = append(out, e.id)
	}
	return out
}

func Ways(in Input) Result {
	var matched []entry
	for _, e := range table {
		if e.adapter == in.Adapter && e.acp == in.ACP {
			matched = append(matched, e)
		}
	}
	if len(matched) == 0 {
		text, ok := unsupported[in.Adapter]
		if !ok {
			text = "Looptender has no way to open a session of this agent."
		}
		return Result{Unsupported: text, Ways: []Way{}}
	}
	out := Result{Provider: matched[0].provider, Ways: []Way{}}
	if !sessionPattern.MatchString(in.Session) {
		return out
	}
	for name := range in.Env {
		if name != matched[0].accountEnv {
			out.OtherEnv = true
		}
	}
	for _, e := range matched {
		out.Ways = append(out.Ways, build(e, in))
	}
	return out
}

func build(e entry, in Input) Way {
	w := Way{ID: e.id, Provider: e.provider, Label: e.label, Kind: e.kind, Use: e.use, DefaultLoginOnly: e.defaultOnly, Doc: e.doc}
	account := ""
	if e.accountEnv != "" {
		account = in.Env[e.accountEnv]
	}
	if e.url != nil {
		w.URL = e.url(in.Session)
		w.Command = opener(in.GOOS) + " " + quote(w.URL)
		if opener(in.GOOS) == "" {
			w.Command = w.URL
			w.Unavailable = "The app link is opened with macOS's open command; on this system open it yourself."
		}
	} else {
		cli := in.CLI
		if cli == "" {
			cli = e.defaultCLI
		}
		w.Argv = e.argv(cli, in.Session)
		w.Dir = in.Workdir
		if account != "" && !e.defaultOnly {
			w.Env = []EnvVar{{Name: e.accountEnv, Value: account}}
		}
		w.Command = commandLine(w.Dir, w.Env, w.Argv)
	}
	if e.defaultOnly && w.Argv != nil {
		w.Clear = e.accountEnv
	}
	if e.defaultOnly && account != "" && !isDefaultHome(account, in.UserHome, e.defaultHome) {
		w.Unavailable = e.otherHome
		if w.Unavailable == "" {
			w.Unavailable = "This route signs in with its own " + e.accountEnv + "; whether " + e.label + " honours one is not verified. Use the terminal command."
		}
	}
	return w
}

func isDefaultHome(dir, home, rel string) bool {
	if home == "" || rel == "" {
		return false
	}
	return filepath.Clean(dir) == filepath.Join(home, rel)
}

func opener(goos string) string {
	if goos == "darwin" {
		return "open"
	}
	return ""
}

func commandLine(dir string, env []EnvVar, argv []string) string {
	var parts []string
	if dir != "" {
		parts = append(parts, "cd "+quote(dir)+" &&")
	}
	sort.Slice(env, func(i, j int) bool { return env[i].Name < env[j].Name })
	for _, v := range env {
		parts = append(parts, v.Name+"="+quote(v.Value))
	}
	for _, a := range argv {
		parts = append(parts, quote(a))
	}
	return strings.Join(parts, " ")
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./:@%+=,-]+$`)

func quote(s string) string {
	if plain.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

type Turn string

const (
	TurnNeverRun   Turn = "never_run"
	TurnRunning    Turn = "running"
	TurnNotRunning Turn = "not_running"
	TurnUnknown    Turn = "unknown"
)

const (
	ReasonRunning     = "A turn is running now, so this way is withheld: it lets you type into the session. Wait for the turn to end, or view only."
	ReasonNotPaused   = "Pause the loop first, so it does not wake while you have the session open."
	ReasonTurnUnknown = "Whether a turn is running could not be read, so this way is withheld."
	NoteViewWhileTurn = "View only: a turn is running. Do not type in it until the loop is paused and the turn has ended."
	NoteViewNotPaused = "View only until the loop is paused: the loop may wake this session while you look."
)

func Allowed(w Way, turn Turn, paused bool) (ok bool, text string) {
	if w.Unavailable != "" {
		return false, w.Unavailable
	}
	if w.Use == View {
		switch {
		case turn == TurnRunning:
			return true, NoteViewWhileTurn
		case !paused:
			return true, NoteViewNotPaused
		}
		return true, ""
	}
	switch {
	case turn == TurnRunning:
		return false, ReasonRunning
	case turn != TurnNeverRun && turn != TurnNotRunning:
		return false, ReasonTurnUnknown
	case !paused:
		return false, ReasonNotPaused
	}
	return true, ""
}
