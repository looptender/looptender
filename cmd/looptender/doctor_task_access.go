package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
)

func onlyAllowsTools(args []string) bool {
	if len(args) == 0 || (args[0] != "--allowedTools" && args[0] != "--allowed-tools") {
		return false
	}
	return !slices.ContainsFunc(args[1:], func(arg string) bool { return strings.HasPrefix(arg, "-") })
}

func doctorTaskAccess(r *doctorReport, id string, a config.Agent, l config.Loop) {
	if a.Claude == nil || !l.PromptGoal {
		return
	}
	goal, err := control.LoadGoal(l.StateDir)
	if err != nil || goal == nil {
		return
	}
	check := "agent." + id + ".task_access"
	latest := goal.Revisions[len(goal.Revisions)-1]
	if latest.Revision == 1 {
		if _, raw, err := prompt.ReadPolicy(l); err == nil && strings.Contains(string(raw), initInlineTaskLead) {
			doctorInlineTask(r, check, string(raw), latest.Spec.ObjectiveRefs)
			return
		}
	}
	args := a.Claude.ExtraArgs
	if mode := claudePermissionMode(*a.Claude); mode == "bypassPermissions" || mode == "auto" || claudeArgGiven(args, "--settings") || claudeArgGiven(args, "--add-dir") {
		return
	}
	rules := append(nativelane.ClaudeToolRules(args, "--allowedTools", "--allowed-tools"), claudeAccountPermissionsOf(a).Allow...)
	var refused []string
	for _, ref := range slices.Concat(latest.Spec.ObjectiveRefs, latest.Spec.AcceptanceRefs) {
		if !filepath.IsAbs(ref) || slices.Contains(refused, ref) || folderHolds(a.Claude.Workdir, ref) {
			continue
		}
		info, err := os.Stat(ref)
		if err != nil || !info.Mode().IsRegular() {
			continue
		}
		if !slices.ContainsFunc(rules, func(rule string) bool { return rule == "Read" || rule == claudeReadRule(ref) }) {
			refused = append(refused, ref)
		}
	}
	if len(refused) == 0 {
		return
	}
	var fixes []string
	for _, ref := range refused {
		if runtime.GOOS != "windows" && nativelane.ClaudeCommandPathProblem(ref, runtime.GOOS) == "" {
			fixes = append(fixes, claudeReadRule(ref))
		}
	}
	fix := "Looptender changes no permission. A person moves the task into the project, or sets the loop up again so the task is sent with every turn."
	if len(fixes) == len(refused) {
		fix = "Looptender changes no permission. To allow only the named file, a person adds " + strings.Join(fixes, ",") + " to this route's --allowedTools, which goes in claude.extra_args."
	}
	r.add(check, "warning", "The goal names a task file outside the project: "+strings.Join(refused, ", ")+". A headless Claude Code turn refuses to read it without a rule, so the agent may not get its task. Only this route's --allowedTools and its account folder's settings.json were checked.", fix)
}

func doctorInlineTask(r *doctorReport, check, sent string, refs []string) {
	for _, ref := range refs {
		if !filepath.IsAbs(ref) {
			continue
		}
		if raw, err := readSetupTask(ref); err == nil && !strings.Contains(sent, strings.TrimSpace(string(raw))) {
			r.add(check, "warning", "The task text in the prompt file and in "+ref+" differ. The agent is sent the prompt file's text.", "Make the two texts agree; edit the prompt file to change what the agent is sent.")
			return
		}
	}
	r.add(check, "ok", "The task text is sent with every turn, so the agent needs no access to the task file.", "")
}
