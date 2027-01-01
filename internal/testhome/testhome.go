package testhome

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/envvar"
)

const (
	folderName = "home-a-test-must-replace-before-writing"
	markerEnv  = "LOOPTENDER_TEST_ISOLATED_HOME"
)

var Programs = []string{"claude", "codex", "cursor-agent", "agent", "grok", "agy", "gemini", "sessionpipe", "bb"}

var cleared = []string{
	"XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME",
	"CLAUDE_CONFIG_DIR", "CODEX_HOME", "GROK_HOME",
	"BB_CLI", "BB_DATA_DIR", "BB_SERVER_URL", "BB_THREAD_STORAGE", "SESSIONPIPE_STATE",
}

var toolchain = []string{"GOENV", "GOCACHE", "GOPATH", "GOMODCACHE"}

type original struct {
	value string
	set   bool
}

var device = map[string]original{}

type Guard struct {
	root     string
	home     string
	runs     string
	shared   string
	folders  []string
	gitReads string
}

func Main(m *testing.M) {
	g := Isolate()
	os.Exit(g.Finish(m.Run()))
}

func Isolate() *Guard {
	if parent := os.Getenv(markerEnv); parent != "" {
		return &Guard{shared: parent}
	}
	root, err := os.MkdirTemp("", "looptender-test-home-")
	if err != nil {
		panic(err)
	}
	g := &Guard{root: root, shared: root, home: filepath.Join(root, folderName), runs: filepath.Join(root, "programs.log")}
	if err := os.Mkdir(g.home, 0o700); err != nil {
		panic(err)
	}
	keepToolchain()
	for _, name := range cleared {
		replace(name, "")
	}
	for _, v := range envvar.Set {
		replace(v.Name(), "")
		replace(v.Legacy(), "")
	}
	replace("HOME", g.home)
	if runtime.GOOS == "windows" {
		for _, name := range []string{"USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
			replace(name, g.home)
		}
	} else {
		replace("PATH", g.programs()+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	replace(markerEnv, root)
	g.allowGitReads()
	if err := os.Chmod(g.home, 0o500); err != nil {
		panic(err)
	}
	return g
}

func (g *Guard) DefaultHome() string { return g.Shared(folderName) }

func (g *Guard) Shared(name string) string { return filepath.Join(g.shared, name) }

func (g *Guard) allowGitReads() {
	state := g.home
	switch runtime.GOOS {
	case "darwin":
		state = filepath.Join(g.home, "Library", "Application Support")
	case "windows":
	default:
		state = filepath.Join(g.home, ".local", "state")
	}
	g.gitReads = filepath.Join(state, "looptender", "git-reads")
	if err := os.MkdirAll(g.gitReads, 0o700); err != nil {
		panic(err)
	}
	for dir := filepath.Dir(g.gitReads); dir != g.home; dir = filepath.Dir(dir) {
		if err := os.Chmod(dir, 0o500); err != nil {
			panic(err)
		}
	}
}

func (g *Guard) openFolders() {
	for dir := filepath.Dir(g.gitReads); dir != g.home; dir = filepath.Dir(dir) {
		_ = os.Chmod(dir, 0o700)
	}
	_ = os.Chmod(g.home, 0o700)
}

func (g *Guard) Folder(prefix string) string {
	dir, err := os.MkdirTemp(g.shared, prefix)
	if err != nil {
		panic(err)
	}
	g.folders = append(g.folders, dir)
	return dir
}

func (g *Guard) Finish(code int) int {
	for _, dir := range g.folders {
		_ = os.RemoveAll(dir)
	}
	if g.root == "" {
		return code
	}
	if left := g.written(); len(left) > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: a test wrote to the default home folder instead of a folder of its own:\n%s\n", strings.Join(left, "\n"))
		code = failed(code)
	}
	if ran, _ := os.ReadFile(g.runs); len(ran) > 0 {
		fmt.Fprintf(os.Stderr, "FAIL: a test ran an agent CLI found on PATH instead of a stand-in:\n%s", ran)
		code = failed(code)
	}
	g.openFolders()
	_ = os.RemoveAll(g.root)
	return code
}

func UseDevice(t testing.TB) {
	t.Helper()
	for name, was := range device {
		t.Setenv(name, was.value)
		if !was.set {
			_ = os.Unsetenv(name)
		}
	}
}

func failed(code int) int {
	if code == 0 {
		return 1
	}
	return code
}

func replace(name, value string) {
	if _, seen := device[name]; !seen {
		was, set := os.LookupEnv(name)
		device[name] = original{was, set}
	}
	if value == "" {
		_ = os.Unsetenv(name)
		return
	}
	if err := os.Setenv(name, value); err != nil {
		panic(err)
	}
}

func keepToolchain() {
	missing := false
	for _, name := range toolchain {
		missing = missing || os.Getenv(name) == ""
	}
	if !missing {
		return
	}
	out, err := exec.Command("go", append([]string{"env", "-json"}, toolchain...)...).Output()
	if err != nil {
		return
	}
	values := map[string]string{}
	if json.Unmarshal(out, &values) != nil {
		return
	}
	for _, name := range toolchain {
		if os.Getenv(name) == "" && values[name] != "" {
			replace(name, values[name])
		}
	}
}

func (g *Guard) programs() string {
	dir := filepath.Join(g.root, "programs")
	if err := os.Mkdir(dir, 0o700); err != nil {
		panic(err)
	}
	for _, name := range Programs {
		script := "#!/bin/sh\nprintf '%s %s\\n' \"" + name + "\" \"$*\" >> '" + g.runs + "'\n" +
			"echo 'test guard: no test may run the " + name + " found on PATH; install a stand-in' >&2\nexit 127\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			panic(err)
		}
	}
	return dir
}

func (g *Guard) written() []string {
	var left []string
	tools := ""
	if config, err := os.UserConfigDir(); err == nil {
		tools = filepath.Join(config, "go")
	}
	_ = filepath.WalkDir(g.home, func(path string, d fs.DirEntry, err error) error {
		if err != nil || path == g.home {
			return nil
		}
		if path == tools && d.IsDir() {
			return filepath.SkipDir
		}
		if path == g.gitReads {
			return filepath.SkipDir
		}
		rel, _ := filepath.Rel(g.home, path)
		if !d.IsDir() || empty(path) {
			left = append(left, "~/"+filepath.ToSlash(rel))
		}
		return nil
	})
	sort.Strings(left)
	return left
}

func empty(dir string) bool {
	entries, err := os.ReadDir(dir)
	return err == nil && len(entries) == 0
}
