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
	info, err := os.Lstat(path)
	if !errors.Is(err, fs.ErrNotExist) && (err != nil || info.Mode()&os.ModeSymlink == 0) {
		return "", false
	}
	versions := filepath.Dir(path)
	share := filepath.Dir(filepath.Dir(versions))
	local := filepath.Dir(share)
	if filepath.Base(versions) != "versions" || filepath.Base(filepath.Dir(versions)) != "claude" || filepath.Base(share) != "share" || filepath.Base(local) != ".local" {
		return "", false
	}
	var target string
	if err == nil {
		target, err = filepath.EvalSymlinks(path)
		if err != nil {
			return "", false
		}
	} else {
		target, _ = ClaudeLauncherTarget(filepath.Join(local, "bin", "claude"))
		if filepath.Dir(target) == versions {
			return target, true
		}
	}
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(target)))
	if filepath.Dir(filepath.Dir(bundle)) != filepath.Join(versions, "bundles") || filepath.Base(bundle) != "claude.app" || target != filepath.Join(bundle, "Contents", "MacOS", "claude") {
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
