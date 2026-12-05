package sharedpaths

import (
	"context"
	"path/filepath"
	"time"
)

type commandResult struct {
	out     []byte
	code    int
	settled bool
}

func protectedEnv(s *scratch, index string) []string {
	env := []string{"PATH=/usr/bin:/bin", "LC_ALL=C", "TZ=UTC", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_SYSTEM=/dev/null", "GIT_CONFIG_GLOBAL=/dev/null", "GIT_ATTR_NOSYSTEM=1", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_REPLACE_OBJECTS=1", "GIT_NO_LAZY_FETCH=1", "GIT_TERMINAL_PROMPT=0"}
	if index != "" {
		env = append(env, "GIT_INDEX_FILE="+index)
	}
	return env
}
func gitArgs(s *scratch, r *repository, args ...string) []string {
	p := []string{"--no-pager", "--no-optional-locks", "-c", "core.hooksPath=" + filepath.Join(s.path, "hooks"), "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.attributesFile=/dev/null", "-c", "diff.external=", "-c", "protocol.allow=never", "-c", "diff.autoRefreshIndex=true", "-c", "maintenance.auto=false", "-c", "gc.auto=0"}
	if r != nil {
		p = append(p, "--git-dir="+r.admin, "--work-tree="+r.work)
	} else {
		p = append(p, "--git-dir="+filepath.Join(s.path, "parser"))
	}
	return append(p, args...)
}

// The callback returns only after its deferred pipe/kqueue closure. Settlement
// may require effort after expiry, but cannot extend the admitted result's
// deadline. Keeping this outer fence avoids checking before deferred cleanup.
func withCommandBudget(ctx context.Context, enclosing budget, run func(budget) (commandResult, error)) (commandResult, error) {
	if enclosing.check() != nil || ctx.Err() != nil {
		return commandResult{code: -1}, errUnavailable
	}
	end := enclosing.now().Add(5 * time.Second)
	if enclosing.end.Before(end) {
		end = enclosing.end
	}
	local := budget{end: end, now: enclosing.now}
	res, err := run(local)
	if err != nil || local.check() != nil || ctx.Err() != nil {
		res.out = nil
		if err == nil {
			err = errUnavailable
		}
		return res, err
	}
	return res, nil
}

type gitSession struct {
	program *guardianExecutable
	s       *scratch
	b       budget
	ctx     context.Context
	settled bool
}

func (g *gitSession) run(r *repository, index string, args ...string) (commandResult, error) {
	if !g.settled || g.b.check() != nil || g.s.empty("hooks") != nil || g.s.empty("parser") != nil || g.s.verify("empty", nil) != nil {
		return commandResult{}, errUnavailable
	}
	if index != "" && g.s.verifyIndex(index) != nil {
		return commandResult{}, errUnavailable
	}
	d, e := guardianOperation(g.s, r, index, args)
	if e != nil {
		return commandResult{}, e
	}
	res, e := runGuardianOwned(g.ctx, g.b, g.program, d)
	g.settled = res.settled
	if index != "" && g.s.verifyIndex(index) != nil {
		res.out = nil
		return res, errUnavailable
	}
	if g.s.empty("hooks") != nil || g.s.empty("parser") != nil || g.s.verify("empty", nil) != nil {
		res.out = nil
		return res, errUnavailable
	}
	return res, e
}
