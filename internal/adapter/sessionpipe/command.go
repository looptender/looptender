package sessionpipe

import (
	"context"
	"os"
	"os/exec"
	"time"

	"github.com/looptender/looptender/internal/winbatch"
)

func Command(ctx context.Context, program string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, program, args...)
	cmd.Env = askEnv(os.Environ())
	cmd.WaitDelay = 2 * time.Second
	winbatch.Quote(cmd)
	return cmd
}
