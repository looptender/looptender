package decide

import "testing"

func TestInPlaceBefore(t *testing.T) {
	want := InPlaceWant{Provider: "claude-code", Model: "example-small-model", Reasoning: "low"}
	idle := ThreadOptions{Read: true, State: Idle, Provider: "claude-code", OptionsKnown: true, Model: "example-large-model", Reasoning: "high", Permission: "accept-edits"}
	with := func(f func(*ThreadOptions)) ThreadOptions {
		o := idle
		f(&o)
		return o
	}
	for name, tc := range map[string]struct {
		want   InPlaceWant
		before ThreadOptions
		v      InPlaceVerdict
	}{
		"idle and different":            {want, idle, InPlaceReady},
		"after an error turn":           {want, with(func(o *ThreadOptions) { o.State = Error }), InPlaceReady},
		"already on the route":          {want, with(func(o *ThreadOptions) { o.Model, o.Reasoning = "example-small-model", "low" }), InPlaceAlreadySet},
		"model only already set":        {InPlaceWant{Provider: "claude-code", Model: "example-large-model"}, idle, InPlaceAlreadySet},
		"a turn is running":             {want, with(func(o *ThreadOptions) { o.State = Active }), InPlaceNotIdle},
		"state unknown":                 {want, with(func(o *ThreadOptions) { o.State = Unknown }), InPlaceNotIdle},
		"a message is queued":           {want, with(func(o *ThreadOptions) { o.Queued = 1 }), InPlaceNotIdle},
		"a background agent is running": {want, with(func(o *ThreadOptions) { o.Background = 1 }), InPlaceNotIdle},
		"another provider":              {want, with(func(o *ThreadOptions) { o.Provider = "codex" }), InPlaceOtherProvider},
		"provider not reported":         {want, with(func(o *ThreadOptions) { o.Provider = "" }), InPlaceUnreadable},
		"provider not asked for":        {InPlaceWant{Model: "example-small-model"}, with(func(o *ThreadOptions) { o.Provider = "" }), InPlaceReady},
		"show failed":                   {want, ThreadOptions{}, InPlaceUnreadable},
		"no execution options":          {want, with(func(o *ThreadOptions) { o.OptionsKnown = false }), InPlaceUnreadable},
		"nothing to change":             {InPlaceWant{Provider: "claude-code"}, idle, InPlaceUnreadable},
	} {
		if got := InPlaceBefore(tc.want, tc.before); got != tc.v {
			t.Errorf("%s: %s, want %s", name, got, tc.v)
		}
	}
}

func TestInPlaceAfter(t *testing.T) {
	want := InPlaceWant{Provider: "claude-code", Model: "example-small-model", Reasoning: "low"}
	before := ThreadOptions{Read: true, State: Error, Provider: "claude-code", OptionsKnown: true, Model: "example-large-model", Reasoning: "high", Permission: "accept-edits"}
	switched := before
	switched.Model, switched.Reasoning = "example-small-model", "low"
	with := func(o ThreadOptions, f func(*ThreadOptions)) ThreadOptions {
		f(&o)
		return o
	}
	for name, tc := range map[string]struct {
		refused bool
		after   ThreadOptions
		v       InPlaceVerdict
	}{
		"took effect":                      {false, switched, InPlaceConfirmed},
		"reported done, nothing changed":   {false, before, InPlaceUnknown},
		"only the model changed":           {false, with(switched, func(o *ThreadOptions) { o.Reasoning = "high" }), InPlaceUnknown},
		"permission changed":               {false, with(switched, func(o *ThreadOptions) { o.Permission = "full" }), InPlaceUnknown},
		"provider changed":                 {false, with(switched, func(o *ThreadOptions) { o.Provider = "codex" }), InPlaceUnknown},
		"a turn started meanwhile":         {false, with(switched, func(o *ThreadOptions) { o.State = Active }), InPlaceUnknown},
		"a message was queued meanwhile":   {false, with(switched, func(o *ThreadOptions) { o.Queued = 1 }), InPlaceUnknown},
		"cannot read afterwards":           {false, ThreadOptions{}, InPlaceUnknown},
		"options gone afterwards":          {false, with(switched, func(o *ThreadOptions) { o.OptionsKnown = false }), InPlaceUnknown},
		"refused and unchanged":            {true, before, InPlaceRefused},
		"refused but changed":              {true, switched, InPlaceUnknown},
		"refused, unchanged, turn started": {true, with(before, func(o *ThreadOptions) { o.State = Active }), InPlaceUnknown},
		"refused and unreadable":           {true, ThreadOptions{}, InPlaceUnknown},
	} {
		if got := InPlaceAfter(want, before, tc.refused, tc.after); got != tc.v {
			t.Errorf("%s: %s, want %s", name, got, tc.v)
		}
	}
	modelOnly := InPlaceWant{Provider: "claude-code", Model: "example-small-model"}
	if got := InPlaceAfter(modelOnly, before, false, with(before, func(o *ThreadOptions) { o.Model = "example-small-model" })); got != InPlaceConfirmed {
		t.Errorf("model only, effort kept: %s", got)
	}
	if got := InPlaceAfter(modelOnly, before, false, with(before, func(o *ThreadOptions) { o.Model, o.Reasoning = "example-small-model", "medium" })); got != InPlaceUnknown {
		t.Errorf("model only, effort changed: %s", got)
	}
	effortOnly := InPlaceWant{Provider: "claude-code", Reasoning: "low"}
	if got := InPlaceAfter(effortOnly, before, false, with(before, func(o *ThreadOptions) { o.Model, o.Reasoning = "example-small-model", "low" })); got != InPlaceUnknown {
		t.Errorf("effort only, model changed: %s", got)
	}
	if !InPlaceConfirmed.Switched() || !InPlaceAlreadySet.Switched() || InPlaceUnknown.Switched() || InPlaceRefused.Switched() {
		t.Error("Switched")
	}
}

func TestHoldUnsentBrief(t *testing.T) {
	for name, tc := range map[string]struct {
		u    UnsentBrief
		want UnsentHold
	}{
		"switched on the thread the loop is on":        {UnsentBrief{SameThread: true, OwnThread: true, Switched: true, OnRoute: true}, UnsentSwitched},
		"switched two fallbacks on another thread":     {UnsentBrief{SameThread: true, Switched: true, OnRoute: true}, UnsentSwitched},
		"switched the loop's thread from another one":  {UnsentBrief{OwnThread: true, Switched: true, OnRoute: true}, UnsentSwitched},
		"already on the route, same thread":            {UnsentBrief{SameThread: true, OwnThread: true, OnRoute: true}, UnsentAlreadyOn},
		"already on the route, entered from elsewhere": {UnsentBrief{OwnThread: true, OnRoute: true}, UnsentNoHold},
		"no model to set on the same thread":           {UnsentBrief{SameThread: true, OwnThread: true}, UnsentNoHold},
		"another thread, nothing switched":             {UnsentBrief{}, UnsentNoHold},
		"another thread switched, not the loop's own":  {UnsentBrief{Switched: true, OnRoute: true}, UnsentNoHold},
	} {
		if got := HoldUnsentBrief(tc.u); got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
}
