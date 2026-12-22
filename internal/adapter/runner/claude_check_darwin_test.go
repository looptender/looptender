package runner

import (
	"context"
	"errors"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func checkStandIn(t *testing.T, behaviour string) string {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), checkStandInName+behaviour)
	if os.Link(self, path) != nil {
		b, err := os.ReadFile(self)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, b, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func scratchIn(t *testing.T) func() []string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("TMPDIR", dir)
	return func() []string {
		left, err := filepath.Glob(filepath.Join(dir, "*"))
		if err != nil {
			t.Fatal(err)
		}
		return left
	}
}

func TestTheCheckPassesARunningTotalAndNamesTheCaseThatFails(t *testing.T) {
	for behaviour, failed := range map[string]string{
		"good":              "",
		"reports-each-turn": CaseResumedSession,
		"ignores-cap":       CaseCap,
		"hides-guesses":     CaseUnpricedModel,
	} {
		t.Run(behaviour, func(t *testing.T) {
			program := checkStandIn(t, behaviour)
			left := scratchIn(t)
			c, err := CheckClaude(context.Background(), program, func(string) {})
			if err != nil {
				t.Fatal(err)
			}
			want, _ := fileSHA256(program)
			if c.FailedCase != failed || (c.Why == "") != (failed == "") || c.Version != checkStandInVersion || c.SHA256 != want {
				t.Errorf("%+v", c)
			}
			if err := c.Unchanged(context.Background()); err != nil {
				t.Error(err)
			}
			if l := left(); len(l) != 0 {
				t.Errorf("left behind: %v", l)
			}
		})
	}
}

func TestTheCheckedProgramReachesOnlyTheFakeEndpoint(t *testing.T) {
	program := checkStandIn(t, "reaches-out")
	outside, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer outside.Close()
	reached := make(chan struct{}, 100)
	go func() {
		for {
			c, err := outside.Accept()
			if err != nil {
				return
			}
			c.Close()
			reached <- struct{}{}
		}
	}()
	if err := os.WriteFile(filepath.Join(filepath.Dir(program), "address"), []byte(outside.Addr().String()), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := CheckClaude(context.Background(), program, func(string) {}); err != nil || c.FailedCase != "" {
		t.Fatalf("%+v %v", c, err)
	}
	refusal, err := os.ReadFile(filepath.Join(filepath.Dir(program), "refusal"))
	if err != nil || !strings.Contains(string(refusal), "operation not permitted") || len(reached) != 0 {
		t.Errorf("%q %v, reached %d times", refusal, err, len(reached))
	}
}

func TestTheCheckSandbox(t *testing.T) {
	b, d := benchFor(t, checkStandIn(t, "good"))
	sandboxCase(t, b, d)
	for _, program := range []string{"/usr/bin/open", "/usr/bin/osascript", "/bin/launchctl", "/usr/bin/security"} {
		if out, err := exec.Command("/usr/bin/sandbox-exec", "-f", d.profile, "/bin/sh", "-c", program+" help").CombinedOutput(); err == nil || !strings.Contains(string(out), sandboxRefusal) {
			t.Errorf("%s: %v %s", program, err, out)
		}
	}
	lookUp := func(profile string) string {
		path := filepath.Join(t.TempDir(), "keychain.sb")
		if err := os.WriteFile(path, []byte(strings.Replace(profile, `(literal "/usr/bin/security") `, "", 1)), 0o600); err != nil {
			t.Fatal(err)
		}
		out, _ := exec.Command("/usr/bin/sandbox-exec", "-f", path, "/usr/bin/security", "find-generic-password", "-s", "looptender-example-no-such-item").CombinedOutput()
		return string(out)
	}
	if direct, allowed := lookUp(b.profile()), lookUp(strings.Replace(b.profile(), keychainDenied, "", 1)); direct == allowed || strings.Contains(direct, sandboxRefusal) {
		t.Errorf("a direct keychain call is not refused: %q, and %q when allowed", direct, allowed)
	}
	open := filepath.Join(t.TempDir(), "open.sb")
	if err := os.WriteFile(open, []byte("(version 1)\n(allow default)\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := b.sandboxRefuses(context.Background(), open); err == nil {
		t.Error("a profile that refuses nothing passed the sandbox's own test")
	}
}

func TestACheckThatCannotFinishHasNoResult(t *testing.T) {
	script := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 0\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ program, why string }{
		"a script":                    {script, "a script or a launcher"},
		"nothing":                     {filepath.Join(t.TempDir(), "claude"), "could not be found"},
		"a folder":                    {t.TempDir(), "not a regular file"},
		"no result":                   {checkStandIn(t, "silent"), "without a result"},
		"an error the sandbox caused": {checkStandIn(t, "needs-the-keychain"), "the sandbox may have caused"},
		"no request":                  {checkStandIn(t, "asks-nothing"), "without asking"},
		"no key":                      {checkStandIn(t, "loses-the-key"), "did not carry the fictional key"},
	} {
		t.Run(name, func(t *testing.T) {
			left := scratchIn(t)
			if c, err := CheckClaude(context.Background(), tc.program, func(string) {}); err == nil || !strings.Contains(err.Error(), tc.why) || c != (ClaudeCheck{}) || len(left()) != 0 {
				t.Errorf("%+v %v %v", c, err, left())
			}
		})
	}
}

func TestAStoppedCheckEndsItsTurnAndLeavesNothing(t *testing.T) {
	program := checkStandIn(t, "hangs")
	left := scratchIn(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go func() {
		for ctx.Err() == nil {
			if _, err := os.Stat(filepath.Join(filepath.Dir(program), "started")); err == nil {
				cancel()
			}
			time.Sleep(20 * time.Millisecond)
		}
	}()
	c, err := CheckClaude(ctx, program, func(string) {})
	if err == nil || !strings.Contains(err.Error(), "stopped") || c != (ClaudeCheck{}) || len(left()) != 0 {
		t.Errorf("%+v %v %v", c, err, left())
	}
	if out, err := exec.Command("/usr/bin/pgrep", "-f", program).Output(); err == nil {
		t.Errorf("still running: %s", out)
	}
}

func TestAProgramThatChangedIsNotRecorded(t *testing.T) {
	program := checkStandIn(t, "good")
	c, err := CheckClaude(context.Background(), program, func(string) {})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(program)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(os.Remove(program), os.WriteFile(program, append(b, 0), 0o700)); err != nil {
		t.Fatal(err)
	}
	if err := c.Unchanged(context.Background()); err == nil {
		t.Error("a changed program passed")
	}
}

func TestTheCheckDoesNotReadTheDevicesOwnRecord(t *testing.T) {
	path := filepath.Join(t.TempDir(), config.ClaudeVersionsFileName)
	old := config.ClaudeVersionsPath
	config.ClaudeVersionsPath = func() (string, error) { return path, nil }
	defer func() { config.ClaudeVersionsPath = old }()
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if c, err := CheckClaude(context.Background(), checkStandIn(t, "good"), func(string) {}); err != nil || c.FailedCase != "" {
		t.Errorf("%+v %v", c, err)
	}
}
