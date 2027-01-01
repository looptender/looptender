package decide

import (
	"testing"
	"time"
)

func TestQuiet(t *testing.T) {
	now := time.Date(2026, 3, 6, 12, 0, 0, 0, time.UTC)
	since := now.Add(-3 * time.Hour)
	known := func(o Observation) QuietInput {
		return QuietInput{ObsKnown: true, Obs: o, Now: now, Since: since, Troubled: 3 * time.Hour, LimitPatience: 6 * time.Hour, SilentAfter: 2 * time.Hour}
	}
	with := func(o Observation, change func(*QuietInput)) QuietInput {
		in := known(o)
		change(&in)
		return in
	}
	failed := Observation{State: Error, ErrorClass: ErrUnknown}
	limited := Observation{State: Error, ErrorClass: ErrRateLimit}
	ahead := limited
	ahead.ResetsAt = now.Add(time.Hour)
	for name, c := range map[string]struct {
		in    QuietInput
		kind  QuietKind
		cause QuietCause
	}{
		"unknown error":           {known(failed), QuietTrouble, QuietError},
		"unknown error, held":     {with(failed, func(in *QuietInput) { in.Held = true }), QuietFinished, ""},
		"outside the window":      {with(failed, func(in *QuietInput) { in.OutsideWindow = true }), QuietFinished, ""},
		"yielded":                 {with(failed, func(in *QuietInput) { in.Yielded = true }), QuietExplained, ""},
		"already reported":        {with(failed, func(in *QuietInput) { in.Reported = true }), QuietExplained, ""},
		"network already told":    {with(failed, func(in *QuietInput) { in.NetworkTold = true }), QuietExplained, ""},
		"network":                 {known(Observation{State: Error, ErrorClass: ErrNetwork}), QuietTrouble, QuietNetwork},
		"overloaded":              {known(Observation{State: Error, ErrorClass: ErrOverloaded}), QuietTrouble, QuietOverloaded},
		"refused":                 {known(Observation{State: Error, ErrorClass: ErrRefused}), QuietTrouble, QuietRefused},
		"queued after an error":   {known(Observation{State: Error, ErrorClass: ErrUnknown, Queued: 1}), QuietTrouble, QuietQueued},
		"provider retry":          {known(Observation{State: Error, ErrorClass: ErrUnknown, Retrying: true}), QuietTrouble, QuietProviderRetry},
		"limit without a reset":   {known(limited), QuietTrouble, QuietLimit},
		"limit with a reset":      {known(ahead), QuietExplained, QuietLimit},
		"limit, reset keeps on":   {with(ahead, func(in *QuietInput) { in.Troubled = 6 * time.Hour }), QuietTrouble, QuietLimit},
		"limit already told":      {with(limited, func(in *QuietInput) { in.LimitTold = true }), QuietExplained, QuietLimit},
		"limit seen while idle":   {known(Observation{State: Idle, IdleUsageLimit: true}), QuietTrouble, QuietLimit},
		"idle":                    {known(Observation{State: Idle}), QuietFinished, ""},
		"idle, queued":            {known(Observation{State: Idle, Queued: 1}), QuietTrouble, QuietQueued},
		"idle, lanes work":        {known(Observation{State: Idle, ActiveChildren: 2, Queued: 1}), QuietExplained, ""},
		"idle, background work":   {known(Observation{State: Idle, Background: 1}), QuietExplained, ""},
		"idle, unverified":        {known(Observation{State: Idle, RetryUnverified: true}), QuietTrouble, QuietUnverified},
		"error, lanes work":       {known(Observation{State: Error, ErrorClass: ErrUnknown, ActiveChildren: 2}), QuietTrouble, QuietError},
		"active":                  {known(Observation{State: Active, Turn: &TurnActivity{LastActivityAt: now.Add(-time.Minute)}}), QuietExplained, ""},
		"active, silent":          {known(Observation{State: Active, Turn: &TurnActivity{LastActivityAt: since}}), QuietTrouble, QuietSilentTurn},
		"active, tool running":    {known(Observation{State: Active, Turn: &TurnActivity{LastActivityAt: since, ToolsRunning: true}}), QuietExplained, ""},
		"active, hung":            {with(Observation{State: Active}, func(in *QuietInput) { in.HungTurn = true }), QuietTrouble, QuietSilentTurn},
		"active, a turn finished": {known(Observation{State: Active, TurnCompletedAt: now.Add(-time.Hour)}), QuietFinished, ""},
		"active, an older finish": {known(Observation{State: Active, TurnCompletedAt: since.Add(-time.Hour), Turn: &TurnActivity{LastActivityAt: since}}), QuietTrouble, QuietSilentTurn},
		"pending":                 {known(Observation{State: Pending}), QuietTrouble, QuietPending},
		"stopping":                {known(Observation{State: Stopping}), QuietTrouble, QuietStopping},
		"waiting on a person":     {known(Observation{State: Active, AwaitingInput: true}), QuietFinished, ""},
		"state unknown":           {known(Observation{State: Unknown}), QuietTrouble, QuietUnread},
		"observed only, silent":   {with(Observation{State: Unknown}, func(in *QuietInput) { in.ObservedOnly = true }), QuietExplained, ""},
		"observed only, error":    {with(failed, func(in *QuietInput) { in.ObservedOnly = true }), QuietTrouble, QuietError},
		"read failed":             {QuietInput{ReadFailed: true, Now: now}, QuietTrouble, QuietUnread},
		"never looked":            {QuietInput{Now: now}, QuietTrouble, QuietNotReached},
		"a state nobody has seen": {known(Observation{State: "example_new_state"}), QuietTrouble, QuietUnread},
	} {
		if got := Quiet(c.in); got.Kind != c.kind || got.Cause != c.cause {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
