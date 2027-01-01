package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

const smolvmInsideExamples = "../../examples/smolvm-inside"

const smolvmStandIn = `#!/bin/sh
log=$STANDIN_DIR/calls
case "$1 $2" in
"--error-format json")
  echo status >>"$log"
  if [ "$STANDIN_STATE" = absent ]; then
    echo '{"error":{"code":"NOT_FOUND","message":"no such machine"}}' >&2
    exit 1
  fi
  printf '{\n  "name": "example-machine",\n  "state": "%s"\n}\n' "$STANDIN_STATE"
  ;;
"machine exec")
  shift 2
  input=no
  if [ "$1" = -i ]; then
    input=yes
    shift
  fi
  machine=$2
  shift 6
  step=$1
  shift
  echo "$machine $step $*" >>"$log"
  if [ "$input" = yes ]; then
    cat >"$STANDIN_DIR/$step.stdin"
  fi
  if [ "$step" = "$STANDIN_FAIL" ]; then
    exit 1
  fi
  if [ "$step" = verify ]; then
    echo v0.6.0
  fi
  ;;
*)
  echo "unexpected $*" >>"$log"
  exit 64
  ;;
esac
`

type smolvmPrepareRun struct {
	output string
	code   int
	calls  []string
	dir    string
}

func runSmolvmPrepare(t *testing.T, state, failStep string, args ...string) smolvmPrepareRun {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("prepare.sh needs a POSIX shell")
	}
	bin, dir := t.TempDir(), t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "smolvm"), []byte(smolvmStandIn), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("sh", append([]string{filepath.Join(smolvmInsideExamples, "prepare.sh")}, args...)...)
	cmd.Env = []string{
		"PATH=" + bin + ":/usr/bin:/bin",
		"STANDIN_DIR=" + dir,
		"STANDIN_STATE=" + state,
		"STANDIN_FAIL=" + failStep,
	}
	out, err := cmd.CombinedOutput()
	run := smolvmPrepareRun{output: string(out), dir: dir}
	if err != nil {
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("prepare.sh: %v: %s", err, out)
		}
		run.code = exit.ExitCode()
	}
	if calls, err := os.ReadFile(filepath.Join(dir, "calls")); err == nil {
		run.calls = strings.Split(strings.TrimSpace(string(calls)), "\n")
	}
	return run
}

func exampleBinary(t *testing.T) (string, []byte) {
	t.Helper()
	content := []byte("fictional looptender build\n")
	path := filepath.Join(t.TempDir(), "looptender")
	if err := os.WriteFile(path, content, 0o700); err != nil {
		t.Fatal(err)
	}
	return path, content
}

func TestSmolvmPrepareInstallsInOrder(t *testing.T) {
	binary, content := exampleBinary(t)
	run := runSmolvmPrepare(t, "running", "", "example-machine", binary)
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.output)
	}
	sum := sha256.Sum256(content)
	want := []string{
		"status",
		"example-machine packages example-machine looptender",
		"example-machine binary /usr/local/bin/looptender",
		"example-machine verify /usr/local/bin/looptender " + hex.EncodeToString(sum[:]),
		"example-machine as-user /usr/local/bin/as-user",
		"example-machine machine-init /usr/local/sbin/machine-init",
		"example-machine set-up-loop /usr/local/bin/set-up-loop",
		"example-machine helpers ",
		"example-machine linger looptender",
	}
	if strings.Join(run.calls, "\n") != strings.Join(want, "\n") {
		t.Fatalf("calls:\n%s\nwant:\n%s", strings.Join(run.calls, "\n"), strings.Join(want, "\n"))
	}
	for step, source := range map[string]string{
		"binary":       binary,
		"as-user":      filepath.Join(smolvmInsideExamples, "as-user.sh"),
		"machine-init": filepath.Join(smolvmInsideExamples, "machine-init.sh"),
		"set-up-loop":  filepath.Join(smolvmInsideExamples, "set-up-loop.sh"),
	} {
		sent, err := os.ReadFile(filepath.Join(run.dir, step+".stdin"))
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(source)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(sent, original) {
			t.Errorf("%s: the machine was sent %d bytes that differ from %s", step, len(sent), source)
		}
	}
	for _, text := range []string{"v0.6.0", "Machine example-machine is ready", "as looptender", "as-user looptender version"} {
		if !strings.Contains(run.output, text) {
			t.Errorf("output lacks %q: %s", text, run.output)
		}
	}
}

func TestSmolvmPrepareNamesTheChosenUser(t *testing.T) {
	binary, _ := exampleBinary(t)
	run := runSmolvmPrepare(t, "running", "", "example-machine", binary, "example_user")
	if run.code != 0 {
		t.Fatalf("exit %d: %s", run.code, run.output)
	}
	if len(run.calls) != 9 || run.calls[1] != "example-machine packages example-machine example_user" ||
		run.calls[8] != "example-machine linger example_user" {
		t.Fatalf("calls: %q", run.calls)
	}
}

func TestSmolvmPrepareRefusesBeforeTouchingTheMachine(t *testing.T) {
	binary, _ := exampleBinary(t)
	missing := filepath.Join(t.TempDir(), "absent")
	for _, tc := range []struct {
		name, state string
		args        []string
		code        int
		calls       int
		message     string
	}{
		{"no arguments", "running", nil, 2, 0, "usage: prepare.sh MACHINE LOOPTENDER_BINARY [USER]"},
		{"too many arguments", "running", []string{"example-machine", binary, "example_user", "extra"}, 2, 0, "usage:"},
		{"root", "running", []string{"example-machine", binary, "root"}, 1, 0, "unprivileged account name"},
		{"user with a space", "running", []string{"example-machine", binary, "example user"}, 1, 0, "unprivileged account name"},
		{"user starting with a digit", "running", []string{"example-machine", binary, "1example"}, 1, 0, "unprivileged account name"},
		{"no binary", "running", []string{"example-machine", missing}, 1, 0, "no readable Looptender binary"},
		{"stopped machine", "stopped", []string{"example-machine", binary}, 1, 1, "machine example-machine is stopped; start it first"},
		{"paused machine", "paused", []string{"example-machine", binary}, 1, 1, "machine example-machine is paused; start it first"},
		{"no machine", "absent", []string{"example-machine", binary}, 1, 1, "create and start it first"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runSmolvmPrepare(t, tc.state, "", tc.args...)
			if run.code != tc.code {
				t.Errorf("exit %d, want %d: %s", run.code, tc.code, run.output)
			}
			if len(run.calls) != tc.calls {
				t.Errorf("smolvm was called %d times, want %d: %q", len(run.calls), tc.calls, run.calls)
			}
			if !strings.Contains(run.output, tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, run.output)
			}
			if strings.Contains(run.output, "is ready") {
				t.Errorf("a refused run reported a ready machine: %s", run.output)
			}
		})
	}
}

func TestSmolvmPrepareStopsAtTheFirstFailedStep(t *testing.T) {
	binary, _ := exampleBinary(t)
	for _, tc := range []struct {
		step    string
		calls   int
		message string
	}{
		{"packages", 2, "could not install packages or add the user"},
		{"binary", 3, "could not copy the binary"},
		{"verify", 4, "the binary was not installed"},
		{"machine-init", 6, "could not copy machine-init"},
		{"set-up-loop", 7, "could not copy set-up-loop"},
		{"helpers", 8, "could not install the helpers"},
		{"linger", 9, "systemd or the user manager is not ready"},
	} {
		t.Run(tc.step, func(t *testing.T) {
			run := runSmolvmPrepare(t, "running", tc.step, "example-machine", binary)
			if run.code != 1 {
				t.Errorf("exit %d, want 1: %s", run.code, run.output)
			}
			if len(run.calls) != tc.calls {
				t.Errorf("smolvm was called %d times, want %d: %q", len(run.calls), tc.calls, run.calls)
			}
			if !strings.Contains(run.output, tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, run.output)
			}
			if strings.Contains(run.output, "is ready") {
				t.Errorf("a failed run reported a ready machine: %s", run.output)
			}
		})
	}
}

func TestSmolvmAsUserEntersTheUserSession(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("as-user.sh runs in a Linux machine")
	}
	published, err := os.ReadFile(filepath.Join(smolvmInsideExamples, "as-user.sh"))
	if err != nil {
		t.Fatal(err)
	}
	const record = "/etc/looptender-machine/user"
	if strings.Count(string(published), record) != 1 {
		t.Fatal("the published as-user.sh must read the user record exactly once")
	}
	for _, tc := range []struct {
		name, user, manager string
		args                []string
		code                int
		want                string
	}{
		{
			"a command", "example_user", "exit 0", []string{"looptender", "status", "-c", "example loop.yaml"}, 0,
			"-t 41 -m -p setpriv --reuid 1001 --regid 1002 --init-groups env -i HOME=/home/example_user " +
				"USER=example_user LOGNAME=example_user TERM=dumb PATH=/usr/local/bin:/usr/bin:/bin " +
				"XDG_RUNTIME_DIR=/run/user/1001 DBUS_SESSION_BUS_ADDRESS=unix:path=/run/user/1001/bus " +
				"sh -c cd \"$HOME\" && exec \"$@\" as-user looptender status -c example loop.yaml",
		},
		{"no command", "example_user", "exit 0", nil, 0, "exec \"$@\" as-user sh"},
		{"no systemd", "example_user", "exit 1", []string{"looptender", "version"}, 1, "systemd is not running in this machine"},
		{"not prepared", "", "exit 0", []string{"looptender", "version"}, 1, "this machine was not prepared"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			work, bin := t.TempDir(), t.TempDir()
			userFile := filepath.Join(work, "user")
			if tc.user != "" {
				if err := os.WriteFile(userFile, []byte(tc.user+"\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			script := filepath.Join(work, "as-user.sh")
			for path, text := range map[string]string{
				script:                         strings.Replace(string(published), record, userFile, 1),
				filepath.Join(bin, "pgrep"):    "#!/bin/sh\necho 41\n" + tc.manager + "\n",
				filepath.Join(bin, "id"):       "#!/bin/sh\nif [ \"$1\" = -u ]; then echo 1001; else echo 1002; fi\n",
				filepath.Join(bin, "getent"):   "#!/bin/sh\necho \"$2:x:1001:1002::/home/$2:/bin/sh\"\n",
				filepath.Join(bin, "nsenter"):  "#!/bin/sh\necho \"$*\"\n",
				filepath.Join(bin, "setpriv"):  "#!/bin/sh\nexit 64\n",
				filepath.Join(bin, "hostname"): "#!/bin/sh\nexit 64\n",
			} {
				if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", append([]string{script}, tc.args...)...)
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				exit, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatalf("as-user.sh: %v: %s", err, out)
				}
				code = exit.ExitCode()
			}
			if code != tc.code {
				t.Errorf("exit %d, want %d: %s", code, tc.code, out)
			}
			if !strings.Contains(string(out), tc.want) {
				t.Errorf("got %q, want it to contain %q", strings.TrimSpace(string(out)), tc.want)
			}
		})
	}
}

func TestSmolvmMachineInitPowersSystemdOffWhenTheMachineStops(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("machine-init.sh sends a Linux real-time signal")
	}
	work, bin := t.TempDir(), t.TempDir()
	manager := exec.Command("sleep", "60")
	if err := manager.Start(); err != nil {
		t.Fatal(err)
	}
	managerDone := make(chan error, 1)
	go func() { managerDone <- manager.Wait() }()
	t.Cleanup(func() { manager.Process.Kill() })
	pid := strconv.Itoa(manager.Process.Pid)
	started := filepath.Join(work, "unshare")
	for path, text := range map[string]string{
		filepath.Join(bin, "pgrep"):   "#!/bin/sh\necho " + pid + "\n",
		filepath.Join(bin, "unshare"): "#!/bin/sh\necho \"$*\" >" + started + "\nwhile kill -0 " + pid + " 2>/dev/null; do sleep 0.1; done\n",
	} {
		if err := os.WriteFile(path, []byte(text), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	machineInit := exec.Command("sh", filepath.Join(smolvmInsideExamples, "machine-init.sh"))
	machineInit.Env = []string{"PATH=" + bin + ":/usr/bin:/bin"}
	if err := machineInit.Start(); err != nil {
		t.Fatal(err)
	}
	initDone := make(chan error, 1)
	go func() { initDone <- machineInit.Wait() }()
	t.Cleanup(func() { machineInit.Process.Kill() })
	deadline := time.Now().Add(10 * time.Second)
	for {
		if args, err := os.ReadFile(started); err == nil && len(args) > 0 {
			if got := strings.TrimSpace(string(args)); got != "--pid --fork --mount-proc /lib/systemd/systemd" {
				t.Fatalf("unshare was given %q", got)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("machine-init.sh did not start systemd")
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-initDone:
		t.Fatalf("machine-init.sh ended while systemd ran: %v", err)
	case <-time.After(300 * time.Millisecond):
	}
	if err := machineInit.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-managerDone:
		exit, ok := err.(*exec.ExitError)
		if !ok {
			t.Fatalf("systemd's stand-in ended with %v", err)
		}
		status, ok := exit.Sys().(syscall.WaitStatus)
		if !ok || !status.Signaled() || int(status.Signal()) != 38 {
			t.Fatalf("systemd's stand-in ended with %v, want signal 38 (SIGRTMIN+4, power off)", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("systemd's stand-in was not told to power off")
	}
	select {
	case <-initDone:
	case <-time.After(10 * time.Second):
		t.Fatal("machine-init.sh did not end after systemd did")
	}
}

const looptenderStandIn = `#!/bin/sh
echo "$*" >>"$HOME/calls"
if [ "$1" = init ] && [ "$STANDIN_INIT" != none ]; then
  mkdir -p "$HOME/.config/looptender/loops/example-loop"
  printf '%s\n' "$STANDIN_CONFIG" >"$HOME/.config/looptender/loops/example-loop/looptender.yaml"
  chmod "$STANDIN_MODE" "$HOME/.config/looptender/loops/example-loop/looptender.yaml"
fi
case "$1 $2" in
"$STANDIN_FAIL "* | "$STANDIN_FAIL")
  exit 1
  ;;
esac
`

func TestSmolvmSetUpLoop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("set-up-loop.sh needs a POSIX shell")
	}
	const written = "version: 1\nloop:\n    adapter: claude\n    prompt_file: prompt.md"
	const configPath = ".config/looptender/loops/example-loop/looptender.yaml"
	initCall := "init --non-interactive --name example-loop --agent claude --task Continue the example task."
	all := []string{initCall, "doctor -c CONFIG", "enable -c CONFIG", "service install -c CONFIG", "service status -c CONFIG"}
	for _, tc := range []struct {
		name, check, config, fail string
		existing                  bool
		code                      int
		calls                     []string
		wantConfig, message       string
	}{
		{
			name: "an address", check: "https://api.example.com/", config: written, calls: all,
			wantConfig: "version: 1\nloop:\n    network:\n        url: https://api.example.com/\n    adapter: claude\n    prompt_file: prompt.md\n",
			message:    "Loop example-loop is set up.",
		},
		{
			name: "the check off", check: "off", config: written, calls: all,
			wantConfig: "version: 1\nloop:\n    network:\n        check: \"off\"\n    adapter: claude\n    prompt_file: prompt.md\n",
			message:    "Loop example-loop is set up.",
		},
		{
			name: "the default check", check: "default", config: written, calls: all,
			wantConfig: written + "\n", message: "Loop example-loop is set up.",
		},
		{
			name: "two space indentation", check: "https://api.example.com/", config: "loop:\n  adapter: claude", calls: all,
			wantConfig: "loop:\n  network:\n    url: https://api.example.com/\n  adapter: claude\n",
			message:    "Loop example-loop is set up.",
		},
		{
			name: "a network setting already there", check: "off", config: "loop:\n    network:\n        check: \"on\"",
			code: 1, calls: []string{initCall}, wantConfig: "loop:\n    network:\n        check: \"on\"\n",
			message: "already has a network setting",
		},
		{
			name: "no loop section", check: "off", config: "version: 1", code: 1, calls: []string{initCall},
			wantConfig: "version: 1\n", message: "found no loop: section",
		},
		{
			name: "an existing loop", check: "off", config: written, existing: true, code: 1,
			wantConfig: "kept\n", message: "already has a configuration",
		},
		{name: "init fails", check: "off", config: written, fail: "init", code: 1, calls: []string{initCall}, message: "init did not create the loop"},
		{name: "init writes nothing", check: "off", config: "none", code: 1, calls: []string{initCall}, message: "init wrote no configuration"},
		{
			name: "doctor fails", check: "off", config: written, fail: "doctor", code: 1, calls: all[:2],
			message: "the loop is not enabled",
		},
		{
			name: "enable fails", check: "off", config: written, fail: "enable", code: 1, calls: all[:3],
			message: "no service was installed",
		},
		{
			name: "service install fails", check: "off", config: written, fail: "service install", code: 1, calls: all[:4],
			message: "service install failed",
		},
		{name: "a plain http address", check: "http://example.com/", code: 1, message: "CHECK must be an https:// address"},
		{name: "an address with a space", check: "https://example.com/ x", code: 1, message: "CHECK has a character"},
		{name: "an address with a quote", check: "https://example.com/\"", code: 1, message: "CHECK has a character"},
		{name: "an address with a line break", check: "https://example.com/\nname: other", code: 1, message: "CHECK has a character"},
		{name: "an empty address", check: "https://", code: 1, message: "CHECK must be an https:// address"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, bin := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "looptender"), []byte(looptenderStandIn), 0o700); err != nil {
				t.Fatal(err)
			}
			config := filepath.Join(home, configPath)
			if tc.existing {
				if err := os.MkdirAll(filepath.Dir(config), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(config, []byte("kept\n"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command("sh", filepath.Join(smolvmInsideExamples, "set-up-loop.sh"),
				"example-loop", tc.check, "--agent", "claude", "--task", "Continue the example task.")
			cmd.Env = []string{
				"PATH=" + bin + ":/usr/bin:/bin",
				"HOME=" + home,
				"STANDIN_CONFIG=" + tc.config,
				"STANDIN_INIT=" + tc.config,
				"STANDIN_FAIL=" + tc.fail,
				"STANDIN_MODE=600",
			}
			out, err := cmd.CombinedOutput()
			code := 0
			if err != nil {
				exit, ok := err.(*exec.ExitError)
				if !ok {
					t.Fatalf("set-up-loop.sh: %v: %s", err, out)
				}
				code = exit.ExitCode()
			}
			if code != tc.code {
				t.Errorf("exit %d, want %d: %s", code, tc.code, out)
			}
			if !strings.Contains(string(out), tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, out)
			}
			if tc.code != 0 && strings.Contains(string(out), "is set up") {
				t.Errorf("a failed run reported a loop that is set up: %s", out)
			}
			var calls []string
			if recorded, err := os.ReadFile(filepath.Join(home, "calls")); err == nil {
				calls = strings.Split(strings.TrimSpace(string(recorded)), "\n")
			}
			var want []string
			for _, call := range tc.calls {
				want = append(want, strings.Replace(call, "CONFIG", config, 1))
			}
			if strings.Join(calls, "\n") != strings.Join(want, "\n") {
				t.Errorf("looptender was called with:\n%s\nwant:\n%s", strings.Join(calls, "\n"), strings.Join(want, "\n"))
			}
			got, err := os.ReadFile(config)
			if tc.wantConfig == "" {
				if err == nil && tc.fail == "" {
					t.Errorf("a configuration was written: %s", got)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != tc.wantConfig {
				t.Errorf("configuration:\n%s\nwant:\n%s", got, tc.wantConfig)
			}
			if tc.existing {
				return
			}
			info, err := os.Stat(config)
			if err != nil {
				t.Fatal(err)
			}
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Errorf("the configuration has mode %o after the run; init wrote it with 600", mode)
			}
		})
	}
}

func TestSmolvmSetUpLoopRefusesBadArguments(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("set-up-loop.sh needs a POSIX shell")
	}
	for _, tc := range []struct {
		name    string
		args    []string
		code    int
		message string
	}{
		{"no arguments", nil, 2, "usage: set-up-loop LOOP CHECK [init arguments]"},
		{"no check", []string{"example-loop"}, 2, "usage:"},
		{"a name with a slash", []string{"../example", "off"}, 1, "LOOP must be a plain loop name"},
		{"a name starting with a dash", []string{"-example", "off"}, 1, "LOOP must be a plain loop name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			home, bin := t.TempDir(), t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "looptender"), []byte(looptenderStandIn), 0o700); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("sh", append([]string{filepath.Join(smolvmInsideExamples, "set-up-loop.sh")}, tc.args...)...)
			cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin", "HOME=" + home}
			out, err := cmd.CombinedOutput()
			exit, ok := err.(*exec.ExitError)
			if !ok || exit.ExitCode() != tc.code {
				t.Errorf("got %v, want exit %d: %s", err, tc.code, out)
			}
			if !strings.Contains(string(out), tc.message) {
				t.Errorf("output lacks %q: %s", tc.message, out)
			}
			if _, err := os.Stat(filepath.Join(home, "calls")); err == nil {
				t.Error("looptender was called")
			}
		})
	}
}
