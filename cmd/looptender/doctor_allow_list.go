package main

import (
	"fmt"
	"runtime"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

const allowListSettingsNote = " Only the route's own arguments were compared: Claude Code's settings files, which can also hold rules, were not read."

type wakeCommand struct {
	name  string
	texts []string
}

func doctorCoordinatorAllowList(r *doctorReport, id string, a config.Agent, l config.Loop) {
	if a.Claude == nil || !coordinatesLanes(l) {
		return
	}
	check := "agent." + id + ".allow_list"
	unchecked := func(why string) {
		r.add(check, "unavailable", "Whether this coordinator's allow-list covers the looptender commands in its wake policy could not be checked: "+why+".", "")
	}
	if runtime.GOOS == "windows" {
		unchecked("the form of a rule for a Windows program path is not verified")
		return
	}
	program, commands, why := wakePolicyCommands(l)
	if why != "" {
		unchecked(why)
		return
	}
	args := a.Claude.ExtraArgs
	refused, unread := matchWakeCommands(nativelane.ClaudeToolRules(args, "--disallowedTools", "--disallowed-tools"), commands, true)
	if len(refused) > 0 {
		r.add(check, "warning", "This coordinator's --disallowedTools refuses looptender commands its wake policy tells it to run: "+strings.Join(refused, ", ")+"."+allowListSettingsNote, "Review the route's --disallowedTools; looptender does not change it. A deny rule wins over every allow rule.")
		return
	}
	if unread > 0 {
		unchecked(unreadRules(unread, "--disallowedTools"))
		return
	}
	mode := claudePermissionMode(*a.Claude)
	if mode == "bypassPermissions" {
		r.add(check, "ok", "This coordinator's permission mode does not consult an allow-list for the looptender commands in its wake policy.", "")
		return
	}
	covered, unread := matchWakeCommands(nativelane.ClaudeToolRules(args, "--allowedTools", "--allowed-tools"), commands, false)
	if len(covered) == len(commands) {
		r.add(check, "ok", "This coordinator's --allowedTools covers the looptender commands in its wake policy: "+strings.Join(covered, ", ")+". The rules were compared as text; Claude Code was not asked.", "")
		return
	}
	switch {
	case unread > 0:
		unchecked(unreadRules(unread, "--allowedTools"))
		return
	case mode == "auto":
		unchecked("in the auto permission mode Claude Code decides on a command no rule covers")
		return
	case claudeArgGiven(args, "--settings"):
		unchecked("the route passes --settings, whose rules are not read")
		return
	}
	var missing []string
	for _, c := range commands {
		if !slices.Contains(covered, c.name) {
			missing = append(missing, c.name)
		}
	}
	fix := "Looptender changes no permission. To allow them, a person adds Bash(" + program + ":*) to the route's --allowedTools, the rule init --role coordinator writes."
	if problem := nativelane.ClaudeRulePathProblem(program, runtime.GOOS); problem != "" {
		fix = "Looptender changes no permission. The program's path " + problem + ", so run looptender from a path without them, then allow that path."
	}
	r.add(check, "warning", "This coordinator's --allowedTools does not cover looptender commands its wake policy tells it to run as "+program+": "+strings.Join(missing, ", ")+". Claude Code can refuse them; a rule for the bare name does not match a command given by path."+allowListSettingsNote, fix)
}

func coordinatesLanes(l config.Loop) bool {
	if role, err := state.LoadLoopRole(l.StateDir); err == nil && role != nil && role.Role == state.RoleCoordinator {
		return true
	}
	f, _, err := nativelane.Load(l.StateDir)
	return err == nil && f.Enabled
}

func unreadRules(n int, flag string) string {
	if n == 1 {
		return "1 entry in " + flag + " has a form looptender does not understand"
	}
	return fmt.Sprintf("%d entries in %s have a form looptender does not understand", n, flag)
}

func wakePolicyCommands(l config.Loop) (program string, commands []wakeCommand, why string) {
	policy, raw, err := prompt.ReadPolicy(l)
	if err != nil {
		return "", nil, "the prompt file could not be read"
	}
	m, ok := prompt.MatchPolicy(string(raw))
	if !ok {
		return "", nil, "the prompt does not hold the generated wake policy, so its commands are not known"
	}
	program, ok = promptPrefixProgram(m.Prefix)
	if !ok {
		return "", nil, "the command prefix in the wake policy is not a plain program path"
	}
	head := strings.TrimSuffix(strings.TrimSpace(string(raw)), m.Task)
	if policy.Source == prompt.PolicyFollowing {
		head = prompt.PolicyHead(m.Prefix, m.ConfigPath)
	}
	add := func(name, rest string) {
		commands = append(commands, wakeCommand{name, []string{
			m.Prefix + rest,
			program + rest,
			program + strings.ReplaceAll(rest, m.ConfigPath, strings.Trim(m.ConfigPath, "'")),
		}})
	}
	for _, line := range strings.Split(head, "\n") {
		rest, ok := strings.CutPrefix(line, m.Prefix+" ")
		if !ok {
			continue
		}
		name, _, _ := strings.Cut(rest, " ")
		add(name, " "+rest)
	}
	if strings.Contains(head, "run cortex recall with the command prefix") {
		add("cortex recall", " cortex recall -c "+m.ConfigPath)
	}
	if len(commands) == 0 {
		return "", nil, "no looptender command was found in the wake policy"
	}
	return program, commands, ""
}

func claudePermissionMode(c config.Claude) string {
	mode := c.PermissionMode
	for i, arg := range c.ExtraArgs {
		if arg == "--dangerously-skip-permissions" {
			return "bypassPermissions"
		}
		if v, ok := strings.CutPrefix(arg, "--permission-mode="); ok {
			mode = v
		} else if arg == "--permission-mode" && i+1 < len(c.ExtraArgs) {
			mode = c.ExtraArgs[i+1]
		}
	}
	return mode
}

func claudeArgGiven(args []string, flag string) bool {
	for _, a := range args {
		if a == flag || strings.HasPrefix(a, flag+"=") {
			return true
		}
	}
	return false
}

func matchWakeCommands(rules []string, commands []wakeCommand, deny bool) (matched []string, unread int) {
	hit := make([]bool, len(commands))
	for _, rule := range rules {
		understood := true
		for i, c := range commands {
			match, ok := claudeRuleMatches(rule, c.texts, deny)
			hit[i] = hit[i] || match
			understood = understood && ok
		}
		if !understood {
			unread++
		}
	}
	for i, c := range commands {
		if hit[i] {
			matched = append(matched, c.name)
		}
	}
	return matched, unread
}

func claudeRuleMatches(rule string, texts []string, deny bool) (match, understood bool) {
	tool, body, scoped := strings.Cut(rule, "(")
	if tool != "Bash" {
		if deny && rule == "*" {
			return true, true
		}
		return false, !strings.Contains(tool, "*") && !strings.EqualFold(tool, "bash")
	}
	if !scoped {
		return true, true
	}
	pattern, closed := strings.CutSuffix(body, ")")
	if !closed || pattern == "" || pattern == ":*" {
		return false, false
	}
	if head, ok := strings.CutSuffix(pattern, ":*"); ok {
		pattern = head + " *"
	}
	literal := pattern
	if i := strings.IndexAny(pattern, "*'\"\\$~"); i >= 0 {
		literal = pattern[:i]
	}
	understood = !strings.ContainsAny(pattern, "'\"\\$~")
	for _, text := range texts {
		if claudePatternMatches(pattern, text) {
			return true, true
		}
	}
	return false, understood || !slices.ContainsFunc(texts, func(text string) bool { return strings.HasPrefix(text, literal) })
}

func claudePatternMatches(pattern, text string) bool {
	parts := strings.Split(pattern, "*")
	if len(parts) == 1 {
		return pattern == text
	}
	if len(parts) == 2 && parts[1] == "" && strings.TrimSuffix(parts[0], " ") == text {
		return true
	}
	last := parts[len(parts)-1]
	rest, ok := strings.CutPrefix(text, parts[0])
	if !ok {
		return false
	}
	for _, part := range parts[1 : len(parts)-1] {
		i := strings.Index(rest, part)
		if i < 0 {
			return false
		}
		rest = rest[i+len(part):]
	}
	return strings.HasSuffix(rest, last)
}
