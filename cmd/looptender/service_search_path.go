package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	serviceMaxLinks     = 64
	serviceGitFileBytes = 4096
	servicePathReason   = "service_path"
	servicePathFix      = "Run it again with this PATH"
	serviceArgumentFix  = "If the command runs that file, keep it in a folder the agent does not write."
	serviceNoFolderFix  = "Every usual folder for programs is one this loop's agent may write. Name a smaller project folder in the configuration, then run the command again."
)

type serviceFolder struct {
	path string
	info os.FileInfo
	role string
}

type serviceFolders struct {
	folders  []serviceFolder
	commons  []string
	home     string
	programs []string
	project  bool

	configured []configuredProgram
	unwritten  bool
}

type servicePathProblems struct {
	entries    []string
	programs   []string
	missing    []string
	kept       []string
	executable string
	program    string
	installed  string
	configured []string
	settings   []string
}

func (p servicePathProblems) any() bool {
	return p.changesPath() || p.executable != "" || len(p.configured) > 0
}

func (p servicePathProblems) changesPath() bool { return len(p.entries) > 0 || len(p.programs) > 0 }

func (p servicePathProblems) found() string {
	all := append(slices.Clone(p.entries), p.programs...)
	if p.executable != "" {
		all = append(all, p.executable)
	}
	all = append(all, p.configured...)
	return strings.Join(all, "; ")
}

func (p servicePathProblems) command(args []string) string {
	program := shellQuote(p.program)
	if p.executable != "" || p.program == "" {
		program = p.installed
	}
	words := []string{program}
	if p.changesPath() {
		words = []string{"PATH=" + shellQuote(strings.Join(p.kept, string(filepath.ListSeparator))), program}
	}
	for _, a := range args {
		words = append(words, shellQuote(a))
	}
	return strings.Join(words, " ")
}

func (p servicePathProblems) unfixable() bool {
	return p.executable != "" && p.installed == "" || p.changesPath() && len(p.kept) == 0
}

func (p servicePathProblems) first() string {
	text := ""
	if p.executable != "" {
		text = "This takes two steps, in this order. 1. Install a looptender release in a folder the loop's agent does not write, as " + p.installed + ". 2. Run the command below with that copy. "
	}
	if len(p.missing) > 0 {
		text += "The PATH below no longer finds " + strings.Join(p.missing, ", ") + "; install what this loop uses of these outside those folders first. "
	}
	return text
}

func (p servicePathProblems) fix(args ...string) string {
	if p.unfixable() {
		return serviceNoFolderFix
	}
	text := p.set() + p.first()
	if p.changesPath() {
		text += servicePathFix + ": "
	} else {
		text += "Then run: "
	}
	return text + p.command(args)
}

func (p servicePathProblems) text(args ...string) string { return p.found() + ". " + p.fix(args...) }

func (p servicePathProblems) replaceService(remove, install []string) string {
	if p.unfixable() {
		return serviceNoFolderFix
	}
	if !p.changesPath() && p.executable == "" {
		return p.set() + "The installed service uses the change from its next check."
	}
	return p.set() + p.first() + "To replace the installed service, run: " + p.command(remove) + " && " + p.command(install)
}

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
	f.programs = servicePrograms(cfg)
	f.configured = configuredPrograms(cfg)
	for _, repo := range nativelane.LoopRepos(cfg) {
		f.project = true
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
	project := f.project
	for _, a := range nativelane.LaneRouteAgents(cfg) {
		f.addRoute(a)
	}
	f.project = project
	return f
}

var sharedTemporaryFolder = "/tmp"

func (f *serviceFolders) addRoute(a config.Agent) {
	const role = "a folder the loop's agent may write"
	var workdir string
	var dirs []string
	switch {
	case a.Claude != nil:
		workdir, dirs = a.Claude.Workdir, claudeArgFolders(a.Claude.ExtraArgs)
	case a.Codex != nil:
		extra, sandbox := codexArgFolders(a.Codex.ExtraArgs, a.Codex.Sandbox)
		workdir, dirs = a.Codex.Workdir, append(extra, a.Codex.WritableRoots...)
		if sandbox != "read-only" {
			dirs = append(dirs, os.TempDir())
			if runtime.GOOS != "windows" {
				dirs = append(dirs, sharedTemporaryFolder)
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
	f.project = f.project || filepath.IsAbs(workdir)
	f.add(workdir, "the agent's working folder")
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			d = filepath.Join(workdir, d)
		}
		f.add(d, role)
	}
}

func claudeArgFolders(args []string) []string {
	var out []string
	for i := 0; i < len(args); i++ {
		if value, joined := strings.CutPrefix(args[i], "--add-dir="); joined {
			out = append(out, value)
			continue
		}
		if args[i] != "--add-dir" {
			continue
		}
		for i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
			i++
			out = append(out, args[i])
		}
	}
	return out
}

func codexArgFolders(args []string, sandbox string) (folders []string, effective string) {
	effective = sandbox
	for i := 0; i < len(args); i++ {
		name, value, joined := strings.Cut(args[i], "=")
		if len(args[i]) > 2 && slices.Contains([]string{"-c", "-s", "-C"}, args[i][:2]) {
			name, value, joined = args[i][:2], strings.TrimPrefix(args[i][2:], "="), true
		}
		switch name {
		case "--add-dir", "--cd", "-C", "-s", "--sandbox", "-c", "--config":
			if !joined && i+1 < len(args) {
				i++
				value = args[i]
			}
		}
		switch name {
		case "--add-dir", "--cd", "-C":
			folders = append(folders, value)
		case "-s", "--sandbox":
			effective = widerSandbox(effective, value)
		case "--full-auto", "--approve-for-me":
			effective = widerSandbox(effective, config.CodexWorkspaceWrite)
		case "--dangerously-bypass-approvals-and-sandbox", "--yolo":
			effective = widerSandbox(effective, name)
		case "-c", "--config":
			roots, mode := codexSetting(value)
			folders = append(folders, roots...)
			effective = widerSandbox(effective, mode)
		}
	}
	return folders, effective
}

func widerSandbox(a, b string) string {
	rank := func(mode string) int {
		switch mode {
		case "":
			return 0
		case "read-only":
			return 1
		case config.CodexWorkspaceWrite:
			return 2
		}
		return 3
	}
	if rank(b) > rank(a) {
		return b
	}
	return a
}

func codexSetting(setting string) (roots []string, sandbox string) {
	var doc struct {
		Mode  string `toml:"sandbox_mode"`
		Write struct {
			Roots []string `toml:"writable_roots"`
		} `toml:"sandbox_workspace_write"`
	}
	if _, err := toml.Decode(setting, &doc); err != nil {
		if key, value, ok := strings.Cut(setting, "="); ok && strings.TrimSpace(key) == "sandbox_mode" {
			return nil, strings.TrimSpace(value)
		}
		return nil, ""
	}
	return doc.Write.Roots, doc.Mode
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
	info, _ := snapshot.Stat(real)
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
		info, err := snapshot.Stat(dir)
		for _, folder := range f.folders {
			if dir == folder.path || folder.info == nil && (runtime.GOOS == "darwin" || runtime.GOOS == "windows") && strings.EqualFold(dir, folder.path) || err == nil && folder.info != nil && os.SameFile(info, folder.info) {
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
	x, err1 := snapshot.Stat(a)
	y, err2 := snapshot.Stat(b)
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
	before := slices.DeleteFunc(filepath.SplitList(searchPath), func(d string) bool { return !filepath.IsAbs(d) })
	f.checkPrograms(&p)
	if len(p.kept) == 0 {
		p.kept = f.outside("/usr/bin", "/bin", "/usr/sbin", "/sbin")
	}
	for _, name := range f.programs {
		if findOnPath(name, before) && !findOnPath(name, p.kept) {
			p.missing = append(p.missing, name)
		}
	}
	f.checkConfigured(&p)
	if filepath.IsAbs(executable) {
		p.executable = f.problem("the looptender executable", executable)
	}
	if p.executable != "" || executable == "" {
		p.installed = f.installFolder()
	}
	return p
}

func (f serviceFolders) outside(paths ...string) []string {
	return slices.DeleteFunc(paths, func(path string) bool { return f.problem("", path) != "" })
}

func (f serviceFolders) installFolder() string {
	if f.home != "" && len(f.outside(filepath.Join(f.home, ".local", "bin"))) > 0 {
		return "~/.local/bin/looptender"
	}
	if other := f.outside("/usr/local/bin", "/opt/looptender/bin"); len(other) > 0 {
		return filepath.Join(other[0], "looptender")
	}
	return ""
}

func (f serviceFolders) checkPrograms(p *servicePathProblems) {
	flagged := func() (name, dir, text string) {
		for _, name := range f.programs {
			if dir, text := f.programProblem(name, p.kept); text != "" {
				return name, dir, text
			}
		}
		return "", "", ""
	}
	for _, name := range f.programs {
		if _, text := f.programProblem(name, p.kept); text != "" {
			p.programs = append(p.programs, text)
		}
	}
	moved := map[string]bool{}
	for name, dir, text := flagged(); text != ""; name, dir, text = flagged() {
		rest := slices.DeleteFunc(slices.Clone(p.kept), func(d string) bool { return d == dir })
		if _, elsewhere := f.programProblem(name, rest); elsewhere == "" && findOnPath(name, rest) && !moved[dir] {
			moved[dir] = true
			rest = append(rest, dir)
		}
		p.kept = rest
	}
}

func (f serviceFolders) programProblem(name string, dirs []string) (dir, text string) {
	for _, dir := range dirs {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); err != nil {
			continue
		}
		for _, location := range pathLocations(path) {
			if folder, held := f.holding(location); held {
				return dir, fmt.Sprintf("the program %s is the link %q, which leads into %s", name, path, folder)
			}
		}
		if _, err := exec.LookPath(path); err == nil {
			return "", ""
		}
	}
	return "", ""
}

func findOnPath(name string, dirs []string) bool {
	return slices.ContainsFunc(dirs, func(dir string) bool {
		_, err := exec.LookPath(filepath.Join(dir, name))
		return err == nil
	})
}

type configuredProgram struct {
	key       string
	path      string
	arguments []string
}

func servicePrograms(cfg *config.Config) []string {
	names := []string{"git", "gh", "bb", "node", "python3"}
	for _, p := range configuredPrograms(cfg) {
		if !strings.ContainsAny(p.path, `/\`) && !slices.Contains(names, p.path) {
			names = append(names, p.path)
		}
	}
	return names
}

func configuredPrograms(cfg *config.Config) []configuredProgram {
	var out []configuredProgram
	where := func(key string) string { return "loop." + key }
	add := func(key string, command ...string) {
		if len(command) > 0 && command[0] != "" {
			out = append(out, configuredProgram{where(key), command[0], command[1:]})
		}
	}
	argv := func(key string, a config.Argv) {
		var command []string
		for _, arg := range a {
			command = append(command, arg.Parts...)
		}
		add(key, command...)
	}
	route := func(a config.Agent) {
		switch {
		case a.BB != nil:
			add("bb.cli", a.BB.CLI)
		case a.Claude != nil:
			add("claude.cli", a.Claude.CLI)
		case a.Codex != nil:
			add("codex.cli", a.Codex.CLI)
		case a.Cursor != nil:
			add("cursor.cli", a.Cursor.CLI)
		case a.Antigravity != nil:
			add("antigravity.cli", a.Antigravity.CLI)
		case a.Sessionpipe != nil:
			add("sessionpipe.cli", a.Sessionpipe.CLI)
		case a.ACP != nil:
			add("acp.command", a.ACP.Command...)
		case a.Process != nil:
			add("process.status_command", a.Process.StatusCommand...)
			add("process.resume_command", a.Process.ResumeCommand...)
			add("process.stop_command", a.Process.StopCommand...)
		case a.Custom != nil:
			d := a.Custom.Definition
			argv("custom.definition.start", d.Start)
			argv("custom.definition.resume", d.Resume)
			if d.Probe != nil {
				argv("custom.definition.probe.argv", d.Probe.Argv)
			}
			if d.Limits != nil {
				argv("custom.definition.limits.argv", d.Limits.Argv)
			}
		}
	}
	route(cfg.Loop.Agent)
	add("probe.cli", cfg.Loop.Probe.CLI)
	add("probe.command", cfg.Loop.Probe.Command...)
	add("network.command", cfg.Loop.Network.Command...)
	if y := cfg.Loop.Yield; y != nil {
		add("yield.busy_command", y.BusyCommand...)
	}
	if r := cfg.Loop.Report; r != nil && r.BBPush != nil {
		add("report.bb_push.cli", r.BBPush.CLI)
	}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			where = func(key string) string { return key + " of route " + c.ID }
			route(c.Agent)
			add("probe.cli", c.Probe.CLI)
			add("probe.command", c.Probe.Command...)
			if name := c.ProbeCLI(); !strings.ContainsAny(name, `/\`) {
				add("probe.cli", name)
			}
		}
	}
	for _, r := range cfg.Loop.LaneRoutes {
		where = func(key string) string { return key + " of lane route " + r.ID }
		route(r.Agent)
	}
	return out
}

func (f serviceFolders) argumentWarnings(cfg *config.Config) []string {
	var out []string
	for _, c := range f.configured {
		for _, argument := range c.arguments {
			path := absoluteFrom(filepath.Dir(cfg.Path()), argument)
			if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
				continue
			}
			if text := f.problem("the file", path); text != "" {
				out = append(out, text+" (an argument of "+c.key+")")
			}
		}
	}
	return out
}

func (f serviceFolders) warnArguments(e env, command string, cfg *config.Config) {
	for _, w := range f.argumentWarnings(cfg) {
		e.errf("%s: warning: %s. %s", command, w, serviceArgumentFix)
	}
}

func (f serviceFolders) checkConfigured(p *servicePathProblems) {
	keys := map[string][]string{}
	var paths []string
	for _, c := range f.configured {
		if !filepath.IsAbs(c.path) {
			continue
		}
		if len(keys[c.path]) == 0 {
			paths = append(paths, c.path)
		}
		if !slices.Contains(keys[c.path], c.key) {
			keys[c.path] = append(keys[c.path], c.key)
		}
	}
	for _, path := range paths {
		text := f.problem("the configured program", path)
		if text == "" {
			continue
		}
		name, key := filepath.Base(path), strings.Join(keys[path], ", ")
		p.configured = append(p.configured, text+" ("+key+")")
		if f.unwritten {
			continue
		}
		if other := f.cleanProgram(name, p.kept); other != "" {
			p.settings = append(p.settings, fmt.Sprintf("Set %s to %q.", key, other))
		} else {
			p.settings = append(p.settings, fmt.Sprintf("Put %s in a folder the loop's agent does not write, and set %s to its path there.", name, key))
		}
	}
}

func (f serviceFolders) cleanProgram(name string, dirs []string) string {
	for _, dir := range dirs {
		path := filepath.Join(dir, name)
		if _, err := exec.LookPath(path); err == nil && f.problem("", path) == "" {
			return path
		}
	}
	return ""
}

func (p servicePathProblems) set() string {
	if len(p.settings) == 0 {
		return ""
	}
	return "In the loop's configuration: " + strings.Join(p.settings, " ") + " "
}

func initProgramWarning(cfg *config.Config) string {
	p := agentWritableFolders(cfg).check(os.Getenv("PATH"), "")
	return strings.Join(p.configured, "; ")
}

func initProgramProblem(cfg *config.Config, project string, args []string) string {
	folders := newServiceFolders()
	folders.configured = configuredPrograms(cfg)
	folders.add(project, "the loop's project")
	p := folders.check(os.Getenv("PATH"), "")
	if len(p.configured) == 0 {
		return ""
	}
	for _, c := range folders.configured {
		if filepath.IsAbs(c.path) {
			folders.programs = append(folders.programs, filepath.Base(c.path))
		}
	}
	p = folders.check(os.Getenv("PATH"), "")
	text := strings.Join(p.configured, "; ") + ". "
	if !p.changesPath() || len(p.kept) == 0 {
		return text + strings.Join(p.settings, " ")
	}
	if len(p.missing) > 0 {
		text += "The PATH below no longer finds " + strings.Join(p.missing, ", ") + "; install what this loop uses of these outside those folders first. "
	}
	command := "PATH=" + shellQuote(strings.Join(p.kept, string(filepath.ListSeparator))) + " " + shellQuote(keepgoingExecutable()) + " init"
	for _, a := range args {
		command += " " + shellQuote(a)
	}
	return text + servicePathFix + ": " + command
}

func doctorConfiguredPrograms(r *doctorReport, cfg *config.Config) {
	folders := agentWritableFolders(cfg)
	if w := folders.argumentWarnings(cfg); len(w) > 0 {
		r.add("config.arguments", "warning", "A configured command is given a file this loop's agent may write: "+strings.Join(w, "; ")+".", serviceArgumentFix)
	}
	p := folders.check(os.Getenv("PATH"), "")
	if len(p.configured) > 0 {
		r.add("config.programs", "warning", "The configuration names a program this loop's agent may write: "+strings.Join(p.configured, "; ")+".", strings.TrimSpace(p.set()))
	}
}

const (
	serviceNoProject    = "This loop's configuration names no project folder, so PATH could not be checked against it."
	serviceNoProjectFix = "Add the project to the configuration, as loop.progress.repositories: [/path/to/project], then check again."
)

type servicePathRefusal struct {
	SchemaVersion int    `json:"schemaVersion"`
	Outcome       string `json:"outcome"`
	Reason        string `json:"reason"`
	Installed     bool   `json:"installed,omitempty"`
	Message       string `json:"message"`
}

func refuseServicePath(e env, p servicePathProblems, config string, installed bool, args []string, asJSON bool) int {
	install := append([]string{"service", "install"}, withoutJSONFlag(args)...)
	message := "service install refused, nothing changed: " + p.text(install...)
	if installed {
		message = "service install refused, nothing changed: this loop's service is installed already and was kept, and these could not be used for a new one: " + p.found() + ". " + p.replaceService([]string{"service", "remove", "-c", config}, install)
	}
	e.errf("%s", message)
	if asJSON {
		_ = json.NewEncoder(e.stdout).Encode(servicePathRefusal{SchemaVersion: 1, Outcome: "refused", Reason: servicePathReason, Installed: installed, Message: message})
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
	folders := agentWritableFolders(cfg)
	folders.configured = nil
	p := folders.check(plan.SearchPath, plan.Executable)
	if !p.any() && !folders.project {
		r.add(id, "warning", serviceNoProject+" The installed service has no relative PATH entry and none in another folder configured for this loop's agent.", serviceNoProjectFix)
		return
	}
	if !p.any() {
		r.add(id, "ok", "The installed service's PATH and executable are outside the folders configured for this loop's agent.", "")
		return
	}
	fix := p.replaceService([]string{"service", "remove", "-c", plan.Config}, []string{"service", "install", "-c", plan.Config})
	r.add(id, "warning", "The installed service records a location this loop's agent may write, or a relative one: "+p.found()+".", fix)
}
