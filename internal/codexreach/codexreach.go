package codexreach

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/pathlinks"
	"github.com/looptender/looptender/internal/snapshot"
)

var SharedTemporaryFolder = "/tmp"

type Set struct {
	roots     []string
	temporary []string
	assumed   []string
	threads   bool
	Unset     bool
}

func Of(agents ...config.Agent) Set {
	var s Set
	for _, a := range agents {
		if a.Codex == nil {
			continue
		}
		sandbox := Arguments(a.Codex.ExtraArgs, a.Codex.Sandbox)
		if !sandbox.MayBeWorkspace {
			continue
		}
		s.Unset = s.Unset || sandbox.Widest == ""
		s.temporary = append(s.temporary, TemporaryFolders(a.Codex.Env)...)
		s.add(a.Codex.Workdir)
		for _, dir := range slices.Concat(sandbox.Folders, a.Codex.WritableRoots, a.Codex.AddDirs) {
			if !filepath.IsAbs(dir) {
				dir = filepath.Join(a.Codex.Workdir, dir)
			}
			s.add(dir)
		}
	}
	return s
}

func Routes(cfg *config.Config) []config.Agent {
	agents := []config.Agent{cfg.Loop.Agent}
	if cfg.FallbackSet != nil {
		for _, c := range cfg.FallbackSet.Candidates {
			if !c.Disabled {
				agents = append(agents, c.Agent)
			}
		}
	}
	return agents
}

func (s *Set) AddThread(dir string) {
	s.threads = true
	s.add(dir)
}

func TemporaryFolders(env map[string]string) []string {
	if runtime.GOOS != "windows" {
		own, set := env["TMPDIR"]
		if !set {
			own = os.TempDir()
		}
		return []string{own, SharedTemporaryFolder}
	}
	var folders []string
	for _, name := range []string{"TMP", "TEMP"} {
		value := os.Getenv(name)
		for key, own := range env {
			if strings.EqualFold(key, name) {
				value = own
			}
		}
		if value != "" {
			folders = append(folders, value)
		}
	}
	if len(folders) == 0 {
		folders = []string{os.TempDir()}
	}
	return folders
}

func (s Set) WithTemporaryFolders() Set {
	s.roots = slices.Clone(s.roots)
	for _, dir := range s.temporary {
		s.add(dir)
	}
	if s.threads {
		known := len(s.roots)
		for _, dir := range TemporaryFolders(nil) {
			s.add(dir)
		}
		s.assumed = s.roots[known:]
	}
	return s
}

func (s Set) Note(folder string) string {
	if !slices.Contains(s.assumed, folder) {
		return ""
	}
	return ", a temporary folder that Looptender assumes this loop's Codex threads in BB can write"
}

func (s *Set) add(dir string) {
	if !filepath.IsAbs(dir) {
		return
	}
	if dir = canonical(dir); !slices.Contains(s.roots, dir) {
		s.roots = append(s.roots, dir)
	}
}

func (s Set) Empty() bool { return len(s.roots) == 0 }

func (s Set) Holding(path string) (string, bool) {
	if !filepath.IsAbs(path) {
		return "", false
	}
	locations := append(pathlinks.Locations(path), canonical(path))
	for _, root := range s.roots {
		if slices.ContainsFunc(locations, func(at string) bool { return s.writable(root, at) }) {
			return root, true
		}
	}
	return "", false
}

func (s Set) writable(root, path string) bool {
	var protected []string
	for _, r := range s.roots {
		folder := filepath.Join(r, ".git")
		if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink == 0 {
			protected = append(protected, folder)
		}
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		switch {
		case slices.ContainsFunc(protected, func(folder string) bool { return !same(folder, root) && same(dir, folder) }):
			return false
		case same(dir, root):
			return true
		case dir == filepath.Dir(dir):
			return false
		}
	}
}

func same(a, b string) bool {
	if a == b {
		return true
	}
	x, err1 := snapshot.Lstat(a)
	y, err2 := snapshot.Lstat(b)
	return err1 == nil && err2 == nil && os.SameFile(x, y)
}

func canonical(path string) string {
	path = filepath.Clean(path)
	for dir, rest := path, ""; ; dir, rest = filepath.Dir(dir), filepath.Join(filepath.Base(dir), rest) {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		if dir == filepath.Dir(dir) {
			return path
		}
	}
}

type Exposure struct {
	Path     string
	Root     string
	Settings bool
	Unset    bool
}

func (e *Exposure) Error() string { return e.Found() + ". " + e.Fix() }

const assumed = " (codex.sandbox is not set, so Looptender assumes workspace-write; set it to read-only if that is what the agent has)"

func (e *Exposure) Found() string {
	note := ""
	if e.Unset {
		note = assumed
	}
	if e.Settings {
		return fmt.Sprintf("the loop's Codex agent can write a Git settings file this repository uses, %q: it is inside %q, a folder its sandbox can write%s", e.Path, e.Root, note)
	}
	return fmt.Sprintf("the loop's Codex agent can write this repository's Git folder, %q: it is inside %q, a folder its sandbox can write, and Codex protects a Git folder only at the top of such a folder%s", e.Path, e.Root, note)
}

func (e *Exposure) Fix() string {
	if e.Settings {
		return "Keep the settings file outside the folders the agent can write"
	}
	return "Make the repository itself the writable folder (codex.workdir or codex.writable_roots), or keep it outside the folders the agent can write"
}

type Reader func(args ...string) (string, error)

var errGitFolder = errors.New("the repository's Git folder or settings could not be read, so whether the loop's Codex agent can write them is unknown")

func (s Set) Repository(dir string, read Reader) error {
	if s.Empty() {
		return nil
	}
	var folders []string
	for _, which := range []string{"--git-dir", "--git-common-dir"} {
		out, err := read("rev-parse", "--path-format=absolute", which)
		out = strings.TrimRight(out, "\r\n")
		if err != nil || !filepath.IsAbs(filepath.FromSlash(out)) {
			return errGitFolder
		}
		folders = append(folders, filepath.FromSlash(out))
	}
	if top, err := read("rev-parse", "--show-toplevel"); err == nil && strings.TrimSpace(top) != "" {
		folders = append([]string{filepath.Join(filepath.FromSlash(strings.TrimRight(top, "\r\n")), ".git")}, folders...)
	}
	for _, folder := range folders {
		if root, ok := s.Holding(folder); ok {
			return &Exposure{Path: folder, Root: root, Unset: s.Unset}
		}
	}
	listing, err := read("config", "--list", "--show-origin", "-z")
	if err != nil {
		return errGitFolder
	}
	return s.settings(dir, listing)
}

func (s Set) PersonalSettings(dir string, read Reader) error {
	if s.Empty() {
		return nil
	}
	listing, err := read("config", "--global", "--list", "--show-origin", "-z")
	if err != nil {
		listing = ""
	}
	return s.settings(dir, listing)
}

func (s Set) settings(dir, listing string) error {
	var files []string
	home, _ := os.UserHomeDir()
	if home != "" {
		files = append(files, filepath.Join(home, ".gitconfig"))
	}
	if xdg := os.Getenv("XDG_CONFIG_HOME"); xdg != "" {
		files = append(files, filepath.Join(xdg, "git", "config"))
	} else if home != "" {
		files = append(files, filepath.Join(home, ".config", "git", "config"))
	}
	fields := strings.Split(listing, "\x00")
	for i := 0; i+1 < len(fields); i += 2 {
		from, isFile := strings.CutPrefix(fields[i], "file:")
		if !isFile {
			continue
		}
		file := within(dir, filepath.FromSlash(from))
		files = append(files, file)
		key, value, _ := strings.Cut(fields[i+1], "\n")
		if key != "include.path" && !(strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path")) {
			continue
		}
		if rest, ok := strings.CutPrefix(value, "~/"); ok && home != "" {
			value = filepath.Join(home, rest)
		}
		files = append(files, within(filepath.Dir(file), filepath.FromSlash(value)))
	}
	seen := map[string]bool{}
	for _, file := range files {
		if seen[file] {
			continue
		}
		seen[file] = true
		if root, ok := s.Holding(file); ok {
			return &Exposure{Path: file, Root: root, Settings: true, Unset: s.Unset}
		}
	}
	return nil
}

func within(dir, path string) string {
	if filepath.IsAbs(path) {
		return filepath.Clean(path)
	}
	return filepath.Join(dir, path)
}

type Sandbox struct {
	Folders        []string
	Widest         string
	MayBeWorkspace bool
}

func Arguments(args []string, configured string) Sandbox {
	var folders []string
	modes, bypassed := []string{configured}, false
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
			modes = append(modes, value)
		case "--full-auto", "--approve-for-me":
			modes = append(modes, config.CodexWorkspaceWrite)
		case "--dangerously-bypass-approvals-and-sandbox", "--yolo":
			modes, bypassed = append(modes, name), true
		case "-c", "--config":
			roots, mode := codexSetting(value)
			folders, modes = append(folders, roots...), append(modes, mode)
		}
	}
	widest := ""
	for _, mode := range modes {
		if width(mode) > width(widest) {
			widest = mode
		}
	}
	return Sandbox{Folders: folders, Widest: widest, MayBeWorkspace: !bypassed && (widest == "" || slices.Contains(modes, config.CodexWorkspaceWrite))}
}

func width(mode string) int {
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
