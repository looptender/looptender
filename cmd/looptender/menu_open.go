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
	menuOpenAgentAsked = "agent_session"
	menuOpenBusy       = "another_request_running"
	menuOpenNoRecord   = "record_not_usable"
	menuOpenBadRecord  = "record_damaged"

	menuOpenWait = 10 * time.Second
	menuOpenPoll = 250 * time.Millisecond

	menuOpenQuestion     = "Open the Looptender menu now? It sits in the menu bar, shows your loops and opens Studio."
	menuOpenNotAskedLine = "Menu: not opened. Run looptender menu open."
	menuOpenUsage        = "usage: looptender menu open | status [--json] [--panel-directory DIR] | login status|on|off|not-now"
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
}

type menuOpenFacts struct {
	os            string
	person        bool
	app           string
	appProblem    string
	running       bool
	desktop       string
	recordProblem string
}

type menuOpenDecision struct {
	launch  bool
	outcome string
	reason  string
}

type menuOpenSystem struct {
	verifyApp func(ctx context.Context, app, program string) string
	desktop   func(ctx context.Context) string
	launch    func(ctx context.Context, app string) error
	alive     func(pid int) bool
	now       func() time.Time
	sleep     func(time.Duration)
}

var menuOpenDir = func() string { return panelClientsDir("") }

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
	switch {
	case f.os != "darwin":
		return refuse(menuOpenNoSystem)
	case !f.person:
		return refuse(menuOpenAgentAsked)
	case f.running:
		return menuOpenDecision{outcome: menuOpenRunning}
	case f.app == "":
		return refuse(menuOpenNoApp)
	case f.appProblem != "":
		return refuse(menuOpenAppFailed)
	case f.desktop != "":
		return refuse(menuOpenNoDesktop)
	case f.recordProblem == menuLoginProblemNewer:
		return refuse(menuOpenNoRecord)
	case f.recordProblem != "":
		return refuse(menuOpenBadRecord)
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

func menuOpenRunningPID(dir string, now time.Time) int {
	beat := menuOpenBeat(dir)
	age := now.Sub(beat.At)
	if beat.PID <= 0 || beat.At.IsZero() || age < -time.Minute || age >= notifyMenuFresh || !menuOpenSys.alive(beat.PID) {
		return 0
	}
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

func menuOpenAwaitStart(dir string, before int, since time.Time) bool {
	deadline := menuOpenSys.now().Add(menuOpenWait)
	for {
		beat := menuOpenBeat(dir)
		if beat.PID > 0 && beat.PID != before && !beat.At.Before(since.Add(-time.Second)) && menuOpenSys.alive(beat.PID) {
			return true
		}
		if !menuOpenSys.now().Before(deadline) {
			return false
		}
		menuOpenSys.sleep(menuOpenPoll)
	}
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
	if dir != "" && f.os == "darwin" {
		f.running = menuOpenRunningPID(dir, now) != 0
	}
	early := decideMenuOpen(f)
	if early.outcome == menuOpenRefused && (early.reason == menuOpenNoSystem || early.reason == menuOpenNoApp || early.reason == menuOpenAgentAsked) {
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
	f.running = menuOpenRunningPID(dir, now) != 0
	if !f.running {
		f.appProblem = menuOpenSys.verifyApp(ctx, f.app, program)
		if f.appProblem == "" {
			f.desktop = menuOpenSys.desktop(ctx)
		}
	}
	d := decideMenuOpen(f)
	rec.Outcome, rec.Reason = d.outcome, d.reason
	if d.launch {
		rec.Outcome = menuOpenUnknown
		if notifyWrite(dir, menuOpenFile, rec) != nil {
			rec.Outcome, rec.Reason = menuOpenRefused, menuOpenNoRecord
			return rec
		}
		earlier := menuOpenBeat(dir).PID
		if menuOpenSys.launch(ctx, f.app) == nil && menuOpenAwaitStart(dir, earlier, now) {
			rec.Outcome = menuOpenStarted
		}
	}
	if f.recordProblem == "" {
		_ = notifyWrite(dir, menuOpenFile, rec)
	}
	return rec
}

func menuOpenLine(rec menuOpenRecord, dir string) string {
	switch rec.Outcome {
	case menuOpenStarted:
		return "Menu: opened. It is in the menu bar."
	case menuOpenRunning:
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
	case menuOpenAgentAsked:
		return "Menu: not opened (this build does not open the menu from an agent's session). The person can open it themselves: run looptender menu open in their own terminal, or open Looptender from Finder."
	case menuOpenBusy:
		return "Menu: not opened (another menu open is running). Try again in a moment."
	case menuOpenBadRecord:
		return "Menu: not opened (the saved record of menu requests is damaged and was left as it is). It only holds the last request, so you may delete it and run this again: " + filepath.Join(dir, menuOpenFile)
	}
	return "Menu: not opened (the saved record of menu requests cannot be used by this build; it was left as it is). Open Looptender from Finder."
}

func menuOpenExit(rec menuOpenRecord) int {
	if rec.Outcome == menuOpenStarted || rec.Outcome == menuOpenRunning {
		return exitOK
	}
	return exitFailed
}

type menuStatus struct {
	Offered   bool            `json:"offered"`
	Installed bool            `json:"installed"`
	Running   bool            `json:"running"`
	Last      *menuOpenRecord `json:"last,omitempty"`
	Problem   string          `json:"problem,omitempty"`
}

func readMenuStatus(dir string) menuStatus {
	st := menuStatus{Offered: menuLoginOffered()}
	if !st.Offered {
		return st
	}
	app, _, _ := menuOpenInstalled()
	st.Installed = app != ""
	st.Running = menuOpenRunningPID(dir, menuOpenSys.now()) != 0
	st.Last, st.Problem = readMenuOpenRecord(dir)
	return st
}

func menuStatusLines(st menuStatus) []string {
	if !st.Offered {
		return []string{"There is no menu app on this system. Open Studio with `looptender panel`."}
	}
	var lines []string
	switch {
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
		for _, line := range menuStatusLines(st) {
			fmt.Fprintln(e.stdout, line)
		}
		return exitOK
	}
	rec := openMenu(e.ctx, dir)
	fmt.Fprintln(e.stdout, menuOpenLine(rec, dir))
	return menuOpenExit(rec)
}

func initMenuOpen(e env, o initOptions) {
	if o.noMenu || !menuLoginOffered() || !menuLoginByPerson() {
		return
	}
	if app, _, _ := menuOpenInstalled(); app == "" {
		return
	}
	dir := menuOpenDir()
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
