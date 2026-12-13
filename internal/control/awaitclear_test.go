package control

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func TestClearAwaitUserClearsOnlyTheAwaitUserHold(t *testing.T) {
	at := time.Date(2026, 12, 14, 9, 0, 0, 0, time.UTC)
	owner := &Ownership{ThreadID: "thr_example_owner", Generation: 3}
	origin := &HoldOrigin{Kind: HoldOriginOwnerRequest, Thread: "thr_example_owner", Generation: 3, At: at}
	question := &Question{ID: "q_0123456789abcdef"}
	briefs := []Brief{{Action: "handoff", Target: "fallback-a"}}
	open := &OpenQuestion{Note: "earlier question", At: at}
	cases := []struct {
		name  string
		in    File
		want  File
		clear AwaitClear
		err   error
	}{
		{
			name:  "await-user alone",
			in:    File{Enabled: true, AwaitingUser: true, AwaitingOrigin: origin, Note: "publish the example release?", Ownership: owner},
			want:  File{Enabled: true, Ownership: owner},
			clear: AwaitClear{NoteCleared: true, Remaining: []string{}},
		},
		{
			name:  "await-user with a spent episode, a brief hold and a question",
			in:    File{Enabled: true, AwaitingUser: true, EpisodeHold: true, BriefHold: briefs, Question: question},
			want:  File{Enabled: true},
			clear: AwaitClear{NewEpisode: true, Question: true, Briefs: briefs, Remaining: []string{}},
		},
		{
			name:  "a pause stays with its note",
			in:    File{Enabled: true, Paused: true, AwaitingUser: true, Note: "paused for the example audit"},
			want:  File{Enabled: true, Paused: true, Note: "paused for the example audit"},
			clear: AwaitClear{Remaining: []string{"paused"}},
		},
		{
			name:  "a stop stays with its lanes request",
			in:    File{Enabled: true, Stop: true, StopLanesAt: &at, StopLanesDropQueued: true, AwaitingUser: true},
			want:  File{Enabled: true, Stop: true, StopLanesAt: &at, StopLanesDropQueued: true},
			clear: AwaitClear{Remaining: []string{"stop requested"}},
		},
		{
			name:  "completion and its open question stay",
			in:    File{Enabled: true, Completed: true, OpenQuestion: open, AwaitingUser: true},
			want:  File{Enabled: true, Completed: true, OpenQuestion: open},
			clear: AwaitClear{Remaining: []string{"completed"}},
		},
		{
			name:  "turned off stays off",
			in:    File{AwaitingUser: true, Paused: true, Stop: true},
			want:  File{Paused: true, Stop: true},
			clear: AwaitClear{Remaining: []string{"turned off", "stop requested", "paused"}},
		},
		{
			name:  "nothing awaiting changes nothing",
			in:    File{Enabled: true, Paused: true, Note: "paused by a person"},
			want:  File{Enabled: true, Paused: true, Note: "paused by a person"},
			clear: AwaitClear{Remaining: []string{"paused"}},
			err:   ErrNotAwaiting,
		},
		{
			name:  "a self-resume record is kept",
			in:    File{Enabled: true, AwaitingUser: true, SelfResumed: &SelfResume{Thread: "thr_example_owner", Hold: HoldOriginTransfer, At: at}},
			want:  File{Enabled: true, SelfResumed: &SelfResume{Thread: "thr_example_owner", Hold: HoldOriginTransfer, At: at}},
			clear: AwaitClear{Remaining: []string{}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.in
			got, err := ClearAwaitUser(&f)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error %v, want %v", err, tc.err)
			}
			if !reflect.DeepEqual(f, tc.want) {
				t.Errorf("control after\n got %+v\nwant %+v", f, tc.want)
			}
			if !reflect.DeepEqual(got, tc.clear) {
				t.Errorf("result\n got %+v\nwant %+v", got, tc.clear)
			}
		})
	}
}

func TestRemainingHoldsNamesEveryHold(t *testing.T) {
	cases := []struct {
		in   File
		want []string
	}{
		{File{Enabled: true}, []string{}},
		{File{Enabled: true, AwaitingUser: true}, []string{"awaiting a person"}},
		{File{SupersededBy: "example-next", Enabled: true}, []string{"superseded"}},
		{File{Enabled: true, Stop: true, Paused: true, AwaitingUser: true, Completed: true}, []string{"stop requested", "paused", "awaiting a person", "completed"}},
	}
	for _, tc := range cases {
		if got := RemainingHolds(tc.in); !reflect.DeepEqual(got, tc.want) {
			t.Errorf("RemainingHolds(%+v) = %v, want %v", tc.in, got, tc.want)
		}
	}
}
