package nativelane

import "testing"

func TestClaudeCommandPathProblem(t *testing.T) {
	for _, c := range []struct {
		path, goos string
		ok         bool
	}{
		{"/opt/example/bin/looptender", "darwin", true},
		{"/opt/example tools/looptender", "linux", true},
		{"/opt/example\ttools/looptender", "linux", false},
		{"/opt/example's/looptender", "darwin", false},
		{"/opt/example (1)/looptender", "darwin", false},
		{"/opt/example*/looptender", "darwin", false},
		{"/opt/example,tools/looptender", "darwin", false},
		{`C:\example tools\looptender.exe`, "windows", false},
	} {
		if got := ClaudeCommandPathProblem(c.path, c.goos); (got == "") != c.ok {
			t.Errorf("%q on %s: %q", c.path, c.goos, got)
		}
	}
}
