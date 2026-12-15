package gitexec

import (
	"context"
	"os"
	"os/exec"
	"strings"
)

const NoProtocol = "looptender-no-network"

type isolatedKey struct{}

func WithIsolation(ctx context.Context) context.Context {
	return context.WithValue(ctx, isolatedKey{}, true)
}

func Isolating(ctx context.Context) bool {
	on, _ := ctx.Value(isolatedKey{}).(bool)
	return on
}

func Env(base []string) []string {
	out := make([]string, 0, len(base)+4)
	for _, kv := range base {
		if !strings.HasPrefix(strings.ToUpper(kv), "GIT_") {
			out = append(out, kv)
		}
	}
	return append(out, "GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL="+NoProtocol)
}

func IsolatedEnv(base []string) []string {
	return append(Env(base), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
}

func Args(args ...string) []string {
	return append([]string{"-c", "protocol.allow=never"}, args...)
}

func Command(ctx context.Context, base []string, args ...string) *exec.Cmd {
	if Isolating(ctx) {
		return Isolated(ctx, base, args...)
	}
	cmd := exec.CommandContext(ctx, "git", Args(args...)...)
	cmd.Env = Env(base)
	return cmd
}

func Isolated(ctx context.Context, base []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", Args(args...)...)
	cmd.Env = IsolatedEnv(base)
	return cmd
}
