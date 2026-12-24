package contextimport

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestAReferenceIntoUnreadMemoryStaysToReview(t *testing.T) {
	later := note(`"id":"later","kind":"fact","claim":"A later rule","conflictsWith":["earlier"],"provenance":{"kind":"agent_claim","sourceRef":"` + src + `"}`)
	for unread, want := range map[int]RunState{0: RunReviewed, 1: RunToReview} {
		res := Check(CheckInput{SourceRef: src, Read: MemoryRead{Unread: unread}, Proposals: []Proposal{{Name: "later.md", Content: later}}})
		if got := StateOf(RunFacts{Manifest: true, Check: &res}); got != want {
			t.Errorf("%d unread: %s, want %s", unread, got, want)
		}
		decided := ReviewFile{Dispositions: []Disposition{{Name: "later.md", State: DispositionRejected}}}
		if got := StateOf(RunFacts{Manifest: true, Check: &res, Review: decided}); got != RunReviewed {
			t.Errorf("%d unread, rejected: %s", unread, got)
		}
	}
}

func TestUnreadMemoryRefusesAcceptingAndNotRejecting(t *testing.T) {
	cases := []struct {
		name    string
		read    MemoryRead
		codes   string
		refused bool
	}{
		{"all read", MemoryRead{}, "", false},
		{"folder not read", MemoryRead{Failed: true}, UnreadScanIncomplete, true},
		{"one file not read", MemoryRead{Unread: 1}, UnreadScanIncomplete, true},
		{"over the byte limit", MemoryRead{OverBytes: 2}, UnreadByteLimit, false},
		{"over the record file size", MemoryRead{TooLarge: 1}, UnreadByteLimit, false},
		{"over the file limit", MemoryRead{OverFiles: 3}, UnreadFileLimit, false},
		{"both", MemoryRead{Unread: 1, OverFiles: 3}, UnreadScanIncomplete + "," + UnreadFileLimit, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			res := Check(CheckInput{SourceRef: src, Read: c.read, Proposals: []Proposal{{Name: "a.md", Content: fact("a", "First standing rule")}, {Name: "b.md", Content: fact("b", "Second standing rule")}}})
			var codes []string
			for _, u := range res.Unread {
				codes = append(codes, u.Code)
			}
			if strings.Join(codes, ",") != c.codes || res.AcceptRefused() != c.refused {
				t.Fatalf("%+v", res.Unread)
			}
			decided := ReviewFile{Dispositions: []Disposition{{Name: "b.md", State: DispositionRejected}}}
			for _, action := range []string{ActionAccept, ActionAcceptRemaining, ActionReject} {
				_, err := PlanFor(res, decided, ReviewRequest{Person: true, Action: action, Name: "a.md", Now: time.Now()})
				if want := c.refused && action != ActionReject; errors.Is(err, ErrMemoryUnread) != want || (!want && err != nil) {
					t.Errorf("%s: %v", action, err)
				}
			}
		})
	}
}
