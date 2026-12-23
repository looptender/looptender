package supervise

import "github.com/looptender/looptender/internal/state"

func (t *tick) settleAgentPending() {
	if t.opts.DryRun || t.agentRead == nil && !t.stopRequested {
		return
	}
	p, err := state.LoadAgentPending(t.loop.StateDir)
	if err != nil {
		t.warn("%v; it starts again from this check", err)
	}
	if err := state.SaveAgentPending(t.loop.StateDir, t.nextAgentPending(p)); err != nil {
		t.warn("since when the agent has been pending was not recorded: %v", err)
	}
}

func (t *tick) nextAgentPending(p *state.AgentPending) *state.AgentPending {
	read := t.agentRead
	if t.stopRequested || read.result == agentReadGone || read.result == agentReadOK && !read.pending {
		return nil
	}
	if p != nil && (p.Identity != read.identity || t.now.Before(p.LastAt) || t.now.Sub(p.LastAt) > t.agentUnreadGap()) {
		p = nil
	}
	if !read.pending {
		return p
	}
	if p == nil {
		p = &state.AgentPending{Target: read.target, Identity: read.identity, Since: t.now}
	}
	p.LastAt = t.now
	p.Checks++
	return p
}
