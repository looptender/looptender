package winbatch

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

const recordVariable = "WINBATCH_RECORD"

func TestMain(m *testing.M) {
	if path := os.Getenv(recordVariable); path != "" {
		raw, err := json.Marshal(os.Args[1:])
		if err != nil || os.WriteFile(path, raw, 0o600) != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func runBatch(t *testing.T, body string, env []string, args ...string) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "a, b & c")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "run.cmd")
	if err := os.WriteFile(script, []byte("@echo off\r\n"+body+"\r\nexit /b 9\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, args...)
	cmd.Dir, cmd.Env = dir, append(os.Environ(), env...)
	Quote(cmd)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 9 {
		t.Errorf("%q: %v, want exit 9", args, err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%q ran a second command: %v", args, entries)
	}
	return string(out)
}

func TestAnArgumentArrivesExactlyAndRunsNothing(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("WINBATCH_HELPER", self)
	t.Setenv("EVIL", `"&echo x>second&"`)
	for _, arg := range []string{
		"a&b", "a|b", "a>b", "a<b", "a^b", "a^^b", "a(b)", "a,b;c=d", "",
		"a&echo x>second", "a&&echo x>second", "a|echo x>second", "a||echo x>second", "a>second", "(echo x>second)", "a^&echo x>second",
		`a"&echo x>second&"`, `a" & echo x>second & "b`, `"&echo x>second`, `a\"&echo x>second`, `a\\"&echo x>second&rem "`, `""&echo x>second&""`,
		"%EVIL%", "%%EVIL%%", "%EVIL:~0%", "%EVIL", "100%", "%", "%%", "%1 %*", "!EVIL!", "^%EVIL^%", `"%EVIL%`, `"%EVIL%"`,
		`{"name":"a & b","list":["c|d"],"text":"say \"100%\" & go"}`, `key="value"`, `key="two words"`, `"`, `""`, `"""`, `a "b`,
		`C:\a b\`, `C:\a\`, `\`, `\\`, `\"`, `\\"`, `a\\\"b c\`, "a\tb", "é & ü",
	} {
		args := []string{"first", arg, "last & word"}
		record := filepath.Join(t.TempDir(), "record")
		out := runBatch(t, "set "+recordVariable+"=%RECORD%\r\n\"%WINBATCH_HELPER%\" %*", []string{"RECORD=" + record}, args...)
		raw, _ := os.ReadFile(record)
		var got []string
		if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, args) || out != "" {
			t.Errorf("a program given %q received %q, %v, output %q", args, got, err, out)
		}
		echoed := strings.TrimSuffix(runBatch(t, "echo(%*", nil, args...), "\r\n")
		for _, older := range []bool{false, true} {
			if arg != "é & ü" && !reflect.DeepEqual(splitArguments(echoed, older), args) {
				t.Errorf("a batch file given %q echoed %s", args, echoed)
			}
		}
	}
}

func TestABatchFileIsFoundAsGoFindsIt(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{"tool", "tool.cmd"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("@exit /b 9\r\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+";"+os.Getenv("PATH"))
	for name, cmd := range map[string]*exec.Cmd{
		"on PATH":                     exec.Command("tool", "a&b"),
		"a path without an extension": exec.Command(filepath.Join(dir, "tool"), "a&b"),
		"a path in the folder":        {Path: `.\tool.cmd`, Args: []string{"tool", "a&b"}, Dir: dir},
	} {
		if Quote(cmd); cmd.SysProcAttr == nil {
			t.Errorf("%s: not seen as a batch file: %v", name, cmd.Err)
			continue
		}
		var exit *exec.ExitError
		if err := cmd.Run(); !errors.As(err, &exit) || exit.ExitCode() != 9 {
			t.Errorf("%s: %v, want exit 9", name, err)
		}
	}
	missing := exec.Command(filepath.Join(dir, "missing"))
	if Quote(missing); missing.SysProcAttr != nil || missing.Run() == nil || missing.ProcessState != nil {
		t.Errorf("a missing program was started: %+v", missing)
	}
}

func TestALongLineRunsOrIsRefused(t *testing.T) {
	script := filepath.Join(t.TempDir(), "run.cmd")
	if err := os.WriteFile(script, []byte("@exit /b 9\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	ran, refused := 0, 0
	for n := 7600; n <= 8300; n += 20 {
		cmd := exec.Command(script, strings.Repeat("a", n))
		if Quote(cmd); cmd.Err != nil {
			if err := cmd.Run(); !errors.Is(err, ErrUnsafe) || cmd.ProcessState != nil {
				t.Fatal(err)
			}
			refused++
			continue
		}
		ran++
		if _ = cmd.Run(); cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 9 {
			t.Errorf("%d characters: %v, want exit 9 or a refusal", n, cmd.ProcessState)
		}
	}
	if ran == 0 || refused == 0 {
		t.Fatalf("ran %d, refused %d", ran, refused)
	}
}

func TestARefusalStartsNothingAndKeepsAnEarlierError(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "run.cmd")
	if err := os.WriteFile(script, []byte("@echo x>\"%~dp0second\"\r\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script, "fictional\nsecret")
	Quote(cmd)
	if err := cmd.Run(); !errors.Is(err, ErrUnsafe) || strings.Contains(err.Error(), "secret") {
		t.Errorf("err = %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("it ran: %v", entries)
	}
	earlier := errors.New("fictional earlier error")
	cmd = exec.Command(script, "a\nb")
	cmd.Err = earlier
	if Quote(cmd); cmd.Err != earlier {
		t.Errorf("the earlier error was replaced by %v", cmd.Err)
	}
}
