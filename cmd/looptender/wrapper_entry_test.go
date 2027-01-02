package main

import (
	"context"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/testhome"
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
	guard := testhome.Isolate()
	for _, name := range chatShellVars {
		os.Unsetenv(name)
	}
	os.Setenv(envvar.NetProbe.Name(), "exit 0")
	switchDir := guard.Folder("timing-switch-")
	config.TimingSwitchPath = func() (string, error) { return filepath.Join(switchDir, config.TimingSwitchFileName), nil }
	config.EffortCeilingPath = func() (string, error) { return filepath.Join(switchDir, config.EffortCeilingFileName), nil }
	config.MeteredApprovalsPath = func() (string, error) { return filepath.Join(switchDir, config.MeteredApprovalsFileName), nil }
	os.Setenv(panelOpenerEnv, "/usr/bin/true")
	os.Setenv(backgroundLaunchEnv, "child")
	panelPeerAgent = func(net.Conn) bool { return false }
	productionStartFirstSessionByPerson = startFirstSessionByPerson
	startFirstSessionByPerson = func() bool { return true }
	productionPlainStartLaunch = plainStartLaunch
	plainStartLaunch = func() (*coordinatorLaunchSlot, string) {
		dir, err := filepath.EvalSymlinks(guard.Folder("plain-start-"))
		if err != nil {
			return nil, err.Error()
		}
		slot, _, err := openCoordinatorLaunchSlot(dir, time.Now())
		if err != nil {
			return nil, err.Error()
		}
		return slot, ""
	}
	studioRouteAddListModels = func(context.Context, string) ([]bbModel, error) { return nil, os.ErrNotExist }
	productionInitBBPermission = initBBPermission
	initBBPermission = func(context.Context, string, string) bbThreadPermission { return bbThreadPermission{} }
	routerLiveStatus = func(context.Context) routerLive { return routerLive{} }
	bbLoginSettings = func([]bbThreadRef, time.Time, bool) map[string]accountuse.BBSettings { return nil }
	runner.SetLoopTurnDirForTest(guard.DefaultHome(), guard.Shared("running-turns"))
	private := guard.Folder("keepgoing-test-user")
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
	accounts.ClaudeManagedSettings = func() []string { return nil }
	accounts.CodexManagedConfig = func() []string { return nil }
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
	if os.Getenv("KEEPGOING_TEST_IDENTITY_CLEARED") == "" {
		os.Unsetenv("BB_THREAD_ID")
		os.Setenv("KEEPGOING_TEST_IDENTITY_CLEARED", "1")
	}
	productionCoordinatorProfileByPerson = coordinatorProfileByPerson
	coordinatorProfileByPerson = enrollByPerson
	code := m.Run()
	panelTestCleanup()
	os.Exit(guard.Finish(code))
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
