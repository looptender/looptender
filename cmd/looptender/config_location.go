package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	configLocationReason    = "config_location"
	configLocationCheck     = "config.location"
	configLocationNote      = "the configuration or a route file is in a folder this loop's sandboxed agent may write; the next start is refused, and looptender doctor gives the command to run"
	configLocationNoProject = "this loop's configuration names no project folder, so looptender cannot tell whether the agent may write the configuration; add loop.progress.repositories: [/path/to/project]"
	configMoveFolders       = 9
	configMoveChoice        = "DIR"
)

type configLocation struct {
	refused  []string
	warned   []string
	commands []string
	choose   bool
	writable []recordedFile
	changed  bool
	unread   bool
}

type agentSandbox int

const (
	sandboxNone agentSandbox = iota
	sandboxUnknown
	sandboxWrites
)

func sandboxOf(a config.Agent) agentSandbox {
	switch {
	case a.Codex != nil:
		_, mode := codexArgFolders(a.Codex.ExtraArgs, a.Codex.Sandbox)
		switch mode {
		case config.CodexWorkspaceWrite:
			return sandboxWrites
		case "":
			return sandboxUnknown
		case "read-only":
			return sandboxNone
		}
		if mode != "--yolo" && mode != "--dangerously-bypass-approvals-and-sandbox" && codexNamesWorkspaceWrite(*a.Codex) {
			return sandboxUnknown
		}
	case a.Antigravity != nil && a.Antigravity.Sandbox:
		return sandboxWrites
	case a.BB != nil:
		return sandboxUnknown
	}
	return sandboxNone
}

func codexNamesWorkspaceWrite(c config.Codex) bool {
	if c.Sandbox == config.CodexWorkspaceWrite {
		return true
	}
	for i := range c.ExtraArgs {
		for _, args := range [][]string{c.ExtraArgs[i : i+1], c.ExtraArgs[i:min(i+2, len(c.ExtraArgs))]} {
			if _, mode := codexArgFolders(args, ""); mode == config.CodexWorkspaceWrite {
				return true
			}
		}
	}
	return false
}

func sandboxedFolders(cfg *config.Config) (writable, unsure serviceFolders) {
	routes := []config.Agent{cfg.Loop.Agent}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			routes = append(routes, c.Agent)
		}
	}
	for _, a := range routes {
		switch sandboxOf(a) {
		case sandboxWrites:
			writable.addRoute(a)
		case sandboxUnknown:
			unsure.addRoute(a)
			if a.BB != nil {
				for _, repo := range nativelane.LoopRepos(cfg) {
					unsure.add(repo, "the loop's project")
				}
			}
		}
	}
	if f, ok, err := nativelane.Load(cfg.Loop.StateDir); err == nil && ok && f.Provider() == "codex" {
		writable.add(nativelane.Dir(cfg.Loop.StateDir), "the loop's lane folders")
		for _, a := range nativelane.LaneRouteAgents(cfg) {
			if sandboxOf(a) == sandboxWrites {
				writable.addRoute(a)
			}
		}
	}
	writable.commons, unsure.commons = nil, nil
	return writable, unsure
}

func locateConfig(cfg *config.Config) configLocation {
	var l configLocation
	path := cfg.Path()
	if path == "" {
		return l
	}
	if cfg.Loop.BB != nil && len(nativelane.LoopRepos(cfg)) == 0 {
		l.warned = append(l.warned, configLocationNoProject)
	}
	writable, unsure := sandboxedFolders(cfg)
	record, changed := configChanged(cfg)
	l.changed, l.unread = changed, record != nil && record.unreadable
	recorded := map[string]bool{}
	for _, f := range record.used(cfg) {
		recorded[f.Role] = true
	}
	if len(recorded) > 0 {
		record.addFolders(&writable)
		writable.commons = nil
	}
	if len(writable.folders) == 0 && len(unsure.folders) == 0 && len(recorded) == 0 {
		return l
	}
	problem := func(role, path string) string {
		p := writable.problem(role, path)
		if p == "" && recorded[role] && record.unreadable {
			p = fmt.Sprintf("looptender's record of %s %q cannot be read", role, path)
		} else if p == "" && recorded[role] {
			p = fmt.Sprintf("%s %q was in a folder this loop's agent may write when looptender recorded it", role, path)
		}
		if p != "" {
			l.writable = append(l.writable, recordedFile{Role: role, Path: path})
		}
		return p
	}
	own := []struct{ what, path string }{{configFileRole, path}, {fallbacksFileRole, cfg.Loop.Fallbacks}}
	routes := ""
	if cfg.Loop.FollowsStandard() {
		routes, _ = config.StandardRoutesPath()
	}
	unsureText := func(what, path string) {
		if path == "" {
			return
		}
		if p := unsure.problem(what, path); p != "" {
			l.warned = append(l.warned, p+"; the configuration does not say whether the agent may write there")
		}
	}
	var held []string
	for _, f := range own {
		if f.path == "" {
			continue
		}
		if p := problem(f.what, f.path); p != "" {
			held = append(held, p)
		} else {
			unsureText(f.what, f.path)
		}
	}
	at := path
	if len(held) > 0 {
		if dir, usable := configMoveFolder(cfg.Loop.Name, writable); usable || len(recorded) > 0 {
			l.refused, l.choose = held, dir == ""
			if l.choose {
				dir = configMoveChoice
			}
			l.commands = append(l.commands, fmt.Sprintf("%s config move -c %s --to %s", initCommandPrefix(), commandQuote(path), commandQuote(dir)))
			at = filepath.Join(dir, filepath.Base(path))
		} else {
			for _, p := range held {
				l.warned = append(l.warned, p+"; every usual folder for it is one the agent may write, so name a smaller working folder for the agent")
			}
		}
	}
	if routes != "" {
		if p := problem(routesFileRole, routes); p == "" {
			unsureText(routesFileRole, routes)
		} else if !recorded[routesFileRole] && (cfg.FallbackSet == nil || cfg.RouteList.Unreadable) || len(held) > 0 && len(l.refused) == 0 {
			l.warned = append(l.warned, p)
		} else {
			l.refused = append(l.refused, p)
			l.commands = append(l.commands, fmt.Sprintf("%s routes own -c %s", initCommandPrefix(), commandQuote(at)))
		}
	}
	if prompt := cfg.Loop.PromptFile; prompt != "" {
		if p := writable.problem("the prompt file", prompt); p != "" {
			l.warned = append(l.warned, p)
		} else {
			unsureText("the prompt file", prompt)
		}
	}
	if len(l.refused) == 0 {
		l.writable = nil
	}
	return l
}

func configMoveFolder(loop string, writable serviceFolders) (dir string, usable bool) {
	for i := 1; i <= configMoveFolders; i++ {
		name := loop
		if i > 1 {
			name = fmt.Sprintf("%s-%d", loop, i)
		}
		dir, err := userdir.Config("loops", name)
		if err != nil {
			return "", true
		}
		if writable.problem("", dir) != "" {
			continue
		}
		usable = true
		if _, err := os.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			return dir, true
		}
	}
	return "", usable
}

func (l configLocation) found() string {
	if l.unread {
		return strings.Join(l.refused, "; ") + ". Whether it changed is not known, so no check runs anything it names; moving it is the way to go on"
	}
	if l.changed {
		return strings.Join(l.refused, "; ") + ". It changed since looptender recorded it, so no check runs anything it names. Your own edit counts too; moving it is the way to go on"
	}
	return strings.Join(l.refused, "; ") + ". This loop's agent runs in a sandbox that may write there"
}

func (l configLocation) fix() string {
	then := " && "
	if runtime.GOOS == "windows" {
		then = "; "
	}
	fix := "Run: " + strings.Join(l.commands, then)
	if l.choose {
		fix += " (replace " + configMoveChoice + " with the full path of a new folder the agent does not write)"
	}
	return fix
}

func (l configLocation) text() string { return l.found() + ". " + l.fix() }

func (l configLocation) warnings() []string {
	var out []string
	if len(l.refused) > 0 {
		out = append(out, l.text())
	}
	return append(out, l.warned...)
}

type configLocationError struct{ location configLocation }

func (e *configLocationError) Error() string { return e.location.text() }

func checkConfigLocation(e env, cfg *config.Config, mode string) error {
	l := locateConfig(cfg)
	if len(l.refused) > 0 {
		return &configLocationError{l}
	}
	for _, w := range l.warned {
		if w == configLocationNoProject && mode == "service" {
			continue
		}
		e.errf("%s: warning: %s", mode, w)
	}
	return nil
}

func configLocationRefused(e env, cfg *config.Config, mode string, err error) int {
	stateDir, loop := cfg.Loop.StateDir, cfg.Loop.Name
	recordConfigLocation(e, cfg)
	e.errf("%s refused, nothing changed: %v", mode, err)
	r := startRefusal{Mode: mode, Reason: refusedConfigLocation}
	if mode == "service" {
		return stopRefusedService(e, stateDir, loop, r)
	}
	noteRefusal(stateDir, loop, r, time.Now())
	return exitFailed
}

func refuseServiceConfigLocation(e env, err error, installed, asJSON bool) int {
	message := "service install refused, nothing changed: " + err.Error()
	if installed {
		message = "service install refused, nothing changed: this loop's service is installed already and was kept. " + err.Error()
	}
	e.errf("%s", message)
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(servicePathRefusal{SchemaVersion: 1, Outcome: "refused", Reason: configLocationReason, Installed: installed, Message: message})
	}
	return exitFailed
}

func doctorConfigLocation(r *doctorReport, cfg *config.Config) {
	if f, replaced := replacedStateFolder(cfg, loadConfigRecord(cfg.Path())); replaced {
		where := f.where()
		r.add(stateFolderCheck, "error", strings.ToUpper(where[:1])+where[1:]+". No check runs anything until this is settled.", f.fix())
	}
	notes, err := savedHoldNotes(cfg.Path(), cfg)
	if err != nil {
		text := err.Error()
		r.add(savedHoldCheck, "error", strings.ToUpper(text[:1])+text[1:]+".", "Look at what is there before you move or delete it.")
	}
	for i, note := range notes {
		r.add(fmt.Sprintf("%s.%d", savedHoldCheck, i+1), "warning", strings.ToUpper(note[:1])+note[1:]+".", "Resume the loop if it should run.")
	}
	l := locateConfig(cfg)
	if len(l.refused) > 0 {
		if l.changed {
			r.add(configLocationCheck, "error", l.found()+".", l.fix()+". Read the moved file before you use it, then resume the loop.")
			return
		}
		r.add(configLocationCheck, "warning", l.found()+". A running daemon goes on; the next start is refused.", l.fix())
	}
	for i, w := range l.warned {
		if w == configLocationNoProject {
			r.add(fmt.Sprintf("%s.%d", configLocationCheck, i+1), "warning", strings.ToUpper(w[:1])+w[1:]+".", serviceNoProjectFix)
			continue
		}
		r.add(fmt.Sprintf("%s.%d", configLocationCheck, i+1), "warning", strings.ToUpper(w[:1])+w[1:]+".", "Keep these files in a folder the agent does not write: looptender config move -c FILE --to DIR copies them.")
	}
}

func configLocationNotes(cfg *config.Config) []string {
	if len(locateConfig(cfg).refused) == 0 {
		return nil
	}
	return []string{configLocationNote}
}
