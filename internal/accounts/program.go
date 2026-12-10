package accounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

func ClaudeLauncherTarget(path string) (string, bool) {
	if filepath.Base(path) != "claude" {
		return "", false
	}
	info, err := os.Lstat(path)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(path))
	if err != nil || parent != filepath.Dir(path) {
		return "", false
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil || target == path {
		return "", false
	}
	return target, true
}

func claudeInstalledLauncher(path string) (string, bool) {
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	versions := filepath.Dir(path)
	share := filepath.Dir(filepath.Dir(versions))
	local := filepath.Dir(share)
	if filepath.Base(versions) != "versions" || filepath.Base(filepath.Dir(versions)) != "claude" || filepath.Base(share) != "share" || filepath.Base(local) != ".local" {
		return "", false
	}
	target, ok := ClaudeLauncherTarget(filepath.Join(local, "bin", "claude"))
	if !ok || filepath.Dir(target) != versions {
		return "", false
	}
	return target, true
}

func ProgramPath(e Entry) string {
	if e.Provider != "claude-code" {
		return e.CLI
	}
	if target, ok := ClaudeLauncherTarget(e.CLI); ok {
		return target
	}
	if target, ok := claudeInstalledLauncher(e.CLI); ok {
		return target
	}
	return e.CLI
}
