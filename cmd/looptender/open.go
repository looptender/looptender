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
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/textfile"
	"github.com/looptender/looptender/internal/winbatch"
)

const openUsage = "usage: looptender open [-c looptender.yaml] [--json]\n" +
	"       looptender open [-c looptender.yaml] --pause [--wait DURATION]\n" +
	"       looptender open [-c looptender.yaml] --launch WAY\n" +
	"       looptender open [-c looptender.yaml] --hand-back"

const openPersonNote = "A person has this loop's session open; Hand back in Studio or looptender open --hand-back returns it."

const openPersonOnly = "only a person from an ordinary terminal outside BB, with no BB thread or supervised loop among its parent processes, can open a loop's session, pause a loop for it or hand it back"

const openSessionRule = "Turns you take continue the same saved session, so the loop's next wake resumes it with them. If you start a new session or fork this one, the loop does not follow: it keeps resuming the saved ID."

const openDefaultWait = 5 * time.Minute

var openByPerson = reviewLevelByPerson

var openGOOS = runtime.GOOS

var openURLCommand = "open"

var openPoll = time.Second

var (
	errOpenAlreadyHeld = errors.New("the loop is already held")
	errOpenHasNote     = errors.New("the loop has a note or a hold of its own; nothing was changed, so that note stays. Pause it yourself with looptender pause, which keeps the note, then open the session")
	errOpenNotPersons  = errors.New("the loop is not paused for a person with its session open, so there is nothing to hand back; nothing was changed")
)

type openWay struct {
	sessionopen.Way
	Allowed bool   `json:"allowed"`
	Note    string `json:"note,omitempty"`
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
	Held          bool      `json:"held"`
	Hold          string    `json:"hold,omitempty"`
	PersonOpen    bool      `json:"personOpen"`
	CanPause      bool      `json:"canPause"`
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

func openHome(dir runner.Dir, in sessionopen.Input) sessionopen.Home {
	name := sessionopen.AccountEnv(in.Adapter, in.ACP)
	switch {
	case name == "":
		return sessionopen.Home{}
	case in.Adapter == "cursor":
		v, ok := dir.GrokSessionHome()
		return sessionopen.Home{Value: v, Recorded: ok}
	}
	v, ok := dir.SessionHome(name)
	return sessionopen.Home{Value: v, Recorded: ok}
}

func openTurn(dir runner.Dir) sessionopen.Turn {
	now, err := dir.TurnNow()
	if err != nil {
		return sessionopen.TurnUnknown
	}
	return sessionopen.Turn(now)
}

func openOwnRecord(f control.File) bool {
	return f.Note != "" || f.EpisodeHold || len(f.BriefHold) > 0 || f.Question != nil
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
	r.Held = !ctl.Supervising()
	if r.Held {
		r.Hold = ctl.Summary()
	}
	r.PersonOpen = ctl.Paused && openMarked(cfg.Loop.StateDir)
	r.CanPause = !r.Held && !openOwnRecord(ctl)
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
	in.Home = openHome(dir, in)
	res := sessionopen.Ways(in)
	r.Provider, r.OtherEnv = res.Provider, res.OtherEnv
	for _, w := range res.Ways {
		ok, note := sessionopen.Allowed(w, turn, r.Held)
		r.Ways = append(r.Ways, openWay{Way: w, Allowed: ok, Note: note})
	}
	if r.PersonOpen {
		r.HandBack = "looptender open --hand-back -c " + cfg.Path()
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
	handBack := fs.Bool("hand-back", false, "hand the session back: lift only the pause that --pause added")
	if err := fs.Parse(args); err != nil || fs.NArg() != 0 || *wait <= 0 {
		e.errf("%s", openUsage)
		return exitUsage
	}
	modes := 0
	for _, on := range []bool{*pause, *launch != "", *handBack} {
		if on {
			modes++
		}
	}
	if modes > 1 {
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
	if modes > 0 && !openByPerson() {
		e.errf("open refused, nothing changed: %s", openPersonOnly)
		return exitFailed
	}
	switch {
	case *pause:
		return openPause(e, cfg, *wait, *asJSON)
	case *handBack:
		return openHandBack(e, cfg)
	}
	if *launch != "" && refuseChangedConfig(e, cfg, "open --launch") {
		return exitFailed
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

func openMarkForPerson(cfg *config.Config) (string, error) {
	held := ""
	_, err := updateControlAnnotated(cfg.Loop.StateDir, "open_pause", func(f *control.File) error {
		held = ""
		if !f.Supervising() {
			held = f.Summary()
			return errOpenAlreadyHeld
		}
		if openOwnRecord(*f) {
			return errOpenHasNote
		}
		if err := writeOpenMarker(cfg.Loop.StateDir); err != nil {
			return err
		}
		f.Paused, f.Note = true, openPersonNote
		return nil
	}, nil)
	if errors.Is(err, errOpenAlreadyHeld) {
		return held, nil
	}
	if err != nil && !errors.Is(err, errControlHistory) {
		return "", err
	}
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "open_pause", Reason: "paused"})
	return "", nil
}

func openReturnToLoop(cfg *config.Config) (control.File, error) {
	f, err := updateControlAnnotated(cfg.Loop.StateDir, "open_hand_back", func(f *control.File) error {
		if !f.Paused || !openMarked(cfg.Loop.StateDir) {
			return errOpenNotPersons
		}
		switch {
		case f.Note == openPersonNote:
			f.Paused, f.Note = false, ""
		case openNoteHasItsOwnHold(*f):
			f.Paused = false
		}
		return nil
	}, nil)
	if err != nil && !errors.Is(err, errControlHistory) {
		return f, err
	}
	removeOpenMarker(cfg.Loop.StateDir)
	_ = state.Append(cfg.Loop.StateDir, state.Event{Loop: cfg.Loop.Name, Event: "control", Action: "open_hand_back", Reason: f.Summary()})
	return f, nil
}

const (
	openMarkerName  = "person-open.json"
	openMarkerLimit = 1024
)

type openMarker struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
}

func openMarkerPath(stateDir string) string {
	return filepath.Join(stateDir, openMarkerName)
}

func writeOpenMarker(stateDir string) error {
	b, err := json.Marshal(openMarker{Version: 1, At: time.Now().UTC()})
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(openMarkerPath(stateDir), append(b, '\n'), 0o600, true)
}

func openMarked(stateDir string) bool {
	b, _, err := textfile.ReadRegularNoFollow(openMarkerPath(stateDir), openMarkerLimit)
	if err != nil {
		return false
	}
	var m openMarker
	return json.Unmarshal(b, &m) == nil && m.Version == 1
}

func removeOpenMarker(stateDir string) {
	_ = os.Remove(openMarkerPath(stateDir))
}

func openNoteHasItsOwnHold(f control.File) bool {
	return f.Stop || f.AwaitingUser || f.EpisodeHold || len(f.BriefHold) > 0 || f.Question != nil || f.Completed
}

func openStillHeldText(f control.File) string {
	if f.Supervising() {
		return ""
	}
	return "It is still " + f.Summary() + ": a hold set before or while you had the session stays until whoever set it lifts it."
}

func openHandBack(e env, cfg *config.Config) int {
	f, err := openReturnToLoop(cfg)
	if err != nil {
		e.errf("open --hand-back refused: %v", err)
		return exitFailed
	}
	if f.Paused {
		fmt.Fprintf(e.stdout, "%s: handed back; it was paused again while you had the session, and that pause stays.\n", cfg.Loop.Name)
	} else {
		fmt.Fprintf(e.stdout, "%s: handed back; only the pause for a person was lifted.\n", cfg.Loop.Name)
	}
	if text := openStillHeldText(f); text != "" {
		fmt.Fprintln(e.stdout, text)
	}
	return exitOK
}

func openPause(e env, cfg *config.Config, wait time.Duration, asJSON bool) int {
	held, err := openMarkForPerson(cfg)
	if err != nil {
		e.errf("open --pause refused: %v", err)
		return exitFailed
	}
	if held != "" {
		fmt.Fprintf(e.stderr, "The loop is already %s, so nothing was changed; open its session on that hold. Lifting that hold is up to whoever set it.\n", held)
	}
	deadline := time.Now().Add(wait)
	for {
		idle, err := openTurnSettled(cfg)
		if err != nil {
			e.errf("open: the loop is held, but %v; nothing was opened", err)
			return exitFailed
		}
		if idle {
			break
		}
		if !time.Now().Before(deadline) {
			e.errf("open: the loop is held, but its turn is still running after %s; wait for it to end, then run looptender open again", wait)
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
	if held != "" {
		r.Outcome = "already_held"
	}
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
		if way.Unavailable == "" && !r.Held {
			e.errf("To continue the session: looptender open --pause, then looptender open --launch %s", id)
		}
		return exitFailed
	}
	if !way.Tried {
		fmt.Fprintf(e.stderr, "Unverified: %s\n", way.Evidence)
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
		winbatch.Quote(cmd)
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
	switch {
	case r.HandBack != "":
		fmt.Fprintf(e.stderr, "When you are done, hand the session back: %s\n", r.HandBack)
	case r.Held:
		fmt.Fprintf(e.stderr, "The loop stays %s; Looptender changed nothing, so lifting that hold is up to whoever set it.\n", r.Hold)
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
	case r.Held:
		fmt.Fprintf(w, "control:   %s; the loop does not wake, and Looptender adds nothing to that hold\n", r.Hold)
	default:
		fmt.Fprintln(w, "control:   not held; the loop may wake this session")
	}
	if r.Unsupported != "" {
		fmt.Fprintln(w, r.Unsupported)
		return exitOK
	}
	for _, way := range r.Ways {
		tags := string(way.Kind)
		if way.Tried {
			tags += "; tried"
		} else {
			tags += "; unverified"
		}
		if way.DefaultLoginOnly {
			tags += "; default login only"
		}
		fmt.Fprintf(w, "\n%s: %s (%s)\n", way.ID, way.Label, tags)
		if way.Allowed {
			fmt.Fprintf(w, "  %s\n", way.Command)
		}
		if way.Note != "" {
			fmt.Fprintf(w, "  %s\n", way.Note)
		}
		if way.Setup != "" {
			fmt.Fprintf(w, "  %s\n", way.Setup)
		}
		fmt.Fprintf(w, "  evidence: %s\n", way.Evidence)
		fmt.Fprintf(w, "  docs: %s\n", way.Doc)
	}
	if r.OtherEnv {
		fmt.Fprintln(w, "\nThis route sets other environment variables; they are not shown or passed.")
	}
	fmt.Fprintf(w, "\n%s\n", r.Rule)
	switch {
	case r.HandBack != "":
		fmt.Fprintf(w, "Hand back: %s\n", r.HandBack)
	case r.Held:
		fmt.Fprintf(w, "The loop was already %s; Looptender changed nothing, so lifting that hold is up to whoever set it.\n", r.Hold)
	case len(r.Ways) > 0 && r.CanPause:
		fmt.Fprintln(w, "To continue the session yourself: looptender open --pause, then looptender open --launch WAY.")
	case len(r.Ways) > 0:
		fmt.Fprintln(w, "The loop has a note of its own, so looptender open --pause would not replace it. Pause it yourself with looptender pause, which keeps the note.")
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
		name, _, _ := strings.Cut(kv, "=")
		drop := false
		for _, u := range w.Unset {
			drop = drop || name == u
		}
		for _, v := range w.Env {
			drop = drop || name == v.Name
		}
		if !drop {
			env = append(env, kv)
		}
	}
	for _, v := range w.Env {
		env = append(env, v.Name+"="+v.Value)
	}
	return env
}
