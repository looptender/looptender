package main

import (
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/prompt"
)

const (
	initPermissionsEdit = "edit"
	initPermissionsNone = "none"

	initInlineTaskLimit = 32 << 10
)

var errInitPermissionsNotPerson = errors.New("--agent-permissions edit is a person's step: it is refused from an agent session (a BB thread identity, a loop supervisor marker, or on macOS and Linux an agent among the parent processes)")

type initAgentPermissions struct {
	Adapter        string   `json:"adapter"`
	PermissionMode string   `json:"permissionMode,omitempty"`
	Sandbox        string   `json:"sandbox,omitempty"`
	AllowedTools   []string `json:"allowedTools,omitempty"`
	commands       []string
	readsTask      string
	readsWhy       string
	project        string
	problem        string
}

func initPermissionsAdmission(o initOptions, visited map[string]bool) error {
	switch o.agentPermissions {
	case initPermissionsEdit:
	case initPermissionsNone:
		return nil
	case "":
		if visited["agent-permissions"] {
			return errors.New("--agent-permissions is edit or none")
		}
		return nil
	default:
		return errors.New("--agent-permissions is edit or none")
	}
	if o.role == initRoleCoordinator {
		return errors.New("--agent-permissions edit does not go with --role coordinator, whose profile sets the permissions")
	}
	if o.agent != "" && o.agent != "claude" && o.agent != "codex" {
		return errors.New("--agent-permissions edit applies only to a headless --agent claude or codex")
	}
	if !coordinatorProfileByPerson() {
		return errInitPermissionsNotPerson
	}
	return nil
}

func planInitAgentPermissions(o initOptions, cfg *config.Config, program, goos string) *initAgentPermissions {
	a := cfg.Loop.Agent
	p := &initAgentPermissions{Adapter: a.Adapter, project: o.project}
	switch {
	case a.Codex != nil:
		p.Sandbox = config.CodexWorkspaceWrite
	case a.Claude != nil:
		p.PermissionMode = coordinatorClaudePermission
		cfgPath := filepath.Join(o.directory, config.FileName)
		if p.problem = completionRuleProblem(program, cfgPath, goos); p.problem == "" {
			p.commands = policyCommandLines(prompt.PolicyHead(commandQuote(program), commandQuote(cfgPath)), commandQuote(program))
			p.AllowedTools = bashRules(p.commands)
		}
		switch {
		case o.goalFile != "":
			if goalFileNeedsReadRule(o) && nativelane.ClaudeRulePathProblem(o.goalFile, goos) == "" && goos != "windows" {
				p.readsTask, p.readsWhy = o.goalFile, "the goal file is outside the project"
				p.AllowedTools = append(p.AllowedTools, claudeReadRule(p.readsTask))
			}
		case o.goalText != "":
		case o.withGoal && !o.taskInline:
			p.readsTask, p.readsWhy = filepath.Join(o.directory, "task.md"), "the task is too long to repeat in every turn"
			p.AllowedTools = append(p.AllowedTools, claudeReadRule(p.readsTask))
		}
	default:
		return nil
	}
	return p
}

func applyInitAgentPermissions(e env, o *initOptions, files map[string][]byte, cfg *config.Config) (*config.Config, error) {
	if o.coordinator != nil || o.agentPermissions == initPermissionsNone {
		return cfg, nil
	}
	p := planInitAgentPermissions(*o, cfg, keepgoingExecutable(), runtime.GOOS)
	if p == nil {
		return cfg, nil
	}
	if o.agentPermissions == "" {
		if !o.terminal || o.memory != nil || !coordinatorProfileByPerson() || !o.prompter.flush() || !o.prompter.canSeeTypedAhead() {
			return cfg, nil
		}
		p.explain(e.stdout)
		answer, err := o.prompter.valid("Give the agent these permissions? (yes/no)", "no", false, initYesNoProblem)
		if err != nil {
			return nil, err
		}
		if !initSaidYes(answer) {
			return cfg, nil
		}
	}
	if o.memory != nil {
		return nil, errors.New("--agent-permissions edit cannot be combined with a WORK memory binding (--memory-work, or one carried over by --succeeds; decline that with --no-memory)")
	}
	switch {
	case cfg.Loop.Codex != nil:
		c := *cfg.Loop.Codex
		c.Sandbox = p.Sandbox
		o.configLoop["codex"] = &c
	case cfg.Loop.Claude != nil:
		c := *cfg.Loop.Claude
		c.PermissionMode = p.PermissionMode
		if len(p.AllowedTools) > 0 {
			c.ExtraArgs = append(append(append([]string(nil), c.ExtraArgs...), "--allowedTools"), p.AllowedTools...)
		}
		o.configLoop["claude"] = &c
	}
	next, err := finishInitConfig(o, files)
	if err != nil {
		return nil, err
	}
	if len(p.commands) > 0 {
		files["prompt.md"] = append(files["prompt.md"], initExactCommandsText...)
		if err := prompt.ValidatePolicyOutput(files["prompt.md"]); err != nil {
			return nil, fmt.Errorf("generated prompt refused (%s)", config.PromptFileProblem(err))
		}
	}
	o.permissions = p
	return next, nil
}

const initExactCommandsText = "\nYour permission covers the complete and await-user commands above only exactly as written, each alone in its own Bash call. Any other option, note or quoting is refused.\n"

func initYesNoProblem(s string) error {
	switch strings.ToLower(s) {
	case "yes", "y", "no", "n":
		return nil
	}
	return errors.New("answer yes or no")
}

func initSaidYes(s string) bool { return strings.EqualFold(s, "yes") || strings.EqualFold(s, "y") }

func (p *initAgentPermissions) explain(w io.Writer) {
	if p.Sandbox != "" {
		fmt.Fprintln(w, "This agent runs without you, so it cannot stop to ask for permission. Without a setting it may not be able to change files or finish.")
		fmt.Fprintln(w, "With yes, setup writes one setting to this loop's configuration:")
	} else {
		fmt.Fprintln(w, "This agent runs without you, so it cannot stop to ask for permission. Without these settings it may not be able to change files or mark the task complete.")
		fmt.Fprintln(w, "With yes, setup writes these settings to this loop's configuration:")
	}
	p.list(w)
}

func (p *initAgentPermissions) list(w io.Writer) {
	if p.Sandbox != "" {
		fmt.Fprintf(w, "  sandbox: %s\n    Change files in %s, and run commands inside Codex's sandbox.\n", p.Sandbox, p.project)
		fmt.Fprintln(w, "  Not given: writing to .git, so the agent cannot commit, and network access.")
		return
	}
	fmt.Fprintf(w, "  permission_mode: %s\n    Create, change and delete files in %s.\n", p.PermissionMode, p.project)
	if len(p.AllowedTools) > 0 {
		fmt.Fprintln(w, "  --allowedTools, for exactly these and nothing else:")
	}
	for _, c := range p.commands {
		fmt.Fprintf(w, "    Run %s\n", c)
	}
	if p.readsTask != "" {
		fmt.Fprintf(w, "    Read %s (%s)\n", p.readsTask, p.readsWhy)
	}
	if p.problem != "" {
		fmt.Fprintf(w, "  Marking the task complete cannot be allowed here: %s. Run looptender complete yourself when the work is done.\n", p.problem)
	}
	fmt.Fprintln(w, "  Not given: any other command that needs approval, such as your tests or git commit. Claude Code's own settings still apply.")
}

func printInitAgentPermissions(w io.Writer, o initOptions, cfg *config.Config) {
	if o.permissions == nil {
		return
	}
	if o.agentPermissions == "" {
		fmt.Fprintln(w, "Agent permissions: the ones you allowed above.")
	} else {
		fmt.Fprintln(w, "Agent permissions, as you allowed:")
		o.permissions.list(w)
	}
	if fs := cfg.FallbackSet; fs != nil && !cfg.Loop.FollowsStandard() {
		for _, c := range fs.Candidates {
			if warning := fallbackPermissionWarning(cfg.Loop.Agent, c.Agent); warning != "" {
				fmt.Fprintf(w, "%s: %s\n", c.ID, warning)
			}
		}
	}
}

func policyCommandLines(head, prefix string) []string {
	var out []string
	for _, line := range strings.Split(head, "\n") {
		if strings.HasPrefix(line, prefix+" ") {
			out = append(out, line)
		}
	}
	return out
}

func bashRules(commands []string) []string {
	rules := make([]string, 0, len(commands))
	for _, c := range commands {
		rules = append(rules, "Bash("+c+")")
	}
	return rules
}

func completionRuleProblem(program, cfgPath, goos string) string {
	if goos == "windows" {
		return "the form of an allow rule for a Windows program path is not verified"
	}
	if problem := nativelane.ClaudeCommandPathProblem(program, goos); problem != "" {
		return "this program's path " + problem
	}
	if problem := nativelane.ClaudeCommandPathProblem(cfgPath, goos); problem != "" {
		return "the configuration's path " + problem
	}
	return ""
}

func claudeReadRule(path string) string { return "Read(" + nativelane.ClaudeRulePath(path) + ")" }

func claudeRunsHeadless(cfg *config.Config) bool {
	if cfg.Loop.Claude != nil {
		return true
	}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if c.Claude != nil {
				return true
			}
		}
	}
	return false
}

func initTaskInline(o initOptions, cfg *config.Config, goos string) bool {
	if !o.withGoal || !claudeRunsHeadless(cfg) {
		return false
	}
	return len(o.task) <= initInlineTaskLimit || goos == "windows" ||
		nativelane.ClaudeCommandPathProblem(filepath.Join(o.directory, "task.md"), goos) != ""
}

func goalFileNeedsReadRule(o initOptions) bool {
	return o.goalFile != "" && !pathWithin(o.project, o.goalFile)
}

func goalFileReadProblem(o initOptions, cfg *config.Config, goos string) string {
	if !goalFileNeedsReadRule(o) || !claudeRunsHeadless(cfg) {
		return ""
	}
	where := "the goal file " + o.goalFile + " is outside the project, "
	move := "Move the goal file into the project folder " + o.project
	switch {
	case cfg.Loop.Claude == nil || (cfg.FallbackSet != nil && claudeRunsHeadless(&config.Config{FallbackSet: cfg.FallbackSet})):
		return where + "and another route of this loop runs Claude Code, which could not read it there. " + move
	case o.permissions != nil && o.permissions.readsTask != "":
		return ""
	case o.permissions == nil:
		return where + "and Claude Code refuses to read a file there unless looptender adds a permission for it, which was turned off. " + move + ", or let looptender add the permissions"
	case goos == "windows":
		return where + "and on Windows looptender cannot allow Claude Code to read just one file there. " + move
	}
	return where + "and its path " + nativelane.ClaudeRulePathProblem(o.goalFile, goos) + ", so looptender cannot allow Claude Code to read just that file. " + move + ", or rename the file and its folders so the path has none of these"
}

func initTaskNotice(o initOptions, a config.Agent) string {
	if o.goalFile != "" || o.goalText != "" {
		return ""
	}
	if a.Claude == nil || !o.withGoal || o.taskInline || o.permissions != nil {
		return ""
	}
	path := filepath.Join(o.directory, "task.md")
	return fmt.Sprintf("The task is too long to repeat in every turn, so the agent must read it from %s, which is outside the project. Claude Code refuses that without a rule. To allow only this file, add `%s` to --allowedTools.", path, claudeReadRule(path))
}
