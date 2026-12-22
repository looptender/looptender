package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

const (
	initRoleTask        = "task"
	initRoleCoordinator = "coordinator"

	coordinatorClaudePermission = "acceptEdits"
	coordinatorBriefsDir        = "briefs"

	toolchainsFromFlag    = "flag"
	toolchainsFromProject = "project_root"
)

type initToolchain struct {
	Name     string
	Marker   string
	Required string
	Optional []string
}

var initToolchains = []initToolchain{
	{Name: "go", Marker: "go.mod", Required: "go", Optional: []string{"gofmt"}},
	{Name: "node", Marker: "package.json", Required: "node", Optional: []string{"npm", "npx"}},
	{Name: "cargo", Marker: "Cargo.toml", Required: "cargo", Optional: []string{"rustc"}},
	{Name: "python", Marker: "pyproject.toml", Required: "python3", Optional: []string{"uv"}},
}

var coordinatorEfforts = map[string][]string{
	"claude": {"low", "medium", "high", "xhigh", "max"},
	"codex":  {"minimal", "low", "medium", "high", "xhigh"},
}

type initProfileCommand struct {
	Name string `json:"name"`
	Path string `json:"path"`
}

type initCoordinatorProfile struct {
	Adapter         string               `json:"adapter"`
	Workdir         string               `json:"workdir"`
	Model           string               `json:"model,omitempty"`
	Effort          string               `json:"effort,omitempty"`
	PermissionMode  string               `json:"permissionMode,omitempty"`
	Sandbox         string               `json:"sandbox,omitempty"`
	NetworkAccess   bool                 `json:"networkAccess"`
	Toolchains      []string             `json:"toolchains"`
	ToolchainSource string               `json:"toolchainSource"`
	Commands        []initProfileCommand `json:"commands"`
	AllowedTools    []string             `json:"allowedTools,omitempty"`
	LaneHandoff     []string             `json:"laneHandoff,omitempty"`
	LanesOwnFolders bool                 `json:"lanesOwnFoldersOnly"`
	WritableDirs    []string             `json:"writableDirs"`
	Path            []string             `json:"path"`
	PathTools       []initProfileCommand `json:"pathTools,omitempty"`
	Notes           []string             `json:"notes,omitempty"`
}

var errCoordinatorProfileNotPerson = errors.New("--role coordinator is a person's step: it is refused from an agent session (a BB thread identity, a loop supervisor marker, or on macOS and Linux an agent among the parent processes)")

var coordinatorProfileByPerson = coordinatorProfilePersonCheck

func coordinatorProfilePersonCheck() bool {
	return coordinatorProfilePersonCheckFor(runtime.GOOS)
}

func coordinatorProfilePersonCheckFor(goos string) bool {
	switch goos {
	case "darwin", "linux":
		return reviewLevelByPerson()
	}
	return enrollByPerson()
}

func initRoleName(o initOptions) string {
	if o.role == "" {
		return initRoleTask
	}
	return o.role
}

func initRoleAdmission(o initOptions, visited map[string]bool) error {
	if visited["path-tool"] && o.role != initRoleCoordinator {
		return errors.New("--path-tool applies only with --role coordinator")
	}
	switch o.role {
	case "", initRoleTask:
		if visited["toolchain"] || visited["effort"] {
			return errors.New("--toolchain and --effort apply only with --role coordinator")
		}
		return nil
	case initRoleCoordinator:
	default:
		return errors.New("--role is task or coordinator")
	}
	if o.agent == "bb" {
		if visited["path-tool"] {
			return errors.New("--path-tool applies only to a headless coordinator (--agent claude or codex); with --agent bb, looptender does not set the session's PATH")
		}
		if visited["toolchain"] || visited["effort"] {
			return errors.New("--toolchain and --effort apply only to a headless coordinator (--agent claude or codex); with --agent bb, --role coordinator records the role and name only")
		}
		return nil
	}
	if !coordinatorProfileByPerson() {
		return errCoordinatorProfileNotPerson
	}
	if o.agent != "" && o.agent != "claude" && o.agent != "codex" {
		return fmt.Errorf("--role coordinator needs a headless --agent claude or codex; %s is not supported, because the coordinator profile sets a headless route's permissions, commands and writable folders", o.agent)
	}
	if len(o.fallbacks) > 0 {
		return errors.New("--role coordinator and --fallback exclude each other: the coordinator profile covers the first route only; add fallbacks after reviewing the profile")
	}
	for _, name := range o.toolchains {
		if name == "none" {
			if len(o.toolchains) > 1 {
				return errors.New("--toolchain none cannot be combined with other toolchains")
			}
			continue
		}
		if initToolchainNamed(name) == nil {
			return fmt.Errorf("--toolchain %q is not one of go, node, cargo, python or none; --path-tool puts another tool's folder on the coordinator's PATH", name)
		}
	}
	if o.effort != "" && o.agent != "" && !slices.Contains(coordinatorEfforts[o.agent], o.effort) {
		return fmt.Errorf("--effort %q is not a %s effort; choose one of %s", o.effort, o.agent, strings.Join(coordinatorEfforts[o.agent], ", "))
	}
	return nil
}

func initToolchainNamed(name string) *initToolchain {
	for i := range initToolchains {
		if initToolchains[i].Name == name {
			return &initToolchains[i]
		}
	}
	return nil
}

func detectInitToolchains(project string) []string {
	var names []string
	for _, t := range initToolchains {
		if info, err := os.Stat(filepath.Join(project, t.Marker)); err == nil && info.Mode().IsRegular() {
			names = append(names, t.Name)
		}
	}
	return names
}

type coordinatorResolver struct {
	lookPath func(string) (string, error)
	commands []initProfileCommand
	notes    []string
}

func (r *coordinatorResolver) resolve(name string) (string, bool) {
	p, err := r.lookPath(name)
	if err != nil {
		return "", false
	}
	if abs, err := filepath.Abs(p); err == nil {
		p = abs
	}
	r.commands = append(r.commands, initProfileCommand{Name: name, Path: p})
	return p, true
}

func (r *coordinatorResolver) resolvePathTool(tool string) (initProfileCommand, error) {
	if tool == "" || (strings.ContainsAny(tool, `/\`) && !filepath.IsAbs(tool)) {
		return initProfileCommand{}, fmt.Errorf("--path-tool %q is not a command name or an absolute path", tool)
	}
	p, err := r.lookPath(tool)
	if err != nil {
		return initProfileCommand{}, fmt.Errorf("--path-tool %q: no such program on PATH or at that path", tool)
	}
	if p, err = filepath.Abs(p); err != nil {
		return initProfileCommand{}, fmt.Errorf("--path-tool %q: %w", tool, err)
	}
	if strings.ContainsRune(filepath.Dir(p), os.PathListSeparator) {
		return initProfileCommand{}, fmt.Errorf("--path-tool %q: its folder %s contains %q, which separates folders in PATH", tool, filepath.Dir(p), os.PathListSeparator)
	}
	return initProfileCommand{Name: filepath.Base(p), Path: p}, nil
}

func (p *initCoordinatorProfile) addPathTools(tools []initProfileCommand) {
	for _, t := range tools {
		if !slices.Contains(p.PathTools, t) {
			p.PathTools = append(p.PathTools, t)
		}
		if dir := filepath.Dir(t.Path); !slices.Contains(p.Path, dir) {
			p.Path = append(p.Path, dir)
		}
	}
	for _, t := range p.PathTools {
		for _, dir := range p.Path {
			if dir == filepath.Dir(t.Path) {
				break
			}
			if info, err := os.Stat(filepath.Join(dir, t.Name)); err == nil && info.Mode().IsRegular() {
				p.Notes = append(p.Notes, fmt.Sprintf("%s is also in %s, which comes earlier on PATH, so the bare name runs that one, not %s", t.Name, dir, t.Path))
				break
			}
		}
	}
}

func applyInitCoordinatorProfile(o *initOptions, files map[string][]byte, cfg *config.Config, lookPath func(string) (string, error)) (*config.Config, error) {
	if o.role != initRoleCoordinator {
		return cfg, nil
	}
	if err := initRoleAdmission(*o, map[string]bool{}); err != nil {
		return nil, err
	}
	if o.agent == "bb" {
		return cfg, nil
	}
	a := cfg.Loop.Agent
	p := &initCoordinatorProfile{Adapter: a.Adapter, Effort: o.effort, Toolchains: []string{}, WritableDirs: []string{}, Path: []string{}, ToolchainSource: toolchainsFromProject}
	r := &coordinatorResolver{lookPath: lookPath}
	looptender := keepgoingExecutable()
	if abs, err := filepath.Abs(looptender); err == nil {
		looptender = abs
	}
	r.commands = append(r.commands, initProfileCommand{Name: "looptender", Path: looptender})
	if _, ok := r.resolve("git"); !ok {
		return nil, errors.New("--role coordinator: git not found on PATH")
	}
	if _, ok := r.resolve("gh"); !ok {
		r.notes = append(r.notes, "gh not found on PATH, so it is left out; install it and run init again to allow it")
	}
	chosen := detectInitToolchains(o.project)
	if o.toolchainsGiven {
		chosen, p.ToolchainSource = nil, toolchainsFromFlag
		for _, name := range o.toolchains {
			if name != "none" && !slices.Contains(chosen, name) {
				chosen = append(chosen, name)
			}
		}
	}
	for _, name := range chosen {
		t := initToolchainNamed(name)
		if _, ok := r.resolve(t.Required); !ok {
			if o.toolchainsGiven {
				return nil, fmt.Errorf("--toolchain %s: %s not found on PATH", t.Name, t.Required)
			}
			r.notes = append(r.notes, fmt.Sprintf("%s was chosen from %s, but %s is not on PATH, so it is left out", t.Name, t.Marker, t.Required))
			continue
		}
		for _, opt := range t.Optional {
			r.resolve(opt)
		}
		p.Toolchains = append(p.Toolchains, t.Name)
	}
	p.Commands, p.Notes = r.commands, r.notes
	var pathTools []initProfileCommand
	for _, name := range o.pathTools {
		tool, err := r.resolvePathTool(name)
		if err != nil {
			return nil, err
		}
		pathTools = append(pathTools, tool)
	}
	if o.memory != nil {
		return nil, errors.New("--role coordinator cannot be combined with a WORK memory binding (--memory-work, or one carried over by --succeeds; decline that with --no-memory)")
	}
	if o.memoryDir != nil {
		if err := realDirectory(o.memoryDir.Path); err != nil {
			return nil, fmt.Errorf("--role coordinator: the project memory directory %v", err)
		}
		p.WritableDirs = append(p.WritableDirs, o.memoryDir.Path)
	}
	p.WritableDirs = append(p.WritableDirs, filepath.Join(o.directory, coordinatorBriefsDir))
	var cli string
	switch {
	case a.Claude != nil:
		cli, p.Workdir, p.Model = a.Claude.CLI, a.Claude.Workdir, a.Claude.Model
	case a.Codex != nil:
		cli, p.Workdir, p.Model = a.Codex.CLI, a.Codex.Workdir, a.Codex.Model
	default:
		return nil, errors.New("--role coordinator needs a headless --agent claude or codex")
	}
	p.Path = coordinatorPath(looptender, cli, p.Commands)
	p.addPathTools(pathTools)
	pathValue := strings.Join(p.Path, string(os.PathListSeparator))
	switch {
	case a.Claude != nil:
		c := *a.Claude
		p.PermissionMode = coordinatorClaudePermission
		named := []struct{ what, path string }{{"the project", p.Workdir}, {"the state folder", cfg.Loop.StateDir}}
		for _, d := range p.WritableDirs {
			named = append(named, struct{ what, path string }{"the writable folder", d})
		}
		for _, cmd := range p.Commands {
			named = append(named, struct{ what, path string }{cmd.Name, cmd.Path})
		}
		for _, n := range named {
			if problem := nativelane.ClaudeRulePathProblem(n.path, runtime.GOOS); problem != "" {
				return nil, fmt.Errorf("--role coordinator: %s at %s %s; move it to a path without them", n.what, n.path, problem)
			}
		}
		for _, cmd := range p.Commands {
			for _, v := range []string{cmd.Name, cmd.Path} {
				rule := "Bash(" + v + ":*)"
				if !slices.Contains(p.AllowedTools, rule) {
					p.AllowedTools = append(p.AllowedTools, rule)
				}
			}
		}
		p.LaneHandoff = nativelane.ClaudeHandoffRules(nativelane.ClaudeAllLanesOutPattern(cfg.Loop.StateDir))
		c.PermissionMode, c.Effort = coordinatorClaudePermission, o.effort
		c.ExtraArgs = append(append([]string(nil), c.ExtraArgs...), "--allowedTools", strings.Join(append(append([]string(nil), p.AllowedTools...), p.LaneHandoff...), ","))
		for _, d := range p.WritableDirs {
			c.ExtraArgs = append(c.ExtraArgs, "--add-dir", d)
		}
		c.Env = withEnv(c.Env, "PATH", pathValue)
		o.configLoop["claude"] = &c
	case a.Codex != nil:
		c := *a.Codex
		for _, d := range p.WritableDirs {
			if problem := config.CodexWritableRootProblem(d); problem != "" {
				return nil, fmt.Errorf("--role coordinator: writable folder %q %s", d, problem)
			}
		}
		p.Sandbox, p.NetworkAccess = config.CodexWorkspaceWrite, true
		c.Sandbox, c.NetworkAccess, c.WritableRoots = config.CodexWorkspaceWrite, true, append([]string(nil), p.WritableDirs...)
		if o.effort != "" {
			c.ExtraArgs = append(append([]string(nil), c.ExtraArgs...), "-c", "model_reasoning_effort="+strconv.Quote(o.effort))
		}
		c.Env = withEnv(c.Env, "PATH", pathValue)
		o.configLoop["codex"] = &c
	}
	o.configLoop["lanes_own_folders_only"] = true
	p.LanesOwnFolders = true
	next, err := finishInitConfig(o, files)
	if err != nil {
		return nil, err
	}
	o.coordinator = p
	return next, nil
}

func realDirectory(p string) error {
	info, err := os.Lstat(p)
	switch {
	case err != nil:
		return fmt.Errorf("%s cannot be checked: %w", p, err)
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%s is a symbolic link; name the real directory", p)
	case !info.IsDir():
		return fmt.Errorf("%s is not a directory", p)
	}
	return nil
}

func createCoordinatorBriefs(setupDir string) (string, error) {
	p := filepath.Join(setupDir, coordinatorBriefsDir)
	if err := os.Mkdir(p, 0o700); err != nil {
		return "", fmt.Errorf("the briefs folder %s could not be created: %w", p, err)
	}
	return p, checkCoordinatorBriefs(p, setupDir)
}

func checkCoordinatorBriefs(p, setupDir string) error {
	if filepath.Dir(p) != setupDir {
		return fmt.Errorf("the briefs folder %s is not directly inside the setup directory %s", p, setupDir)
	}
	if err := realDirectory(p); err != nil {
		return fmt.Errorf("the briefs folder %v", err)
	}
	info, err := os.Lstat(p)
	if err != nil {
		return err
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		return fmt.Errorf("the briefs folder %s has mode %04o, not 0700", p, info.Mode().Perm())
	}
	return nil
}

func coordinatorPath(looptender, cli string, commands []initProfileCommand) []string {
	var dirs []string
	add := func(d string) {
		if d != "" && d != "." && !slices.Contains(dirs, d) {
			dirs = append(dirs, d)
		}
	}
	add(filepath.Dir(looptender))
	if cli != "" {
		add(filepath.Dir(cli))
	}
	for _, c := range commands {
		add(filepath.Dir(c.Path))
	}
	if runtime.GOOS == "windows" {
		if root := os.Getenv("SystemRoot"); root != "" {
			add(filepath.Join(root, "System32"))
		}
		return dirs
	}
	for _, d := range []string{"/usr/bin", "/bin", "/usr/sbin", "/sbin"} {
		add(d)
	}
	return dirs
}

func withEnv(base map[string]string, key, value string) map[string]string {
	env := make(map[string]string, len(base)+1)
	for k, v := range base {
		env[k] = v
	}
	env[key] = value
	return env
}

func printInitCoordinatorProfile(w io.Writer, o initOptions) {
	p := o.coordinator
	if p == nil {
		return
	}
	route := "Claude Code"
	if p.Adapter == "codex" {
		route = "Codex"
	}
	fmt.Fprintf(w, "Role: coordinator. Coordinator profile for the %s route, from a fixed template and the flags given:\n", route)
	fmt.Fprintf(w, "  Working directory: %s\n", p.Workdir)
	if p.Model != "" || p.Effort != "" {
		fmt.Fprintf(w, "  Model: %s; effort: %s\n", orDefault(p.Model, "CLI default"), orDefault(p.Effort, "CLI default"))
	}
	if p.PermissionMode != "" {
		fmt.Fprintf(w, "  Permission mode: %s\n", p.PermissionMode)
	}
	if p.Sandbox != "" {
		fmt.Fprintf(w, "  Sandbox: %s, network on\n", p.Sandbox)
	}
	source := "chosen with --toolchain"
	if p.ToolchainSource == toolchainsFromProject {
		source = "from files in the project root; choose others with --toolchain"
	}
	fmt.Fprintf(w, "  Toolchains: %s (%s)\n", orDefault(strings.Join(p.Toolchains, ", "), "none"), source)
	for _, c := range p.Commands {
		fmt.Fprintf(w, "  Command: %s at %s\n", c.Name, c.Path)
	}
	if len(p.AllowedTools) > 0 {
		fmt.Fprintf(w, "  Allowed commands: %s\n", strings.Join(p.AllowedTools, ", "))
	}
	if len(p.LaneHandoff) > 0 {
		fmt.Fprintf(w, "  Lane handoff: %s\n", strings.Join(p.LaneHandoff, ", "))
	}
	fmt.Fprintf(w, "  Also writable: %s\n", strings.Join(p.WritableDirs, ", "))
	fmt.Fprintf(w, "  PATH: %s\n", strings.Join(p.Path, string(os.PathListSeparator)))
	for _, t := range p.PathTools {
		permission := "setup adds no allow rule for it, so Claude Code can still refuse to run it"
		if p.Adapter == "codex" {
			permission = "the sandbox still governs what it can do"
		}
		fmt.Fprintf(w, "  On PATH only: %s at %s; %s\n", t.Name, t.Path, permission)
	}
	if p.LanesOwnFolders {
		fmt.Fprintln(w, "  Lanes: only their own folders; they do not inherit the folders above (loop.lanes_own_folders_only: true)")
	}
	for _, n := range p.Notes {
		fmt.Fprintf(w, "  Note: %s\n", n)
	}
	if p.Adapter == "codex" {
		fmt.Fprintln(w, "  Codex has no command list: its sandbox governs what runs. The profile adds no permission flag beyond the above, and no mode that skips permission checks.")
	} else {
		fmt.Fprintln(w, "  No other command is allowed by the profile: no permission flag beyond this list, and no mode that skips permission checks.")
	}
}

func orDefault(s, d string) string {
	if s == "" {
		return d
	}
	return s
}

func initRecordCoordinatorBriefs(o initOptions, tell io.Writer) {
	if o.coordinator == nil {
		return
	}
	fmt.Fprintf(tell, "Created the coordinator's briefs folder: %s\n", filepath.Join(o.directory, coordinatorBriefsDir))
}
