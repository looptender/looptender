package decide

import "time"

const (
	MinLaneSlots = 2
	MaxLaneSlots = 50
)

const LaneSlotsWakeReason = "lane slots are free while other lanes work"

type LaneSlots struct {
	Slots        int
	Verified     bool
	Changed      bool
	AtCap        bool
	Overloaded   bool
	TurnEndKnown bool
	SinceTurnEnd time.Duration
}

func laneSlotsWake(in Input) bool {
	s, o := in.LaneSlots, in.Obs
	return s.Slots > 0 && o.ActiveChildren > 0 && o.ActiveChildren < s.Slots &&
		s.Verified && !o.ChildrenUnverified && s.Changed && !s.AtCap && !s.Overloaded &&
		o.State == Idle && !o.IdleUsageLimit && in.InWindow &&
		!o.RetryUnverified && !o.Retrying && o.Queued == 0 && o.Background == 0 &&
		!in.NetworkDown && !in.HostOverload && !in.SendsNearCap &&
		s.TurnEndKnown && s.SinceTurnEnd >= in.MinWakeInterval && in.SinceWake >= in.MinWakeInterval &&
		!idleSpaced(in) && !routeOrSpendPending(in)
}

func routeOrSpendPending(in Input) bool {
	if g := in.MeteredTurn; g != nil && g.Hold {
		return true
	}
	for _, rule := range []func(Input) (Decision, bool){decideQuotaSwitch, decideReserveSwitch, decideQuotaHold} {
		if _, due := rule(in); due {
			return true
		}
	}
	return in.SwitchBackReady
}

func LanesSettledOrWorking(c *DirectChildren) bool {
	if c == nil {
		return true
	}
	if !c.Complete {
		return false
	}
	for _, s := range c.States {
		switch s.Execution {
		case "active", "idle", "error":
		default:
			return false
		}
		if s.PendingInteraction {
			return false
		}
	}
	return true
}
