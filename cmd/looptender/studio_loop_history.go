package main

import (
	"time"

	"github.com/looptender/looptender/internal/adapter/sessionpipe"
)

type studioContinuedIn struct {
	Key string     `json:"key,omitempty"`
	At  *time.Time `json:"at,omitempty"`
}

type studioSessionpipeWake struct {
	Since      *time.Time `json:"since,omitempty"`
	ForSeconds *int64     `json:"forSeconds,omitempty"`
	Text       string     `json:"text"`
	Held       bool       `json:"held,omitempty"`
	Outcome    string     `json:"outcome,omitempty"`
	Code       string     `json:"code,omitempty"`
	Until      *time.Time `json:"until,omitempty"`
}

func studioTimeOf(t *time.Time) *time.Time {
	if t == nil || t.IsZero() {
		return nil
	}
	at := *t
	return &at
}

func studioLineageOf(l *listLineage) *listLineage {
	if l == nil || l.Count < 1 {
		return nil
	}
	return &listLineage{Count: l.Count, From: l.From}
}

func studioContinuedInOf(a *archiveView) *studioContinuedIn {
	if a == nil || a.ContinuedIn == nil {
		return nil
	}
	return &studioContinuedIn{Key: a.ContinuedIn.Key, At: studioTimeOf(a.ContinuedIn.At)}
}

func studioMigrationReviewOf(r dockMigrationReview) *dockMigrationReview {
	if r.Availability == "" || r.Availability == "not_recorded" {
		return nil
	}
	r.ObservedAt = studioTimeOf(r.ObservedAt)
	return &r
}

func studioSessionpipeWakeOf(w *sessionpipeWakeStatus) *studioSessionpipeWake {
	if w == nil {
		return nil
	}
	if w.Held {
		out := &studioSessionpipeWake{Held: true, Outcome: w.Outcome, Code: sessionpipe.KnownWakeCode(w.Code), Until: studioTimeOf(w.Until), Text: "the next wake is held"}
		if out.Until != nil {
			out.Text = sessionpipeWakeHeldText(out.Outcome, out.Code, *out.Until)
		} else if out.Outcome == sessionpipe.WakeAnsweredByCopy {
			out.Text = sessionpipeWakeHeldText(out.Outcome, out.Code, time.Time{})
		}
		return out
	}
	if w.Outcome == sessionpipe.WakeNotSent {
		code := sessionpipe.KnownWakeCode(w.Code)
		return &studioSessionpipeWake{Outcome: w.Outcome, Code: code, Text: sessionpipe.NotListeningText(code)}
	}
	d := (time.Duration(w.ForSeconds) * time.Second).Truncate(time.Minute)
	seconds := int64(d / time.Second)
	return &studioSessionpipeWake{Since: studioTimeOf(&w.Since), ForSeconds: &seconds, Text: sessionpipeWakeRunningText(w.Since, d)}
}
