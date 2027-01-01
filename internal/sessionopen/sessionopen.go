package sessionopen

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/looptender/looptender/internal/shellline"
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
	Argv             []string `json:"argv,omitempty"`
	URL              string   `json:"url,omitempty"`
	Env              []EnvVar `json:"env,omitempty"`
	Unset            []string `json:"unset,omitempty"`
	Dir              string   `json:"dir,omitempty"`
	Command          string   `json:"command"`
	DefaultLoginOnly bool     `json:"defaultLoginOnly,omitempty"`
	Tried            bool     `json:"tried"`
	Evidence         string   `json:"evidence"`
	Setup            string   `json:"setup,omitempty"`
	Unavailable      string   `json:"unavailable,omitempty"`
	Doc              string   `json:"doc"`
}

type Home struct {
	Value    string
	Recorded bool
}

type Input struct {
	Adapter  string
	ACP      bool
	CLI      string
	Workdir  string
	Env      map[string]string
	Home     Home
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
	defaultCLI  string
	accountEnv  string
	defaultHome string
	url         func(session string) string
	argv        func(cli, session string) []string
	defaultOnly bool
	otherHome   string
	setup       string
	tried       bool
	evidence    string
	doc         string
}

const (
	DesktopOtherFolder  = "Withheld: this session was saved under its own CLAUDE_CONFIG_DIR, and Claude desktop reads one config folder for the whole app. In a person's test on 2026-12-12 it opened a different conversation for such a session; a session in the default folder opened correctly. Use the terminal command."
	FolderNotOnRecord   = "Withheld: the folder this session was saved under is not on record yet, so the app could open a different conversation. The record is written when the loop's next turn starts. Use the terminal command."
	ClaudeSetupNote     = "The first time this config folder is used in a terminal, Claude Code may show its first-run setup (theme and welcome screens) before the session. Finishing it does not change the login."
	SessionpipeObserved = "This loop only observes a session through Sessionpipe, so Looptender offers no way to open it: it never ran the session, has no record of the folder or account folder it was started in, and cannot tell whether it is still open where it runs. Open it where it runs."
	grokEvidence        = "Documented by the provider. Grok 1.0.116 opened a session saved in each mode this way, offline with a stand-in model; nobody has yet opened a print-mode loop's saved session this way."
	grokACPEvidence     = "A live check opened a loop's saved ACP session this way with grok 1.0.116 on macOS, on 2027-01-01."
	grokDoc             = "https://docs.grok.com/build/cli/headless-scripting"
	untried             = "Documented by the provider; nobody has yet opened a loop's saved session this way."
)

var table = []entry{
	{
		id: "claude-code-terminal", adapter: "claude", provider: "claude-code", label: "Claude Code in a terminal",
		kind: Terminal, defaultCLI: "claude", accountEnv: "CLAUDE_CONFIG_DIR", defaultHome: ".claude",
		argv:     func(cli, s string) []string { return []string{cli, "--resume", s} },
		setup:    ClaudeSetupNote,
		tried:    true,
		evidence: "A person resumed a loop's saved session this way, under the loop's own config folder, on 2026-12-12.",
		doc:      "https://code.claude.com/docs/en/sessions",
	},
	{
		id: "claude-desktop", adapter: "claude", provider: "claude-code", label: "Claude desktop",
		kind: App, defaultCLI: "claude", accountEnv: "CLAUDE_CONFIG_DIR", defaultHome: ".claude",
		argv:        func(cli, s string) []string { return []string{cli, "--desktop", "--resume", s} },
		defaultOnly: true,
		otherHome:   DesktopOtherFolder,
		tried:       true,
		evidence:    "A person opened a command-line session from the default config folder this way on 2026-12-12.",
		doc:         "https://code.claude.com/docs/en/desktop#coming-from-the-cli",
	},
	{
		id: "codex-app", adapter: "codex", provider: "codex", label: "Codex app",
		kind: App, accountEnv: "CODEX_HOME", defaultHome: ".codex",
		url:         func(s string) string { return "codex://threads/" + s },
		defaultOnly: true,
		tried:       true,
		evidence:    "A person opened a loop's saved session this way, on the default Codex home, on 2026-12-12. The app shows a message box, so it can continue the session.",
		doc:         "https://learn.chatgpt.com/docs/reference/commands",
	},
	{
		id: "codex-terminal", adapter: "codex", provider: "codex", label: "Codex in a terminal",
		kind: Terminal, defaultCLI: "codex", accountEnv: "CODEX_HOME", defaultHome: ".codex",
		argv:     func(cli, s string) []string { return []string{cli, "resume", s} },
		evidence: untried,
		doc:      "https://learn.chatgpt.com/docs/developer-commands?surface=cli",
	},
	{
		id: "antigravity-terminal", adapter: "antigravity", provider: "antigravity", label: "Antigravity CLI",
		kind: Terminal, defaultCLI: "agy",
		argv:     func(cli, s string) []string { return []string{cli, "--conversation", s} },
		evidence: "Documented by the provider; whether agy accepts the ACP session ID the loop saves has not been tried.",
		doc:      "https://antigravity.google/docs/cli/reference/",
	},
	{
		id: "grok-build-terminal", adapter: "cursor", acp: true, provider: "grok-build", label: "Grok Build CLI",
		kind: Terminal, defaultCLI: "grok", accountEnv: "GROK_HOME", defaultHome: ".grok",
		argv:     func(cli, s string) []string { return []string{cli, "--resume", s} },
		tried:    true,
		evidence: grokACPEvidence,
		doc:      grokDoc,
	},
	{
		id: "grok-build-terminal", adapter: "cursor", provider: "grok-build", label: "Grok Build CLI",
		kind: Terminal, defaultCLI: "agent", accountEnv: "GROK_HOME", defaultHome: ".grok",
		argv:     func(cli, s string) []string { return []string{cli, "--resume", s} },
		evidence: grokEvidence,
		doc:      grokDoc,
	},
}

var unsupported = map[string]string{
	"bb":          "This loop's session is a BB thread; open it in BB.",
	"process":     "This loop runs a session through its own commands; Looptender has no way to open it.",
	"sessionpipe": SessionpipeObserved,
	"custom":      "This loop runs an agent defined in its configuration; Looptender has no way to open its session.",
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
	seen := map[string]bool{}
	for _, e := range table {
		if !seen[e.id] {
			out = append(out, e.id)
		}
		seen[e.id] = true
	}
	return out
}

func AccountEnv(adapter string, acp bool) string {
	for _, e := range table {
		if e.adapter == adapter && e.acp == acp {
			return e.accountEnv
		}
	}
	return ""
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
	w := Way{ID: e.id, Provider: e.provider, Label: e.label, Kind: e.kind, DefaultLoginOnly: e.defaultOnly, Tried: e.tried, Evidence: e.evidence, Doc: e.doc}
	folder, recorded := "", false
	if e.accountEnv != "" {
		folder = in.Env[e.accountEnv]
		if in.Home.Recorded {
			folder, recorded = in.Home.Value, true
		}
	}
	other := folder != "" && !isDefaultHome(folder, in.UserHome, e.defaultHome)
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
		switch {
		case e.accountEnv == "":
		case e.defaultOnly || folder == "":
			w.Unset = []string{e.accountEnv}
		default:
			w.Env = []EnvVar{{Name: e.accountEnv, Value: folder}}
		}
		w.Command = commandLine(in.GOOS, w.Dir, w.Env, w.Unset, w.Argv)
	}
	if other && e.setup != "" {
		w.Setup = e.setup
	}
	switch {
	case w.Unavailable != "":
	case e.defaultOnly && !recorded:
		w.Unavailable = FolderNotOnRecord
	case e.defaultOnly && other:
		w.Unavailable = e.otherHome
		if w.Unavailable == "" {
			w.Unavailable = "Withheld: this session was saved under its own " + e.accountEnv + ", and whether " + e.label + " can open one is not known. Use the terminal command."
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

func commandLine(goos, dir string, env []EnvVar, unset, argv []string) string {
	line := shellline.Line{Dir: dir, Unset: unset}
	for _, v := range env {
		line.Set = append(line.Set, shellline.Var{Name: v.Name, Value: v.Value})
	}
	if goos == "windows" {
		line.Command = shellline.PowerShellCommand(argv)
	} else {
		quoted := make([]string, len(argv))
		for i, a := range argv {
			quoted[i] = quote(a)
		}
		line.Command = strings.Join(quoted, " ")
	}
	return line.Text(goos, quote)
}

var plain = regexp.MustCompile(`^[A-Za-z0-9_./:@%+,-][A-Za-z0-9_./:@%+=,-]*$`)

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
	ReasonRunning     = "A turn is running now, so this way is withheld: it lets you type into the session. Wait for the turn to end."
	ReasonNotHeld     = "Withheld until the loop is held, so it does not wake this session while you have it open. Pause it first."
	ReasonTurnUnknown = "Whether a turn is running could not be read, so this way is withheld."
)

func Allowed(w Way, turn Turn, held bool) (ok bool, text string) {
	switch {
	case w.Unavailable != "":
		return false, w.Unavailable
	case turn == TurnRunning:
		return false, ReasonRunning
	case turn != TurnNeverRun && turn != TurnNotRunning:
		return false, ReasonTurnUnknown
	case !held:
		return false, ReasonNotHeld
	}
	return true, ""
}
