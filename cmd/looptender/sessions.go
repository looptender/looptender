package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/state"
)

const (
	maxOtherLoops         = 192
	unreadableCheckRecent = 24 * time.Hour
)

type otherLoop struct {
	Loop       string
	Config     string
	StateDir   string
	Primary    bool
	Shares     []string
	Held       string
	Archived   bool
	Unreadable bool
	Evidence   string
}

func loopSessions(cfg *config.Config) (primary session.Identity, havePrimary bool, all map[session.Identity]string) {
	all = map[session.Identity]string{}
	primary, havePrimary = session.Of(cfg.Loop.Agent)
	if havePrimary {
		all[primary] = "primary"
	}
	if fb := currentRoutes(cfg); fb != nil {
		for _, c := range fb.Candidates {
			if c.Disabled {
				continue
			}
			if id, ok := session.Of(c.Agent); ok {
				if _, seen := all[id]; !seen {
					all[id] = "fallback " + c.ID
				}
			}
		}
	}
	return primary, havePrimary, all
}

func activeAgent(cfg *config.Config) config.Agent {
	st, err := state.Load(cfg.Loop.StateDir)
	fb := effectiveRoutes(cfg, st)
	if err != nil || st.Target() == state.Primary || fb == nil {
		return cfg.Loop.Agent
	}
	c, ok := fb.Find(st.Target())
	if !ok || c.Disabled {
		return cfg.Loop.Agent
	}
	if a, known := st.CandidateAgent(c); known {
		return a
	}
	return c.Agent
}

func registrationArchived(dir string, ctl control.File) bool {
	if ctl.Supervising() {
		return false
	}
	_, err := os.Stat(filepath.Join(dir, control.ArchiveFileName))
	return !errors.Is(err, os.ErrNotExist)
}

func unreadableRegistration(entry registry.Entry, primary session.Identity, now time.Time) (otherLoop, bool) {
	if entry.ID == "" {
		return otherLoop{}, false
	}
	dir, err := filepath.EvalSymlinks(entry.StateDir)
	if err != nil || dir != entry.StateDir {
		return otherLoop{}, false
	}
	var ctl control.File
	if readTransferRecord(dir, control.FileName, &ctl) != nil || !ctl.Enabled ||
		control.CheckOwner(ctl, "", false) != nil || control.CheckTransferReady(ctl) != nil {
		return otherLoop{}, false
	}
	evidence := ""
	if ctl.BBTarget != "" {
		if primary.Kind == "bb" && transferThreadID.MatchString(primary.ID) && ctl.BBTarget == primary.ID && ctl.Ownership != nil {
			evidence = "was transferred to this BB thread"
		}
	} else {
		evidence = recentSupervision(dir, primary, now)
	}
	if evidence == "" {
		return otherLoop{}, false
	}
	return otherLoop{
		Loop: entry.Loop, Config: entry.ConfigPath, StateDir: dir, Evidence: evidence,
		Primary: true, Unreadable: true, Held: loopHeld(ctl, false), Archived: registrationArchived(dir, ctl),
	}, true
}

func recentSupervision(stateDir string, primary session.Identity, now time.Time) string {
	sessions, _, err := session.Dir()
	if err != nil {
		return ""
	}
	last, seen, ok := session.LastSupervised(sessions, stateDir)
	if !ok || last != primary {
		return ""
	}
	var st state.File
	if readTransferRecord(stateDir, state.FileName, &st) != nil || st.Target() != state.Primary || !seen.After(st.LastHandoffAt) ||
		(st.MovedAt != nil && !seen.After(*st.MovedAt)) {
		return ""
	}
	if running, err := lock.Held(stateDir, lock.Daemon); err == nil && running {
		return "last supervised " + primary.Describe() + " and its supervisor is still running"
	}
	if !st.CheckedAt.IsZero() && now.Sub(st.CheckedAt) < unreadableCheckRecent {
		return "last checked " + primary.Describe() + " at " + st.CheckedAt.UTC().Format(time.RFC3339)
	}
	return ""
}

func findOtherLoops(cfg *config.Config) []otherLoop {
	self := session.CleanPath(cfg.Loop.StateDir)
	type found struct {
		entry    registry.Entry
		stateDir string
	}
	var candidates []found
	seen := make(map[string]int)
	add := func(entry registry.Entry) {
		key := session.CleanPath(entry.StateDir)
		if key == "" || key == self {
			return
		}
		if i, ok := seen[key]; ok {
			if entry.ID != "" && entry.StateDir == key && candidates[i].entry.StateDir != key {
				candidates[i].entry = entry
			}
			return
		}
		if len(candidates) >= maxOtherLoops {
			return
		}
		seen[key] = len(candidates)
		candidates = append(candidates, found{entry, key})
	}
	for _, dir := range registriesUnderBothNames() {
		if f, err := registry.Load(dir); err == nil {
			for _, e := range f.Entries {
				add(e)
			}
		}
	}
	if dir, _, err := session.Dir(); err == nil {
		for _, s := range session.All(dir, maxOtherLoops) {
			add(registry.Entry{Loop: s.Loop, ConfigPath: s.Config, StateDir: s.StateDir})
		}
	}
	primary, havePrimary, mine := loopSessions(cfg)
	myDir := session.Workdir(activeAgent(cfg))
	myRepos := map[string]bool{}
	for _, r := range cfg.Loop.Progress.Repositories {
		if p := session.CleanPath(r); p != "" {
			myRepos[p] = true
		}
	}
	var out []otherLoop
	for _, c := range candidates {
		other, err := config.Load(c.entry.ConfigPath)
		if err != nil {
			if havePrimary {
				if o, ok := unreadableRegistration(c.entry, primary, time.Now()); ok {
					out = append(out, o)
				}
			}
			continue
		}
		if session.CleanPath(other.Loop.StateDir) != c.stateDir {
			continue
		}
		ctl, err := control.Load(c.stateDir)
		if err != nil || !ctl.Enabled {
			continue
		}
		o := otherLoop{Loop: other.Loop.Name, Config: other.Path(), StateDir: c.stateDir, Held: loopHeld(ctl, false)}
		o.Archived = registrationArchived(c.stateDir, ctl)
		theirPrimary, theirHave, theirs := loopSessions(other)
		if havePrimary && theirHave && theirPrimary == primary {
			o.Primary = true
		}
		for id, where := range theirs {
			mineWhere, ok := mine[id]
			if !ok || (o.Primary && id == primary) {
				continue
			}
			o.Shares = append(o.Shares, fmt.Sprintf("its %s and this loop's %s are the same %s", where, mineWhere, id.Describe()))
		}
		if myDir != "" {
			if theirDir := session.Workdir(activeAgent(other)); theirDir == myDir {
				o.Shares = append(o.Shares, "its current agent works in the same directory, "+myDir)
			}
		}
		for _, r := range other.Loop.Progress.Repositories {
			if p := session.CleanPath(r); p != "" && myRepos[p] {
				o.Shares = append(o.Shares, "it tracks the same repository, "+p+" (a warning about shared work, not a conflict)")
				break
			}
		}
		if o.Primary || len(o.Shares) > 0 {
			out = append(out, o)
		}
	}
	return out
}

func secondLoopConflict(cfg *config.Config, others []otherLoop) *otherLoop {
	if _, ok := session.Of(cfg.Loop.Agent); !ok {
		return nil
	}
	for i := range others {
		if others[i].Primary {
			return &others[i]
		}
	}
	return nil
}

func unreadableRegistrationText(o otherLoop) string {
	status := "enabled"
	if o.Held != "" {
		status += ", held: " + o.Held
	}
	if o.Archived {
		status += ", archived"
	}
	return fmt.Sprintf("loop %s (%s) %s (%s). Its configuration cannot be read. This registration does not prove current activity. A person should restore and inspect that loop before setting up another", o.Loop, o.Config, o.Evidence, status)
}

func refuseSecondLoop(cfg *config.Config, others []otherLoop, command string) string {
	o := secondLoopConflict(cfg, others)
	if o == nil {
		return ""
	}
	if o.Unreadable {
		return command + ": " + unreadableRegistrationText(*o) + ". --allow-second-loop explicitly permits dual registrations"
	}
	primary, _ := session.Of(cfg.Loop.Agent)
	status := "registered and enabled with no recorded hold"
	if o.Held != "" {
		status = "registered and enabled, held: " + o.Held
	}
	reuse := ""
	if o.Archived {
		status += "; archived"
		reuse = "A person must unarchive it before reuse; unarchive resumes nothing. "
	}
	return fmt.Sprintf("%s: loop %s (%s) is %s for %s. This registration blocks a second loop; it does not prove current activity. %sTo reuse it, a person must review its task, routes, limits and holds, then explicitly resume from the panel or a terminal outside BB (resume clears other holds too). For a fresh attachment, disable that loop first, then preview and attach the new one. Pause or archive alone does not release this guard. --allow-second-loop explicitly permits dual registrations and is not routine reuse", command, o.Loop, o.Config, status, primary.Describe(), reuse)
}

type refusedResult struct {
	SchemaVersion int            `json:"schemaVersion"`
	Outcome       string         `json:"outcome"`
	Refusal       sessionRefusal `json:"refusal"`
}

type sessionRefusal struct {
	Code           string `json:"code"`
	OtherLoop      string `json:"otherLoop"`
	Held           string `json:"held,omitempty"`
	Archived       bool   `json:"archived,omitempty"`
	SuccessionHold string `json:"successionHold,omitempty"`
}

const refusalSecondLoop = "second_loop_on_session"

func printSecondLoopRefusal(e env, other *otherLoop) {
	_ = json.NewEncoder(e.stdout).Encode(refusedResult{SchemaVersion: 1, Outcome: "refused", Refusal: sessionRefusal{Code: refusalSecondLoop, OtherLoop: other.Loop, Held: other.Held, Archived: other.Archived}})
}

func sharedLoopWarnings(cfg *config.Config, others []otherLoop) []string {
	primary, _ := session.Of(cfg.Loop.Agent)
	var out []string
	for _, o := range others {
		if o.Unreadable {
			out = append(out, unreadableRegistrationText(o))
			continue
		}
		state := "is enabled and supervising"
		if o.Held != "" {
			until := "it sends nothing while it is " + o.Held
			if o.Held == "paused" || o.Held == "awaiting a person" {
				until = "it sends nothing until a person resumes it"
			}
			state = "is enabled but held (" + o.Held + "): " + until
		}
		if o.Archived {
			state = "is archived (held: " + o.Held + "): it sends nothing and cannot be resumed until it is unarchived"
		}
		if o.Primary {
			if o.Archived {
				out = append(out, fmt.Sprintf("loop %s (%s) also names %s but %s", o.Loop, o.Config, primary.Describe(), strings.TrimPrefix(state, "is ")))
			} else if o.Held != "" {
				out = append(out, fmt.Sprintf("loop %s (%s) also supervises %s but %s; once it resumes, the two can both prompt it, though never at the same moment", o.Loop, o.Config, primary.Describe(), strings.TrimPrefix(state, "is enabled but ")))
			} else {
				out = append(out, fmt.Sprintf("loop %s (%s) also supervises %s; the two can both prompt it, though never at the same moment", o.Loop, o.Config, primary.Describe()))
			}
		}
		for _, s := range o.Shares {
			out = append(out, fmt.Sprintf("loop %s (%s) %s, and %s", o.Loop, o.Config, state, s))
		}
	}
	return out
}

func noteSupervisor(cfg *config.Config) error {
	id, ok := session.Of(cfg.Loop.Agent)
	if !ok {
		id, ok = session.Observed(cfg.Loop.Agent)
	}
	if !ok || cfg.Path() == "" {
		return nil
	}
	dir, _, err := session.Dir(true)
	if err != nil {
		return err
	}
	return session.Note(dir, id, session.Supervisor{Loop: cfg.Loop.Name, Config: cfg.Path(), StateDir: cfg.Loop.StateDir, SeenAt: time.Now().UTC()}, 2*time.Second)
}

func alreadyOnBeforeFolderClaims(cfg *config.Config) bool {
	if a := cfg.Loop.Agent.Adapter; a != "antigravity" && a != "acp" {
		return false
	}
	ctl, err := control.Load(cfg.Loop.StateDir)
	return err == nil && ctl.Enabled
}

func checkSecondLoop(e env, cfg *config.Config, command string, allow bool, asJSON ...bool) bool {
	others := findOtherLoops(cfg)
	if msg := refuseSecondLoop(cfg, others, command); msg != "" && !allow && !alreadyOnBeforeFolderClaims(cfg) {
		e.errf("%s", msg)
		if len(asJSON) > 0 && asJSON[0] {
			printSecondLoopRefusal(e, secondLoopConflict(cfg, others))
		}
		return false
	}
	for _, w := range sharedLoopWarnings(cfg, others) {
		e.errf("warning: %s", w)
	}
	return true
}

func sessionClaimText(cfg *config.Config, now time.Time) string {
	id, ok := session.Of(cfg.Loop.Agent)
	if !ok {
		return ""
	}
	dir, _, err := session.Dir()
	if err != nil {
		_, message, fix := sessionDirectoryCheck()
		return message + " " + fix
	}
	if !session.Private(dir) {
		return dir + " is not private; the next check makes it 0700"
	}
	h := session.Peek(dir, id)
	if h == nil || h.PID == os.Getpid() {
		return ""
	}
	if !h.Until.IsZero() && now.After(h.Until) {
		return fmt.Sprintf("claimed by loop %s (pid %d) past its own time limit at %s: that process is stuck, and checks of every loop on this session skip until it ends. Find process %d and stop it; keepgoing does not break the claim", h.Loop, h.PID, h.Until.Local().Format("15:04"), h.PID)
	}
	return fmt.Sprintf("being checked by loop %s (pid %d) since %s", h.Loop, h.PID, h.Since.Local().Format("15:04:05"))
}

func sessionDirectoryCheck() (status, message, fix string) {
	dir, _, err := session.Dir()
	var undetermined *session.UndeterminedError
	var unsafe *session.UnsafeError
	switch {
	case errors.As(err, &undetermined):
		return "error", "Session claims cannot be kept: " + undetermined.Error() + ". Checks still run, but are not protected against another loop acting on the same session at the same moment.", "To fix it, " + undetermined.Fix() + "."
	case errors.As(err, &unsafe):
		return "error", "Session claims cannot be kept safely: " + unsafe.Error() + ". Checks act on nothing until this is fixed; a requested stop still goes ahead.", "To fix it, " + unsafe.Fix() + "."
	case err != nil:
		return "error", "Session claims cannot be kept: " + err.Error() + ".", "Set " + session.DirEnv + " to a private directory of your own."
	case !session.Private(dir):
		return "warning", "The session claim directory " + dir + " is not private (mode 0700).", "The next check makes it private, or run chmod 700 on it."
	}
	if _, name := envvar.SessionDir.Lookup(); name != "" {
		return "ok", name + " is set: session claims are kept in " + dir + ". Loops given other directories do not see each other's claims.", "Unset it so every loop uses the default directory."
	}
	return "", "", ""
}
