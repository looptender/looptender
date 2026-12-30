package decide

import "time"

const (
	ModelSwitchRequestTTL     = 30 * time.Minute
	ModelSwitchUnconfirmedFor = 24 * time.Hour
)

type SwitchState string

const (
	SwitchPending           SwitchState = "pending"
	SwitchApplyUnconfirmed  SwitchState = "apply_unconfirmed"
	SwitchInForce           SwitchState = "in_force"
	SwitchRevertUnconfirmed SwitchState = "revert_unconfirmed"
	SwitchReverted          SwitchState = "reverted"
	SwitchEndedLeft         SwitchState = "ended_left"
	SwitchEndedElsewhere    SwitchState = "ended_elsewhere"
	SwitchExpired           SwitchState = "expired"
	SwitchRefused           SwitchState = "refused"
	SwitchStoodDown         SwitchState = "stood_down"
)

func (s SwitchState) Applied() bool {
	return s == SwitchApplyUnconfirmed || s == SwitchInForce || s == SwitchRevertUnconfirmed
}

func (s SwitchState) Live() bool { return s == SwitchPending || s.Applied() }

type SwitchPart struct {
	Set       string
	Before    string
	Replaced  string
	StoodDown bool
}

func (p SwitchPart) claimed() bool { return p.Set != "" && !p.StoodDown }

func (p SwitchPart) onThread(s SwitchState) string {
	if s == SwitchPending {
		return p.Replaced
	}
	return p.Set
}

type SwitchRecord struct {
	State       SwitchState
	Route       string
	Provider    string
	Model       SwitchPart
	Effort      SwitchPart
	ConfirmedAt time.Time
	EndsAt      time.Time
}

func (r SwitchRecord) carries() bool {
	return r.State == SwitchPending && (r.Model.Replaced != "" || r.Effort.Replaced != "")
}

type SwitchBounds struct {
	OutsidePolicy bool
	AboveCeiling  bool
	RouteRefuses  bool
}

type SwitchRequest struct {
	Record   SwitchRecord
	Bounds   SwitchBounds
	Readable bool
	Granted  bool
}

type ModelSwitchInput struct {
	Control     Control
	Superseded  bool
	Now         time.Time
	Record      *SwitchRecord
	Bounds      SwitchBounds
	Request     *SwitchRequest
	Refusal     bool
	Route       string
	SetsPerTurn bool
	Thread      ThreadOptions
}

type SwitchVerdict string

const (
	SwitchDoNone                 SwitchVerdict = "none"
	SwitchDoStopped              SwitchVerdict = "stopped"
	SwitchDoHeld                 SwitchVerdict = "held"
	SwitchDoRefused              SwitchVerdict = "refused"
	SwitchDoWaitRefusal          SwitchVerdict = "wait_refusal"
	SwitchDoReplace              SwitchVerdict = "replace"
	SwitchDoWaitRoute            SwitchVerdict = "wait_route"
	SwitchDoWaitBoundary         SwitchVerdict = "wait_boundary"
	SwitchDoWaitRead             SwitchVerdict = "wait_read"
	SwitchDoApply                SwitchVerdict = "apply"
	SwitchDoExpired              SwitchVerdict = "expired"
	SwitchDoInForce              SwitchVerdict = "in_force"
	SwitchDoApplyUnconfirmed     SwitchVerdict = "apply_unconfirmed"
	SwitchDoStandDown            SwitchVerdict = "stand_down"
	SwitchDoRevert               SwitchVerdict = "revert"
	SwitchDoRevertAgain          SwitchVerdict = "revert_again"
	SwitchDoEndedLeft            SwitchVerdict = "ended_left"
	SwitchDoEndedElsewhere       SwitchVerdict = "ended_elsewhere"
	SwitchDoStandDownUnconfirmed SwitchVerdict = "stand_down_unconfirmed"
)

type SwitchRefusal string

const (
	SwitchUnreadable    SwitchRefusal = "request_unreadable"
	SwitchNotGranted    SwitchRefusal = "not_granted"
	SwitchRequestOld    SwitchRefusal = "request_expired"
	SwitchOutsidePolicy SwitchRefusal = "outside_model_policy"
	SwitchAboveCeiling  SwitchRefusal = "above_effort_ceiling"
	SwitchRouteRefuses  SwitchRefusal = "route_refuses"
	SwitchOtherProvider SwitchRefusal = "provider_differs"
)

type SwitchParts struct {
	Model  bool
	Effort bool
}

func (p SwitchParts) any() bool { return p.Model || p.Effort }

type SwitchOutcome struct {
	Verdict SwitchVerdict
	Refusal SwitchRefusal
	Parts   SwitchParts
}

func ModelSwitch(in ModelSwitchInput) SwitchOutcome {
	c := in.Control
	switch {
	case c.Stop:
		return SwitchOutcome{Verdict: SwitchDoStopped}
	case !c.Enabled || in.Superseded || c.Paused || c.AwaitingUser || c.Completed:
		return SwitchOutcome{Verdict: SwitchDoHeld}
	}
	live := in.Record != nil && in.Record.State.Live()
	if live && in.Now.Before(in.Record.ConfirmedAt) {
		return SwitchOutcome{Verdict: SwitchDoNone}
	}
	if in.Request == nil {
		if !live {
			return SwitchOutcome{Verdict: SwitchDoNone}
		}
		return in.judge(*in.Record, in.Bounds)
	}
	if why := in.requestRefusal(); why != "" {
		if !live {
			return SwitchOutcome{Verdict: SwitchDoRefused, Refusal: why}
		}
		out := in.judge(*in.Record, in.Bounds)
		if out.Refusal == "" {
			out.Refusal = why
		}
		return out
	}
	if live {
		if in.Refusal {
			return SwitchOutcome{Verdict: SwitchDoWaitRefusal}
		}
		return SwitchOutcome{Verdict: SwitchDoReplace}
	}
	request := in.Request.Record
	request.State = SwitchPending
	return in.judge(request, in.Request.Bounds)
}

func (in ModelSwitchInput) requestRefusal() SwitchRefusal {
	r := in.Request
	age := in.Now.Sub(r.Record.ConfirmedAt)
	switch {
	case !r.Readable:
		return SwitchUnreadable
	case !r.Granted:
		return SwitchNotGranted
	case age < 0 || age > ModelSwitchRequestTTL:
		return SwitchRequestOld
	}
	return in.outside(r.Record, r.Bounds)
}

func (in ModelSwitchInput) outside(r SwitchRecord, b SwitchBounds) SwitchRefusal {
	switch {
	case b.OutsidePolicy:
		return SwitchOutsidePolicy
	case b.AboveCeiling:
		return SwitchAboveCeiling
	case b.RouteRefuses:
		return SwitchRouteRefuses
	case in.Route == r.Route && in.Thread.Provider != "" && in.Thread.Provider != r.Provider:
		return SwitchOtherProvider
	}
	return ""
}

func (in ModelSwitchInput) judge(r SwitchRecord, b SwitchBounds) SwitchOutcome {
	var why SwitchRefusal
	if r.State == SwitchPending {
		why = in.outside(r, b)
	}
	ended := r.State == SwitchRevertUnconfirmed || !in.Now.Before(r.EndsAt)
	switch {
	case why != "" && !r.carries():
		return SwitchOutcome{Verdict: SwitchDoRefused, Refusal: why}
	case in.Refusal:
		return SwitchOutcome{Verdict: SwitchDoWaitRefusal, Refusal: why}
	case r.State == SwitchPending && ended && !r.carries():
		return SwitchOutcome{Verdict: SwitchDoExpired}
	case ended || why != "":
		out := in.end(r)
		out.Refusal = why
		return out
	case r.State == SwitchPending:
		return in.apply(r)
	}
	return in.during(r)
}

func (in ModelSwitchInput) apply(r SwitchRecord) SwitchOutcome {
	switch {
	case in.Route != r.Route:
		return SwitchOutcome{Verdict: SwitchDoWaitRoute}
	case !atBoundary(in.Thread):
		return SwitchOutcome{Verdict: SwitchDoWaitBoundary}
	case !in.readable(r):
		return SwitchOutcome{Verdict: SwitchDoWaitRead}
	}
	return SwitchOutcome{Verdict: SwitchDoApply, Parts: SwitchParts{Model: r.Model.claimed(), Effort: r.Effort.claimed()}}
}

func (in ModelSwitchInput) during(r SwitchRecord) SwitchOutcome {
	switch {
	case in.Route != r.Route:
		return SwitchOutcome{Verdict: SwitchDoWaitRoute}
	case !in.readable(r):
		return SwitchOutcome{Verdict: SwitchDoWaitRead}
	}
	changed := SwitchParts{
		Model:  r.Model.claimed() && !in.holds(r, r.Model.Set, in.Thread.Model),
		Effort: r.Effort.claimed() && !in.holds(r, r.Effort.Set, in.Thread.Reasoning),
	}
	switch {
	case !changed.any():
		return SwitchOutcome{Verdict: SwitchDoInForce}
	case r.State == SwitchApplyUnconfirmed:
		return SwitchOutcome{Verdict: SwitchDoApplyUnconfirmed}
	}
	return SwitchOutcome{Verdict: SwitchDoStandDown, Parts: changed}
}

func (in ModelSwitchInput) end(r SwitchRecord) SwitchOutcome {
	again := r.State == SwitchRevertUnconfirmed
	switch {
	case !atBoundary(in.Thread):
		return SwitchOutcome{Verdict: SwitchDoWaitBoundary}
	case in.Route != r.Route:
		return SwitchOutcome{Verdict: SwitchDoEndedElsewhere}
	case again && in.Now.Sub(r.EndsAt) >= ModelSwitchUnconfirmedFor:
		return SwitchOutcome{Verdict: SwitchDoStandDownUnconfirmed}
	case !in.readable(r):
		return SwitchOutcome{Verdict: SwitchDoWaitRead}
	}
	ours := func(p SwitchPart, reported string) bool {
		if !p.claimed() || p.onThread(r.State) == "" || p.Before == "" && !in.SetsPerTurn {
			return false
		}
		return in.holds(r, p.onThread(r.State), reported) ||
			r.State != SwitchInForce && p.Replaced != "" && in.holds(r, p.Replaced, reported) ||
			again && in.holds(r, p.Before, reported)
	}
	parts := SwitchParts{Model: ours(r.Model, in.Thread.Model), Effort: ours(r.Effort, in.Thread.Reasoning)}
	switch {
	case !parts.any():
		return SwitchOutcome{Verdict: SwitchDoEndedLeft}
	case again:
		return SwitchOutcome{Verdict: SwitchDoRevertAgain, Parts: parts}
	}
	return SwitchOutcome{Verdict: SwitchDoRevert, Parts: parts}
}

func (in ModelSwitchInput) readable(r SwitchRecord) bool {
	o := in.Thread
	return in.SetsPerTurn || o.Read && o.OptionsKnown && o.Provider != "" &&
		(!r.Model.claimed() || o.Model != "") && (!r.Effort.claimed() || o.Reasoning != "")
}

func (in ModelSwitchInput) holds(r SwitchRecord, value, reported string) bool {
	return in.SetsPerTurn || in.Thread.Provider == r.Provider && value == reported
}

func ReplaceSwitch(first, next SwitchRecord) SwitchRecord {
	next.State = SwitchPending
	if !first.State.Applied() && !first.carries() || first.Route != next.Route || first.Provider != next.Provider {
		return next
	}
	next.Model = replacePart(first.State, first.Model, next.Model)
	next.Effort = replacePart(first.State, first.Effort, next.Effort)
	return next
}

func replacePart(state SwitchState, first, next SwitchPart) SwitchPart {
	on := first.onThread(state)
	if !first.claimed() || on == "" {
		return next
	}
	if next.Set == "" {
		next.Set = on
	}
	next.Before, next.Replaced = first.Before, on
	return next
}
