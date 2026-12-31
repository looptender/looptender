package supervise

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/session"
	"github.com/looptender/looptender/internal/testhome"
)

func TestMain(m *testing.M) {
	runner.SetCursorAdmissionBudgetForTest(time.Hour)
	runner.MaybeRunTurn()
	if receipt := os.Getenv("KEEPGOING_SUPERVISE_CURSOR_RECEIPT"); receipt != "" {
		if os.WriteFile(receipt, []byte("invoked"), 0o600) != nil {
			os.Exit(2)
		}
		os.Exit(0)
	}
	if os.Getenv("KEEPGOING_SUPERVISE_AGY_HELPER") == "1" {
		runSuperviseAntigravityStandIn()
		os.Exit(0)
	}
	if os.Getenv("KEEPGOING_SUPERVISE_ACP_HELPER") == "1" {
		runSuperviseACPStandIn()
		os.Exit(0)
	}
	guard := testhome.Isolate()
	accounts.ClaudeManagedSettings = func() []string { return nil }
	accounts.CodexManagedConfig = func() []string { return nil }
	private := guard.Folder("keepgoing-supervise-sessions")
	os.Setenv(session.DirEnv, filepath.Join(private, "sessions"))
	runner.SetLoopTurnDirForTest(guard.DefaultHome(), guard.Shared("running-turns"))
	config.MeteredApprovalsPath = func() (string, error) { return filepath.Join(private, config.MeteredApprovalsFileName), nil }
	control.MoveGrantDir = func() (string, error) { return filepath.Join(private, "move-grants"), nil }
	fixed, r := hostcheck.Fixed(), hostcheck.System
	r.LoadAverage, r.Cores, r.MemoryFreePercent = fixed.LoadAverage, fixed.Cores, fixed.MemoryFreePercent
	hostcheck.PinForTests(r)
	admission.PinForTests(admission.Default())
	os.Exit(guard.Finish(m.Run()))
}
