package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	menuAgentsFile    = "menu-agents.json"
	menuAgentsLock    = "menu-agents"
	menuAgentsVersion = 1

	menuAgentsGap   = 10 * time.Minute
	menuAgentsDay   = 24 * time.Hour
	menuAgentsDaily = 6

	menuAgentsUsage = "usage: looptender menu agents status [--json] | on | off"
	menuQuitUsage   = "usage: looptender menu quit-recorded --pid PID"

	menuAgentsOffCommand = "looptender menu agents off"
	menuAgentsInitLine   = "Agents: an agent's session may open a limited menu on this Mac, which says so and carries none of your authority. To turn that off: " + menuAgentsOffCommand

	menuAgentsOnLine  = "Agents may open the menu: yes. A menu an agent opens is limited and says so."
	menuAgentsOffLine = "Agents may open the menu: no. Turn it on with looptender menu agents on."
)

var (
	errMenuAgentsPerson  = errors.New("turning this on is a person's step: run it in your own terminal, not from an agent's session")
	errMenuAgentsProblem = errors.New("the saved setting cannot be read")
)

type menuAgentsRecord struct {
	Version        int         `json:"version"`
	Off            bool        `json:"off,omitempty"`
	ChangedAt      *time.Time  `json:"changedAt,omitempty"`
	Starts         []time.Time `json:"starts,omitempty"`
	UnknownAt      *time.Time  `json:"unknownAt,omitempty"`
	QuitFromMenuAt *time.Time  `json:"quitFromMenuAt,omitempty"`
	QuitPID        int         `json:"quitPid,omitempty"`
}

func readMenuAgents(dir string) (menuAgentsRecord, string) {
	rec := menuAgentsRecord{Version: menuAgentsVersion}
	if dir == "" {
		return rec, menuLoginProblemUnreadable
	}
	path := filepath.Join(dir, menuAgentsFile)
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		return rec, ""
	}
	var saved menuAgentsRecord
	b, err := snapshot.ReadRegular(path, 64<<10)
	if err != nil || json.Unmarshal(b, &saved) != nil || saved.Version < menuAgentsVersion {
		return rec, menuLoginProblemUnreadable
	}
	if saved.Version > menuAgentsVersion {
		return rec, menuLoginProblemNewer
	}
	return saved, ""
}

func updateMenuAgents(dir string, overDamage bool, change func(*menuAgentsRecord) bool) error {
	if dir == "" {
		return errMenuAgentsProblem
	}
	l, err := menuLockAcquire(dir, menuAgentsLock)
	if err != nil {
		return err
	}
	defer l.Release()
	rec, problem := readMenuAgents(dir)
	if problem == menuLoginProblemNewer || (problem != "" && !overDamage) {
		return errMenuAgentsProblem
	}
	if !change(&rec) {
		return nil
	}
	rec.Version = menuAgentsVersion
	return notifyWrite(dir, menuAgentsFile, rec)
}

func menuAgentsRecent(starts []time.Time, now time.Time) []time.Time {
	var recent []time.Time
	for _, at := range starts {
		if now.Sub(at) < menuAgentsDay {
			recent = append(recent, at)
		}
	}
	return recent
}

func menuAgentsPace(starts []time.Time, now time.Time) (tooSoon, dayFull bool) {
	recent := menuAgentsRecent(starts, now)
	for _, at := range recent {
		if now.Sub(at) < menuAgentsGap {
			tooSoon = true
		}
	}
	return tooSoon, len(recent) >= menuAgentsDaily
}

func setMenuAgents(dir string, allow, person bool, now time.Time) error {
	if allow && !person {
		return errMenuAgentsPerson
	}
	at := now.UTC()
	return updateMenuAgents(dir, !allow, func(rec *menuAgentsRecord) bool {
		dropped := allow && menuAgentsDropAhead(rec, at)
		if rec.Off == !allow && rec.ChangedAt != nil {
			return dropped
		}
		rec.Off, rec.ChangedAt = !allow, &at
		return true
	})
}

func menuAgentsStartBegins(dir string, now time.Time) error {
	at := now.UTC()
	return updateMenuAgents(dir, false, func(rec *menuAgentsRecord) bool {
		rec.Starts = append(menuAgentsRecent(rec.Starts, at), at)
		rec.UnknownAt = &at
		return true
	})
}

func menuAgentsStartConfirmed(dir string) error {
	return updateMenuAgents(dir, false, func(rec *menuAgentsRecord) bool {
		if rec.UnknownAt == nil {
			return false
		}
		rec.UnknownAt = nil
		return true
	})
}

func menuAgentsQuit(dir string, pid int, now time.Time) error {
	at := now.UTC()
	return updateMenuAgents(dir, false, func(rec *menuAgentsRecord) bool {
		rec.QuitFromMenuAt, rec.QuitPID = &at, pid
		return true
	})
}

func menuAgentsAhead(starts []time.Time, now time.Time) bool {
	for _, at := range starts {
		if at.After(now) {
			return true
		}
	}
	return false
}

func menuAgentsDropAhead(rec *menuAgentsRecord, now time.Time) bool {
	if !menuAgentsAhead(rec.Starts, now) {
		return false
	}
	var kept []time.Time
	for _, at := range rec.Starts {
		if !at.After(now) {
			kept = append(kept, at)
		}
	}
	rec.Starts = kept
	return true
}

func menuAgentsPersonMenu(dir string, pid int, now time.Time) {
	rec, problem := readMenuAgents(dir)
	if problem != "" || (rec.UnknownAt == nil && !menuAgentsAhead(rec.Starts, now) && (rec.QuitFromMenuAt == nil || rec.QuitPID == pid)) {
		return
	}
	_ = updateMenuAgents(dir, false, func(rec *menuAgentsRecord) bool {
		changed := menuAgentsDropAhead(rec, now) || rec.UnknownAt != nil
		rec.UnknownAt = nil
		if rec.QuitFromMenuAt != nil && rec.QuitPID != pid {
			rec.QuitFromMenuAt, rec.QuitPID, changed = nil, 0, true
		}
		return changed
	})
}

func menuAgentsBeat(pid int) {
	if pid <= 0 || menuOriginMarked() {
		return
	}
	dir, now := menuOpenDir(), menuOpenSys.now()
	rec, problem := readMenuAgents(dir)
	if problem != "" || (rec.UnknownAt == nil && rec.QuitFromMenuAt == nil && !menuAgentsAhead(rec.Starts, now)) || !menuLoginByPerson() {
		return
	}
	menuAgentsPersonMenu(dir, pid, now)
}

var menuOpenLoop = func() string {
	marked, a := os.LookupEnv(control.SupervisedLoopVar)
	legacy, b := os.LookupEnv("KEEPGOING_SUPERVISED_LOOP")
	if !a && !b {
		return ""
	}
	dir := session.CleanPath(firstNonEmptyText(marked, legacy))
	if dir == "" {
		return menuOpenLoopHeld
	}
	ctl, err := control.Load(dir)
	if err != nil || !decide.ControlAdmitsLanes(ctl.Gate()) {
		return menuOpenLoopHeld
	}
	return ""
}

type menuAgentsStatus struct {
	MayOpen        bool       `json:"mayOpen"`
	Off            bool       `json:"off"`
	QuitFromMenuAt *time.Time `json:"quitFromMenuAt,omitempty"`
	UnknownAt      *time.Time `json:"unknownAt,omitempty"`
	StartsToday    int        `json:"startsToday"`
	Problem        string     `json:"problem,omitempty"`
}

func readMenuAgentsStatus(dir string, now time.Time) menuAgentsStatus {
	rec, problem := readMenuAgents(dir)
	st := menuAgentsStatus{Off: rec.Off, QuitFromMenuAt: rec.QuitFromMenuAt, UnknownAt: rec.UnknownAt, StartsToday: len(menuAgentsRecent(rec.Starts, now)), Problem: problem}
	st.MayOpen = problem == "" && !rec.Off && rec.QuitFromMenuAt == nil && rec.UnknownAt == nil
	return st
}

func menuAgentsLine(st menuAgentsStatus, dir string) string {
	switch {
	case st.Problem == menuLoginProblemNewer:
		return "Agents may open the menu: no. The saved setting was written by a newer Looptender and was left as it is."
	case st.Problem != "":
		return "Agents may open the menu: no. The saved setting is damaged and was left as it is. Turn it off with looptender menu agents off, or delete it to start again: " + filepath.Join(dir, menuAgentsFile)
	case st.Off:
		return menuAgentsOffLine
	case st.QuitFromMenuAt != nil:
		return "Agents may open the menu: not now. It was quit from its own menu, so agents do not reopen it until you open it yourself."
	case st.UnknownAt != nil:
		return "Agents may open the menu: not now. A start for an agent could not be confirmed, so agents do not try again until you open it yourself."
	}
	return menuAgentsOnLine
}

type initMenuAgentsReport struct {
	MayOpen bool   `json:"mayOpen"`
	TurnOff string `json:"turnOff"`
	Text    string `json:"text"`
}

func initMenuAgentsJSON() *initMenuAgentsReport {
	if !menuLoginOffered() {
		return nil
	}
	if app, _, _ := menuOpenInstalled(); app == "" {
		return nil
	}
	dir := menuOpenDir()
	st := readMenuAgentsStatus(dir, menuOpenSys.now())
	r := &initMenuAgentsReport{MayOpen: st.Problem == "" && !st.Off, TurnOff: menuAgentsOffCommand, Text: menuAgentsLine(st, dir)}
	if r.MayOpen {
		r.Text = menuAgentsInitLine
	}
	return r
}

func menuAgentsCommand(e env, args []string) int {
	fs := flag.NewFlagSet("menu agents", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	asJSON := fs.Bool("json", false, "")
	if len(args) == 0 || fs.Parse(args[1:]) != nil || fs.NArg() != 0 || (*asJSON && args[0] != "status") {
		e.errf("%s", menuAgentsUsage)
		return exitUsage
	}
	dir := menuOpenDir()
	now := menuOpenSys.now()
	switch args[0] {
	case "status":
	case "on", "off":
		err := setMenuAgents(dir, args[0] == "on", menuLoginByPerson(), now)
		if err != nil {
			e.errf("menu agents %s refused, nothing changed: %v", args[0], err)
			return exitFailed
		}
	default:
		e.errf("%s", menuAgentsUsage)
		return exitUsage
	}
	st := readMenuAgentsStatus(dir, now)
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(st)
		return exitOK
	}
	fmt.Fprintln(e.stdout, menuAgentsLine(st, dir))
	return exitOK
}

func menuQuitCommand(e env, args []string) int {
	fs := flag.NewFlagSet("menu quit-recorded", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	pid := fs.Int("pid", 0, "")
	if fs.Parse(args) != nil || fs.NArg() != 0 || *pid <= 0 {
		e.errf("%s", menuQuitUsage)
		return exitUsage
	}
	dir := menuOpenDir()
	if err := menuAgentsQuit(dir, *pid, menuOpenSys.now()); err != nil {
		e.errf("menu quit-recorded: could not save")
		return exitFailed
	}
	return exitOK
}
