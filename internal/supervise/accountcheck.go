package supervise

import (
	"context"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
)

func (t *tick) limitAccountCheck(agent config.Agent, obs decide.Observation) {
	if t.opts.AccountCheck == nil || t.opts.DryRun || agent.Account == "" || obs.ErrorClass != decide.ErrRateLimit || t.left() < 20*time.Second {
		return
	}
	ctx, cancel := context.WithTimeout(t.ctx, 12*time.Second)
	defer cancel()
	t.opts.AccountCheck(ctx, agent.Account)
}
