package gitexec

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/pathlinks"
)

type Filter struct {
	Name     string
	Personal bool
	Settings map[string]string
	replaced bool
}

type Places struct {
	Folders  []string
	Writable func(path string) (string, bool)
	Note     func(folder string) string
	Programs []string
	InTree   func(words []string) bool
}

func Filters(listing string, personalOnly bool) ([]Filter, error) {
	found := map[string]*Filter{}
	var names []string
	fields := strings.Split(listing, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		key, value, given := strings.Cut(fields[i+1], "\n")
		rest, isFilter := strings.CutPrefix(key, "filter.")
		at := strings.LastIndex(rest, ".")
		if !isFilter || at < 0 || fields[i] == "command" {
			continue
		}
		name, setting := rest[:at], rest[at+1:]
		if strings.ContainsAny(name, "=\n") {
			return nil, errFilterName
		}
		if !given {
			value = "true"
		}
		f := found[name]
		if f == nil {
			f = &Filter{Name: name, Settings: map[string]string{}}
			found[name] = f
			names = append(names, name)
		}
		personal := slices.Contains([]string{"system", "global", "unknown"}, fields[i])
		f.Personal = f.Personal || personal
		if personal || !personalOnly {
			f.Settings[setting] = value
		} else if setting == "process" {
			f.replaced = true
		}
	}
	filters := make([]Filter, 0, len(names))
	for _, name := range names {
		filters = append(filters, *found[name])
	}
	return filters, nil
}

func (f Filter) setting(name, value string) []string {
	return []string{"-c", "filter." + f.Name + "." + name + "=" + value}
}

func (f Filter) Off() []string {
	return slices.Concat(f.setting("clean", ""), f.setting("smudge", ""), f.setting("process", ""), f.setting("required", "false"))
}

func (f Filter) Stop() []string {
	return slices.Concat(f.setting("clean", ""), f.setting("smudge", ""), f.setting("process", ""), f.setting("required", "true"))
}

func (f Filter) Pin() []string {
	required := f.Settings["required"]
	if required == "" {
		required = "false"
	}
	args := slices.Concat(f.setting("clean", f.Settings["clean"]), f.setting("smudge", f.Settings["smudge"]), f.setting("required", required))
	if process := f.Settings["process"]; process != "" {
		args = append(args, f.setting("process", process)...)
	}
	return args
}

func (f Filter) Refused(p Places, settings ...string) *Refusal {
	if key := "filter." + f.Name + ".process"; f.replaced && f.Settings["process"] == "" {
		return &Refusal{
			Reason: fmt.Sprintf("the content filter %q was not run, because the repository's own settings replace it (%s)", f.Name, key),
			Fix:    "Remove " + key + " from the repository's settings",
		}
	}
	for _, setting := range settings {
		command := f.Settings[setting]
		if command == "" {
			continue
		}
		key := "filter." + f.Name + "." + setting
		why, argument := p.refuses(command)
		if why == "" {
			continue
		}
		fix := "Set " + key + " to a program outside the repository and outside every folder the agent can write, by absolute path or by a name on PATH, with no file of the repository in its arguments"
		if argument {
			fix = "Move that file outside the repository and outside every folder the agent can write, and change the argument in " + key + " to its new absolute path"
		}
		return &Refusal{Reason: fmt.Sprintf("the content filter %q was not run, because %s (%s)", f.Name, why, key), Fix: fix}
	}
	return nil
}

var (
	runners = regexp.MustCompile(`^(sh|bash|dash|zsh|ksh|mksh|ash|fish|csh|tcsh|busybox|toybox|env|command|exec|eval|source|\.|builtin|xargs|nohup|nice|time|timeout|sudo|doas|su|setsid|stdbuf|script|watch|parallel|find|make|gmake|bmake|cmake|ninja|just|task|rake|bundle|gradle|gradlew|mvn|ant|bazel|meson|scons|python|pythonw|pypy|ipython|py|uv|uvx|pip|pipx|pipenv|poetry|hatch|pdm|rye|tox|nox|conda|mamba|micromamba|node|nodejs|deno|bun|bunx|npm|npx|pnpm|pnpx|yarn|corepack|tsx|ts-node|prettier|eslint|stylelint|jupyter|jupyter-nbconvert|jupytext|ruby|irb|perl|php|lua|luajit|tclsh|wish|expect|guile|racket|julia|r|rscript|java|kotlin|scala|groovy|dotnet|go|cargo|rustup|swift|ghc|runghc|stack|cabal|elixir|mix|erl|escript|awk|gawk|mawk|nawk|git|docker|podman|nix|nix-shell|direnv|mise|rtx|asdf|devbox|pre-commit|osascript|powershell|pwsh|cmd|cscript|wscript|ssh)$`)
	version = regexp.MustCompile(`[-_]?[0-9][0-9.]*[a-z]?$`)
	program = regexp.MustCompile(`(?i)\.(exe|com|bat|cmd)$`)
)

var lfsArguments = []string{"clean -- %f", "clean %f", "smudge -- %f", "smudge %f", "smudge --skip -- %f", "smudge --skip %f", "filter-process", "filter-process --skip"}

func isRunner(path string) bool {
	name := strings.ToLower(program.ReplaceAllString(filepath.Base(path), ""))
	return runners.MatchString(name) || runners.MatchString(version.ReplaceAllString(name, ""))
}

func (p Places) refuses(command string) (why string, argument bool) {
	words, ok := plainWords(command)
	if !ok || strings.Contains(words[0], "=") {
		return "its command is more than one program with plain arguments", false
	}
	name, args := words[0], words[1:]
	if isRunner(name) {
		return fmt.Sprintf("its program %q runs code from other files", name), false
	}
	path, why := p.program(name)
	if why != "" {
		return why, false
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return fmt.Sprintf("its program %q could not be read", name), false
	}
	base := strings.ToLower(filepath.Base(real))
	if isRunner(real) && base != "busybox" && base != "toybox" || slices.Contains(strings.Split(filepath.ToSlash(path), "/"), "shims") {
		return fmt.Sprintf("its program %q runs code from other files", name), false
	}
	for _, at := range []string{path, real} {
		if folder, note, held := p.holds(at); held {
			return fmt.Sprintf("its program %q is inside %q%s", at, folder, note), false
		}
	}
	if strings.EqualFold(program.ReplaceAllString(filepath.Base(path), ""), "git-lfs") && slices.Contains(lfsArguments, strings.Join(args, " ")) {
		return "", false
	}
	return p.arguments(args), true
}

func (p Places) program(name string) (path, why string) {
	if filepath.IsAbs(name) {
		if _, err := exec.LookPath(name); err != nil {
			return "", fmt.Sprintf("its program %q could not be found", name)
		}
		return name, ""
	}
	if strings.ContainsAny(name, `/\`) {
		return "", fmt.Sprintf("its program %q is a relative path", name)
	}
	for _, dir := range append(slices.Clone(p.Programs), filepath.SplitList(os.Getenv("PATH"))...) {
		if !filepath.IsAbs(dir) {
			return "", "PATH has a relative entry"
		}
		at := filepath.Join(dir, name)
		if folder, note, held := p.holds(at); held {
			return "", fmt.Sprintf("PATH looks for its program in %q, inside %q%s", dir, folder, note)
		}
		if found, err := exec.LookPath(at); err == nil {
			return found, ""
		}
	}
	return "", fmt.Sprintf("its program %q was not found on PATH", name)
}

func (p Places) holds(path string) (folder, note string, held bool) {
	locations := append(pathlinks.Locations(path), path)
	for _, folder := range p.Folders {
		if slices.ContainsFunc(locations, func(at string) bool { return inside(folder, at) }) {
			return folder, "", true
		}
	}
	if p.Writable == nil {
		return "", "", false
	}
	folder, held = p.Writable(path)
	if held && p.Note != nil {
		note = p.Note(folder)
	}
	return folder, note, held
}

func (p Places) arguments(args []string) string {
	var relative []string
	for _, arg := range args {
		if arg == "%f" || arg == "--" {
			continue
		}
		for _, word := range pathsIn(arg) {
			refusal := fmt.Sprintf("its argument %q names a file the agent may be able to write", arg)
			if filepath.IsAbs(word) {
				if _, note, held := p.holds(word); held {
					return refusal + note
				}
				if real, err := filepath.EvalSymlinks(word); err == nil {
					if _, note, held := p.holds(real); held {
						return refusal + note
					}
				}
				continue
			}
			if slices.Contains(strings.FieldsFunc(word, func(r rune) bool { return r == '/' || r == '\\' }), "..") || strings.HasPrefix(word, "./") {
				return refusal
			}
			for _, folder := range p.Folders {
				if _, err := os.Lstat(filepath.Join(folder, word)); err == nil {
					return refusal
				}
			}
			relative = append(relative, word)
		}
	}
	if len(relative) > 0 && p.InTree != nil && p.InTree(relative) {
		return "one of its arguments names a file of the repository"
	}
	return ""
}

func pathsIn(arg string) []string {
	paths := []string{arg}
	if !strings.HasPrefix(arg, "-") {
		return paths
	}
	if _, value, ok := strings.Cut(arg, "="); ok && value != "" {
		paths = append(paths, value)
	}
	if at := strings.Index(arg, "/"); at > 0 {
		paths = append(paths, arg[at:])
	}
	if len(arg) > 2 && arg[1] != '-' {
		paths = append(paths, arg[2:])
	}
	return paths
}

func plainWords(command string) ([]string, bool) {
	var words []string
	var word strings.Builder
	open, quote := false, rune(0)
	for _, r := range command {
		switch {
		case quote != 0 && r == quote:
			quote = 0
		case quote == '\'':
			word.WriteRune(r)
		case strings.ContainsRune("`$\\\n\r", r):
			return nil, false
		case quote == '"':
			word.WriteRune(r)
		case r == '\'' || r == '"':
			quote, open = r, true
		case strings.ContainsRune(";&|<>(){}*?[]!#~^", r):
			return nil, false
		case r == ' ' || r == '\t':
			if open {
				words, open = append(words, word.String()), false
				word.Reset()
			}
		default:
			open = true
			word.WriteRune(r)
		}
	}
	if open {
		words = append(words, word.String())
	}
	return words, quote == 0 && len(words) > 0 && words[0] != ""
}

func inside(folder, path string) bool {
	if real, err := filepath.EvalSymlinks(folder); err == nil && real != folder && inside(real, path) {
		return true
	}
	rel, err := filepath.Rel(folder, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func ProgramFolders(execPath string) []string {
	execPath = filepath.FromSlash(strings.TrimSpace(execPath))
	if !filepath.IsAbs(execPath) {
		return nil
	}
	folders := []string{execPath}
	if runtime.GOOS == "windows" {
		system := filepath.Dir(filepath.Dir(execPath))
		folders = append(folders, filepath.Join(system, "bin"), filepath.Join(filepath.Dir(system), "usr", "bin"))
	}
	return folders
}

var errOwnSettings = &Refusal{
	Reason: "the worktree has settings of its own (config.worktree) besides those for a sparse checkout",
	Fix:    "Remove the other settings from that file",
}

func OwnSettings(listing string, read func() (string, error)) error {
	on := false
	fields := strings.Split(listing, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		if key, value, given := strings.Cut(fields[i+1], "\n"); key == "extensions.worktreeconfig" {
			on = !given || !slices.Contains([]string{"false", "no", "off", "0", ""}, strings.ToLower(value))
		}
	}
	if !on {
		return nil
	}
	own, err := read()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return errOwnSettings
	}
	for _, entry := range strings.Split(own, "\x00") {
		key, _, _ := strings.Cut(entry, "\n")
		if key != "" && !slices.Contains([]string{"core.sparsecheckout", "core.sparsecheckoutcone", "index.sparse"}, key) {
			return errOwnSettings
		}
	}
	return nil
}
