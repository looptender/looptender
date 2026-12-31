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
	values   []string
	from, to int
}

var limitsArgNames = map[string]string{"--config": "-c", "--sandbox": "-s", "--profile": "-p", "--add-dir": "--add-dir", "--settings": "--settings", "-c": "-c", "-s": "-s", "-p": "-p"}

func limitsReadArgs(args []string, claude bool) []limitsArg {
	out := []limitsArg{}
	for i := 0; i < len(args); i++ {
		item, arg := limitsArg{from: i}, args[i]
		name, value, joined := strings.Cut(arg, "=")
		switch {
		case !claude && len(arg) > 2 && slices.Contains([]string{"-c", "-s", "-p"}, arg[:2]):
			item.name, item.values = arg[:2], []string{strings.TrimPrefix(arg[2:], "=")}
		case limitsArgNames[name] == "" || claude && strings.HasPrefix(limitsArgNames[name], "-") && !strings.HasPrefix(limitsArgNames[name], "--"):
			continue
		case joined:
			item.name, item.values = limitsArgNames[name], []string{value}
		case claude && name == "--add-dir":
			item.name = name
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				item.values = append(item.values, args[i])
			}
		case i+1 < len(args):
			i++
			item.name, item.values = limitsArgNames[name], []string{args[i]}
		}
		item.to = i + 1
		out = append(out, item)
	}
	return out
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
	unread       []string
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
			} else {
				r.unread = append(r.unread, arg.name+" "+strings.Join(arg.values, " "))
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
					r.unread = append(r.unread, "-c "+arg.values[0])
				}
			case arg.name == "-p", key == "profile", key == "default_permissions", key == "sandbox_workspace_write", strings.HasPrefix(key, "permissions"), strings.HasPrefix(key, "profiles"):
				r.unread = append(r.unread, arg.name+" "+strings.Join(arg.values, " "))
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
	built := limitsReachOf(a)
	if old != nil && limitsHeadlessPermissionOf(old.Agent) == limitsHeadlessPermissionOf(a) {
		allowed = had
	}
	unread := ""
	if old == nil && len(built.unread) > 0 && slices.ContainsFunc(list, func(x config.Candidate) bool {
		return (x.Claude != nil || x.Codex != nil) && !slices.Equal(limitsReachOf(x.Agent).unread, built.unread)
	}) {
		unread, _, _ = strings.Cut(built.unread[0], " ")
		if step.Folders != limitsFoldersCoordinator {
			return a, fmt.Errorf("the coordinator's extra_args have %s, which may open folders or the network that the list it had did not. Choose the coordinator's folders for this step, or change the list itself", unread)
		}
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
	c.raises = c.raises || more || unread != ""
	switch {
	case next.Codex == nil:
	case now.network && !got.network:
		own("Step %d gets no network access%s. The coordinator has it now.", n, as)
	case got.network && !allowed.network:
		own("Step %d gets network access, more than %s.", n, limitsMoreThan(found, now.network))
	case !now.networkKnown && c.active.BB == nil && old == nil && !got.network:
		c.notes = append(c.notes, fmt.Sprintf("Step %d gets no network access, unless you choose it for that step.", n))
	}
	kept := slices.DeleteFunc(slices.Clone(now.folders), func(f string) bool { return !got.holds(f) })
	switch {
	case now.everywhere:
	case len(now.folders) > 0 && len(kept) == 0:
		own("Step %d gets none of the coordinator's extra folders%s.", n, as)
	case len(kept) < len(now.folders):
		own("Step %d gets %d of the coordinator's %d extra folders%s.", n, len(kept), len(now.folders), as)
	case unread != "" || slices.ContainsFunc(got.folders, func(f string) bool { return !allowed.holds(f) }):
		own("Step %d gets the coordinator's extra folders, more than the list it had allowed.", n)
	}
	return next, nil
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
	case len(got.unread) > 0 && slices.ContainsFunc(old, func(o config.Candidate) bool {
		return (o.Claude != nil || o.Codex != nil) && !slices.Equal(limitsReachOf(o.Agent).unread, got.unread)
	}):
		return "settings from the coordinator's extra_args"
	}
	return ""
}

func limitsSameReach(a, b config.Agent) bool {
	one, two := limitsReachOf(a), limitsReachOf(b)
	return one.network == two.network && one.covers(two) && two.covers(one)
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
