package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const (
	limitsFoldersCoordinator = "coordinator"
	limitsFoldersNone        = "none"
)

type limitsArg struct {
	name     string
	flag     string
	values   []string
	from, to int
}

const limitsArgMany = 2

var (
	limitsArgNames = map[string]string{"--config": "-c", "--sandbox": "-s", "--profile": "-p", "--allowed-tools": "--allowedTools", "--disallowed-tools": "--disallowedTools", "--model": "--model", "-m": "--model"}

	limitsClaudeArgs = map[string]int{
		"--verbose": 0, "--no-chrome": 0, "--no-session-persistence": 0, "--include-partial-messages": 0, "--include-hook-events": 0, "--disable-slash-commands": 0,
		"--strict-mcp-config": 0, "--restricted": 0, "--forward-subagent-text": 0, "--exclude-dynamic-system-prompt-sections": 0, "--dangerously-skip-permissions": 0,
		"--append-system-prompt": 1, "--append-system-prompt-file": 1, "--system-prompt": 1, "--system-prompt-file": 1, "--model": 1, "--fallback-model": 1, "--effort": 1,
		"--max-budget-usd": 1, "--max-turns": 1, "--output-format": 1, "--input-format": 1, "--json-schema": 1, "--name": 1, "--autocompact": 1, "--permission-mode": 1,
		"--disallowedTools": limitsArgMany, "--tools": limitsArgMany, "--add-dir": limitsArgMany,
	}
	limitsCodexArgs = map[string]int{
		"--json": 0, "--skip-git-repo-check": 0, "--ephemeral": 0, "--strict-config": 0, "--full-auto": 0, "--yolo": 0, "--dangerously-bypass-approvals-and-sandbox": 0,
		"--model": 1, "--color": 1, "--output-schema": 1, "-s": 1, "-c": 1, "--add-dir": 1,
	}
	limitsCodexSettings = []string{"model", "model_reasoning_effort", "model_reasoning_summary", "model_verbosity", "sandbox_mode", limitsNetworkSetting, limitsFoldersSetting}
)

func limitsReadArgs(args []string, claude bool) []limitsArg {
	known := limitsCodexArgs
	if claude {
		known = limitsClaudeArgs
	}
	out := []limitsArg{}
	for i := 0; i < len(args); {
		item, arg := limitsArg{from: i}, args[i]
		name, value, joined := strings.Cut(arg, "=")
		if !claude && len(arg) > 2 && slices.Contains([]string{"-c", "-s", "-p", "-m"}, arg[:2]) {
			name, value, joined = arg[:2], strings.TrimPrefix(arg[2:], "="), true
		}
		item.flag, item.name = name, name
		if same := limitsArgNames[name]; same != "" && !(claude && strings.HasPrefix(name, "--") && !strings.HasPrefix(same, "--")) && !(claude && len(name) == 2) {
			item.name = same
		}
		most, ok := known[item.name]
		if !ok {
			most = limitsArgMany
		}
		i++
		switch {
		case arg == "--":
			i = len(args)
		case joined:
			item.values = []string{value}
		case most == 1 && i < len(args):
			item.values = []string{args[i]}
			i++
		case most == limitsArgMany:
			for i < len(args) && !strings.HasPrefix(args[i], "-") {
				item.values = append(item.values, args[i])
				i++
			}
		}
		item.to = i
		out = append(out, item)
	}
	return out
}

func (a limitsArg) opens(claude bool) bool {
	known := limitsCodexArgs
	if claude {
		known = limitsClaudeArgs
	}
	if _, ok := known[a.name]; !ok {
		return true
	}
	key, value := a.setting()
	if a.name != "-c" {
		return false
	}
	return !slices.Contains(limitsCodexSettings, key) || key == limitsFoldersSetting && json.Unmarshal([]byte(value), &[]string{}) != nil
}

func (a limitsArg) said() string {
	if key, _ := a.setting(); key != "" {
		return bbLabel(key, 60)
	}
	return bbLabel(a.flag, 40)
}

func (a limitsArg) same(b limitsArg) bool {
	return a.name == b.name && slices.Equal(a.values, b.values)
}

func limitsOpenArgs(a config.Agent) []limitsArg {
	args, claude := []string{}, a.Claude != nil
	switch {
	case claude:
		args = a.Claude.ExtraArgs
	case a.Codex != nil:
		args = a.Codex.ExtraArgs
	}
	return slices.DeleteFunc(limitsReadArgs(args, claude), func(arg limitsArg) bool { return !arg.opens(claude) })
}

func limitsUnlistedArgs(a config.Agent, list []config.Candidate) []limitsArg {
	same := slices.DeleteFunc(slices.Clone(list), func(x config.Candidate) bool { return x.Adapter != a.Adapter })
	if len(list) == 0 {
		return nil
	}
	return slices.DeleteFunc(limitsOpenArgs(a), func(arg limitsArg) bool {
		return len(same) > 0 && !slices.ContainsFunc(same, func(x config.Candidate) bool { return !slices.ContainsFunc(limitsOpenArgs(x.Agent), arg.same) })
	})
}

func limitsArgsSaid(args []limitsArg) string {
	names := []string{}
	for _, arg := range args {
		if said := arg.said(); !slices.Contains(names, said) {
			names = append(names, said)
		}
	}
	return limitsNamesLine(names)
}

func (c *limitsLoopChange) withoutUnlistedArgs(n int, provider string) *config.Config {
	own := c.cfg.Loop.Agent
	left := limitsUnlistedArgs(own, c.candidates())
	if adapter, _ := bbProbeKind(provider); len(left) == 0 || own.Adapter != adapter {
		return c.cfg
	}
	drop := func(arg limitsArg) bool { return slices.ContainsFunc(left, arg.same) }
	cfg := *c.cfg
	if own.Claude != nil {
		claude := *own.Claude
		claude.ExtraArgs = limitsWithoutArgs(claude.ExtraArgs, true, drop)
		cfg.Loop.Claude = &claude
	} else {
		codex := *own.Codex
		codex.ExtraArgs = limitsWithoutArgs(codex.ExtraArgs, false, drop)
		cfg.Loop.Codex = &codex
	}
	c.own = append(c.own, fmt.Sprintf("Step %d leaves out %s from the coordinator's extra_args, because it may allow more than the list it had.", n, limitsArgsSaid(left)))
	return &cfg
}

func (a limitsArg) setting() (key, value string) {
	if a.name != "-c" || len(a.values) != 1 {
		return "", ""
	}
	key, value, _ = strings.Cut(a.values[0], "=")
	return strings.NewReplacer(`"`, "", "'", "", " ", "").Replace(key), strings.TrimSpace(value)
}

func limitsCodexSandbox(c config.Codex) string {
	sandbox := c.Sandbox
	for _, arg := range c.ExtraArgs {
		if arg == "--full-auto" {
			sandbox = config.CodexWorkspaceWrite
		}
	}
	for _, arg := range limitsReadArgs(c.ExtraArgs, false) {
		if key, value := arg.setting(); key == "sandbox_mode" {
			sandbox = strings.Trim(value, `"'`)
		}
	}
	for _, arg := range limitsReadArgs(c.ExtraArgs, false) {
		if arg.name == "-s" && len(arg.values) == 1 {
			sandbox = arg.values[0]
		}
	}
	return sandbox
}

type limitsReach struct {
	network      bool
	networkKnown bool
	everywhere   bool
	folders      []string
}

const (
	limitsNetworkSetting = "sandbox_workspace_write.network_access"
	limitsFoldersSetting = "sandbox_workspace_write.writable_roots"
)

func limitsReachOf(a config.Agent) limitsReach {
	r := limitsReach{}
	switch {
	case a.Claude != nil:
		r.everywhere = limitsPermissionWord(a) == limitsPermissionFull
		for _, arg := range limitsReadArgs(a.Claude.ExtraArgs, true) {
			if arg.name == "--add-dir" {
				r.folders = append(r.folders, arg.values...)
			}
		}
	case a.Codex != nil:
		r.networkKnown = true
		roots := slices.Clone(a.Codex.WritableRoots)
		r.network = a.Codex.NetworkAccess
		added := []string{}
		for _, arg := range limitsReadArgs(a.Codex.ExtraArgs, false) {
			key, value := arg.setting()
			switch {
			case arg.name == "--add-dir":
				added = append(added, arg.values...)
			case key == limitsNetworkSetting:
				r.network = value == "true"
			case key == limitsFoldersSetting:
				roots = nil
				if json.Unmarshal([]byte(value), &roots) != nil {
					roots = nil
				}
			}
		}
		r.folders = append(roots, added...)
		switch {
		case limitsPermissionWord(a) == limitsPermissionFull:
			r.everywhere, r.network = true, true
		case limitsCodexSandbox(*a.Codex) != config.CodexWorkspaceWrite:
			r.network, r.folders = false, nil
		}
	}
	return r
}

func limitsFoldersHold(folders []string, path string) bool {
	return slices.ContainsFunc(folders, func(f string) bool { return folderHolds(filepath.Clean(f), filepath.Clean(path)) })
}

func (r limitsReach) holds(path string) bool {
	return r.everywhere || limitsFoldersHold(r.folders, path)
}

func (r limitsReach) covers(o limitsReach) bool {
	switch {
	case o.network && !r.network && r.networkKnown:
		return false
	case o.everywhere:
		return r.everywhere
	}
	return !slices.ContainsFunc(o.folders, func(f string) bool { return !r.holds(f) })
}

func limitsLessReach(a, b limitsReach) limitsReach {
	out := limitsReach{networkKnown: a.networkKnown || b.networkKnown, everywhere: a.everywhere && b.everywhere}
	out.network = (a.network || !a.networkKnown) && (b.network || !b.networkKnown) && out.networkKnown
	for _, side := range [][2]limitsReach{{a, b}, {b, a}} {
		for _, f := range side[0].folders {
			if !out.everywhere && side[1].holds(f) && !limitsFoldersHold(out.folders, f) {
				out.folders = append(out.folders, f)
			}
		}
	}
	return out
}

func limitsReachHad(list []config.Candidate) (had limitsReach, found bool) {
	for _, x := range list {
		if x.Claude == nil && x.Codex == nil {
			continue
		}
		if r := limitsReachOf(x.Agent); found {
			had = limitsLessReach(had, r)
		} else {
			had, found = r, true
		}
	}
	return had, found
}

func limitsWithoutArgs(args []string, claude bool, drop func(limitsArg) bool) []string {
	out, at := []string{}, 0
	for _, arg := range limitsReadArgs(args, claude) {
		if drop(arg) {
			out, at = append(out, args[at:arg.from]...), arg.to
		}
	}
	if out = append(out, args[at:]...); len(out) == 0 {
		return nil
	}
	return out
}

func limitsWithReach(a config.Agent, want limitsReach) config.Agent {
	have := limitsReachOf(a)
	sandboxed := a.Codex != nil && limitsCodexSandbox(*a.Codex) != config.CodexWorkspaceWrite && (a.Codex.NetworkAccess || len(a.Codex.WritableRoots) > 0)
	if !sandboxed && (have.everywhere || (a.Claude != nil || have.network == want.network) && have.covers(want) && want.covers(have)) {
		return a
	}
	if want.everywhere {
		want.network, want.folders = false, nil
	}
	if a.Claude != nil {
		claude := *a.Claude
		claude.ExtraArgs = limitsWithoutArgs(claude.ExtraArgs, true, func(arg limitsArg) bool { return arg.name == "--add-dir" })
		for _, f := range want.folders {
			claude.ExtraArgs = append(claude.ExtraArgs, "--add-dir", f)
		}
		a.Claude = &claude
		return a
	}
	codex := *a.Codex
	codex.ExtraArgs = limitsWithoutArgs(codex.ExtraArgs, false, func(arg limitsArg) bool {
		key, _ := arg.setting()
		return arg.name == "--add-dir" || key == limitsNetworkSetting || key == limitsFoldersSetting
	})
	codex.NetworkAccess, codex.WritableRoots = false, nil
	if limitsCodexSandbox(codex) == config.CodexWorkspaceWrite {
		codex.NetworkAccess = want.network
		for _, f := range want.folders {
			if f = filepath.Clean(f); config.CodexWritableRootProblem(f) == "" && len(codex.WritableRoots) < config.MaxCodexWritableRoots {
				codex.WritableRoots = append(codex.WritableRoots, f)
			}
		}
	}
	a.Codex = &codex
	return a
}

func (s limitsSetupStep) picksReach() bool { return s.Network != nil || s.Folders != "" }

func (s *limitsSetup) stepReach(c *limitsLoopChange, n int, step limitsSetupStep, old *config.Candidate, a config.Agent) (config.Agent, error) {
	now, list := limitsReachOf(c.active.Agent), c.candidates()
	if old != nil {
		list = []config.Candidate{*old}
	}
	had, found := limitsReachHad(list)
	allowed := now
	switch {
	case c.active.BB != nil && old == nil:
		allowed = limitsReach{networkKnown: true}
	case c.active.BB != nil:
		allowed = had
	case found:
		allowed = limitsLessReach(now, had)
	}
	if old != nil && limitsHeadlessPermissionOf(old.Agent) == limitsHeadlessPermissionOf(a) {
		allowed = had
	}
	want, err := limitsReachPicked(c, step, a, now, allowed)
	if err != nil {
		return a, err
	}
	next := limitsWithReach(a, want)
	got := limitsReachOf(next)
	if got.everywhere {
		return next, nil
	}
	own := func(format string, a ...any) { c.own = append(c.own, fmt.Sprintf(format, a...)) }
	as := ""
	if found && !step.picksReach() {
		as = ", as in the list it had"
	}
	more := !allowed.covers(got)
	if !allowed.networkKnown {
		more = more || got.network
	}
	c.raises = c.raises || more
	switch {
	case next.Codex == nil:
	case now.network && !got.network:
		own("Step %d gets no network access%s. The coordinator has it now.", n, as)
	case got.network && !allowed.network:
		own("Step %d gets network access, more than %s.", n, limitsMoreThan(found, now.network))
	case !now.networkKnown && c.active.BB == nil && old == nil && !got.network:
		c.notes = append(c.notes, fmt.Sprintf("Step %d gets no network access.", n))
	}
	kept := slices.DeleteFunc(slices.Clone(now.folders), func(f string) bool { return !got.holds(f) })
	switch {
	case now.everywhere:
	case len(now.folders) > 0 && len(kept) == 0:
		own("Step %d gets none of the coordinator's extra folders%s.", n, as)
	case len(kept) < len(now.folders):
		own("Step %d gets %d of the coordinator's %d extra folders%s.", n, len(kept), len(now.folders), as)
	case slices.ContainsFunc(got.folders, func(f string) bool { return !allowed.holds(f) }):
		own("Step %d gets the coordinator's extra folders, more than the list it had allowed.", n)
	}
	return next, nil
}

func (c *limitsLoopChange) saysReach(n int, a config.Agent) {
	r := limitsReachOf(a)
	if r.everywhere {
		return
	}
	has := []string{}
	if r.network {
		has = append(has, "network access")
	}
	if len(r.folders) > 0 {
		has = append(has, limitsFoldersSaid(r.folders))
	}
	less := func(said string) bool {
		return strings.HasPrefix(said, fmt.Sprintf("Step %d gets no network access", n)) || strings.HasPrefix(said, fmt.Sprintf("Step %d gets none of the coordinator's extra folders", n))
	}
	switch {
	case len(has) > 0:
		c.own = append(c.own, fmt.Sprintf("Step %d has %s. Change that with looptender limits set.", n, strings.Join(has, " and ")))
	case slices.ContainsFunc(slices.Concat(c.own, c.notes), less):
		c.own = append(c.own, fmt.Sprintf("Change network access and extra folders of step %d with looptender limits set.", n))
	}
}

func limitsMoreThan(list, coordinator bool) string {
	if list && coordinator {
		return "the list it had allowed"
	}
	return "the coordinator has now"
}

func limitsReachPicked(c *limitsLoopChange, step limitsSetupStep, a config.Agent, now, want limitsReach) (limitsReach, error) {
	full := limitsPermissionWord(a) == limitsPermissionFull
	if step.Network != nil {
		switch {
		case a.Codex == nil:
			return want, errors.New("headless Claude Code has no network setting. Leave the network out for this step")
		case full && !*step.Network:
			return want, errors.New("full permission always includes the network. Choose editing files only for this step, or leave the network out")
		case !full && *step.Network && limitsCodexSandbox(*a.Codex) != config.CodexWorkspaceWrite:
			return want, errors.New("network access needs the permission to edit files. Choose that permission for this step too")
		}
		want.network, want.networkKnown = *step.Network, true
	}
	switch step.Folders {
	case limitsFoldersNone:
		if full {
			return want, errors.New("full permission reaches every folder. Choose editing files only for this step, or leave the folders out")
		}
		want.everywhere, want.folders = false, nil
	case limitsFoldersCoordinator:
		switch {
		case c.active.BB != nil:
			return want, errors.New("a coordinator in BB has no extra folders to give. Leave the folders out")
		case now.everywhere && !full:
			return want, errors.New("the coordinator may write in every folder, which only full permission gives. Choose full permission for this step, or leave the folders out")
		case a.Codex != nil && !full && limitsCodexSandbox(*a.Codex) != config.CodexWorkspaceWrite:
			return want, errors.New("extra folders need the permission to edit files. Choose that permission for this step too")
		}
		want.folders = now.folders
	}
	return want, nil
}

func limitsDefaultReaches(x config.Candidate, old []config.Candidate) string {
	got := limitsReachOf(x.Agent)
	had, found := limitsReachHad(old)
	if !found || got.everywhere {
		return ""
	}
	switch {
	case got.network && had.networkKnown && !had.network:
		return "network access"
	case slices.ContainsFunc(got.folders, func(f string) bool { return !had.holds(f) }):
		return "extra folders"
	case len(limitsUnlistedArgs(x.Agent, old)) > 0:
		return limitsArgsSaid(limitsUnlistedArgs(x.Agent, old)) + " from the coordinator's extra_args"
	}
	return ""
}

func limitsSameReach(a, b config.Agent) bool {
	one, two := limitsReachOf(a), limitsReachOf(b)
	return one.network == two.network && one.covers(two) && two.covers(one) && slices.EqualFunc(limitsOpenArgs(a), limitsOpenArgs(b), limitsArg.same)
}

func limitsDefaultNoReach(n int) string {
	return fmt.Sprintf("Step %d: the default list cannot hold network access or extra folders. Leave those out, or leave the default list as it is.", n)
}

func limitsFoldersSaid(folders []string) string {
	switch len(folders) {
	case 0:
		return "no extra folders"
	case 1:
		return "1 extra folder"
	}
	return fmt.Sprintf("%d extra folders", len(folders))
}

func limitsNotUsed(l config.Loop, planned []limitsPlanned, routes []config.Route, used []config.Candidate, skipped []config.RouteSkip, steps map[string]int) []string {
	out := []string{}
	for n, p := range planned {
		why, found := "", false
		for _, rt := range routes {
			if steps[rt.ID] != n || found {
				continue
			}
			at := slices.IndexFunc(skipped, func(x config.RouteSkip) bool { return x.ID == rt.ID })
			switch {
			case rt.Disabled, slices.ContainsFunc(used, func(x config.Candidate) bool { return x.ID == rt.ID }):
				why, found = "", true
			case at < 0:
				why = "its saved order of the default list leaves it out"
			case why == "":
				why = limitsSkippedWhy(l, rt.Provider, rt.Enter, skipped[at].Reason)
			}
		}
		if why != "" {
			out = append(out, limitsNotUsedSaid(n, p.step, why))
		}
	}
	return out
}

func limitsNotUsedSaid(n int, step limitsSetupStep, why string) string {
	return fmt.Sprintf("Step %d, %s, is not used here, because %s.", n+1, step.words(), why)
}

func limitsSkippedWhy(l config.Loop, provider, kind, reason string) string {
	switch {
	case reason == config.RouteSkipSameGroup:
		return "it has the same usage limit as the model this coordinator starts on"
	case reason == config.RouteSkipOwnModel, reason == config.RouteSkipOwnAgent:
		return "this coordinator already starts on that model"
	case reason == config.RouteSkipNewConversation:
		return "this coordinator may not start new conversations"
	case reason == config.MeteredNotAllowed:
		return "it is paid by use, which this coordinator does not allow"
	case l.BB != nil && kind == config.EnterHeadless:
		return "it works in a session of its own, and this coordinator works in a BB conversation"
	case l.BB == nil && kind != config.EnterHeadless:
		return "it needs a BB conversation, and this coordinator runs headless"
	case kind == config.EnterSameConversation && provider != l.Provider:
		return "a conversation keeps its provider, and this one is on " + studioProviderName(l.Provider)
	}
	return "it does not fit this coordinator"
}
