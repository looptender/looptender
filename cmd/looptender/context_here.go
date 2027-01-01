package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/loopcontext"
	"github.com/looptender/looptender/internal/session"
)

const (
	hereNone    = "none"
	hereOne     = "one"
	hereSeveral = "several"
	hereUnknown = "unknown"
)

const (
	hereNoLoop       = "no loop targets this session"
	hereBBCaller     = "taken from BB_THREAD_ID, which is checked only for its form and not with BB; the working directory is not used."
	hereDirCaller    = "BB_THREAD_ID is not set, so the caller is identified only by its working directory: a loop whose active target is a headless agent working in this directory is found, whichever conversation in that directory is asking."
	hereProcessLimit = "A process loop's session is its resume command, which a working directory cannot match, so a process loop is not found this way."
	hereRecordsBasis = "Loops are found only in the session records that enable and each check write, then checked against each loop's current configuration and state; a loop that has not recorded this session is not found."
	hereNoParent     = "Parent threads are not looked up, so a lane is not found through the loop that supervises its parent."
	hereExactDir     = "Only this exact directory matches: a session working in a parent or a subdirectory of it is not found."
	hereOlderBuild   = "Headless and process turns that looptender starts do not inherit the BB_THREAD_ID their supervisor was started with, unless the loop's configuration sets it in env. A supervisor on an older build passes it until it is restarted, and an agent in its turns is then identified as that BB thread, not as its own session."
	hereThisSession  = "this session"
	hereSessionID    = "Any process can set this variable, so it says which session is asking and does not prove it. Only a loop that observes exactly this session is found this way; the working directory is not used."
	hereTwoObserve   = "looptender does not choose between them: ask the person which one to use"
	sourceObserved   = "session_variable"
)

type hereView struct {
	SchemaVersion int        `json:"schemaVersion"`
	Caller        hereCaller `json:"caller"`
	Outcome       string     `json:"outcome"`
	Text          string     `json:"text"`
	Loops         []hereLoop `json:"loops"`
	NotCounted    []hereSkip `json:"notCounted"`
	Basis         []string   `json:"basis"`
	Unavailable   string     `json:"unavailable,omitempty"`
	ids           []session.Identity
	subject       string
	observed      bool
}

type hereCaller struct {
	Source   string `json:"source"`
	BBThread string `json:"bbThread,omitempty"`
	Workdir  string `json:"workdir,omitempty"`
	Session  string `json:"session,omitempty"`
	Variable string `json:"variable,omitempty"`
	Text     string `json:"text"`
}

type hereLoop struct {
	Loop    string           `json:"loop"`
	Config  string           `json:"config"`
	Context loopcontext.View `json:"context"`
	Chat    string           `json:"chat,omitempty"`
}

type hereSkip struct {
	Count    int    `json:"count"`
	Reason   string `json:"reason"`
	Verified bool   `json:"verified"`
	Loop     string `json:"loop,omitempty"`
	Config   string `json:"config,omitempty"`
}

func contextHereCmd(e env, now time.Time, asJSON bool) int {
	thread := os.Getenv("BB_THREAD_ID")
	if thread != "" && control.CheckOwner(control.File{}, thread, false) != nil {
		e.errf("context --here: BB_THREAD_ID is set but is not a BB thread ID")
		return exitUsage
	}
	cwd := ""
	if thread == "" {
		wd, err := os.Getwd()
		if err != nil {
			e.errf("context --here: the working directory cannot be read")
			return exitFailed
		}
		cwd = session.CleanPath(wd)
	}
	v := hereFindCaller(thread, cwd, now)
	if asJSON {
		b, _ := json.MarshalIndent(v, "", "  ")
		fmt.Fprintln(e.stdout, string(b))
	} else {
		fmt.Fprint(e.stdout, v.text())
	}
	if v.Outcome == hereUnknown {
		return exitFailed
	}
	for _, l := range v.Loops {
		if len(l.Context.Unavailable) > 0 {
			return exitFailed
		}
	}
	return exitOK
}

func hereCallerOf(thread, cwd string) (hereCaller, []session.Identity) {
	if thread != "" {
		return hereCaller{Source: "bb_thread_id", BBThread: thread, Text: "BB thread " + thread + ", " + hereBBCaller},
			[]session.Identity{{Kind: "bb", ID: thread}}
	}
	ids := make([]session.Identity, 0, len(session.HeadlessKinds))
	for _, k := range session.HeadlessKinds {
		ids = append(ids, session.Identity{Kind: k, ID: cwd})
	}
	return hereCaller{Source: "working_directory", Workdir: cwd, Text: "working directory " + cwd + ". " + hereDirCaller}, ids
}

func hereFindCaller(thread, cwd string, now time.Time) hereView {
	if thread != "" {
		return hereFind(thread, cwd, now)
	}
	chat, err := chatShellSession()
	if chat.session != "" {
		if v := hereFindObserved(chat, now); v.Outcome != hereNone {
			return v
		}
	}
	v := hereFind(thread, cwd, now)
	switch {
	case err != nil:
		v.Basis = append(v.Basis, "No loop was looked up by session ID: "+hereSessionProblem(err))
	case chat.session != "":
		v.Basis = append(v.Basis, "No loop was found that observes "+chat.session+" ("+chat.origin()+"), so the working directory was used.")
	}
	return v
}

func hereSessionProblem(err error) string {
	var several *severalSessionsError
	if errors.As(err, &several) {
		return "this shell names two sessions, in " + several.first + " and " + several.second + ", and looptender does not choose between them."
	}
	return "the variable that names this shell's session does not hold a session ID."
}

func hereFindObserved(chat chatSession, now time.Time) hereView {
	v := hereView{SchemaVersion: 1, Loops: []hereLoop{}, NotCounted: []hereSkip{}, observed: true,
		Caller: hereCaller{Source: sourceObserved, Session: chat.session, Variable: chat.variable, Text: "session " + chat.session + ", " + chat.origin() + ". " + hereSessionID},
		ids:    []session.Identity{{Kind: config.SessionpipeAdapter, ID: chat.session}},
		Basis:  []string{hereRecordsBasis}}
	v.search(now)
	return v
}

func hereFind(thread, cwd string, now time.Time) hereView {
	caller, ids := hereCallerOf(thread, cwd)
	v := hereView{SchemaVersion: 1, Caller: caller, Loops: []hereLoop{}, NotCounted: []hereSkip{}, ids: ids}
	v.Basis = []string{hereRecordsBasis, hereNoParent}
	if thread == "" {
		v.subject = "a session working in " + cwd
		v.Basis = append(v.Basis, hereExactDir, hereProcessLimit)
	} else {
		v.Basis = append(v.Basis, hereOlderBuild)
	}
	v.search(now)
	return v
}

func (v *hereView) search(now time.Time) {
	dir, _, err := session.Lookup()
	if err != nil {
		v.Unavailable = "the session records cannot be read: " + err.Error()
		v.finish()
		return
	}
	seen := map[string]bool{}
	var recorded []session.Supervisor
	for _, id := range v.ids {
		list, err := session.Recorded(dir, id)
		if err != nil {
			v.Unavailable = err.Error()
			v.finish()
			return
		}
		for _, s := range list {
			key := session.CleanPath(s.StateDir)
			if key == "" {
				key = s.StateDir
			}
			if !seen[key] {
				seen[key] = true
				recorded = append(recorded, s)
			}
		}
	}
	for _, s := range recorded {
		v.check(s, now)
	}
	v.finish()
}

func (v *hereView) check(s session.Supervisor, now time.Time) {
	skip := func(verified bool, reason string) {
		if !verified {
			v.NotCounted = append(v.NotCounted, hereSkip{Count: 1, Loop: s.Loop, Config: s.Config, Reason: reason})
			return
		}
		for i := range v.NotCounted {
			if c := &v.NotCounted[i]; c.Verified && c.Reason == reason {
				c.Count++
				return
			}
		}
		v.NotCounted = append(v.NotCounted, hereSkip{Count: 1, Reason: reason, Verified: true})
	}
	if _, err := os.Stat(s.Config); errors.Is(err, os.ErrNotExist) {
		skip(true, "its configuration file no longer exists")
		return
	}
	cfg, err := config.Load(s.Config)
	if err != nil {
		skip(false, "its configuration does not load, so its target is unknown")
		return
	}
	if mine, theirs := session.CleanPath(cfg.Loop.StateDir), session.CleanPath(s.StateDir); mine != theirs {
		skip(true, "its configuration now names another state directory")
		return
	}
	in := readContextInput(cfg, s.Config, now)
	switch {
	case in.State == nil:
		skip(false, "its state.json cannot be read, so its active route is unknown")
		return
	case in.TargetPending:
		skip(false, "its active route starts a new BB thread that has not been recorded yet, so its target is unknown")
		return
	case in.TargetAgent == nil:
		skip(true, "its active route is missing or switched off in its configuration")
		return
	}
	id, ok := session.Of(*in.TargetAgent)
	if v.observed {
		id, ok = session.Observed(*in.TargetAgent)
	}
	if !ok || !v.matches(id) {
		skip(true, "its active route targets another session")
		return
	}
	l := hereLoop{Loop: cfg.Loop.Name, Config: cfg.Path(), Context: loopcontext.Build(in)}
	if v.observed {
		l.Chat = chatText(cfg, currentShell(exec.LookPath), cfg.Path())
	}
	v.Loops = append(v.Loops, l)
}

func (v *hereView) matches(id session.Identity) bool {
	for _, c := range v.ids {
		if c == id {
			return true
		}
	}
	return false
}

func (v *hereView) finish() {
	unverified := 0
	for _, s := range v.NotCounted {
		if !s.Verified {
			unverified += s.Count
		}
	}
	names := make([]string, len(v.Loops))
	for i, l := range v.Loops {
		names[i] = l.Loop
	}
	subject := v.subject
	if subject == "" {
		subject = hereThisSession
	}
	one, many, warning := "targets", "target", "Two loops on one session can both prompt it, though never at the same moment"
	if v.observed {
		one, many, warning = "observes", "observe", hereTwoObserve
	}
	switch {
	case v.Unavailable != "":
		v.Outcome, v.Text = hereUnknown, "whether a loop "+one+" "+subject+" is unknown: "+v.Unavailable
		return
	case len(v.Loops) == 0:
		v.Outcome, v.Text = hereNone, "no loop "+one+" "+subject
	case len(v.Loops) == 1:
		v.Outcome, v.Text = hereOne, "loop "+names[0]+" "+one+" "+subject
	default:
		v.Outcome, v.Text = hereSeveral, fmt.Sprintf("%d loops %s %s: %s. %s", len(v.Loops), many, subject, strings.Join(names, ", "), warning)
	}
	if unverified > 0 {
		if len(v.Loops) == 0 {
			v.Text = "no loop is known to " + many + " " + subject
		}
		v.Outcome = hereUnknown
		v.Text += fmt.Sprintf("; whether %d other recorded loop(s) do could not be checked", unverified)
	}
}

func (v hereView) text() string {
	var b strings.Builder
	line := func(label, s string) { fmt.Fprintf(&b, "%-10s %s\n", label+":", s) }
	line("caller", v.Caller.Text)
	line("found", v.Text)
	for _, s := range v.NotCounted {
		if s.Verified {
			line("not counted", fmt.Sprintf("%d recorded loop(s): %s", s.Count, s.Reason))
		} else {
			line("not counted", fmt.Sprintf("loop %s (%s): %s", s.Loop, s.Config, s.Reason))
		}
	}
	for _, s := range v.Basis {
		line("basis", s)
	}
	for _, l := range v.Loops {
		fmt.Fprintf(&b, "\n%s (%s)\n", l.Loop, l.Config)
		b.WriteString(l.Context.Text())
		if l.Chat != "" && len(v.Loops) == 1 {
			fmt.Fprintf(&b, "for this chat:\n  %s\n", strings.ReplaceAll(l.Chat, "\n", "\n  "))
		}
	}
	return b.String()
}
