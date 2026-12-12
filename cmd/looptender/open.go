package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/sessionopen"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
)

const openUsage = "usage: looptender open [-c looptender.yaml] [--json]\n" +
	"       looptender open [-c looptender.yaml] --pause [--wait DURATION]\n" +
	"       looptender open [-c looptender.yaml] --launch WAY"

const openPersonNote = "A person has this loop's session open; resume hands it back."

const openPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can open a loop's session or pause a loop for it"

const openSessionRule = "Turns you take continue the same saved session, so the loop's next wake resumes it with them. If you start a new session or fork this one, the loop does not follow: it keeps resuming the saved ID."

const openClaudeSetupText = "This Claude config folder has not been through Claude Code's first-run setup, so opening it shows that setup (theme and welcome screens) before the session. Finish it once; the login is not changed."

const openClaudeSetupMax = 32 << 20

const openDefaultWait = 5 * time.Minute

var openByPerson = reviewLevelByPerson

var openGOOS = runtime.GOOS

var openURLCommand = "open"

var openPoll = time.Second

type openWay struct {
	sessionopen.Way
	Allowed bool   `json:"allowed"`
	Note    string `json:"note,omitempty"`
	Setup   string `json:"setup,omitempty"`
}

type openReport struct {
	SchemaVersion int       `json:"schemaVersion"`
	Loop          string    `json:"loop"`
	Target        string    `json:"target"`
	Adapter       string    `json:"adapter,omitempty"`
	Provider      string    `json:"provider,omitempty"`
	Turn          string    `json:"turn"`
	Session       string    `json:"session,omitempty"`
	SessionState  string    `json:"sessionState"`
	Paused        bool      `json:"paused"`
	PersonOpen    bool      `json:"personOpen"`
	Unsupported   string    `json:"unsupported,omitempty"`
	OtherEnv      bool      `json:"otherEnv,omitempty"`
	Ways          []openWay `json:"ways"`
	Rule          string    `json:"rule"`
	HandBack      string    `json:"handBack,omitempty"`
	Outcome       string    `json:"outcome,omitempty"`
}

type openTarget struct {
	id    string
	agent config.Agent
	known bool
}

func openTargetOf(cfg *config.Config, st state.File) openTarget {
	if st.Target() == state.Primary {
		return openTarget{id: state.Primary, agent: cfg.Loop.Agent, known: true}
	}
	c, ok := effectiveRoutes(cfg, st).Find(st.Target())
	if !ok || c.Disabled {
		return openTarget{id: st.Target()}
	}
	a, known := st.CandidateAgent(c)
	return openTarget{id: st.Target(), agent: a, known: known}
}

func openInput(a config.Agent) (sessionopen.Input, bool) {
	in := sessionopen.Input{Adapter: a.Adapter, GOOS: openGOOS}
	in.UserHome, _ = os.UserHomeDir()
	switch {
	case a.Claude != nil && a.Adapter == "claude":
		in.CLI, in.Workdir, in.Env = a.Claude.CLI, a.Claude.Workdir, a.Claude.Env
	case a.Codex != nil && a.Adapter == "codex":
		in.CLI, in.Workdir, in.Env = a.Codex.CLI, a.Codex.Workdir, a.Codex.Env
	case a.Antigravity != nil && a.Adapter == "antigravity":
		in.CLI, in.Workdir, in.Env = a.Antigravity.CLI, a.Antigravity.Workdir, a.Antigravity.Env
	case a.Cursor != nil && a.Adapter == "cursor":
		in.CLI, in.Workdir, in.Env, in.ACP = a.Cursor.CLI, a.Cursor.Workdir, a.Cursor.Env, a.Cursor.ACP()
		return in, in.ACP
	default:
		return in, false
	}
	return in, true
}

func openSessionKeptACP(a config.Agent) bool {
	return a.Adapter == "antigravity" || (a.Adapter == "cursor" && a.Cursor != nil && a.Cursor.ACP())
}

func openSession(dir runner.Dir, a config.Agent) (string, string) {
	var id string
	var err error
	if openSessionKeptACP(a) {
		id, err = dir.InspectAntigravitySession()
	} else {
		id, err = dir.InspectSession()
	}
	switch {
	case err != nil:
		return "", "unavailable"
	case id == "":
		return "", "missing"
	}
	return id, "saved"
}

func openClaudeSetupPending(configDir, home string) bool {
	path := filepath.Join(configDir, ".claude.json")
	if configDir == "" {
		if home == "" {
			return false
		}
		path = filepath.Join(home, ".claude.json")
	}
	raw, _, err := textfile.ReadRegularNoFollow(path, openClaudeSetupMax)
	if errors.Is(err, textfile.ErrNotExist) {
		return true
	}
	if err != nil {
		return false
	}
	var done struct {
		HasCompletedOnboarding bool `json:"hasCompletedOnboarding"`
	}
	if json.Unmarshal(raw, &done) != nil {
		return false
	}
	return !done.HasCompletedOnboarding
}

func openTurn(dir runner.Dir) sessionopen.Turn {
	now, err := dir.TurnNow()
	if err != nil {
		return sessionopen.TurnUnknown
	}
	return sessionopen.Turn(now)
}

func buildOpenReport(cfg *config.Config) (openReport, error) {
	r := openReport{SchemaVersion: 1, Loop: cfg.Loop.Name, Ways: []openWay{}, Rule: openSessionRule, Turn: string(sessionopen.TurnUnknown), SessionState: "unavailable"}
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return r, errors.New("the loop's state cannot be read")
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	if err != nil {
		return r, errors.New("the loop's controls cannot be read")
	}
	r.Paused = ctl.Paused
	r.PersonOpen = ctl.Paused && ctl.Note == openPersonNote
	t := openTargetOf(cfg, st)
	r.Target = t.id
	if !t.known {
		r.Unsupported = "The loop's current route is not configured, so its session cannot be found."
		return r, nil
	}
	r.Adapter = t.agent.Adapter
	in, supported := openInput(t.agent)
	if !supported {
		r.Unsupported = sessionopen.Ways(in).Unsupported
		return r, nil
	}
	dir := runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", t.id))
	turn := openTurn(dir)
	r.Turn = string(turn)
	in.Session, r.SessionState = openSession(dir, t.agent)
	r.Session = in.Session
	res := sessionopen.Ways(in)
	r.Provider, r.OtherEnv = res.Provider, res.OtherEnv
	setup := ""
	if t.agent.Adapter == "claude" && len(res.Ways) > 0 && openClaudeSetupPending(in.Env["CLAUDE_CONFIG_DIR"], in.UserHome) {
		setup = openClaudeSetupText
	}
	for _, w := range res.Ways {
		ok, note := sessionopen.Allowed(w, turn, ctl.Paused)
		r.Ways = append(r.Ways, openWay{Way: w, Allowed: ok, Note: note, Setup: setup})
	}
	if ctl.Paused {
		r.HandBack = "looptender resume -c " + cfg.Path()
	}
	return r, nil
}

func openCommand(e env, args []string) int {
	fs := flag.NewFlagSet("open", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	cfgPath := fs.String("c", "", "path to the config file")
	asJSON := fs.Bool("json", false, "print machine-readable JSON")
	pause := fs.Bool("pause", false, "pause the loop for a person and wait until no turn is running")
	wait := fs.Duration("wait", openDefaultWait, "with --pause: how long to wait for the running turn to end")
	launch := fs.String("launch", "", "open the session in this way, by its id")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || (*pause && *launch != "") || *wait <= 0 {
		e.errf("%s", openUsage)
		return exitUsage
	}
	if !configDefault(e, "config", fs, cfgPath) {
		return exitUsage
	}
	cfg, err := config.Load(*cfgPath)
	if err != nil {
		e.errf("config: %v", err)
		return exitUsage
	}
	if (*pause || *launch != "") && !openByPerson() {
		e.errf("open refused, nothing changed: %s", openPersonOnly)
		return exitFailed
	}
	if *pause {
		return openPause(e, cfg, *wait, *asJSON)
	}
	r, err := buildOpenReport(cfg)
	if err != nil {
		e.errf("open: %v", err)
		return exitFailed
	}
	if *launch != "" {
		return openLaunch(e, r, *launch)
	}
	return printOpen(e, r, *asJSON)
}

func openPause(e env, cfg *config.Config, wait time.Duration, asJSON bool) int {
	if code := controlCmd(env{ctx: e.ctx, stdout: io.Discard, stderr: e.stderr}, cfg, "pause", openPersonNote); code != exitOK {
		return code
	}
	deadline := time.Now().Add(wait)
	for {
		idle, err := openTurnSettled(cfg)
		if err != nil {
			e.errf("open: the loop is paused, but %v; nothing was opened", err)
			return exitFailed
		}
		if idle {
			break
		}
		if !time.Now().Before(deadline) {
			e.errf("open: the loop is paused, but its turn is still running after %s; wait for it to end, then run looptender open again", wait)
			return exitFailed
		}
		select {
		case <-e.ctx.Done():
			return exitFailed
		case <-time.After(openPoll):
		}
	}
	r, err := buildOpenReport(cfg)
	if err != nil {
		e.errf("open: %v", err)
		return exitFailed
	}
	r.Outcome = "paused"
	return printOpen(e, r, asJSON)
}

func openTurnSettled(cfg *config.Config) (bool, error) {
	tick, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Tick)
	if errors.Is(err, lock.ErrHeld) {
		return false, nil
	}
	if err != nil {
		return false, errors.New("its check lock could not be read")
	}
	defer tick.Release()
	st, err := state.Load(cfg.Loop.StateDir)
	if err != nil {
		return false, errors.New("its state cannot be read")
	}
	t := openTargetOf(cfg, st)
	switch openTurn(runner.Dir(filepath.Join(cfg.Loop.StateDir, "targets", t.id))) {
	case sessionopen.TurnRunning:
		return false, nil
	case sessionopen.TurnUnknown:
		return false, errors.New("whether a turn is running cannot be read")
	}
	return true, nil
}

func openLaunch(e env, r openReport, id string) int {
	var way *openWay
	for i := range r.Ways {
		if r.Ways[i].ID == id {
			way = &r.Ways[i]
		}
	}
	if way == nil {
		e.errf("open: %q is not a way to open this loop's session; run looptender open to list them", id)
		return exitUsage
	}
	if !way.Allowed {
		e.errf("open refused, nothing opened: %s", way.Note)
		if way.Unavailable == "" && way.Use == sessionopen.Continue {
			e.errf("To continue the session: looptender open --pause, then looptender open --launch %s", id)
		}
		return exitFailed
	}
	if way.Note != "" {
		fmt.Fprintln(e.stderr, way.Note)
	}
	if way.Setup != "" {
		fmt.Fprintln(e.stderr, way.Setup)
	}
	var cmd *exec.Cmd
	if way.URL != "" {
		cmd = exec.Command(openURLCommand, way.URL)
	} else {
		cmd = exec.Command(way.Argv[0], way.Argv[1:]...)
		cmd.Dir = way.Dir
		cmd.Env = openEnviron(way.Way)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, e.stdout, e.stderr
	if err := cmd.Run(); err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			return exit.ExitCode()
		}
		e.errf("open: %s could not be started", way.Label)
		return exitFailed
	}
	if r.HandBack != "" && way.Use == sessionopen.Continue {
		fmt.Fprintf(e.stderr, "When you are done, hand the session back: %s\n", r.HandBack)
	}
	return exitOK
}

func printOpen(e env, r openReport, asJSON bool) int {
	if asJSON {
		enc := json.NewEncoder(e.stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(r); err != nil {
			return exitFailed
		}
		return exitOK
	}
	w := e.stdout
	fmt.Fprintf(w, "loop:      %s (route %s", r.Loop, r.Target)
	if r.Provider != "" {
		fmt.Fprintf(w, ", %s", r.Provider)
	}
	fmt.Fprintln(w, ")")
	fmt.Fprintf(w, "turn:      %s\n", openTurnText(r.Turn))
	switch r.SessionState {
	case "saved":
		fmt.Fprintf(w, "session:   %s (saved resume ID)\n", r.Session)
	case "missing":
		fmt.Fprintln(w, "session:   none saved yet; a first turn saves its session ID when it ends")
	default:
		if r.Unsupported == "" {
			fmt.Fprintln(w, "session:   the saved resume ID cannot be read")
		}
	}
	switch {
	case r.PersonOpen:
		fmt.Fprintln(w, "control:   paused; a person has the session open")
	case r.Paused:
		fmt.Fprintln(w, "control:   paused")
	default:
		fmt.Fprintln(w, "control:   not paused; the loop may wake this session")
	}
	if r.Unsupported != "" {
		fmt.Fprintln(w, r.Unsupported)
		return exitOK
	}
	for _, way := range r.Ways {
		tags := string(way.Use)
		if way.DefaultLoginOnly {
			tags += "; default login only"
		}
		fmt.Fprintf(w, "\n%s: %s (%s)\n", way.ID, way.Label, tags)
		fmt.Fprintf(w, "  %s\n", way.Command)
		if way.Note != "" {
			fmt.Fprintf(w, "  %s\n", way.Note)
		}
		if way.Setup != "" {
			fmt.Fprintf(w, "  %s\n", way.Setup)
		}
		fmt.Fprintf(w, "  docs: %s\n", way.Doc)
	}
	if r.OtherEnv {
		fmt.Fprintln(w, "\nThis route sets other environment variables; they are not shown or passed.")
	}
	fmt.Fprintf(w, "\n%s\n", r.Rule)
	if r.HandBack != "" {
		fmt.Fprintf(w, "Hand back: %s\n", r.HandBack)
	} else if len(r.Ways) > 0 {
		fmt.Fprintln(w, "To continue the session yourself: looptender open --pause, then looptender open --launch WAY.")
	}
	return exitOK
}

func openTurnText(turn string) string {
	switch sessionopen.Turn(turn) {
	case sessionopen.TurnRunning:
		return "running now"
	case sessionopen.TurnNotRunning:
		return "not running"
	case sessionopen.TurnNeverRun:
		return "no turn has run yet"
	}
	return "unknown; whether a turn is running could not be read"
}

func openEnviron(w sessionopen.Way) []string {
	var env []string
	for _, kv := range os.Environ() {
		if w.Clear != "" && strings.HasPrefix(kv, w.Clear+"=") {
			continue
		}
		env = append(env, kv)
	}
	for _, v := range w.Env {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}
