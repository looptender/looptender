package main

import (
	"fmt"

	"github.com/looptender/looptender/internal/config"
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

func headlessPermissionSet(a config.Agent) string {
	switch {
	case a.Claude != nil:
		if mode := claudePermissionMode(*a.Claude); mode != "" {
			return "permission mode " + mode
		}
		for _, flag := range []string{"--allowedTools", "--allowed-tools", "--settings"} {
			if claudeArgGiven(a.Claude.ExtraArgs, flag) {
				return flag
			}
		}
	case a.Codex != nil:
		if a.Codex.Sandbox != "" {
			return "sandbox " + a.Codex.Sandbox
		}
		if len(a.Codex.ExtraArgs) > 0 {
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

func fallbackPermissionWarning(primary, added config.Agent) string {
	had := headlessPermissionSet(primary)
	key := headlessPermissionKey(added)
	if had == "" || key == "" || headlessPermissionSet(added) != "" {
		return ""
	}
	return fmt.Sprintf("The first route sets %s; this fallback sets nothing and nothing was copied. After a handoff the agent may not be able to change files. To allow edits there too, add `%s` to this fallback's %s: block in the fallbacks file.", had, key, added.Adapter)
}
