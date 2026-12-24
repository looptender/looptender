package decide

const (
	TurnCapReason     = "the turn reached its spending cap"
	TurnCapHoldReason = "turns kept reaching their spending cap; raise claude.max_budget_usd or split the work, then resume"
)

func StoppedByTurnCap(o Observation) bool {
	e := o.Evidence
	return o.State == Error && classOrUnknown(o.ErrorClass) == ErrUnknown && e.Source == "claude_result" &&
		(e.Category == "error_max_budget_usd" || e.Code == "budget_exhausted")
}

func turnCapHoldReason(in Input) string {
	if g := in.MeteredTurn; g != nil && g.Hold {
		return g.Reason
	}
	return TurnCapHoldReason
}
