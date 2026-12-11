package decide

type InPlaceVerdict string

const (
	InPlaceReady         InPlaceVerdict = "in_place_ready"
	InPlaceAlreadySet    InPlaceVerdict = "in_place_already_set"
	InPlaceNotIdle       InPlaceVerdict = "not_at_turn_boundary"
	InPlaceOtherProvider InPlaceVerdict = "provider_differs"
	InPlaceUnreadable    InPlaceVerdict = "execution_options_unreadable"
	InPlaceConfirmed     InPlaceVerdict = "in_place_confirmed"
	InPlaceRefused       InPlaceVerdict = "in_place_refused"
	InPlaceUnknown       InPlaceVerdict = "in_place_unknown"
)

func (v InPlaceVerdict) Switched() bool {
	return v == InPlaceAlreadySet || v == InPlaceConfirmed
}

type InPlaceWant struct {
	Provider  string
	Model     string
	Reasoning string
}

type ThreadOptions struct {
	Read         bool
	State        State
	Queued       int
	Background   int
	Provider     string
	OptionsKnown bool
	Model        string
	Reasoning    string
	Permission   string
}

func atBoundary(o ThreadOptions) bool {
	return (o.State == Idle || o.State == Error) && o.Queued == 0 && o.Background == 0
}

func (w InPlaceWant) matches(o ThreadOptions) bool {
	return (w.Model == "" || o.Model == w.Model) && (w.Reasoning == "" || o.Reasoning == w.Reasoning)
}

func sameOptions(a, b ThreadOptions) bool {
	return a.Model == b.Model && a.Reasoning == b.Reasoning && a.Permission == b.Permission && a.Provider == b.Provider
}

func InPlaceBefore(want InPlaceWant, before ThreadOptions) InPlaceVerdict {
	switch {
	case want.Model == "" && want.Reasoning == "":
		return InPlaceUnreadable
	case !before.Read || !before.OptionsKnown:
		return InPlaceUnreadable
	case want.Provider != "" && before.Provider == "":
		return InPlaceUnreadable
	case want.Provider != "" && before.Provider != want.Provider:
		return InPlaceOtherProvider
	case !atBoundary(before):
		return InPlaceNotIdle
	case want.matches(before):
		return InPlaceAlreadySet
	}
	return InPlaceReady
}

func InPlaceAfter(want InPlaceWant, before ThreadOptions, refused bool, after ThreadOptions) InPlaceVerdict {
	readable := after.Read && after.OptionsKnown
	switch {
	case !readable:
		return InPlaceUnknown
	case refused && sameOptions(before, after) && atBoundary(after):
		return InPlaceRefused
	case refused:
		return InPlaceUnknown
	case after.Provider != before.Provider || after.Permission != before.Permission:
		return InPlaceUnknown
	case want.Model == "" && after.Model != before.Model, want.Reasoning == "" && after.Reasoning != before.Reasoning:
		return InPlaceUnknown
	case !atBoundary(after):
		return InPlaceUnknown
	case want.matches(after):
		return InPlaceConfirmed
	}
	return InPlaceUnknown
}

type UnsentBrief struct {
	SameThread bool
	OwnThread  bool
	Switched   bool
	OnRoute    bool
}

type UnsentHold string

const (
	UnsentNoHold    UnsentHold = ""
	UnsentSwitched  UnsentHold = "switched"
	UnsentAlreadyOn UnsentHold = "already_on"
	UnsentUnknown   UnsentHold = "unknown"
)

func HoldUnsentBrief(u UnsentBrief) UnsentHold {
	switch {
	case u.Switched && (u.SameThread || u.OwnThread):
		return UnsentSwitched
	case u.OnRoute && u.SameThread:
		return UnsentAlreadyOn
	}
	return UnsentNoHold
}
