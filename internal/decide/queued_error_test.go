package decide

import (
	"strings"
	"testing"
	"time"
)

// An errored session whose queued messages are never dispatched is held for
// a person after SilentRetryPatience, and never sent anything.
func TestQueuedAfterErrorIsBounded(t *testing.T) {
	m := time.Minute
	patience := SilentRetryPatience(30*m, 60*m, 0) // base(): 30m stall, 60m wake interval, no nudges
	for _, tc := range []struct {
		name   string
		mut    func(*Input)
		action Action
		reason string
	}{
		{"not yet observed", func(*Input) {}, None, "messages already queued after error"},
		{"just under the patience waits", func(i *Input) { i.QueuedErrorFor = patience - time.Second }, None, "messages already queued after error"},
		{"at the patience holds", func(i *Input) { i.QueuedErrorFor = patience }, AwaitUser, QueuedErrorHoldReason + " for 1h30m0s"},
		{"more nudges, more patience", func(i *Input) { i.QueuedErrorFor, i.MaxNudges = patience, 3 }, None, "messages already queued after error"},
		{"network down never holds", func(i *Input) { i.QueuedErrorFor, i.NetworkDown = patience, true }, None, NetworkDownReason},
		{"fresh provider retry waits", func(i *Input) { i.QueuedErrorFor, i.Obs.Retrying = patience, true }, None, "provider is retrying the turn"},
		{"unverified retry evidence waits", func(i *Input) { i.QueuedErrorFor, i.Obs.RetryUnverified = patience, true }, None, "provider retry state unverified"},
		{"stop wins", func(i *Input) { i.QueuedErrorFor, i.Control.Stop = patience, true }, None, "stop requested; session not running"},
		{"pause wins", func(i *Input) { i.QueuedErrorFor, i.Control.Paused = patience, true }, None, "paused"},
		{"existing hold wins", func(i *Input) { i.QueuedErrorFor, i.Control.AwaitingUser = patience, true }, None, "awaiting user"},
		{"outside window waits", func(i *Input) { i.QueuedErrorFor, i.InWindow = patience, false }, None, "outside window"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := base()
			in.Obs = Observation{State: Error, ErrorClass: ErrUnknown, RetryKnown: true, Queued: 1}
			tc.mut(&in)
			d := Decide(in)
			if d.Action != tc.action || d.Reason != tc.reason {
				t.Fatalf("got %s %q, want %s %q", d.Action, d.Reason, tc.action, tc.reason)
			}
			if d.Action == AwaitUser && (!d.EpisodeSpent || !strings.HasPrefix(d.Reason, QueuedErrorHoldReason)) {
				t.Fatalf("hold not an episode hold: %+v", d)
			}
		})
	}
}
