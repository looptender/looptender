package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/session"
)

var productionCoordinatorProfileByPerson func() bool

func TestMain(m *testing.M) {
	runner.SetCursorAdmissionBudgetForTest(time.Hour)
	runner.MaybeRunTurn()
	adapterCheckHelper()
	contextHereAgentHelper()
	cortexSafeWriteHelper()
	scheduleCommandHelper()
	cursorJourneyHelper()
	initCursorInvocationTrap()
	if len(os.Args) > 1 && (os.Args[1] == "thread" || os.Args[1] == "concurrency-limit") {
		os.Exit(1)
	}
	os.Setenv(envvar.NetProbe.Name(), "exit 0")
	switchDir, err := os.MkdirTemp("", "timing-switch-")
	if err != nil {
		panic(err)
	}
	config.TimingSwitchPath = func() (string, error) { return filepath.Join(switchDir, config.TimingSwitchFileName), nil }
	config.EffortCeilingPath = func() (string, error) { return filepath.Join(switchDir, config.EffortCeilingFileName), nil }
	config.MeteredApprovalsPath = func() (string, error) { return filepath.Join(switchDir, config.MeteredApprovalsFileName), nil }
	os.Setenv(panelOpenerEnv, "/usr/bin/true")
	os.Setenv(backgroundLaunchEnv, "child")
	panelPeerAgent = func(net.Conn) bool { return false }
	productionStartFirstSessionByPerson = startFirstSessionByPerson
	startFirstSessionByPerson = func() bool { return true }
	routerLiveStatus = func(context.Context) routerLive { return routerLive{} }
	bbLoginSettings = func([]bbThreadRef, time.Time, bool) map[string]accountuse.BBSettings { return nil }
	private, err := os.MkdirTemp("", "keepgoing-test-user")
	if err != nil {
		panic(err)
	}
	os.Setenv(registryDirEnv, filepath.Join(private, "registry"))
	awayDir = func() (string, error) { return filepath.Join(private, "away"), nil }
	awayTelegramDir = func() (string, error) { return filepath.Join(private, "telegram"), nil }
	agreementDigestDir = func() (string, error) { return filepath.Join(private, "agreements"), nil }
	productionAgreementByPerson = agreementByPerson
	agreementByPerson = func() bool { return true }
	refusalFallbackDir = func() (string, error) { return filepath.Join(private, "refused-service-starts"), nil }
	os.Setenv(session.DirEnv, filepath.Join(private, "sessions"))
	control.MoveGrantDir = func() (string, error) { return filepath.Join(private, "move-grants"), nil }
	config.RouterStateDir = func() (string, error) { return filepath.Join(private, "router"), nil }
	routerServiceProgram = func() string { return "" }
	os.Setenv(config.RoutesFileEnv, filepath.Join(private, config.RoutesFileName))
	doctorAccountsCatalog = filepath.Join(private, "accounts")
	setupAccountsDir = filepath.Join(private, "accounts")
	limitAccountsDir = filepath.Join(private, "accounts")
	os.Setenv("XDG_STATE_HOME", filepath.Join(private, "xdg-state"))
	home := os.Getenv("HOME")
	realConfigHome := buildUserConfigHome
	buildUserConfigHome = func() (string, error) {
		if os.Getenv("HOME") != home {
			return realConfigHome()
		}
		return filepath.Join(private, "config"), nil
	}
	realStateBase := panelStateBase
	panelStateBase = func() (string, error) {
		if os.Getenv("HOME") != home {
			return realStateBase()
		}
		return filepath.Join(private, "state"), nil
	}
	for _, v := range envvar.Set {
		os.Unsetenv(v.Legacy())
	}
	if os.Getenv("KEEPGOING_TEST_IDENTITY_CLEARED") == "" {
		os.Unsetenv("BB_THREAD_ID")
		os.Setenv("KEEPGOING_TEST_IDENTITY_CLEARED", "1")
	}
	productionCoordinatorProfileByPerson = coordinatorProfileByPerson
	coordinatorProfileByPerson = enrollByPerson
	guard := guardAgentCLIs(private)
	code := m.Run()
	if reached := guard(); reached != "" {
		fmt.Fprintf(os.Stderr, "FAIL: a test ran an agent CLI found on PATH instead of a stand-in:\n%s", reached)
		code = 1
	}
	panelTestCleanup()
	os.RemoveAll(private)
	os.RemoveAll(switchDir)
	os.Exit(code)
}

var productionAgreementByPerson func() bool

func TestHelperProcessKeepsTheIdentityItIsGiven(t *testing.T) {
	if os.Getenv("BB_THREAD_ID") != "" {
		t.Fatalf("the test process inherited a BB thread identity")
	}
	c := exec.Command(os.Args[0], "-test.run=^TestIdentityHelper$")
	c.Env = append(os.Environ(), "KEEPGOING_IDENTITY_HELPER=1", "BB_THREAD_ID=thr_example_helper")
	out, err := c.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "identity=thr_example_helper\n") {
		t.Fatalf("helper: %v\n%s", err, out)
	}
}

func TestIdentityHelper(t *testing.T) {
	if os.Getenv("KEEPGOING_IDENTITY_HELPER") != "1" {
		t.Skip("subprocess helper")
	}
	fmt.Printf("identity=%s\n", os.Getenv("BB_THREAD_ID"))
}

var guardedAgentCLIs = []string{"claude", "codex", "cursor-agent", "agent", "bb"}

func guardAgentCLIs(private string) func() string {
	if runtime.GOOS == "windows" {
		return func() string { return "" }
	}
	dir := filepath.Join(private, "agent-cli-guard")
	log := filepath.Join(private, "agent-cli-guard.log")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		panic(err)
	}
	for _, name := range guardedAgentCLIs {
		script := "#!/bin/sh\nprintf '%s %s\\n' \"" + name + "\" \"$*\" >> '" + log + "'\n" +
			"echo 'test guard: no test may run the " + name + " found on PATH; install a stand-in' >&2\nexit 127\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o700); err != nil {
			panic(err)
		}
	}
	os.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return func() string {
		b, _ := os.ReadFile(log)
		return string(b)
	}
}
