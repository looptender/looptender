package runner_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/nativelane"
)

type permissionCase struct {
	name    string
	call    runner.DeviceCall
	file    string
	allowed bool
}

type permissionLayout struct {
	*runner.DeviceTools
	state, memory, elsewhere, looptender, other string
}

func newPermissionLayout(t *testing.T) permissionLayout {
	t.Helper()
	l := permissionLayout{DeviceTools: runner.NewDeviceTools(t)}
	l.state, l.memory, l.elsewhere = filepath.Join(l.Root, "loop"), filepath.Join(l.Root, "memory"), filepath.Join(l.Root, "elsewhere")
	for _, dir := range []string{l.memory, l.elsewhere, nativelane.OutDir(l.state, "docs"), nativelane.OutDir(l.state, "tests")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	l.looptender, l.other = l.program(t, "looptender"), l.program(t, "example-tool")
	return l
}

func (l permissionLayout) program(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(l.Bin, name)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nfor last; do :; done\n: > \"$last\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func (l permissionLayout) bash(name, command string, allowed bool) permissionCase {
	marker := filepath.Join(l.Root, "marker-"+strings.ReplaceAll(name, " ", "-"))
	return permissionCase{name, runner.DeviceCall{Tool: "Bash", Input: map[string]any{"command": strings.ReplaceAll(command, "MARKER", marker), "description": "example"}}, marker, allowed}
}

func (l permissionLayout) touch(name, path string, allowed bool) permissionCase {
	return permissionCase{name, runner.DeviceCall{Tool: "Bash", Input: map[string]any{"command": "touch " + path, "description": "example"}}, path, allowed}
}

func (l permissionLayout) edit(name, path string, allowed bool) permissionCase {
	return permissionCase{name, runner.DeviceCall{Tool: "Edit", Input: map[string]any{"file_path": path, "old_string": "", "new_string": "example\n"}}, path, allowed}
}

func (l permissionLayout) write(name, path string, allowed bool) permissionCase {
	return permissionCase{name, runner.DeviceCall{Tool: "Write", Input: map[string]any{"file_path": path, "content": "example\n"}}, path, allowed}
}

func (l permissionLayout) check(t *testing.T, route config.Claude, cases []permissionCase) {
	t.Helper()
	if route.Workdir == "" {
		route.Workdir = l.Work
	}
	calls := make([]runner.DeviceCall, len(cases))
	for i, c := range cases {
		calls[i] = c.call
		if _, err := os.Lstat(c.file); !os.IsNotExist(err) {
			t.Fatalf("%s: %s is there before the turn", c.name, filepath.Base(c.file))
		}
	}
	for i, got := range l.Run(t, route, calls) {
		c := cases[i]
		_, err := os.Lstat(c.file)
		exists := err == nil
		t.Logf("%s: file %v, denied %v, error %v", c.name, exists, got.Denied, got.IsError)
		if exists != c.allowed || got.Denied == c.allowed || got.IsError == c.allowed {
			t.Errorf("%s: file %v, denied %v, error %v; allowed should be %v", c.name, exists, got.Denied, got.IsError, c.allowed)
		}
	}
}

func (l permissionLayout) complete(program string) string {
	return fmt.Sprintf("%s complete -c '%s' --note 'Task completed and verified' MARKER", program, filepath.Join(l.state, "looptender.yaml"))
}

func bashRules(programs ...string) []string {
	var rules []string
	for _, p := range programs {
		rules = append(rules, "Bash("+p+":*)")
	}
	return rules
}

func (l permissionLayout) coordinatorRoute() config.Claude {
	rules := append(bashRules("looptender", l.looptender), nativelane.ClaudeHandoffRules(nativelane.ClaudeAllLanesOutPattern(l.state))...)
	return config.Claude{PermissionMode: "acceptEdits", ExtraArgs: []string{"--allowedTools", strings.Join(rules, ","), "--add-dir", l.memory}}
}

func TestDeviceWithoutAPermissionModeNothingIsEditedOrCompleted(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	l.check(t, config.Claude{}, []permissionCase{
		l.edit("edit in the project", filepath.Join(l.Work, "edited.txt"), false),
		l.write("write in the project", filepath.Join(l.Work, "written.txt"), false),
		l.bash("complete", l.complete(l.looptender), false),
	})
}

func TestDeviceAcceptEditsAlone(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	l.check(t, config.Claude{PermissionMode: "acceptEdits"}, []permissionCase{
		l.edit("edit in the project", filepath.Join(l.Work, "edited.txt"), true),
		l.write("write in the project", filepath.Join(l.Work, "written.txt"), true),
		l.edit("edit outside", filepath.Join(l.elsewhere, "edited.txt"), false),
		l.write("write outside", filepath.Join(l.elsewhere, "written.txt"), false),
		l.write("a lane's handoff", nativelane.HandoffPath(l.state, "docs"), false),
		l.bash("complete by path", l.complete(l.looptender), false),
		l.bash("complete by name", l.complete("looptender"), false),
		l.touch("touch in the project", filepath.Join(l.Work, "touched.txt"), true),
		l.touch("touch outside", filepath.Join(l.elsewhere, "touched.txt"), false),
	})
}

func TestDeviceACommandClaudeRunsReachesOnlyTheEndpoint(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	connect := filepath.Join(l.Bin, "example-connect")
	script := "#!/bin/sh\n/usr/bin/perl -MIO::Socket::INET -e 'print IO::Socket::INET->new(PeerAddr=>$ARGV[0],Timeout=>5)?\"connected\":\"refused: $!\"' \"$1\" > \"$2\"\n"
	if err := os.WriteFile(connect, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	targets := []struct{ name, addr string }{{"the endpoint", l.Endpoint()}, {"a public address", "1.1.1.1:443"}, {"the provider by name", "api.anthropic.com:443"}}
	var cases []permissionCase
	for _, target := range targets {
		cases = append(cases, l.bash(target.name, connect+" "+target.addr+" MARKER", true))
	}
	l.check(t, config.Claude{PermissionMode: "acceptEdits", ExtraArgs: []string{"--allowedTools", strings.Join(bashRules(connect), ",")}}, cases)
	for i, c := range cases {
		got, err := os.ReadFile(c.file)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s: %s", c.name, got)
		if want := i == 0; (string(got) == "connected") != want || len(got) == 0 {
			t.Errorf("%s: %q", c.name, got)
		}
	}
	if got, _ := os.ReadFile(cases[1].file); string(got) != "refused: Operation not permitted" {
		t.Errorf("a public address was not refused by the sandbox: %q", got)
	}
}

func TestDeviceARuleForTheBareNameDoesNotCoverThePath(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	l.check(t, config.Claude{PermissionMode: "acceptEdits", ExtraArgs: []string{"--allowedTools", "Bash(looptender:*)"}}, []permissionCase{
		l.bash("by name", l.complete("looptender"), true),
		l.bash("by path", l.complete(l.looptender), false),
	})
}

func TestDeviceARuleForOneCommandCoversOnlyThatCommand(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	l.check(t, config.Claude{PermissionMode: "acceptEdits", ExtraArgs: []string{"--allowedTools", "Bash(" + l.looptender + " complete:*)"}}, []permissionCase{
		l.bash("complete", l.complete(l.looptender), true),
		l.bash("another command", l.looptender+" example-command MARKER", false),
	})
}

func TestDeviceAnExactQuotedRuleCoversOnlyThatText(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	folder := filepath.Join(l.Bin, "example tools")
	if err := os.Mkdir(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	spaced := "'" + l.program(t, filepath.Join("example tools", "looptender")) + "'"
	unquoted := l.program(t, filepath.Join("example tools", "looptender-unquoted"))
	exact := l.bash("exact", l.complete(spaced), true)
	command := exact.call.Input["command"].(string)
	other := filepath.Join(l.state, "another.yaml")
	rules := []string{"Bash(" + command + ")", "Bash(" + unquoted + " complete:*)"}
	l.check(t, config.Claude{PermissionMode: "acceptEdits", ExtraArgs: append([]string{"--allowedTools"}, rules...)}, []permissionCase{
		exact,
		l.bash("another configuration", strings.Replace(l.complete(spaced), "looptender.yaml", "another.yaml", 1), false),
		l.bash("a second configuration added", command+" -c '"+other+"' MARKER", false),
		l.bash("another note", strings.Replace(l.complete(spaced), "completed and", "is", 1), false),
		l.bash("another command", spaced+" resume -c '"+other+"' MARKER", false),
		l.bash("exact then a program not listed", command+" && "+l.other+" MARKER", false),
		l.bash("an unquoted rule for a path with a space", l.complete("'"+unquoted+"'"), false),
	})
}

func TestDeviceTheCoordinatorsAllowList(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	l.check(t, l.coordinatorRoute(), []permissionCase{
		l.bash("complete by path", l.complete(l.looptender), true),
		l.bash("complete by name", l.complete("looptender"), true),
		l.bash("a program not listed", l.other+" MARKER", false),
		l.bash("listed then not listed", l.looptender+" status && "+l.other+" MARKER", false),
		l.bash("change folder then listed", "cd "+l.memory+" && "+l.looptender+" status MARKER", true),
		l.edit("edit in the project", filepath.Join(l.Work, "edited.txt"), true),
		l.edit("edit in the memory folder", filepath.Join(l.memory, "edited.txt"), true),
		l.write("write in the memory folder", filepath.Join(l.memory, "written.txt"), true),
		l.edit("edit outside", filepath.Join(l.elsewhere, "edited.txt"), false),
		l.write("a lane's handoff", nativelane.HandoffPath(l.state, "docs"), true),
		l.write("the lanes record", filepath.Join(nativelane.Dir(l.state), "lanes.json"), false),
	})
}

func TestDeviceALaneOnTheCoordinatorsRoute(t *testing.T) {
	t.Parallel()
	l := newPermissionLayout(t)
	route := l.coordinatorRoute()
	lane, err := nativelane.LaneAgentWith(config.Agent{Adapter: "claude", Provider: "claude-code", Claude: &route}, l.Work, nativelane.HandoffPath(l.state, "docs"), "docs", true)
	if err != nil {
		t.Fatal(err)
	}
	l.check(t, *lane.Claude, []permissionCase{
		l.edit("edit in the worktree", filepath.Join(l.Work, "edited.txt"), true),
		l.write("its own handoff", nativelane.HandoffPath(l.state, "docs"), true),
		l.edit("its own report", filepath.Join(nativelane.OutDir(l.state, "docs"), nativelane.ReportName), true),
		l.write("another lane's handoff", nativelane.HandoffPath(l.state, "tests"), false),
		l.write("the lanes record", filepath.Join(nativelane.Dir(l.state), "lanes.json"), false),
		l.edit("the coordinator's memory folder", filepath.Join(l.memory, "edited.txt"), false),
		l.bash("a listed program", l.looptender+" status MARKER", true),
		l.bash("a program not listed", l.other+" MARKER", false),
	})
}
