package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	menuLoginFile    = "menu-login.json"
	menuLoginLock    = "menu-login"
	menuLoginVersion = 1

	menuLoginFromInit     = "init"
	menuLoginFromMenu     = "menu"
	menuLoginFromStudio   = "studio"
	menuLoginFromTerminal = "terminal"
	menuLoginFromSystem   = "system"

	menuLoginProblemUnreadable = "unreadable"
	menuLoginProblemNewer      = "newer_version"

	menuLoginQuestion     = "Start the Looptender menu when you log in to this Mac?"
	menuLoginQuestionMore = "Your loops keep running either way; this only puts the menu in the menu bar for you. You can change it later in the menu or in Studio's Settings."
	menuLoginNotAsked     = "Start at login: not asked. Only a person can answer; it is off. Turn it on in the menu or in Studio's Settings."
	menuLoginNotOffered   = "Start at login is not offered on this system: there is no menu app here."
	menuLoginUsage        = "usage: looptender menu login status [--json] | on | off | not-now  [--from init|menu|studio|terminal|system] [--panel-directory DIR]"
)

var (
	errMenuLoginNotPerson = errors.New("turning on Start at login, or answering its question, is a person's step: it is accepted only from an ordinary terminal outside BB, a menu a person opened, or a person's own Studio session")
	errMenuLoginUnusable  = errors.New("the saved Start at login setting cannot be read by this build, so it was left as it is")
	errMenuLoginFrom      = errors.New("--from is init, menu, studio or terminal, and system only with off")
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
	UpdatedAt    time.Time  `json:"updatedAt"`
}

type menuLoginState struct {
	Offered      bool   `json:"offered"`
	StartAtLogin bool   `json:"startAtLogin"`
	Asked        bool   `json:"asked"`
	Problem      string `json:"problem,omitempty"`
}

type menuLoginChange struct {
	on     *bool
	answer bool
	from   string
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
	return &menuLoginState{Offered: menuLoginOffered(), StartAtLogin: rec.StartAtLogin, Asked: rec.AskedAt != nil, Problem: problem}
}

func menuLoginFromKnown(from string, c menuLoginChange) bool {
	switch from {
	case menuLoginFromInit, menuLoginFromMenu, menuLoginFromStudio, menuLoginFromTerminal:
		return true
	case menuLoginFromSystem:
		return c.on != nil && !*c.on && !c.answer
	}
	return false
}

func menuLoginAcquire(dir string) (*lock.Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	var err error
	for i := 0; i < 100; i++ {
		var l *lock.Lock
		if l, err = lock.AcquireNamed(dir, menuLoginLock); err == nil {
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
	if !menuLoginFromKnown(c.from, c) {
		return menuLoginState{}, errMenuLoginFrom
	}
	if !person && (c.answer || c.on == nil || *c.on) {
		return *readMenuLoginState(dir), errMenuLoginNotPerson
	}
	if dir == "" {
		return menuLoginState{}, errors.New("no panel directory")
	}
	l, err := menuLoginAcquire(dir)
	if err != nil {
		return menuLoginState{}, err
	}
	defer l.Release()
	rec, problem := readMenuLoginRecord(dir)
	if problem != "" {
		return *readMenuLoginState(dir), errMenuLoginUnusable
	}
	at := now.UTC()
	rec.Version, rec.UpdatedAt = menuLoginVersion, at
	if c.on != nil {
		rec.StartAtLogin, rec.ChangedFrom = *c.on, c.from
	}
	if person && c.from != menuLoginFromSystem && rec.AskedAt == nil {
		rec.AskedAt, rec.AnsweredFrom = &at, c.from
	}
	if err := notifyWrite(dir, menuLoginFile, rec); err != nil {
		return menuLoginState{}, err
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
	case st.Problem != "":
		return "Start at login: off. The saved setting cannot be read by this build (" + st.Problem + "); it was left as it is."
	case st.StartAtLogin:
		return "Start at login: on. The menu adds itself to Login Items in System Settings the next time it runs."
	case st.Asked:
		return "Start at login: off."
	}
	return "Start at login: off, and the setup question has not been answered yet."
}

func menuCommand(e env, args []string) int {
	if len(args) < 2 || args[0] != "login" {
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("menu login", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	panelDir := fs.String("panel-directory", "", "")
	from := fs.String("from", menuLoginFromTerminal, "")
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
	case "off":
		change = menuLoginChange{on: &off, from: *from}
	case "not-now":
		change = menuLoginChange{answer: true, from: *from}
	default:
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	if *asJSON {
		e.errf("%s", menuLoginUsage)
		return exitUsage
	}
	st, err := setMenuLogin(dir, change, menuLoginByPerson(), time.Now())
	switch {
	case errors.Is(err, errMenuLoginFrom):
		e.errf("menu login: %v", err)
		return exitUsage
	case err != nil:
		e.errf("menu login %s refused, nothing changed: %v", args[1], err)
		return exitFailed
	}
	fmt.Fprintln(e.stdout, menuLoginSentence(st))
	return exitOK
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
	if !o.terminal {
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
