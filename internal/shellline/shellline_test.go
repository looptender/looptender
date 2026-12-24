package shellline

import "testing"

func TestTextPerSystem(t *testing.T) {
	raw := func(s string) string { return s }
	for _, tc := range []struct {
		name, posix, windows string
		line                 Line
	}{
		{"command alone", "claude", "claude", Line{Command: "claude"}},
		{"folder", "cd /work && claude", "Set-Location -LiteralPath '/work' -ErrorAction Stop; claude", Line{Dir: "/work", Command: "claude"}},
		{"set", "A=it's x", "& { $was1 = $env:A; try { $env:A = 'it''s'; x } finally { $env:A = $was1 } }", Line{Set: []Var{{"A", "it's"}}, Command: "x"}},
		{"unset and set", "env -u A B=b x", "& { $was1 = $env:A; $was2 = $env:B; try { $env:A = $null; $env:B = 'b'; x } finally { $env:A = $was1; $env:B = $was2 } }", Line{Unset: []string{"A"}, Set: []Var{{"B", "b"}}, Command: "x"}},
	} {
		if got := tc.line.Text("darwin", raw); got != tc.posix {
			t.Errorf("%s on macOS: %s", tc.name, got)
		}
		if got := tc.line.Text("linux", raw); got != tc.posix {
			t.Errorf("%s on Linux: %s", tc.name, got)
		}
		if got := tc.line.Text("windows", raw); got != tc.windows {
			t.Errorf("%s on Windows: %s", tc.name, got)
		}
	}
	if got := Setting("windows", "A", "C:\\a b", raw); got != `$env:A = 'C:\a b'` {
		t.Errorf("setting on Windows: %s", got)
	}
	if got := Setting("linux", "A", "/a", raw); got != "A=/a" {
		t.Errorf("setting on Linux: %s", got)
	}
}

func TestPowerShellQuoting(t *testing.T) {
	for in, want := range map[string]string{"a b": "'a b'", "it's": "'it''s'", "‘a’": "'‘‘a’’'", "$x": "'$x'", "": "''"} {
		if got := QuotePowerShell(in); got != want {
			t.Errorf("%q: %s", in, got)
		}
	}
	if got := PowerShellCommand([]string{`C:\a b\claude.exe`, "--resume", "a.b"}); got != `& 'C:\a b\claude.exe' --resume 'a.b'` {
		t.Error(got)
	}
	if got := PowerShellCommand([]string{"claude", "--resume", "a-1"}); got != "claude --resume a-1" {
		t.Error(got)
	}
}
