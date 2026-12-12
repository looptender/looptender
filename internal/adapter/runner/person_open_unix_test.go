//go:build unix

package runner

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func TestNextWakeAfterAPersonContinuedResumesTheSavedSession(t *testing.T) {
	const saved = "00000000-0000-4000-8000-000000000001"
	dir := t.TempDir()
	log := filepath.Join(dir, "calls")
	cli := fakeCLI(t, `echo "$@" >> `+log+`; case "$*" in *-p*) cat >/dev/null; echo '`+claudeOK+`';; esac`)
	c := NewClaude(config.Claude{CLI: cli, Workdir: dir}, filepath.Join(dir, "target"))
	ctx := context.Background()
	if err := c.Send(ctx, "fictional first task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	if obs, _ := c.Observe(ctx); obs.State != decide.Idle || c.dir.Session() != saved {
		t.Fatalf("first turn: %+v %q", obs, c.dir.Session())
	}
	for _, person := range [][]string{{"--resume", saved}, {"--resume", saved, "--fork-session"}} {
		if err := exec.Command(cli, person...).Run(); err != nil {
			t.Fatal(err)
		}
	}
	if now, err := c.dir.TurnNow(); err != nil || now != TurnNotRunning {
		t.Fatalf("a person's own process was read as the loop's turn: %q %v", now, err)
	}
	if err := c.Send(ctx, "fictional next task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitPhase(t, c.dir, Finished)
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	calls := strings.Split(strings.TrimSpace(string(b)), "\n")
	last := calls[len(calls)-1]
	if len(calls) != 4 || !strings.Contains(last, "-p") || !strings.Contains(last, "--resume "+saved) || strings.Contains(last, "--fork-session") {
		t.Fatalf("next wake: %q", calls)
	}
	if obs, _ := c.Observe(ctx); obs.State != decide.Idle || c.dir.Session() != saved {
		t.Fatalf("after the next wake: %+v %q", obs, c.dir.Session())
	}
}
