package main

import (
	"path/filepath"
	"runtime"
	"strings"

	"github.com/looptender/looptender/internal/accounts"
)

const accountDefaultDirWarning = "this entry selects Claude Code's default config directory (~/.claude) as an explicit directory. Claude Code treats CLAUDE_CONFIG_DIR set to that directory as a different login context from the default login, so the entry can report no login while you are signed in"

const accountDefaultDirFix = "Use --selection inherited for the default login; keep explicit_directory for a second, separate config directory."

func accountDefaultDirectory(provider, home string) string {
	if provider != "claude-code" || home == "" {
		return ""
	}
	return filepath.Join(home, ".claude")
}

func accountExplicitIsDefault(e accounts.Entry, home string) bool {
	if e.Mode != "explicit_directory" || e.Directory == "" {
		return false
	}
	def := accountDefaultDirectory(e.Provider, home)
	if def == "" {
		return false
	}
	if resolved, err := filepath.EvalSymlinks(def); err == nil {
		def = resolved
	}
	return accountSameDirectory(e.Directory, def)
}

func accountSameDirectory(a, b string) bool {
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}

var doctorAccountsCatalog = ""

func doctorAccountDefaultDirectories(r *doctorReport, catalogDir, home string) {
	f := routeAccountCatalog(catalogDir)
	if f == nil {
		return
	}
	for _, e := range f.Entries {
		if accountExplicitIsDefault(e, home) {
			r.add("accounts."+e.ID+".directory", "warning", "Account "+e.Label+": "+accountDefaultDirWarning+".", accountDefaultDirFix)
		}
	}
}
