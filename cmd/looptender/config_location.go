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
	configLocationReason = "config_location"
	configLocationCheck  = "config.location"
	configLocationNote   = "the configuration or a route file is in a folder this loop's sandboxed agent may write; the next start is refused, and looptender doctor gives the command to run"
	configMoveFolders    = 9
	configMoveChoice     = "DIR"
)

type configLocation struct {
	refused  []string
	warned   []string
	commands []string
	choose   bool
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
	writable, unsure := sandboxedFolders(cfg)
	if len(writable.folders) == 0 && len(unsure.folders) == 0 {
		return l
	}
	own := []struct{ what, path string }{{"the configuration", path}, {"the fallbacks file", cfg.Loop.Fallbacks}}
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
		if p := writable.problem(f.what, f.path); p != "" {
			held = append(held, p)
		} else {
			unsureText(f.what, f.path)
		}
	}
	at := path
	if len(held) > 0 {
		if dir, usable := configMoveFolder(cfg.Loop.Name, writable); usable {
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
		if p := writable.problem("the standard route list", routes); p == "" {
			unsureText("the standard route list", routes)
		} else if cfg.FallbackSet == nil || cfg.RouteList.Unreadable || len(held) > 0 && len(l.refused) == 0 {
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
		e.errf("%s: warning: %s", mode, w)
	}
	return nil
}

func configLocationRefused(e env, stateDir, loop, mode string, err error) int {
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
	l := locateConfig(cfg)
	if len(l.refused) > 0 {
		r.add(configLocationCheck, "warning", l.found()+". A running daemon goes on; the next start is refused.", l.fix())
	}
	for i, w := range l.warned {
		r.add(fmt.Sprintf("%s.%d", configLocationCheck, i+1), "warning", strings.ToUpper(w[:1])+w[1:]+".", "Keep these files in a folder the agent does not write: looptender config move -c FILE --to DIR copies them.")
	}
}

func configLocationNotes(cfg *config.Config) []string {
	if len(locateConfig(cfg).refused) == 0 {
		return nil
	}
	return []string{configLocationNote}
}
