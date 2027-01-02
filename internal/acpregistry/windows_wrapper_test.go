package acpregistry

import "testing"

func TestShellAndPackageWrappersAreRefusedWithAnyWindowsExtension(t *testing.T) {
	for _, cmd := range []string{"npx", "npx.exe", "npx.cmd", "NPX.CMD", "./uvx.bat", `.\powershell.com`, "pipx.Cmd"} {
		if got, err := validateBinaryCommand("example", cmd); err == nil {
			t.Errorf("%q accepted as %q", cmd, got)
		}
	}
	for _, cmd := range []string{"example-agent.cmd", "npx-agent.bat", "example.sh"} {
		if _, err := validateBinaryCommand("example", cmd); err != nil {
			t.Errorf("%q: %v", cmd, err)
		}
	}
}
