package accounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

var codexRelease = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)(?:-(?:aarch64|x86_64)-[0-9A-Za-z_-]+)?$`)

func ClaudeLauncherTarget(path string) (string, bool) {
	return launcherTarget(path, "claude")
}

func CodexLauncherTarget(path string) (string, bool) {
	target, ok := launcherTarget(path, "codex")
	if !ok || CodexReleaseVersion(target) == "" {
		return "", false
	}
	return target, true
}

func LauncherTarget(provider, path string) (string, bool) {
	switch provider {
	case "claude-code":
		return ClaudeLauncherTarget(path)
	case "codex":
		return CodexLauncherTarget(path)
	}
	return "", false
}

func CodexReleaseVersion(path string) string {
	_, version := codexStandalone(path)
	return version
}

func codexStandalone(path string) (standalone, version string) {
	bin := filepath.Dir(path)
	release := filepath.Dir(bin)
	releases := filepath.Dir(release)
	standalone = filepath.Dir(releases)
	match := codexRelease.FindStringSubmatch(filepath.Base(release))
	if match == nil || filepath.Base(path) != "codex" || filepath.Base(bin) != "bin" || filepath.Base(releases) != "releases" || filepath.Base(standalone) != "standalone" || filepath.Base(filepath.Dir(standalone)) != "packages" {
		return "", ""
	}
	return standalone, match[1]
}

func launcherTarget(path, name string) (string, bool) {
	if filepath.Base(path) != name {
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

func codexInstalledRelease(path string) (string, bool) {
	standalone, _ := codexStandalone(path)
	if standalone == "" {
		return "", false
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	target, err := filepath.EvalSymlinks(filepath.Join(standalone, "current", "bin", "codex"))
	if err != nil {
		return "", false
	}
	if found, _ := codexStandalone(target); found != standalone {
		return "", false
	}
	return target, true
}

func ProgramPath(e Entry) string {
	if target, ok := LauncherTarget(e.Provider, e.CLI); ok {
		return target
	}
	installed := func(string) (string, bool) { return "", false }
	switch e.Provider {
	case "claude-code":
		installed = claudeInstalledLauncher
	case "codex":
		installed = codexInstalledRelease
	}
	if target, ok := installed(e.CLI); ok {
		return target
	}
	return e.CLI
}
