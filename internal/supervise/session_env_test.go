package supervise

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/admission"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/session"
)

// No test takes a claim in the person's own session directory.
func TestMain(m *testing.M) {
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
	private, err := os.MkdirTemp("", "keepgoing-supervise-sessions")
	if err != nil {
		panic(err)
	}
	os.Setenv(session.DirEnv, filepath.Join(private, "sessions"))
	// A loaded test machine decides nothing, and no test reads this
	// computer's admission settings: a light load, the default level.
	fixed, r := hostcheck.Fixed(), hostcheck.System
	r.LoadAverage, r.Cores, r.MemoryFreePercent = fixed.LoadAverage, fixed.Cores, fixed.MemoryFreePercent
	hostcheck.PinForTests(r)
	admission.PinForTests(admission.Default())
	os.Unsetenv(envvar.SessionDir.Legacy()) // the earlier name is still read
	code := m.Run()
	os.RemoveAll(private)
	os.Exit(code)
}
