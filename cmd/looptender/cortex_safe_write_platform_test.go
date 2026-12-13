package main

import (
	"bytes"
	"context"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestCortexSafeWriteUnsupportedPlatform(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		t.Skip("the unsupported-platform refusal runs on other targets")
	}
	if cortexSafeSupported() {
		t.Fatal("safe writes claimed on a platform without the no-follow lock")
	}
	dir := t.TempDir()
	for _, args := range [][]string{
		{"note", "append", "--memory", dir, "--file", "coordinator/WORK.md", "--text", "x"},
		{"decision", "add", "--memory", dir, "--one-off", "--text", "x"},
		{"index", "line", "add", "--memory", dir, "--line", "- [A](a.md) — x"},
	} {
		var out, errOut bytes.Buffer
		code := cortexCommandWithClock(env{ctx: context.Background(), stdout: &out, stderr: &errOut}, args, nil)
		if code != exitFailed || !strings.Contains(errOut.String(), "safe_write_unsupported") || !strings.Contains(errOut.String(), "edit the file directly") {
			t.Fatalf("%v: code %d: %s", args, code, errOut.String())
		}
	}
	if v := observeCortexWrites(dir, time.Now()); v.Journal != "absent" && v.Journal != "unsupported" {
		t.Fatalf("%+v", v)
	}
}
