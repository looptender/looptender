package winbatch

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestAScriptRunsWhateverItsFolderIsCalled(t *testing.T) {
	names, sh := []string{"script.sh"}, "#!/bin/sh\necho \"ran [$1] [$2]\"\nexit 9\n"
	if runtime.GOOS == "windows" {
		names, sh = []string{"script.bat", "script.CMD"}, "@echo off\r\necho ran [%~1] [%~2]\r\nexit /b 9\r\n"
	}
	folders := []string{"plain", "a, b & c"}
	if runtime.GOOS == "windows" {
		folders = append(folders, "a b", "a,b", "a;b", "a=b", "a&b", "a(b)", "a^b", "a%b", "a%TEMP%b", "a!b", "a'b")
	}
	for _, folder := range folders {
		for _, name := range names {
			path := filepath.Join(t.TempDir(), folder, name)
			if err := os.Mkdir(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(sh), 0o700); err != nil {
				t.Fatal(err)
			}
			for want, args := range map[string][]string{
				"ran [] []":              nil,
				"ran [one] [two]":        {"one", "two"},
				"ran [one] [two words]":  {"one", "two words"},
				"ran [a, b] [d ; e]":     {"a, b", "d ; e"},
				"ran [two words] [last]": {"two words", "last"},
			} {
				cmd := exec.Command(path, args...)
				Quote(cmd)
				out, err := cmd.CombinedOutput()
				if got := strings.TrimSpace(string(out)); got != want || cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != 9 {
					t.Errorf("%s in %q with %q: %v, output %q, want exit 9 and %q", name, folder, args, err, got, want)
				}
			}
		}
	}
}

func TestOnlyABatchFileIsQuoted(t *testing.T) {
	cmd := exec.Command(os.Args[0], "one")
	Quote(cmd)
	if cmd.SysProcAttr != nil {
		t.Fatalf("a program that is not a batch file was changed: %+v", cmd.SysProcAttr)
	}
}
