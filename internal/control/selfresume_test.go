package control

import (
	"errors"
	"testing"
	"time"
)

func TestDecideSelfResume(t *testing.T) {
	const owner, lane, previous, other = "thr_owner", "thr_lane", "thr_previous", "thr_other"
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	own := func(kind string, thread string, generation uint64) *HoldOrigin {
		return &HoldOrigin{Kind: kind, Thread: thread, Generation: generation, At: at}
	}
	held := func(origin *HoldOrigin, mutate ...func(*File)) File {
		f := File{Enabled: true, AwaitingUser: true, AwaitingOrigin: origin, BBTarget: owner,
			Ownership: &Ownership{ThreadID: owner, Generation: 3, Followed: &Followed{Base: 2, From: []string{previous}}}}
		for _, m := range mutate {
			m(&f)
		}
		return f
	}
	tests := []struct {
		name    string
		caller  string
		f       File
		earlier bool
		want    string
	}{
		{"owner clears the hold its transfer left", owner, held(own(HoldOriginTransfer, owner, 3)), false, HoldOriginTransfer},
		{"owner clears its own await-user request", owner, held(own(HoldOriginOwnerRequest, owner, 3)), false, HoldOriginOwnerRequest},
		{"owner clears a hold an earlier apply left", owner, held(nil), true, HoldOriginTransfer},
		{"owner clears its own hold under a person's pause", owner, held(own(HoldOriginOwnerRequest, owner, 3), func(f *File) { f.Paused = true }), false, HoldOriginOwnerRequest},
		{"owner clears its own hold under a stop", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.Stop = true }), false, HoldOriginTransfer},
		{"no origin is a person's hold", owner, held(nil), false, ""},
		{"unknown origin kind", owner, held(own("unclassified", owner, 3)), false, ""},
		{"lane refused", lane, held(own(HoldOriginOwnerRequest, owner, 3)), false, ""},
		{"predecessor refused", previous, held(own(HoldOriginTransfer, owner, 3)), false, ""},
		{"another coordinator refused", other, held(own(HoldOriginTransfer, owner, 3)), true, ""},
		{"unknown caller refused", "", held(own(HoldOriginOwnerRequest, owner, 3)), false, ""},
		{"stale generation refused", owner, held(own(HoldOriginOwnerRequest, owner, 2)), false, ""},
		{"newer generation refused", owner, held(own(HoldOriginTransfer, owner, 4)), false, ""},
		{"origin for a predecessor refused", owner, held(own(HoldOriginOwnerRequest, previous, 3)), false, ""},
		{"no owner refused", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.Ownership = nil }), false, ""},
		{"not awaiting refused", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.AwaitingUser = false; f.Paused = true }), false, ""},
		{"refusal question stays a person's", owner, held(own(HoldOriginOwnerRequest, owner, 3), func(f *File) { f.Question = &Question{Kind: QuestionRefused} }), false, ""},
		{"account restriction stays a person's", owner, held(own(HoldOriginOwnerRequest, owner, 3), func(f *File) { f.Question = &Question{Kind: QuestionRestricted} }), true, ""},
		{"spent error budget stays a person's", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.EpisodeHold = true }), false, ""},
		{"unconfirmed brief stays a person's", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.BriefHold = []Brief{{Action: "handoff", Target: "spare"}} }), false, ""},
		{"pending transfer refused", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.PendingTransfer = &PendingBBTransfer{} }), false, ""},
		{"superseded refused", owner, held(own(HoldOriginTransfer, owner, 3), func(f *File) { f.SupersededBy = "example-next" }), false, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := DecideSelfResume(SelfResumeRequest{Caller: tc.caller, Control: tc.f, EarlierTransferHold: tc.earlier})
			if got != tc.want {
				t.Fatalf("hold = %q, want %q (err %v)", got, tc.want, err)
			}
			if tc.want == "" && !errors.Is(err, ErrNotSelfResumable) {
				t.Fatalf("err = %v, want ErrNotSelfResumable", err)
			}
			if tc.want != "" && err != nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestApplySelfResumeClearsOnlyItsHold(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name     string
		f        File
		wantNote string
	}{
		{"alone", File{Enabled: true, AwaitingUser: true, Note: "asked"}, ""},
		{"under a pause", File{Enabled: true, AwaitingUser: true, Paused: true, Note: "paused by a person"}, "paused by a person"},
		{"under a stop", File{Enabled: true, AwaitingUser: true, Stop: true, Note: "stop"}, "stop"},
		{"after completion", File{Enabled: true, AwaitingUser: true, Completed: true, Note: "done"}, "done"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := tc.f
			f.Ownership = &Ownership{ThreadID: "thr_owner", Generation: 3}
			f.AwaitingOrigin = &HoldOrigin{Kind: HoldOriginOwnerRequest, Thread: "thr_owner", Generation: 3}
			ApplySelfResume(&f, HoldOriginOwnerRequest, at)
			if f.AwaitingUser || f.AwaitingOrigin != nil || f.Note != tc.wantNote {
				t.Fatalf("after self-resume: awaiting %v origin %v note %q", f.AwaitingUser, f.AwaitingOrigin, f.Note)
			}
			if f.Paused != tc.f.Paused || f.Stop != tc.f.Stop || f.Completed != tc.f.Completed {
				t.Fatalf("other holds changed: %+v", f)
			}
			want := SelfResume{Thread: "thr_owner", Generation: 3, Hold: HoldOriginOwnerRequest, At: at}
			if f.SelfResumed == nil || *f.SelfResumed != want {
				t.Fatalf("record = %+v, want %+v", f.SelfResumed, want)
			}
		})
	}
}

func TestAwaitOrigin(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	prior := &HoldOrigin{Kind: HoldOriginTransfer, Thread: "thr_owner", Generation: 3, At: at}
	tests := []struct {
		name        string
		wasAwaiting bool
		prior       *HoldOrigin
		ownerThread bool
		want        *HoldOrigin
	}{
		{"owner thread starts a hold", false, nil, true, &HoldOrigin{Kind: HoldOriginOwnerRequest, Thread: "thr_owner", Generation: 3, At: at}},
		{"owner thread adds to its own hold", true, prior, true, prior},
		{"owner thread adds to a person's hold", true, nil, true, nil},
		{"a person starts a hold", false, nil, false, nil},
		{"a person adds to the owner's hold", true, prior, false, nil},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := AwaitOrigin(tc.wasAwaiting, tc.prior, tc.ownerThread, "thr_owner", 3, at)
			if (got == nil) != (tc.want == nil) || (got != nil && *got != *tc.want) {
				t.Fatalf("origin = %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestTransferHold(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	tests := []struct {
		name         string
		wasAwaiting  bool
		takeOver     bool
		paused       bool
		want         string
		wantAwaiting bool
		wantOrigin   bool
	}{
		{"take-over of a running loop adds no hold", false, true, false, TransferHoldRelease, false, false},
		{"take-over keeps a person's pause", false, true, true, TransferHoldRelease, false, false},
		{"take-over keeps an earlier await-user", true, true, false, TransferHoldKept, true, false},
		{"a person's move holds for the new owner", false, false, false, TransferHoldTransfer, true, true},
		{"a person's move keeps an earlier await-user as it was", true, false, false, TransferHoldKept, true, false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			hold := TransferHold(tc.wasAwaiting, tc.takeOver)
			if hold != tc.want {
				t.Fatalf("hold = %q, want %q", hold, tc.want)
			}
			f := File{Enabled: true, AwaitingUser: true, Paused: tc.paused, Ownership: &Ownership{ThreadID: "thr_dest", Generation: 4}}
			FinishTransferHold(&f, hold, at)
			if f.AwaitingUser != tc.wantAwaiting || (f.AwaitingOrigin != nil) != tc.wantOrigin || f.Paused != tc.paused {
				t.Fatalf("after finish: awaiting %v origin %+v paused %v", f.AwaitingUser, f.AwaitingOrigin, f.Paused)
			}
			if tc.wantOrigin && *f.AwaitingOrigin != (HoldOrigin{Kind: HoldOriginTransfer, Thread: "thr_dest", Generation: 4, At: at}) {
				t.Fatalf("origin = %+v", f.AwaitingOrigin)
			}
		})
	}
}
