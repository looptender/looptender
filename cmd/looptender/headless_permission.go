package main

import (
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	otherClaudeSettings   = "Project and managed settings can also hold rules and were not read"
	codexCompletionAsk    = "Codex's workspace-write sandbox is expected to refuse the loop's state folder, so `looptender complete` leaves a completion request instead and the loop's supervisor records it at its next check"
	codexCompletionNone   = "Codex's read-only sandbox is expected to refuse both `looptender complete` and a completion request, so the agent cannot mark the loop complete and a finished loop keeps sending turns"
	codexCompletionOwn    = "No sandbox is named, so Codex's own default applies: read-only, unless its config.toml, which was not read, names another. With workspace-write the agent can request completion with `looptender complete`; with read-only it cannot, and a finished loop keeps sending turns"
	codexCompletionPerson = "Otherwise check the work and run `looptender complete` yourself, and set a send limit or a deadline. Do not make the state folder writable for the agent: it also holds the loop's stops, pauses and holds."
)

func headlessPermissionKey(a config.Agent) string {
	switch {
	case a.Claude != nil:
		return "permission_mode: acceptEdits"
	case a.Codex != nil:
		return "sandbox: workspace-write"
	}
	return ""
}

func claudeModeEdits(mode string) bool {
	return !slices.Contains([]string{"", "default", "manual", "plan", "dontAsk"}, mode)
}

func claudeRulesNameEdits(rules []string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool {
		tool, _, _ := strings.Cut(rule, "(")
		return tool == "Edit" || tool == "Write" || rule == "Bash" || rule == "Bash(*)" || rule == "*"
	})
}

func headlessPermissionSet(a config.Agent) string {
	switch {
	case a.Claude != nil:
		mode := claudePermissionMode(*a.Claude)
		if claudeModeEdits(mode) {
			return "permission mode " + mode
		}
		if mode != "plan" && claudeRulesNameEdits(nativelane.ClaudeToolRules(a.Claude.ExtraArgs, "--allowedTools", "--allowed-tools")) {
			return "an --allowedTools rule for edits"
		}
		if mode == "" && claudeArgGiven(a.Claude.ExtraArgs, "--settings") {
			return "--settings"
		}
	case a.Codex != nil:
		if a.Codex.Sandbox != "" && a.Codex.Sandbox != "read-only" {
			return "sandbox " + a.Codex.Sandbox
		}
		if a.Codex.Sandbox == "" && len(a.Codex.ExtraArgs) > 0 {
			return "extra_args"
		}
	}
	return ""
}

func headlessPermissionNotice(a config.Agent) string {
	if headlessPermissionSet(a) != "" {
		return ""
	}
	switch {
	case a.Claude != nil:
		return fmt.Sprintf("Setup sets no permission mode. A headless Claude Code turn cannot ask you, so unless this account's own settings allow edits, the agent cannot change files. To allow edits in the project, add `%s` under claude: in the configuration.", headlessPermissionKey(a))
	case a.Codex != nil:
		return fmt.Sprintf("Setup sets no sandbox. A headless Codex turn is read-only unless this account's own config.toml says otherwise, so the agent may not be able to change files. To allow edits in the project, add `%s` under codex: in the configuration; Codex still keeps .git read-only.", headlessPermissionKey(a))
	}
	return ""
}

func headlessCompletionNotice(a config.Agent, program, goos string) string {
	switch {
	case a.Claude != nil:
		if len(nativelane.ClaudeToolRules(a.Claude.ExtraArgs, "--allowedTools", "--allowed-tools")) > 0 {
			return ""
		}
		lead := "Permission to edit files does not let a Claude Code agent run `looptender complete`, so a finished loop can keep sending turns. "
		if goos == "windows" {
			return lead + "The form of an allow rule for a Windows program path is not verified. Check the work and run `looptender complete` yourself."
		}
		if problem := nativelane.ClaudeRulePathProblem(program, goos); problem != "" {
			return lead + "This program's path " + problem + ". Run setup from a looptender whose path has none of these."
		}
		return lead + "To allow it, add this under claude: in the configuration: `extra_args: [\"--allowedTools\", \"" + strings.Join(completionRules(program, []string{"complete", "await-user", "cortex recall"}), ",") + "\"]`."
	case a.Codex != nil:
		return codexCompletionNotice(a.Codex.Sandbox)
	}
	return ""
}

func codexCompletionNotice(sandbox string) string {
	switch sandbox {
	case "danger-full-access":
		return ""
	case config.CodexWorkspaceWrite:
		return codexCompletionAsk + "."
	case "read-only":
		return codexCompletionNone + ". To let it, use `sandbox: workspace-write`. " + codexCompletionPerson
	}
	return codexCompletionOwn + ". " + codexCompletionPerson
}

func completionRules(program string, commands []string) []string {
	rules := make([]string, 0, len(commands))
	for _, c := range commands {
		rules = append(rules, "Bash("+program+" "+c+":*)")
	}
	return rules
}

func fallbackPermissionWarning(primary, added config.Agent) string {
	had := headlessPermissionSet(primary)
	key := headlessPermissionKey(added)
	if had == "" || key == "" || headlessPermissionSet(added) != "" {
		return ""
	}
	return fmt.Sprintf("The first route sets %s; this fallback sets nothing and nothing was copied. After a handoff the agent may not be able to change files. To allow edits there too, add `%s` to this fallback's %s: block in the fallbacks file.", had, key, added.Adapter)
}

type claudeAccountPermissions struct {
	config.AccountPermissions
	read bool
	note string
}

func claudeAccountPermissionsOf(a config.Agent) claudeAccountPermissions {
	dir := a.Claude.Env["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		return claudeAccountPermissions{note: "This route names no account folder, and the default login's settings, which may hold a permission, were not read. " + otherClaudeSettings + "."}
	}
	p, err := config.ReadAccountPermissions(dir)
	if err != nil {
		return claudeAccountPermissions{note: "The account folder's settings.json could not be read, so whether it holds a permission is not known. " + otherClaudeSettings + "."}
	}
	return claudeAccountPermissions{AccountPermissions: p, read: true, note: "The account folder's settings.json was read too. " + otherClaudeSettings + "."}
}

func doctorHeadlessPermission(r *doctorReport, id string, a config.Agent, inherits bool) {
	if a.Claude == nil && a.Codex == nil {
		return
	}
	check := "agent." + id + ".permission"
	set := headlessPermissionSet(a)
	fix := "Looptender changes no permission. To allow edits in the project, a person adds `" + headlessPermissionKey(a) + "` to this route's " + a.Adapter + ": block."
	if a.Codex != nil {
		if inherits {
			fix = "Looptender changes no permission. A route from the standard list takes its sandbox from a first route that is also Codex; otherwise a person sets `sandbox_mode = \"workspace-write\"` in the account folder's config.toml."
		}
		switch {
		case set == "extra_args":
			r.add(check, "unavailable", "Whether this route's agent may change files was not checked: it sets no sandbox, and its extra_args, which can set one, are not interpreted.", "")
		case set != "":
			r.add(check, "ok", "This route sets "+set+". Codex was not asked what that allows.", "")
		case a.Codex.Sandbox != "":
			r.add(check, "warning", "This route sets sandbox "+a.Codex.Sandbox+", so its agent cannot change files.", fix)
		default:
			r.add(check, "warning", "This route sets no sandbox, and a headless Codex turn is then read-only, so its agent may not be able to change files. Codex's own config.toml may allow it and was not read.", fix)
		}
		return
	}
	if inherits {
		fix = "Looptender changes no permission. A route from the standard list takes its permission mode from a first route that is also Claude Code; otherwise a person sets `\"permissions\": {\"defaultMode\": \"acceptEdits\"}` in the account folder's settings.json."
	}
	account := claudeAccountPermissionsOf(a)
	mode := claudePermissionMode(*a.Claude)
	refusedBy := ""
	switch {
	case claudeRulesRefuseEdits(nativelane.ClaudeToolRules(a.Claude.ExtraArgs, "--disallowedTools", "--disallowed-tools")):
		refusedBy = "This route's --disallowedTools"
	case claudeRulesRefuseEdits(account.Refuse):
		refusedBy = "The account folder's settings.json"
	}
	switch {
	case refusedBy != "":
		r.add(check, "warning", refusedBy+" refuses edits or asks about them, and a headless turn cannot ask, so this route's agent may not be able to change files.", "Looptender changes no permission. A person reviews that rule; it wins over every permission to edit.")
	case set == "--settings":
		r.add(check, "unavailable", "Whether this route's agent may change files was not checked: the route passes --settings, whose content is not read.", "")
	case set != "":
		r.add(check, "ok", "This route sets "+set+". Claude Code was not asked what that allows.", "")
	case mode == "" && claudeModeEdits(account.Mode):
		r.add(check, "ok", "The account folder's settings.json sets a default permission mode that can allow edits. Claude Code was not asked.", "")
	case mode != "plan" && account.Mode != "plan" && claudeRulesNameEdits(account.Allow):
		r.add(check, "ok", "The account folder's settings.json holds an allow rule for edits. Claude Code was not asked.", "")
	case mode != "":
		r.add(check, "warning", "This route sets permission mode "+mode+", which does not allow edits by itself, so its agent may not be able to change files. "+account.note, fix)
	default:
		r.add(check, "warning", "This route sets no permission to edit files, and a headless Claude Code turn cannot ask for one, so its agent may not be able to change files. "+account.note, fix)
	}
}

func claudeRulesRefuseEdits(rules []string) bool {
	return slices.ContainsFunc(rules, func(rule string) bool {
		return slices.Contains([]string{"Edit", "Edit(*)", "Write", "Write(*)", "*"}, rule)
	})
}

func doctorCodexCompletion(r *doctorReport, id string, a config.Agent, stateDir string) {
	if a.Codex == nil || a.Codex.Sandbox == "danger-full-access" {
		return
	}
	check := "agent." + id + ".completion"
	unchecked := func(why string) {
		r.add(check, "unavailable", "Whether this route's agent can run `looptender complete` was not checked: "+why+".", "")
	}
	if a.Codex.Sandbox == "" && len(a.Codex.ExtraArgs) > 0 {
		unchecked("it sets no sandbox, and its extra_args, which can set one, are not interpreted")
		return
	}
	if a.Codex.Sandbox == config.CodexWorkspaceWrite && slices.ContainsFunc(append([]string{a.Codex.Workdir}, a.Codex.WritableRoots...), func(root string) bool { return folderHolds(root, stateDir) }) {
		unchecked("the loop's state folder is inside a folder this route may write, where the agent can also change the loop's stops, pauses and holds")
		return
	}
	const allow = "To let the agent request completion, allow it the workspace-write sandbox, as this route's permission check describes. "
	switch a.Codex.Sandbox {
	case config.CodexWorkspaceWrite:
		if err := nativelane.CheckRequestFolder(stateDir); err != nil && !errors.Is(err, nativelane.ErrNoRequestFolder) {
			r.add(check, "warning", "This route's agent cannot mark the loop complete: Codex's sandbox is expected to refuse the loop's state folder, and new sessions are not given the request folder. A finished loop then keeps sending turns.", "Fix what this route's request_folder check names. "+codexCompletionPerson)
			return
		}
		r.add(check, "ok", codexCompletionAsk+".", "")
	case "read-only":
		r.add(check, "warning", codexCompletionNone+".", allow+codexCompletionPerson)
	default:
		r.add(check, "warning", codexCompletionOwn+".", allow+codexCompletionPerson)
	}
}

func folderHolds(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && filepath.IsLocal(rel)
}

func headlessNotices(a config.Agent) []string {
	var out []string
	for _, n := range []string{headlessPermissionNotice(a), headlessCompletionNotice(a, keepgoingExecutable(), runtime.GOOS)} {
		if n != "" {
			out = append(out, n)
		}
	}
	return out
}
