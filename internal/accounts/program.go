package accounts

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var ClaudeVersion = regexp.MustCompile(`^[0-9]{1,4}\.[0-9]{1,4}\.[0-9]{1,6}$`)

var codexRelease = regexp.MustCompile(`^([0-9]+\.[0-9]+\.[0-9]+(?:-[0-9A-Za-z.]+)?)(?:-(?:aarch64|x86_64)-[0-9A-Za-z_-]+)?$`)

var HomebrewPrefixes = []string{"/opt/homebrew", "/usr/local", "/home/linuxbrew/.linuxbrew"}

func ClaudeLauncherTarget(path string) (string, bool) {
	return launcherTarget(path, "claude")
}

func CodexLauncherTarget(path string) (string, bool) {
	target, ok := launcherTarget(path, "codex")
	if !ok {
		return "", false
	}
	next, err := os.Readlink(path)
	if err != nil {
		return "", false
	}
	if !filepath.IsAbs(next) {
		next = filepath.Join(filepath.Dir(path), next)
	}
	if prefix, _ := codexHomebrew(target); prefix != "" {
		if path != filepath.Join(prefix, "bin", "codex") || filepath.Clean(next) != target {
			return "", false
		}
		return target, true
	}
	current := filepath.Dir(filepath.Dir(filepath.Clean(next)))
	if filepath.Clean(next) != filepath.Join(current, "bin", "codex") || filepath.Base(current) != "current" {
		return "", false
	}
	if info, err := os.Lstat(current); err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", false
	}
	install, err := filepath.EvalSymlinks(filepath.Dir(current))
	if err != nil || filepath.Base(filepath.Dir(filepath.Dir(install))) != ".codex" {
		return "", false
	}
	if standalone, _ := codexStandalone(target); standalone != install {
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
	if _, version := codexStandalone(path); version != "" {
		return version
	}
	_, version := codexHomebrew(path)
	return version
}

func codexHomebrew(path string) (prefix, version string) {
	bin := filepath.Dir(path)
	release := filepath.Dir(bin)
	cask := filepath.Dir(release)
	prefix = filepath.Dir(filepath.Dir(cask))
	match := codexRelease.FindStringSubmatch(filepath.Base(release))
	if match == nil || path != filepath.Join(prefix, "Caskroom", "codex", filepath.Base(release), "bin", "codex") || !slices.Contains(HomebrewPrefixes, prefix) {
		return "", ""
	}
	return prefix, match[1]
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
	info, err := os.Lstat(path)
	if !errors.Is(err, fs.ErrNotExist) && (err != nil || info.Mode()&os.ModeSymlink == 0) {
		return "", false
	}
	versions, launcher := claudeInstall(path)
	if versions == "" {
		return "", false
	}
	var target string
	if err == nil {
		target, err = filepath.EvalSymlinks(path)
		if err != nil {
			return "", false
		}
	} else {
		target, _ = ClaudeLauncherTarget(launcher)
		if filepath.Dir(target) == versions {
			return target, true
		}
	}
	if build, ok := claudeBundleFolder(target); !ok || filepath.Dir(build) != filepath.Join(versions, "bundles") {
		return "", false
	}
	return target, true
}

func claudeInstall(path string) (versions, launcher string) {
	versions = filepath.Dir(path)
	if build, ok := claudeBundleFolder(path); ok && filepath.Base(filepath.Dir(build)) == "bundles" {
		versions = filepath.Dir(filepath.Dir(build))
	}
	share := filepath.Dir(filepath.Dir(versions))
	local := filepath.Dir(share)
	if filepath.Base(versions) != "versions" || filepath.Base(filepath.Dir(versions)) != "claude" || filepath.Base(share) != "share" || filepath.Base(local) != ".local" {
		return "", ""
	}
	return versions, filepath.Join(local, "bin", "claude")
}

func ClaudeInstallLauncher(path string) string {
	_, launcher := claudeInstall(path)
	return launcher
}

func claudeBundleFolder(program string) (string, bool) {
	bundle := filepath.Dir(filepath.Dir(filepath.Dir(program)))
	build := filepath.Dir(bundle)
	return build, filepath.Base(bundle) == "claude.app" && program == filepath.Join(bundle, "Contents", "MacOS", "claude")
}

func ClaudeProgramVersion(program string) string {
	name := filepath.Base(program)
	if build, ok := claudeBundleFolder(program); ok {
		name, _, _ = strings.Cut(filepath.Base(build), "@")
	}
	if !ClaudeVersion.MatchString(name) {
		return ""
	}
	return name
}

func codexInstalledRelease(path string) (string, bool) {
	standalone, _ := codexStandalone(path)
	prefix, _ := codexHomebrew(path)
	if standalone == "" && prefix == "" {
		return "", false
	}
	if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
		return "", false
	}
	if prefix != "" {
		target, ok := CodexLauncherTarget(filepath.Join(prefix, "bin", "codex"))
		if found, _ := codexHomebrew(target); !ok || found != prefix {
			return "", false
		}
		return target, true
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

func codexLauncherLeft(e Entry) bool {
	if e.Provider != "codex" {
		return false
	}
	info, err := os.Lstat(e.CLI)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return false
	}
	_, ok := CodexLauncherTarget(e.CLI)
	return !ok
}
