package gitexec

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"

	"github.com/looptender/looptender/internal/winbatch"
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
	return append(out, readOnlyEnv()...)
}

func readOnlyEnv() []string {
	return []string{"GIT_OPTIONAL_LOCKS=0", "GIT_TERMINAL_PROMPT=0", "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=" + NoProtocol}
}

func IsolatedEnv(base []string) []string {
	return append(Env(base), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "GIT_NO_REPLACE_OBJECTS=1", "GIT_PAGER=cat", "GIT_EDITOR=:")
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
	winbatch.Quote(cmd)
	return cmd
}

func IsolatedArgs(args ...string) []string {
	return Args(append([]string{"-c", "core.fsmonitor=false", "-c", "core.hooksPath=" + os.DevNull, "-c", "submodule.recurse=false", "-c", "diff.ignoreSubmodules=all", "-c", "status.submoduleSummary=false", "-c", "log.showSignature=false", "-c", "log.mailmap=false", "-c", "gc.auto=0", "-c", "maintenance.auto=false", "-c", "core.pager=cat"}, args...)...)
}

func Isolated(ctx context.Context, base []string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "git", IsolatedArgs(args...)...)
	cmd.Env = IsolatedEnv(base)
	winbatch.Quote(cmd)
	return cmd
}

func Progress(ctx context.Context, base []string, args ...string) *exec.Cmd {
	if Isolating(ctx) {
		return Isolated(ctx, base, args...)
	}
	cmd := exec.CommandContext(ctx, "git", IsolatedArgs(args...)...)
	cmd.Env = ProgressEnv(base)
	winbatch.Quote(cmd)
	return cmd
}

func ProgressEnv(base []string) []string {
	return append(append([]string(nil), base...), readOnlyEnv()...)
}

func ListFilters() []string {
	return []string{"config", "--name-only", "-z", "--get-regexp", `^filter\.`}
}

func NoFilters(err error) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == 1
}

var errFilterName = errors.New("a content filter has a name this build cannot turn off")

func FiltersOff(listing string) ([]string, error) {
	var off []string
	seen := map[string]bool{}
	for _, key := range strings.Split(listing, "\x00") {
		first, last := strings.Index(key, "."), strings.LastIndex(key, ".")
		if first < 0 || first == last {
			continue
		}
		filter := key[:last]
		if strings.ContainsAny(filter, "=\n") {
			return nil, errFilterName
		}
		if !seen[filter] {
			seen[filter] = true
			off = append(off, "-c", filter+".clean=", "-c", filter+".smudge=", "-c", filter+".process=", "-c", filter+".required=false")
		}
	}
	return off, nil
}
