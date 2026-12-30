package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	serviceMaxLinks      = 64
	serviceGitFileBytes  = 4096
	servicePathReason    = "service_path"
	servicePathFix       = "Run it again with a PATH without the entries named here"
	serviceExecutableFix = "Install looptender in a folder the loop's agent does not write, such as ~/.local/bin, and run that copy."
	servicePathFallback  = "/usr/bin:/bin:/usr/sbin:/sbin"
	serviceInstalledCopy = "~/.local/bin/looptender"
)

type serviceFolder struct {
	path string
	info os.FileInfo
	role string
}

type serviceFolders struct {
	folders []serviceFolder
	commons []string
	home    string
}

type servicePathProblems struct {
	entries    []string
	kept       []string
	executable string
	program    string
}

func (p servicePathProblems) any() bool { return len(p.entries) > 0 || p.executable != "" }

func (p servicePathProblems) found() string {
	all := slices.Clone(p.entries)
	if p.executable != "" {
		all = append(all, p.executable)
	}
	return strings.Join(all, "; ")
}

func (p servicePathProblems) command(args []string) string {
	program := shellQuote(p.program)
	if p.executable != "" || p.program == "" {
		program = serviceInstalledCopy
	}
	words := []string{program}
	if len(p.entries) > 0 {
		kept := strings.Join(p.kept, string(filepath.ListSeparator))
		if kept == "" {
			kept = servicePathFallback
		}
		words = []string{"PATH=" + shellQuote(kept), program}
	}
	for _, a := range args {
		words = append(words, shellQuote(a))
	}
	return strings.Join(words, " ")
}

func (p servicePathProblems) fix(args ...string) string {
	text := ""
	if p.executable != "" {
		text = serviceExecutableFix + " "
	}
	if len(p.entries) > 0 {
		text += servicePathFix + ": "
	} else {
		text += "Then run: "
	}
	return text + p.command(args)
}

func (p servicePathProblems) text(args ...string) string { return p.found() + ". " + p.fix(args...) }

func withoutJSONFlag(args []string) []string {
	var out []string
	for _, a := range args {
		if name, _, _ := strings.Cut(strings.TrimLeft(a, "-"), "="); strings.HasPrefix(a, "-") && name == "json" {
			continue
		}
		out = append(out, a)
	}
	return out
}

func newServiceFolders() serviceFolders {
	home, err := os.UserHomeDir()
	if err != nil {
		return serviceFolders{}
	}
	if real, err := canonicalFuturePath(home); err == nil {
		home = real
	}
	return serviceFolders{home: home}
}

func agentWritableFolders(cfg *config.Config) serviceFolders {
	f := newServiceFolders()
	for _, repo := range nativelane.LoopRepos(cfg) {
		f.add(repo, "the loop's project")
	}
	f.add(nativelane.Dir(cfg.Loop.StateDir), "the loop's lane folders")
	routes := []config.Agent{cfg.Loop.Agent}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			routes = append(routes, c.Agent)
		}
	}
	for _, a := range routes {
		f.addRoute(a)
	}
	return f
}

func (f *serviceFolders) addRoute(a config.Agent) {
	const role = "a folder the loop's agent may write"
	var workdir string
	var dirs []string
	switch {
	case a.Claude != nil:
		workdir, dirs = a.Claude.Workdir, foldersInArgs(a.Claude.ExtraArgs)
	case a.Codex != nil:
		workdir, dirs = a.Codex.Workdir, append(foldersInArgs(a.Codex.ExtraArgs), a.Codex.WritableRoots...)
		if a.Codex.Sandbox != "read-only" {
			dirs = append(dirs, os.TempDir())
			if runtime.GOOS != "windows" {
				dirs = append(dirs, "/tmp")
			}
		}
	case a.Cursor != nil:
		workdir = a.Cursor.Workdir
	case a.Antigravity != nil:
		workdir, dirs = a.Antigravity.Workdir, a.Antigravity.AddDirs
	case a.ACP != nil:
		workdir = a.ACP.Workdir
	case a.Custom != nil:
		workdir = a.Custom.Workdir
	}
	f.add(workdir, "the agent's working folder")
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			d = filepath.Join(workdir, d)
		}
		f.add(d, role)
	}
}

func foldersInArgs(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		switch name {
		case "--add-dir", "--cd", "-C":
			if joined {
				out = append(out, value)
				continue
			}
			for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
			}
		case "-c", "--config":
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
			key, list, _ := strings.Cut(value, "=")
			var roots []string
			if strings.TrimSpace(key) == "sandbox_workspace_write.writable_roots" && json.Unmarshal([]byte(list), &roots) == nil {
				out = append(out, roots...)
			}
		}
	}
	return out
}

func (f *serviceFolders) add(path, role string) {
	if !filepath.IsAbs(path) {
		return
	}
	real, err := canonicalFuturePath(path)
	if err != nil {
		real = filepath.Clean(path)
	}
	if slices.ContainsFunc(f.folders, func(x serviceFolder) bool { return x.path == real }) {
		return
	}
	info, _ := os.Stat(real)
	f.folders = append(f.folders, serviceFolder{path: real, info: info, role: role})
	for dir := real; dir != filepath.Dir(dir) && dir != f.home; dir = filepath.Dir(dir) {
		if common := gitCommonFolder(dir); common != "" {
			f.commons = append(f.commons, common)
			return
		}
	}
}

func gitCommonFolder(checkout string) string {
	link := filepath.Join(checkout, ".git")
	info, err := os.Stat(link)
	if err != nil {
		return ""
	}
	admin := link
	if !info.IsDir() {
		b, _, err := textfile.ReadRegularNoFollow(link, serviceGitFileBytes)
		dir, ok := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir: ")
		if err != nil || !ok {
			return ""
		}
		admin = absoluteFrom(checkout, dir)
	}
	if b, _, err := textfile.ReadRegularNoFollow(filepath.Join(admin, "commondir"), serviceGitFileBytes); err == nil {
		admin = absoluteFrom(admin, strings.TrimSpace(string(b)))
	}
	return admin
}

func absoluteFrom(base, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(base, path)
}

func (f serviceFolders) holding(location string) (string, bool) {
	for dir := location; ; dir = filepath.Dir(dir) {
		info, err := os.Stat(dir)
		for _, folder := range f.folders {
			if dir == folder.path || err == nil && folder.info != nil && os.SameFile(info, folder.info) {
				return fmt.Sprintf("%q, %s", folder.path, folder.role), true
			}
		}
		if len(f.commons) > 0 {
			if common := gitCommonFolder(dir); common != "" && slices.ContainsFunc(f.commons, func(c string) bool { return sameFolder(c, common) }) {
				return fmt.Sprintf("%q, a checkout of the loop's project", dir), true
			}
		}
		if dir == filepath.Dir(dir) {
			return "", false
		}
	}
}

func sameFolder(a, b string) bool {
	if a == b {
		return true
	}
	x, err1 := os.Stat(a)
	y, err2 := os.Stat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func pathLocations(path string) []string {
	sep := string(filepath.Separator)
	root := func(p string) (string, []string) {
		volume := filepath.VolumeName(p)
		return volume + sep, strings.Split(filepath.ToSlash(p[len(volume):]), "/")
	}
	at, rest := root(path)
	var out []string
	links := 0
	for len(rest) > 0 {
		name := rest[0]
		rest = rest[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, name)
		info, err := os.Lstat(next)
		if err != nil {
			return append(out, filepath.Join(append([]string{next}, rest...)...))
		}
		if info.Mode()&os.ModeSymlink == 0 {
			at = next
			continue
		}
		out = append(out, next)
		target, err := os.Readlink(next)
		if links++; err != nil || links > serviceMaxLinks {
			return out
		}
		if filepath.IsAbs(target) {
			var parts []string
			at, parts = root(target)
			rest = append(parts, rest...)
		} else {
			rest = append(strings.Split(filepath.ToSlash(target), "/"), rest...)
		}
	}
	return append(out, at)
}

func (f serviceFolders) problem(what, path string) string {
	for _, location := range pathLocations(path) {
		if folder, held := f.holding(location); held {
			return fmt.Sprintf("%s %q is inside %s", what, path, folder)
		}
	}
	return ""
}

func (f serviceFolders) check(searchPath, executable string) servicePathProblems {
	p := servicePathProblems{program: executable}
	add := func(entry, text string) {
		switch {
		case text == "":
			p.kept = append(p.kept, entry)
		case !slices.Contains(p.entries, text):
			p.entries = append(p.entries, text)
		}
	}
	for _, entry := range filepath.SplitList(searchPath) {
		switch {
		case entry == "":
			add(entry, "PATH has an empty entry, which means the current folder")
		case !filepath.IsAbs(entry):
			add(entry, fmt.Sprintf("PATH entry %q is not an absolute path", entry))
		default:
			add(entry, f.problem("PATH entry", entry))
		}
	}
	if filepath.IsAbs(executable) {
		p.executable = f.problem("the looptender executable", executable)
	}
	return p
}

type servicePathRefusal struct {
	SchemaVersion int    `json:"schemaVersion"`
	Outcome       string `json:"outcome"`
	Reason        string `json:"reason"`
	Message       string `json:"message"`
}

func refuseServicePath(e env, p servicePathProblems, args []string, asJSON bool) int {
	message := "service install refused, nothing changed: " + p.text(append([]string{"service", "install"}, withoutJSONFlag(args)...)...)
	e.errf("%s", message)
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(servicePathRefusal{SchemaVersion: 1, Outcome: "refused", Reason: servicePathReason, Message: message})
	}
	return exitFailed
}

func launchPathError(folders serviceFolders, executable string, args ...string) error {
	if runtime.GOOS == "windows" {
		return nil
	}
	if p := folders.check(os.Getenv("PATH"), executable); p.any() {
		return errors.New(p.text(args...))
	}
	return nil
}

func doctorServicePath(r *doctorReport, cfg *config.Config) {
	const id = "service.search_path"
	h := doctorServiceHostFn()
	dir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil || h.platform != "darwin" && h.platform != "linux" {
		return
	}
	plan, exists, err := readServicePlan(h, dir)
	if !exists {
		return
	}
	if err != nil {
		r.add(id, "unavailable", "The user service's record could not be validated, so its PATH was not checked.", "Run looptender service status to inspect the recorded service.")
		return
	}
	p := agentWritableFolders(cfg).check(plan.SearchPath, plan.Executable)
	if !p.any() {
		r.add(id, "ok", "The installed service's PATH and executable are outside the folders configured for this loop's agent.", "")
		return
	}
	fix := ""
	if p.executable != "" {
		fix = serviceExecutableFix + " "
	}
	fix += "To replace the installed service, run: " + p.command([]string{"service", "remove", "-c", plan.Config}) + " && " + p.command([]string{"service", "install", "-c", plan.Config})
	r.add(id, "warning", "The installed service records a location this loop's agent may write, or a relative one: "+p.found()+".", fix)
}
