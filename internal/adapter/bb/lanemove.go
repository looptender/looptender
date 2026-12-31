package bb

import "github.com/looptender/looptender/internal/adapter"

func (a *Adapter) LaneSession(id string) (adapter.LaneSession, bool) {
	if _, direct := a.childProviders[id]; !direct || !childIDPattern.MatchString(id) || id == a.cfg.Thread {
		return nil, false
	}
	cfg := a.cfg
	cfg.Thread = id
	lane := NewWithRunner(cfg, a.run)
	lane.Timeout, lane.now = a.Timeout, a.now
	return lane, true
}

var _ adapter.LaneMover = (*Adapter)(nil)
