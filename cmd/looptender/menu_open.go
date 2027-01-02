package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	menuOpenFile    = "menu-open.json"
	menuOpenLock    = "menu-open"
	menuOpenVersion = 1

	menuOpenBundleID = "local.keepgoing.menu-preview"

	menuOpenByPerson = "person"
	menuOpenByAgent  = "agent"

	menuOpenStarted = "started"
	menuOpenRunning = "already_running"
	menuOpenRefused = "refused"
	menuOpenUnknown = "unknown"

	menuOpenNoSystem   = "no_menu_on_this_system"
	menuOpenNoApp      = "no_menu_app_in_install"
	menuOpenAppFailed  = "menu_app_not_verified"
	menuOpenNoDesktop  = "no_desktop_session"
	menuOpenAgentsOff  = "turned_off_for_agents"
	menuOpenNoSetting  = "agents_setting_not_readable"
	menuOpenQuit       = "quit_from_menu"
	menuOpenEarlier    = "earlier_start_unknown"
	menuOpenLoopHeld   = "loop_not_running"
	menuOpenTooSoon    = "too_soon"
	menuOpenDayCap     = "daily_cap"
	menuOpenBusy       = "another_request_running"
	menuOpenOtherFirst = "another_start_came_first"
	menuOpenNoRecord   = "record_not_usable"
	menuOpenBadRecord  = "record_damaged"

	menuOpenWait = 10 * time.Second
	menuOpenPoll = 250 * time.Millisecond

	menuOpenQuestion     = "Open the Looptender menu now? It sits in the menu bar, shows your loops and opens Studio."
	menuOpenNotAskedLine = "Menu: not opened. Run looptender menu open."
	menuOpenUsage        = "usage: looptender menu open | status [--json] [--panel-directory DIR] | login status|on|off|not-now | agents status|on|off"
	menuOpenAgentWord    = "--opened-for-agent"
)

var menuOpenApps = []struct{ app, program string }{
	{"LooptenderMenu.app", "LooptenderMenu"},
	{"KeepgoingMenu.app", "KeepgoingMenu"},
}

type menuOpenRecord struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
	AskedBy string    `json:"askedBy"`
	Caller  string    `json:"caller,omitempty"`
	Build   string    `json:"build,omitempty"`
	Outcome string    `json:"outcome"`
	Reason  string    `json:"reason,omitempty"`
	Limited bool      `json:"limited,omitempty"`
}

type menuOpenFacts struct {
	os            string
	person        bool
	app           string
	appProblem    string
	running       bool
	desktop       string
	recordProblem string
	agents        string
	quit          bool
	earlier       bool
	loop          string
	tooSoon       bool
	dayFull       bool
}

type menuOpenDecision struct {
	launch  bool
	outcome string
	reason  string
}

type menuOpenSystem struct {
	verifyApp func(ctx context.Context, app, program string) string
	desktop   func(ctx context.Context) string
	launch    func(ctx context.Context, app string, forAgent bool) error
	alive     func(pid int) bool
	now       func() time.Time
	sleep     func(time.Duration)
}

var menuOpenDir = menuOwnDir

var menuOpenSys = menuOpenSystem{
	verifyApp: menuOpenVerifyApp,
	desktop:   menuOpenDesktop,
	launch:    menuOpenLaunch,
	alive:     pollerProcessAlive,
	now:       time.Now,
	sleep:     time.Sleep,
}

func decideMenuOpen(f menuOpenFacts) menuOpenDecision {
	refuse := func(reason string) menuOpenDecision {
		return menuOpenDecision{outcome: menuOpenRefused, reason: reason}
	}
	record := func() (menuOpenDecision, bool) {
		switch {
		case f.recordProblem == menuLoginProblemNewer:
			return refuse(menuOpenNoRecord), true
		case f.recordProblem != "":
			return refuse(menuOpenBadRecord), true
		}
		return menuOpenDecision{}, false
	}
	switch {
	case f.os != "darwin":
		return refuse(menuOpenNoSystem)
	case f.running:
		return menuOpenDecision{outcome: menuOpenRunning}
	case f.app == "":
		return refuse(menuOpenNoApp)
	}
	if !f.person {
		if d, bad := record(); bad {
			return d
		}
		switch {
		case f.agents != "":
			return refuse(f.agents)
		case f.quit:
			return refuse(menuOpenQuit)
		case f.earlier:
			return refuse(menuOpenEarlier)
		case f.loop != "":
			return refuse(f.loop)
		case f.tooSoon:
			return refuse(menuOpenTooSoon)
		case f.dayFull:
			return refuse(menuOpenDayCap)
		}
	}
	switch {
	case f.appProblem != "":
		return refuse(menuOpenAppFailed)
	case f.desktop != "":
		return refuse(menuOpenNoDesktop)
	}
	if d, bad := record(); bad {
		return d
	}
	return menuOpenDecision{launch: true}
}

func menuOpenInstalled() (app, program, build string) {
	exe, err := menuLoginExecutable()
	if err != nil {
		return "", "", ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	folder := filepath.Dir(exe)
	if filepath.Base(filepath.Dir(folder)) != "builds" {
		return "", "", ""
	}
	for _, c := range menuOpenApps {
		path := filepath.Join(folder, c.app)
		if info, err := os.Lstat(path); err == nil && info.IsDir() {
			return path, c.program, filepath.Base(folder)
		}
	}
	return "", "", filepath.Base(folder)
}

func readMenuOpenRecord(dir string) (*menuOpenRecord, string) {
	if dir == "" {
		return nil, ""
	}
	path := filepath.Join(dir, menuOpenFile)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return nil, ""
	}
	var rec menuOpenRecord
	b, err := snapshot.ReadRegular(path, 64<<10)
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Version < menuOpenVersion {
		return nil, menuLoginProblemUnreadable
	}
	if rec.Version > menuOpenVersion {
		return nil, menuLoginProblemNewer
	}
	return &rec, ""
}

func menuOpenBeat(dir string) notifyMenuBeat {
	var beat notifyMenuBeat
	notifyRead(dir, notifyMenuFile, &beat)
	return beat
}

func menuOpenRunningBeat(dir string, now time.Time) (notifyMenuBeat, bool) {
	beat := menuOpenBeat(dir)
	age := now.Sub(beat.At)
	if beat.PID <= 0 || beat.At.IsZero() || age < -time.Minute || age >= notifyMenuFresh || !menuOpenSys.alive(beat.PID) {
		return notifyMenuBeat{}, false
	}
	return beat, true
}

func menuOpenRunningPID(dir string, now time.Time) int {
	beat, _ := menuOpenRunningBeat(dir, now)
	return beat.PID
}

func menuOpenSSH(env []string) bool {
	for _, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		switch name {
		case "SSH_CONNECTION", "SSH_CLIENT", "SSH_TTY":
			if value != "" {
				return true
			}
		}
	}
	return false
}

func menuOpenChainSSH(p peerProcess, pid, uid int) bool {
	for range peerAncestorLimit {
		if pid <= 1 {
			return false
		}
		ppid, owner, err := p.parent(pid)
		if err != nil || owner != uid {
			return false
		}
		if env, err := p.environ(pid); err == nil && menuOpenSSH(env) {
			return true
		}
		pid = ppid
	}
	return false
}

func menuOpenAwaitStart(dir string, before int, since time.Time) (notifyMenuBeat, bool) {
	deadline := menuOpenSys.now().Add(menuOpenWait)
	for {
		beat := menuOpenBeat(dir)
		if beat.PID > 0 && beat.PID != before && !beat.At.Before(since.Add(-time.Second)) && menuOpenSys.alive(beat.PID) {
			return beat, true
		}
		if !menuOpenSys.now().Before(deadline) {
			return notifyMenuBeat{}, false
		}
		menuOpenSys.sleep(menuOpenPoll)
	}
}

func menuOpenLaunchArguments(app string, forAgent bool) []string {
	if forAgent {
		return []string{"-g", app, "--args", menuOpenAgentWord}
	}
	return []string{"-g", app}
}

func menuOpenAgentFacts(f *menuOpenFacts, dir string, now time.Time) {
	rec, problem := readMenuAgents(dir)
	switch {
	case problem != "":
		f.agents = menuOpenNoSetting
	case rec.Off:
		f.agents = menuOpenAgentsOff
	}
	f.quit, f.earlier = rec.QuitFromMenuAt != nil, rec.UnknownAt != nil
	f.tooSoon, f.dayFull = menuAgentsPace(rec.Starts, now)
	f.loop = menuOpenLoop()
}

func openMenu(ctx context.Context, dir string) menuOpenRecord {
	now := menuOpenSys.now().UTC()
	rec := menuOpenRecord{Version: menuOpenVersion, At: now, AskedBy: menuOpenByPerson}
	f := menuOpenFacts{os: menuLoginOS, person: menuLoginByPerson()}
	if !f.person {
		rec.AskedBy, rec.Caller = menuOpenByAgent, panelCallerHash()
	}
	var program string
	f.app, program, rec.Build = menuOpenInstalled()
	running := func() {
		var beat notifyMenuBeat
		beat, f.running = menuOpenRunningBeat(dir, now)
		rec.Limited = f.running && beat.Limited
	}
	if dir != "" && f.os == "darwin" {
		running()
	}
	early := decideMenuOpen(f)
	if early.outcome == menuOpenRefused && (early.reason == menuOpenNoSystem || early.reason == menuOpenNoApp) {
		rec.Outcome, rec.Reason = early.outcome, early.reason
		return rec
	}
	if dir == "" {
		rec.Outcome, rec.Reason = menuOpenRefused, menuOpenNoRecord
		return rec
	}
	l, err := menuLockAcquire(dir, menuOpenLock)
	if err != nil {
		rec.Outcome, rec.Reason = menuOpenRefused, menuOpenBusy
		return rec
	}
	defer l.Release()
	_, f.recordProblem = readMenuOpenRecord(dir)
	running()
	if !f.person {
		menuOpenAgentFacts(&f, dir, now)
	}
	if !f.running && (f.person || decideMenuOpen(f).launch) {
		f.appProblem = menuOpenSys.verifyApp(ctx, f.app, program)
		if f.appProblem == "" {
			f.desktop = menuOpenSys.desktop(ctx)
		}
	}
	d := decideMenuOpen(f)
	rec.Outcome, rec.Reason = d.outcome, d.reason
	if !d.launch {
		if f.person && f.recordProblem == "" {
			_ = notifyWrite(dir, menuOpenFile, rec)
		}
		return rec
	}
	rec.Outcome, rec.Limited = menuOpenUnknown, !f.person
	if (!f.person && menuAgentsStartBegins(dir, now) != nil) || notifyWrite(dir, menuOpenFile, rec) != nil {
		rec.Outcome, rec.Reason, rec.Limited = menuOpenRefused, menuOpenNoRecord, false
		return rec
	}
	earlier := menuOpenBeat(dir).PID
	if menuOpenSys.launch(ctx, f.app, !f.person) != nil {
		_ = notifyWrite(dir, menuOpenFile, rec)
		return rec
	}
	beat, ok := menuOpenAwaitStart(dir, earlier, now)
	switch {
	case !ok:
	case f.person && beat.Limited:
		rec.Outcome, rec.Reason, rec.Limited = menuOpenRunning, menuOpenOtherFirst, true
	case f.person:
		rec.Outcome = menuOpenStarted
		menuAgentsPersonMenu(dir, 0, now)
	case !beat.Limited:
		rec.Outcome, rec.Reason, rec.Limited = menuOpenRunning, menuOpenOtherFirst, false
		_ = menuAgentsStartConfirmed(dir)
	default:
		rec.Outcome = menuOpenStarted
		_ = menuAgentsStartConfirmed(dir)
	}
	_ = notifyWrite(dir, menuOpenFile, rec)
	return rec
}

func menuOpenLine(rec menuOpenRecord, dir string) string {
	agent := rec.AskedBy == menuOpenByAgent
	switch rec.Outcome {
	case menuOpenStarted:
		if agent {
			return "Menu: opened at your agent's request, limited. It is in the menu bar. Quit it and open Looptender yourself for full controls. To stop agents opening it: looptender menu agents off."
		}
		return "Menu: opened. It is in the menu bar."
	case menuOpenRunning:
		if agent && rec.Reason == menuOpenOtherFirst {
			return "Menu: already started by a person. Nothing was opened for your agent, and that menu is not limited."
		}
		if rec.Limited && !agent {
			return "Menu: already running, limited: it was opened at an agent's request or from an agent's session. Quit it and run this again for full controls."
		}
		return "Menu: already running."
	case menuOpenUnknown:
		return "Menu: the start could not be confirmed and was not retried. Open Looptender from Finder."
	}
	switch rec.Reason {
	case menuOpenNoSystem:
		return "There is no menu app on this system. Open Studio with `looptender panel`."
	case menuOpenNoApp:
		return "Menu: not opened (this install has no menu app). Open Studio with looptender panel."
	case menuOpenAppFailed:
		return "Menu: not opened (the menu app in this install did not pass its checks). Run looptender doctor, or install again."
	case menuOpenNoDesktop:
		return "Menu: not opened (no desktop session). Open Looptender from Finder when you are at the computer."
	case menuOpenAgentsOff:
		return "Menu: not opened (turned off for agents). Open Looptender from Finder."
	case menuOpenNoSetting:
		return "Menu: not opened (the setting that lets agents open the menu could not be read). Open Looptender from Finder."
	case menuOpenQuit:
		return "Menu: not opened (it was quit from its own menu; agents do not reopen it). Open Looptender from Finder."
	case menuOpenEarlier:
		return "Menu: not opened (an earlier start for an agent could not be confirmed; agents do not try again). Open Looptender from Finder."
	case menuOpenLoopHeld:
		return "Menu: not opened (this session's loop is stopped, paused, waiting for a person, complete or not enabled, or its controls could not be read). Open Looptender from Finder."
	case menuOpenTooSoon, menuOpenDayCap:
		return "Menu: not opened (agents open it at most once in 10 minutes and 6 times a day). Open Looptender from Finder."
	case menuOpenBusy:
		return "Menu: not opened (another menu open is running). Try again in a moment."
	case menuOpenBadRecord:
		if agent {
			return "Menu: not opened (the saved record of menu requests is damaged and was left as it is). Open Looptender from Finder."
		}
		return "Menu: not opened (the saved record of menu requests is damaged and was left as it is). It only holds the last request, so you may delete it and run this again: " + filepath.Join(dir, menuOpenFile)
	}
	return "Menu: not opened (the saved record of menu requests cannot be used by this build; it was left as it is). Open Looptender from Finder."
}

func menuOpenInitLine(rec menuOpenRecord, dir string) string {
	line := menuOpenLine(rec, dir)
	switch {
	case strings.Contains(line, menuAgentsOffCommand), rec.Reason == menuOpenAgentsOff, rec.Reason == menuOpenNoSystem, rec.Reason == menuOpenNoApp:
		return line
	}
	return line + " To stop agents asking for it: " + menuAgentsOffCommand + "."
}

func menuOpenExit(rec menuOpenRecord) int {
	if rec.Outcome == menuOpenStarted || rec.Outcome == menuOpenRunning {
		return exitOK
	}
	return exitFailed
}

type menuStatus struct {
	Offered   bool              `json:"offered"`
	Installed bool              `json:"installed"`
	Running   bool              `json:"running"`
	Limited   bool              `json:"limited,omitempty"`
	Agents    *menuAgentsStatus `json:"agents,omitempty"`
	Last      *menuOpenRecord   `json:"last,omitempty"`
	Problem   string            `json:"problem,omitempty"`
}

func readMenuStatus(dir string) menuStatus {
	st := menuStatus{Offered: menuLoginOffered()}
	if !st.Offered {
		return st
	}
	app, _, _ := menuOpenInstalled()
	st.Installed = app != ""
	var beat notifyMenuBeat
	beat, st.Running = menuOpenRunningBeat(dir, menuOpenSys.now())
	st.Limited = st.Running && beat.Limited
	agents := readMenuAgentsStatus(dir, menuOpenSys.now())
	st.Agents = &agents
	st.Last, st.Problem = readMenuOpenRecord(dir)
	return st
}

func menuStatusLines(st menuStatus, dir string) []string {
	if !st.Offered {
		return []string{"There is no menu app on this system. Open Studio with `looptender panel`."}
	}
	var lines []string
	switch {
	case st.Running && st.Limited:
		lines = append(lines, "Menu: running, limited: it was opened at an agent's request or from an agent's session.")
	case st.Running:
		lines = append(lines, "Menu: running.")
	case st.Installed:
		lines = append(lines, "Menu: not running. Open it with looptender menu open.")
	default:
		lines = append(lines, "Menu: not running, and this install has no menu app.")
	}
	switch {
	case st.Problem != "":
		lines = append(lines, "Last request: the saved record cannot be read by this build ("+st.Problem+").")
	case st.Last == nil:
		lines = append(lines, "Last request: none recorded.")
	default:
		by := "a person"
		if st.Last.AskedBy == menuOpenByAgent {
			by = "an agent's session"
		}
		what := strings.ReplaceAll(st.Last.Outcome, "_", " ")
		if st.Last.Reason != "" {
			what += ", " + strings.ReplaceAll(st.Last.Reason, "_", " ")
		}
		lines = append(lines, fmt.Sprintf("Last request: %s, by %s: %s.", st.Last.At.UTC().Format(time.RFC3339), by, what))
	}
	if st.Agents != nil {
		lines = append(lines, menuAgentsLine(*st.Agents, dir))
	}
	return lines
}

func menuOpenCommand(e env, verb string, args []string) int {
	fs := flag.NewFlagSet("menu "+verb, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	panelDir := new(string)
	if verb == "status" {
		fs.StringVar(panelDir, "panel-directory", "", "")
	}
	asJSON := fs.Bool("json", false, "")
	if fs.Parse(args) != nil || fs.NArg() != 0 || (*asJSON && verb != "status") {
		e.errf("%s", menuOpenUsage)
		return exitUsage
	}
	dir := menuOpenDir()
	if *panelDir != "" {
		dir = panelClientsDir(*panelDir)
	}
	if verb == "status" {
		st := readMenuStatus(dir)
		if *asJSON {
			_ = json.NewEncoder(e.stdout).Encode(st)
			return exitOK
		}
		for _, line := range menuStatusLines(st, dir) {
			fmt.Fprintln(e.stdout, line)
		}
		return exitOK
	}
	rec := openMenu(e.ctx, dir)
	fmt.Fprintln(e.stdout, menuOpenLine(rec, dir))
	return menuOpenExit(rec)
}

func initMenuOpen(e env, o initOptions) {
	if o.noMenu || !menuLoginOffered() {
		return
	}
	dir := menuOpenDir()
	if !menuLoginByPerson() {
		rec := openMenu(e.ctx, dir)
		fmt.Fprintln(e.stdout, menuOpenInitLine(rec, dir))
		return
	}
	if app, _, _ := menuOpenInstalled(); app == "" {
		return
	}
	if st := readMenuAgentsStatus(dir, menuOpenSys.now()); st.Problem == "" && !st.Off {
		fmt.Fprintln(e.stdout, menuAgentsInitLine)
	}
	if menuOpenRunningPID(dir, menuOpenSys.now()) != 0 {
		return
	}
	if !o.terminal || !o.prompter.flush() || !o.prompter.canSeeTypedAhead() {
		fmt.Fprintln(e.stdout, menuOpenNotAskedLine)
		return
	}
	answer, err := o.prompter.ask(menuOpenQuestion, "no")
	if err != nil {
		return
	}
	switch strings.ToLower(answer) {
	case "y", "yes":
		fmt.Fprintln(e.stdout, menuOpenLine(openMenu(e.ctx, dir), dir))
	default:
		fmt.Fprintln(e.stdout, menuOpenNotAskedLine)
	}
}
