package config

var headlessPermissions = map[string]map[string]string{
	"claude": {"accept-edits": "acceptEdits", "auto": "auto", "full": "bypassPermissions"},
	"codex":  {"accept-edits": CodexWorkspaceWrite, "full": "danger-full-access"},
}

func HeadlessPermissionMode(adapter, word string) (string, bool) {
	mode, ok := headlessPermissions[adapter][word]
	return mode, ok
}

func HeadlessPermissionWord(adapter, mode string) string {
	for word, value := range headlessPermissions[adapter] {
		if value == mode {
			return word
		}
	}
	return ""
}

func LowerPermission(a, b string) string {
	if PermissionRank(b) >= 0 && PermissionRank(b) < PermissionRank(a) {
		return b
	}
	return a
}
