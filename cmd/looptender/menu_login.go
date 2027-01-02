package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	menuLoginFile    = "menu-login.json"
	menuLoginOffFile = "menu-login-off.json"
	menuLoginLock    = "menu-login"
	menuLoginVersion = 1

	menuLoginFromInit     = "init"
	menuLoginFromMenu     = "menu"
	menuLoginFromStudio   = "studio"
	menuLoginFromTerminal = "terminal"
	menuLoginFromSystem   = "system"

	menuLoginProblemUnreadable = "unreadable"
	menuLoginProblemNewer      = "newer_version"

	menuLoginRegisterPending     = "pending"
	menuLoginRegisterFailed      = "failed"
	menuLoginRegisterUnconfirmed = "unconfirmed"

	menuLoginReportRegistered  = "registered"
	menuLoginReportFailed      = "register-failed"
	menuLoginReportUnconfirmed = "register-unconfirmed"

	menuLoginQuestion     = "Start the Looptender menu when you log in to this Mac?"
	menuLoginQuestionMore = "Your loops keep running either way; this only puts the menu in the menu bar for you. You can change it later in the menu or in Studio's Settings."
	menuLoginNotAsked     = "Start at login: not asked. Only a person can answer; it is off. Turn it on in the menu or in Studio's Settings."
	menuLoginNotOffered   = "Start at login is not offered on this system: there is no menu app here."
	menuLoginNoApp        = "Start at login was not turned on: this install has no menu app to start. Install Looptender with its menu app, then run this again."
	menuLoginUsage        = "usage: looptender menu login status [--json] | on | off | not-now  [--from init|menu|studio|terminal|system] [--panel-directory DIR]"
)

var (
	errMenuLoginNotPerson = errors.New("turning on Start at login, or answering its question, is a person's step: it is accepted only from an ordinary terminal outside BB, a menu a person opened, or a person's own Studio session")
	errMenuLoginUnusable  = errors.New("the saved Start at login setting cannot be read by this build, so it was left as it is")
	errMenuLoginFrom      = errors.New("--from is init, menu, studio or terminal, and system only with off and with the menu's own reports")
	errMenuLoginNoApp     = errors.New(menuLoginNoApp)
	errMenuLoginReport    = errors.New("--error is service-management or other, a colon and the system's error number, and is given only with register-failed")

	menuLoginErrorPattern = regexp.MustCompile(`^(service-management|other):-?[0-9]{1,9}$`)
)

var (
	menuLoginOS                   = runtime.GOOS
	menuLoginChain    peerProcess = systemPeerProcess{}
	menuLoginByPerson             = func() bool {
		return enrollByPerson() && !peerChainAgent(menuLoginChain, os.Getpid(), os.Getuid())
	}
	menuLoginExecutable = os.Executable
)

type menuLoginRecord struct {
	Version      int        `json:"version"`
	StartAtLogin bool       `json:"startAtLogin"`
	AskedAt      *time.Time `json:"askedAt,omitempty"`
	AnsweredFrom string     `json:"answeredFrom,omitempty"`
	ChangedFrom  string     `json:"changedFrom,omitempty"`
	Register     string     `json:"register,omitempty"`
	RegisterErr  string     `json:"registerError,omitempty"`
	UpdatedAt    time.Time  `json:"updatedAt"`
}

type menuLoginOffRequest struct {
	Version int       `json:"version"`
	At      time.Time `json:"at"`
	From    string    `json:"from"`
}

type menuLoginState struct {
	Offered      bool   `json:"offered"`
	StartAtLogin bool   `json:"startAtLogin"`
	Asked        bool   `json:"asked"`
	Problem      string `json:"problem,omitempty"`
	Register     string `json:"register,omitempty"`
	RegisterErr  string `json:"registerError,omitempty"`
	OffRequested bool   `json:"offRequested,omitempty"`
}

type menuLoginChange struct {
	on          *bool
	answer      bool
	report      string
	reportError string
	from        string
}

func menuLoginOffered() bool { return menuLoginOS == "darwin" }

func readMenuLoginRecord(dir string) (menuLoginRecord, string) {
	var rec menuLoginRecord
	if dir == "" {
		return rec, ""
	}
	path := filepath.Join(dir, menuLoginFile)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return rec, ""
	}
	b, err := snapshot.ReadRegular(path, 64<<10)
	if err != nil || json.Unmarshal(b, &rec) != nil || rec.Version < menuLoginVersion {
		return menuLoginRecord{}, menuLoginProblemUnreadable
	}
	if rec.Version > menuLoginVersion {
		return menuLoginRecord{}, menuLoginProblemNewer
	}
	return rec, ""
}

func readMenuLoginState(dir string) *menuLoginState {
	rec, problem := readMenuLoginRecord(dir)
	st := &menuLoginState{Offered: menuLoginOffered(), StartAtLogin: rec.StartAtLogin, Asked: rec.AskedAt != nil, Problem: problem}
	if rec.StartAtLogin {
		st.Register, st.RegisterErr = rec.Register, rec.RegisterErr
	}
	if problem != "" {
		st.OffRequested = menuLoginOffVersion(dir) == menuLoginVersion
	}
	return st
}

func menuLoginOffVersion(dir string) int {
	var off menuLoginOffRequest
	if !notifyRead(dir, menuLoginOffFile, &off) {
		return 0
	}
	return off.Version
}

func menuLoginOffSettle(dir string, rec *menuLoginRecord, at time.Time) bool {
	if menuLoginOffVersion(dir) != menuLoginVersion {
		return false
	}
	if rec.StartAtLogin {
		rec.Version, rec.UpdatedAt = menuLoginVersion, at
		rec.StartAtLogin, rec.ChangedFrom, rec.Register, rec.RegisterErr = false, menuLoginFromSystem, "", ""
		if notifyWrite(dir, menuLoginFile, *rec) != nil {
			return false
		}
	}
	_ = os.Remove(filepath.Join(dir, menuLoginOffFile))
	return true
}

func settleMenuLoginOff(dir string, now time.Time) {
	if dir == "" || !menuLoginOffered() {
		return
	}
	if _, err := os.Lstat(filepath.Join(dir, menuLoginOffFile)); err != nil {
		return
	}
	l, err := menuLockAcquire(dir, menuLoginLock)
	if err != nil {
		return
	}
	defer l.Release()
	if rec, problem := readMenuLoginRecord(dir); problem == "" {
		menuLoginOffSettle(dir, &rec, now.UTC())
	}
}

func menuLoginFromKnown(from string, c menuLoginChange) bool {
	if c.report != "" {
		return from == menuLoginFromSystem && c.on == nil && !c.answer
	}
	switch from {
	case menuLoginFromInit, menuLoginFromMenu, menuLoginFromStudio, menuLoginFromTerminal:
		return true
	case menuLoginFromSystem:
		return c.on != nil && !*c.on && !c.answer
	}
	return false
}

func menuLoginReportKnown(c menuLoginChange) bool {
	switch c.report {
	case "":
		return c.reportError == ""
	case menuLoginReportRegistered, menuLoginReportUnconfirmed:
		return c.reportError == ""
	case menuLoginReportFailed:
		return menuLoginErrorPattern.MatchString(c.reportError)
	}
	return false
}

func menuLockAcquire(dir, name string) (*lock.Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	for i := 0; i < 100; i++ {
		var l *lock.Lock
		if l, err = lock.AcquireNamed(dir, name); err == nil {
			return l, nil
		}
		time.Sleep(20 * time.Millisecond)
	}
	return nil, err
}

func setMenuLogin(dir string, c menuLoginChange, person bool, now time.Time) (menuLoginState, error) {
	if !menuLoginOffered() {
		return menuLoginState{}, errors.New(menuLoginNotOffered)
	}
	if !menuLoginReportKnown(c) {
		return menuLoginState{}, errMenuLoginReport
	}
	if !menuLoginFromKnown(c.from, c) {
		return menuLoginState{}, errMenuLoginFrom
	}
	if !person && c.report == "" && (c.answer || c.on == nil || *c.on) {
		return *readMenuLoginState(dir), errMenuLoginNotPerson
	}
	if c.on != nil && *c.on && installedMenuApp() == "" {
		return *readMenuLoginState(dir), errMenuLoginNoApp
	}
	if dir == "" {
		return menuLoginState{}, errors.New("no panel directory")
	}
	l, err := menuLockAcquire(dir, menuLoginLock)
	if err != nil {
		return menuLoginState{}, err
	}
	defer l.Release()
	rec, problem := readMenuLoginRecord(dir)
	at := now.UTC()
	if problem != "" {
		if c.on == nil || *c.on || c.answer {
			return *readMenuLoginState(dir), errMenuLoginUnusable
		}
		if menuLoginOffVersion(dir) > menuLoginVersion {
			return *readMenuLoginState(dir), nil
		}
		if err := notifyWrite(dir, menuLoginOffFile, menuLoginOffRequest{Version: menuLoginVersion, At: at, From: c.from}); err != nil {
			return *readMenuLoginState(dir), err
		}
		return *readMenuLoginState(dir), nil
	}
	menuLoginOffSettle(dir, &rec, at)
	if c.report != "" && !rec.StartAtLogin {
		return *readMenuLoginState(dir), nil
	}
	rec.Version, rec.UpdatedAt = menuLoginVersion, at
	switch c.report {
	case menuLoginReportRegistered:
		rec.Register, rec.RegisterErr = "", ""
	case menuLoginReportFailed:
		rec.Register, rec.RegisterErr = menuLoginRegisterFailed, strings.Replace(c.reportError, ":", " ", 1)
	case menuLoginReportUnconfirmed:
		rec.Register, rec.RegisterErr = menuLoginRegisterUnconfirmed, ""
	}
	if c.on != nil {
		rec.StartAtLogin, rec.ChangedFrom = *c.on, c.from
		rec.Register, rec.RegisterErr = "", ""
		if *c.on {
			rec.Register = menuLoginRegisterPending
		}
	}
	if person && c.report == "" && c.from != menuLoginFromSystem && rec.AskedAt == nil {
		rec.AskedAt, rec.AnsweredFrom = &at, c.from
	}
	if err := notifyWrite(dir, menuLoginFile, rec); err != nil {
		return menuLoginState{}, err
	}
	if menuLoginOffVersion(dir) <= menuLoginVersion {
		_ = os.Remove(filepath.Join(dir, menuLoginOffFile))
	}
	return *readMenuLoginState(dir), nil
}

func installedMenuApp() string {
	exe, err := menuLoginExecutable()
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	build := filepath.Dir(exe)
	if filepath.Base(filepath.Dir(build)) != "builds" {
		return ""
	}
	for _, name := range []string{"LooptenderMenu.app", "KeepgoingMenu.app"} {
		app := filepath.Join(build, name)
		if info, err := os.Stat(app); err == nil && info.IsDir() {
			return app
		}
	}
	return ""
}

func menuLoginSentence(st menuLoginState) string {
	switch {
	case st.Problem != "" && st.OffRequested:
		return "Start at login: off was asked for. The saved setting cannot be read by this build (" + st.Problem + ") and was left as it is; the menu removes itself from Login Items the next time it runs."
	case st.Problem != "":
		return "Start at login: off. The saved setting cannot be read by this build (" + st.Problem + "); it was left as it is."
	case st.StartAtLogin && st.Register == menuLoginRegisterFailed:
		return "Start at login: not registered. macOS did not add the menu to Login Items (error " + st.RegisterErr + "). Turn it off and on again in the menu to try again."
	case st.StartAtLogin && st.Register == menuLoginRegisterUnconfirmed:
		return "Start at login: not confirmed. The menu asked macOS to add it to Login Items, and macOS does not list it. Look in System Settings under Login Items, or turn it off and on again in the menu."
	case st.StartAtLogin && st.Register == menuLoginRegisterPending:
		return "Start at login: on. The menu adds itself to Login Items in System Settings the next time it runs."
	case st.StartAtLogin:
		return "Start at login: on."
	case st.Asked:
		return "Start at login: off."
	}
	return "Start at login: off, and the setup question has not been answered yet."
}

func menuCommand(e env, args []string) int {
	if len(args) >= 1 && (args[0] == "open" || args[0] == "status") {
		return menuOpenCommand(e, args[0], args[1:])
	}
	if len(args) >= 1 && args[0] == "agents" {
		return menuAgentsCommand(e, args[1:])
	}
	if len(args) >= 1 && args[0] == "quit-recorded" {
		return menuQuitCommand(e, args[1:])
	}
	if len(args) < 2 || args[0] != "login" {
		e.errf("%s", menuOpenUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("menu login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	panelDir := fs.String("panel-directory", "", "")
	from := fs.String("from", menuLoginFromTerminal, "")
	reportError := fs.String("error", "", "")
	asJSON := fs.Bool("json", false, "")
	if fs.Parse(args[2:]) != nil || fs.NArg() != 0 {
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	dir := panelClientsDir(*panelDir)
	var change menuLoginChange
	on, off := true, false
	switch args[1] {
	case "status":
		settleMenuLoginOff(dir, time.Now())
		st := readMenuLoginState(dir)
		if *asJSON {
			_ = json.NewEncoder(e.stdout).Encode(st)
			return exitOK
		}
		if !st.Offered {
			fmt.Fprintln(e.stdout, menuLoginNotOffered)
			return exitOK
		}
		fmt.Fprintln(e.stdout, menuLoginSentence(*st))
		return exitOK
	case "on":
		change = menuLoginChange{on: &on, from: *from}
	case menuLoginReportRegistered, menuLoginReportFailed, menuLoginReportUnconfirmed:
		change = menuLoginChange{report: args[1], reportError: *reportError, from: *from}
	case "off":
		change = menuLoginChange{on: &off, from: *from}
	case "not-now":
		change = menuLoginChange{answer: true, from: *from}
	default:
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	if *asJSON || (*reportError != "" && change.report != menuLoginReportFailed) {
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	st, err := setMenuLogin(dir, change, menuLoginByPerson(), time.Now())
	switch {
	case errors.Is(err, errMenuLoginNoApp):
		e.errf("%s", menuLoginNoApp)
		return exitFailed
	case errors.Is(err, errMenuLoginFrom), errors.Is(err, errMenuLoginReport):
		e.errf("menu login: %v", err)
		return exitUsage
	case err != nil:
		e.errf("menu login %s refused, nothing changed: %v", args[1], err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, menuLoginSentence(st))
	return exitOK
}

type initMenuLoginReport struct {
	State        string `json:"state"`
	StartAtLogin bool   `json:"startAtLogin"`
	Text         string `json:"text"`
}

func initMenuLoginJSON() *initMenuLoginReport {
	if !menuLoginOffered() || installedMenuApp() == "" {
		return nil
	}
	st := readMenuLoginState(panelClientsDir(""))
	if st.Asked || st.Problem != "" {
		return nil
	}
	return &initMenuLoginReport{State: "not_asked", Text: menuLoginNotAsked}
}

func initMenuLogin(e env, o initOptions) {
	if !menuLoginOffered() || installedMenuApp() == "" {
		return
	}
	dir := panelClientsDir("")
	st := readMenuLoginState(dir)
	if st.Asked || st.Problem != "" {
		return
	}
	if !menuLoginByPerson() {
		fmt.Fprintln(e.stdout, menuLoginNotAsked)
		return
	}
	if !o.terminal || !o.prompter.flush() || !o.prompter.canSeeTypedAhead() {
		return
	}
	fmt.Fprintln(e.stdout, menuLoginQuestionMore)
	answer, err := o.prompter.ask(menuLoginQuestion, "no")
	if err != nil {
		return
	}
	on := false
	switch strings.ToLower(answer) {
	case "y", "yes":
		on = true
	}
	change := menuLoginChange{answer: true, from: menuLoginFromInit}
	if on {
		change.on = &on
	}
	got, err := setMenuLogin(dir, change, true, time.Now())
	if err != nil {
		fmt.Fprintf(e.stdout, "Start at login: the answer could not be saved (%v). Change it in the menu or in Studio's Settings.\n", err)
		return
	}
	fmt.Fprintln(e.stdout, menuLoginSentence(got))
}
