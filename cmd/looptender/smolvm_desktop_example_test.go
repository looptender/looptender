package main

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const smolvmDesktopExamples = "../../examples/smolvm-desktop"

var smolvmDesktopUnits = []string{"desktop-display.service", "desktop-windows.service", "desktop-view.service"}

type smolvmDesktopRun struct {
	output string
	code   int
	calls  []string
	dir    string
}

func runSmolvmDesktop(t *testing.T, script, state, failStep string, args ...string) smolvmDesktopRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip(script + " needs a POSIX shell")
	}
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "smolvm"), []byte(smolvmStandIn), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(smolvmDesktopExamples, script)}, args...)...)
	cmd.Env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"STANDIN_DIR=" + dir,
		"STANDIN_STATE=" + state,
		"STANDIN_FAIL=" + failStep,
	}
	out, err := cmd.CombinedOutput()
	run := smolvmDesktopRun{output: string(out), dir: dir}
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("%s: %v: %s", script, err, out)
		}
		run.code = exit.ExitCode()
	}
	if calls, err := os.ReadFile(filepath.Join(dir, "calls")); err == nil {
		run.calls = strings.Split(strings.TrimSpace(string(calls)), "\n")
	}
	return run
}

func TestSmolvmDesktopPrepareInstallsInOrder(t *testing.T) {
	run := runSmolvmDesktop(t, "prepare-desktop.sh", "running", "", "example-machine")
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.output)
	}
	want := []string{
		"status",
		"example-machine prepared ",
		"example-machine packages ",
		"example-machine desktop-display.service /etc/systemd/user/desktop-display.service",
		"example-machine desktop-windows.service /etc/systemd/user/desktop-windows.service",
		"example-machine desktop-view.service /etc/systemd/user/desktop-view.service",
		"example-machine session ",
		"example-machine start",
	}
	if strings.Join(run.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(run.calls, "\n"), strings.Join(want, "\n"))
	}
	for _, unit := range smolvmDesktopUnits {
		sent, err := os.ReadFile(filepath.Join(run.dir, unit+".stdin"))
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(filepath.Join(smolvmDesktopExamples, unit))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(sent, original) {
			t.Errorf("%s: the machine was sent %d bytes that differ from the published unit", unit, len(sent))
		}
	}
	for _, text := range []string{
		"Machine example-machine has a desktop on display :1",
		"vnc://127.0.0.1:5901",
		"smolvm machine exec --name example-machine -- as-user cat .config/desktop/view-password",
	} {
		if !strings.Contains(run.output, text) {
			t.Errorf("output lacks %q: %s", text, run.output)
		}
	}
}

func TestSmolvmDesktopPrepareRefusesAndStopsAtTheFirstFailedStep(t *testing.T) {
	for _, tc := range []struct {
		name, state, failStep string
		args                  []string
		code, calls           int
		message               string
	}{
		{"no arguments", "running", "", nil, 2, 0, "usage: prepare-desktop.sh MACHINE"},
		{"too many arguments", "running", "", []string{"example-machine", "extra"}, 2, 0, "usage:"},
		{"stopped machine", "stopped", "", []string{"example-machine"}, 1, 1, "machine example-machine is stopped; start it first"},
		{"no machine", "absent", "", []string{"example-machine"}, 1, 1, "create and start it first"},
		{"machine not prepared", "running", "prepared", []string{"example-machine"}, 1, 2, "run examples/smolvm-inside/prepare.sh first"},
		{"packages", "running", "packages", []string{"example-machine"}, 1, 3, "could not install the desktop packages"},
		{"a unit", "running", "desktop-windows.service", []string{"example-machine"}, 1, 5, "could not copy desktop-windows.service"},
		{"session", "running", "session", []string{"example-machine"}, 1, 7, "could not write the viewing password or the display setting"},
		{"start", "running", "start", []string{"example-machine"}, 1, 8, "the desktop services did not start"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmolvmDesktop(t, "prepare-desktop.sh", tc.state, tc.failStep, tc.args...)
			if run.code != tc.code {
				t.Errorf("exit %d, want %d: %s", run.code, tc.code, run.output)
			}
			if len(run.calls) != tc.calls {
				t.Errorf("smolvm was called %d times, want %d: %q", len(run.calls), tc.calls, run.calls)
			}
			if !strings.Contains(run.output, tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, run.output)
			}
			if strings.Contains(run.output, "has a desktop") {
				t.Errorf("a refused run reported a desktop: %s", run.output)
			}
		})
	}
}

func TestSmolvmDesktopUnitsKeepTheViewReadOnlyAndTheDisplayLocal(t *testing.T) {
	for unit, wants := range map[string][]string{
		"desktop-display.service": {"Xvfb :1 ", "-nolisten tcp", "WantedBy=default.target"},
		"desktop-windows.service": {"Environment=DISPLAY=:1", "After=desktop-display.service", "WantedBy=default.target"},
		"desktop-view.service": {
			"-display :1 ", "-rfbport 5901 ", "-rfbauth %h/.config/desktop/view-password.vnc", " -viewonly ",
			"After=desktop-display.service", "WantedBy=default.target",
		},
	} {
		text, err := os.ReadFile(filepath.Join(smolvmDesktopExamples, unit))
		if err != nil {
			t.Fatal(err)
		}
		for _, want := range wants {
			if !strings.Contains(string(text), want) {
				t.Errorf("%s lacks %q", unit, want)
			}
		}
		if strings.Contains(string(text), "-nopw") {
			t.Errorf("%s shares the screen without a password", unit)
		}
	}
}

func TestSmolvmDesktopRecordCopiesTheRecordingOut(t *testing.T) {
	output := filepath.Join(t.TempDir(), "example.mp4")
	run := runSmolvmDesktop(t, "record.sh", "running", "", "example-machine", "12", output)
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.output)
	}
	want := []string{"example-machine record 12", "example-machine copy"}
	if strings.Join(run.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls: %q, want %q", run.calls, want)
	}
	if _, err := os.Stat(output); err != nil {
		t.Errorf("no recording was written: %v", err)
	}
	if !strings.Contains(run.output, "Recorded 12 seconds of machine example-machine to "+output) {
		t.Errorf("output: %s", run.output)
	}
}

func TestSmolvmDesktopRecordRefusesAndLeavesNoFileBehind(t *testing.T) {
	existing := filepath.Join(t.TempDir(), "existing.mp4")
	if err := os.WriteFile(existing, []byte("an earlier recording\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fresh := filepath.Join(t.TempDir(), "example.mp4")
	for _, tc := range []struct {
		name, failStep string
		args           []string
		code, calls    int
		message        string
	}{
		{"no arguments", "", nil, 2, 0, "usage: record.sh MACHINE SECONDS OUTPUT.mp4"},
		{"seconds not a number", "", []string{"example-machine", "ten", fresh}, 1, 0, "SECONDS must be a whole number from 1 to 3600"},
		{"zero seconds", "", []string{"example-machine", "0", fresh}, 1, 0, "SECONDS must be a whole number from 1 to 3600"},
		{"too long", "", []string{"example-machine", "3601", fresh}, 1, 0, "SECONDS must be a whole number from 1 to 3600"},
		{"output exists", "", []string{"example-machine", "12", existing}, 1, 0, "exists; choose another file"},
		{"recording fails", "record", []string{"example-machine", "12", fresh}, 1, 1, "run prepare-desktop.sh first"},
		{"copy fails", "copy", []string{"example-machine", "12", fresh}, 1, 2, "could not copy the recording out of the machine"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmolvmDesktop(t, "record.sh", "running", tc.failStep, tc.args...)
			if run.code != tc.code {
				t.Errorf("exit %d, want %d: %s", run.code, tc.code, run.output)
			}
			if len(run.calls) != tc.calls {
				t.Errorf("smolvm was called %d times, want %d: %q", len(run.calls), tc.calls, run.calls)
			}
			if !strings.Contains(run.output, tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, run.output)
			}
			if _, err := os.Stat(fresh); err == nil {
				t.Errorf("a refused or failed run left %s behind", fresh)
			}
			if kept, err := os.ReadFile(existing); err != nil || string(kept) != "an earlier recording\n" {
				t.Errorf("the earlier recording was changed: %q, %v", kept, err)
			}
		})
	}
}

func TestSmolvmDesktopDemoDrivesTheDesktopOnce(t *testing.T) {
	run := runSmolvmDesktop(t, "demo.sh", "running", "", "example-machine")
	if run.code != 0 || len(run.calls) != 1 || run.calls[0] != "example-machine demo" {
		t.Fatalf("exit %d, calls %q: %s", run.code, run.calls, run.output)
	}
	if !strings.Contains(run.output, "opened and closed a terminal and a browser window in machine example-machine") {
		t.Errorf("output: %s", run.output)
	}
	failed := runSmolvmDesktop(t, "demo.sh", "running", "demo", "example-machine")
	if failed.code != 1 || !strings.Contains(failed.output, "run prepare-desktop.sh first") ||
		strings.Contains(failed.output, "opened and closed") {
		t.Errorf("a failed demo: exit %d: %s", failed.code, failed.output)
	}
	usage := runSmolvmDesktop(t, "demo.sh", "running", "")
	if usage.code != 2 || len(usage.calls) != 0 || !strings.Contains(usage.output, "usage: demo.sh MACHINE") {
		t.Errorf("no arguments: exit %d, calls %q: %s", usage.code, usage.calls, usage.output)
	}
}
