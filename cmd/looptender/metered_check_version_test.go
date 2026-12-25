package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
)

func putProgram(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o700); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:])
}

func claudeOnPath(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	name := "claude"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	return putProgram(t, filepath.Join(dir, name), body)
}

type checkVersionFixture struct {
	path   string
	ran    int
	result runner.ClaudeCheck
	err    error
	change error
	answer io.Reader
	at     time.Time
}

func newCheckVersionFixture(t *testing.T) *checkVersionFixture {
	t.Helper()
	f := &checkVersionFixture{path: filepath.Join(t.TempDir(), config.ClaudeVersionsFileName), answer: strings.NewReader(""), at: time.Date(2026, 12, 20, 9, 0, 0, 0, time.UTC)}
	f.result = runner.ClaudeCheck{Version: "2.1.999", SHA256: strings.Repeat("a", 64)}
	oldPath, oldChain := config.ClaudeVersionsPath, ceilingChainAgent
	config.ClaudeVersionsPath = func() (string, error) { return f.path, nil }
	ceilingChainAgent = func() bool { return false }
	t.Cleanup(func() { config.ClaudeVersionsPath, ceilingChainAgent = oldPath, oldChain })
	return f
}

func (f *checkVersionFixture) run(ctx context.Context, vars map[string]string, args ...string) (int, string) {
	var out bytes.Buffer
	code := meteredCheckVersion(env{ctx: ctx, stdout: &out, stderr: &out}, args, func(k string) (string, bool) { v, ok := vars[k]; return v, ok }, claudeVersionCheck{
		available: func() error { return nil },
		find:      func() (string, error) { return "/fictional/claude", nil },
		check: func(context.Context, string, func(string)) (runner.ClaudeCheck, error) {
			f.ran++
			return f.result, f.err
		},
		unchanged: func(context.Context, runner.ClaudeCheck) error { return f.change },
		answer:    f.answer,
		now:       func() time.Time { return f.at },
	})
	return code, out.String()
}

func (f *checkVersionFixture) recorded(t *testing.T) []config.ClaudeVersion {
	t.Helper()
	v, err := config.LoadClaudeVersions(f.path)
	if err != nil {
		t.Fatal(err)
	}
	return v.Programs
}

func TestOnlyAPersonChecksOrRemovesAVersion(t *testing.T) {
	f := newCheckVersionFixture(t)
	f.answer = strings.NewReader("y\n")
	refused := func(name string, vars map[string]string) {
		t.Helper()
		for _, args := range [][]string{nil, {"--remove", "2.1.999"}} {
			if code, out := f.run(context.Background(), vars, args...); code == exitOK || !strings.Contains(out, "refused, nothing changed") {
				t.Errorf("%s %v: %d %s", name, args, code, out)
			}
		}
		if code, out := f.run(context.Background(), vars, "--list"); code != exitOK || !strings.Contains(out, "2.1.346") {
			t.Errorf("%s may not read the list: %d %s", name, code, out)
		}
	}
	for _, v := range completionMarkers {
		refused(v, map[string]string{v: "example"})
	}
	ceilingChainAgent = func() bool { return true }
	refused("below an agent", nil)
	if f.ran != 0 || len(f.recorded(t)) != 0 {
		t.Errorf("ran %d times", f.ran)
	}
}

func TestAPassIsRecordedOnlyWhenThePersonConfirms(t *testing.T) {
	stopped, stop := context.WithCancel(context.Background())
	stop()
	never, w := io.Pipe()
	defer w.Close()
	for _, tc := range []struct {
		name   string
		ctx    context.Context
		answer io.Reader
		change error
		keeps  bool
	}{
		{"yes", context.Background(), strings.NewReader("y\n"), nil, true},
		{"no", context.Background(), strings.NewReader("n\n"), nil, false},
		{"no answer", context.Background(), strings.NewReader(""), nil, false},
		{"stopped at the question", stopped, never, nil, false},
		{"the program changed", context.Background(), strings.NewReader("yes\n"), errors.New("the program changed"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCheckVersionFixture(t)
			f.answer, f.change = tc.answer, tc.change
			code, out := f.run(tc.ctx, nil)
			if got := f.recorded(t); (code == exitOK) != tc.keeps || (len(got) == 1) != tc.keeps || (tc.keeps && !got[0].Counts()) {
				t.Errorf("%d %+v %s", code, got, out)
			}
		})
	}
}

func TestAFailureIsRecordedWithoutAskingAndRemoveKeepsIt(t *testing.T) {
	f := newCheckVersionFixture(t)
	f.answer = strings.NewReader("y\n")
	if code, out := f.run(context.Background(), nil); code != exitOK {
		t.Fatal(out)
	}
	f.result.FailedCase, f.result.Why, f.at = runner.CaseCap, "example reason", f.at.Add(time.Hour)
	if code, out := f.run(context.Background(), nil); code == exitOK || strings.Contains(out, "[y/N]") || !strings.Contains(out, "the cap on a turn (example reason)") {
		t.Errorf("%d %s", code, out)
	}
	if code, out := f.run(context.Background(), nil, "--remove", "2.1.999"); code == exitOK || !strings.Contains(out, "does not clear a failure") {
		t.Errorf("%d %s", code, out)
	}
	if got := f.recorded(t); len(got) != 1 || got[0].Passed || got[0].FailedCase != runner.CaseCap {
		t.Errorf("%+v", got)
	}
	if _, out := f.run(context.Background(), nil, "--list"); !strings.Contains(out, "2.1.999 (program aaaaaaaaaaaa), 2026-12-20: failed, the cap on a turn; counted in full") {
		t.Error(out)
	}
	f.err = errors.New("a turn did not finish in time")
	if code, out := f.run(context.Background(), nil); code == exitOK || !strings.Contains(out, "nothing recorded") || len(f.recorded(t)) != 1 {
		t.Errorf("%d %s", code, out)
	}
	f.err, f.change, f.result.SHA256 = nil, errors.New("the program changed"), strings.Repeat("b", 64)
	if code, out := f.run(context.Background(), nil); code == exitOK || !strings.Contains(out, "nothing recorded") || len(f.recorded(t)) != 1 {
		t.Errorf("a failure of a program that changed: %d %s", code, out)
	}
	f.change, f.result.SHA256 = nil, strings.Repeat("a", 64)
	f.result.FailedCase, f.err, f.at, f.answer = "", nil, f.at.Add(time.Hour), strings.NewReader("y\n")
	if code, out := f.run(context.Background(), nil); code != exitOK || !f.recorded(t)[0].Passed {
		t.Errorf("%d %s", code, out)
	}
	if code, out := f.run(context.Background(), nil, "--remove", "2.1.999"); code != exitOK || len(f.recorded(t)) != 0 {
		t.Errorf("%d %s", code, out)
	}
}

func TestAnUnreadableVersionRecordIsNamedAndNotReplaced(t *testing.T) {
	f := newCheckVersionFixture(t)
	if err := os.WriteFile(f.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{nil, {"--list"}, {"--remove", "2.1.999"}} {
		if code, out := f.run(context.Background(), nil, args...); code == exitOK || !strings.Contains(out, config.ClaudeVersionsFileName) || !strings.Contains(out, "every version counts in full here") {
			t.Errorf("%v: %d %s", args, code, out)
		}
	}
	if b, _ := os.ReadFile(f.path); string(b) != "{" || f.ran != 0 {
		t.Errorf("%q, ran %d times", b, f.ran)
	}
}

func TestShowAndDoctorNameAFailureAndAnUnreadableRecord(t *testing.T) {
	f := newCheckVersionFixture(t)
	_, path := meteredFixture(t)
	f.result.SHA256 = claudeOnPath(t, "example 2.1.999")
	views := func() map[string]string {
		var show, doctor, e bytes.Buffer
		run(context.Background(), []string{"metered", "show", "-c", path}, &show, &e)
		run(context.Background(), []string{"doctor", "-c", path, "--offline", "--json"}, &doctor, &e)
		return map[string]string{"metered show": show.String(), "doctor": doctor.String()}
	}
	says := func(want string, shown bool) {
		t.Helper()
		for name, s := range views() {
			if strings.Contains(s, want) != shown {
				t.Errorf("%s: %q shown is %v:\n%s", name, want, !shown, s)
			}
		}
	}
	says("counts in full", false)
	f.result.FailedCase = runner.CaseResumedSession
	f.run(context.Background(), nil)
	says("Claude Code 2.1.999 (program "+f.result.SHA256[:12]+") failed this device's check on 2026-12-20: a resumed session's turns.", true)
	if err := os.WriteFile(f.path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	says("claude-versions.json could not be read, so every Claude Code version counts in full on this device.", true)
}

func TestTheRealCheckRefusesOffMacOS(t *testing.T) {
	if runtime.GOOS == "darwin" {
		t.Skip("macOS runs the check")
	}
	f := newCheckVersionFixture(t)
	var out bytes.Buffer
	if code := meteredCheckVersion(env{ctx: context.Background(), stdout: &out, stderr: &out}, nil, func(string) (string, bool) { return "", false }, installedClaudeCheck); code == exitOK || !strings.Contains(out.String(), "only on macOS") || len(f.recorded(t)) != 0 {
		t.Errorf("%d %s", code, out.String())
	}
}
