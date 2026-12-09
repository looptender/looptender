package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
)

func signedPresenceReply(req presenceRequest, digest, outcome string) presenceReply {
	key := make([]byte, 32)
	for i := range key {
		key[i] = unhex(req.Key[2*i])<<4 | unhex(req.Key[2*i+1])
	}
	return presenceReply{V: 1, Digest: digest, Nonce: req.Nonce, Outcome: outcome, MAC: presenceMAC(key, digest, req.Nonce, outcome)}
}

func unhex(c byte) byte {
	if c <= '9' {
		return c - '0'
	}
	return c - 'a' + 10
}

type scriptedPresence struct {
	unavailable error
	reply       func(presenceRequest) (presenceReply, error)
	asked       int
	seen        []presenceRequest
}

func (s *scriptedPresence) Available() error { return s.unavailable }
func (s *scriptedPresence) Ask(_ context.Context, req presenceRequest) (presenceReply, error) {
	s.asked++
	s.seen = append(s.seen, req)
	return s.reply(req)
}

const (
	exampleDigest      = "1111111111111111111111111111111111111111111111111111111111111111"
	otherExampleDigest = "2222222222222222222222222222222222222222222222222222222222222222"
)

func examplePresenceRequest() control.LocalEnrollRequest {
	q := control.LocalEnrollRequest{Action: control.LocalEnroll, Principal: "example-coordinator"}
	q.Coordinator.Runtime = "/example/loops/demo/runtime"
	return q
}

func TestConfirmPresenceAcceptsOnlyAFreshVerifiedConfirmationOfThisDigest(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	clock := func() time.Time { return now }
	var earlier presenceReply
	{
		p := &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			earlier = signedPresenceReply(r, r.Digest, presenceConfirmed)
			return earlier, nil
		}}
		if err := confirmPresence(context.Background(), p, exampleDigest, examplePresenceRequest(), clock); err != nil {
			t.Fatal("setup confirmation refused", err)
		}
	}
	cases := []struct {
		name  string
		p     *scriptedPresence
		clock func() time.Time
		want  error
	}{
		{"confirmed", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, r.Digest, presenceConfirmed), nil
		}}, clock, nil},
		{"cancelled", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, r.Digest, "cancelled"), nil
		}}, clock, errPresenceDeclined},
		{"unavailable", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, r.Digest, "unavailable"), nil
		}}, clock, errPresenceDeclined},
		{"failed", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, r.Digest, "failed"), nil
		}}, clock, errPresenceDeclined},
		{"wrong digest", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return signedPresenceReply(r, otherExampleDigest, presenceConfirmed), nil
		}}, clock, errPresenceMismatch},
		{"digest swapped", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			out := signedPresenceReply(r, otherExampleDigest, presenceConfirmed)
			out.Digest = r.Digest
			return out, nil
		}}, clock, errPresenceMismatch},
		{"outcome relabelled", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			out := signedPresenceReply(r, r.Digest, "cancelled")
			out.Outcome = presenceConfirmed
			return out, nil
		}}, clock, errPresenceMismatch},
		{"replayed earlier reply", &scriptedPresence{reply: func(presenceRequest) (presenceReply, error) {
			return earlier, nil
		}}, clock, errPresenceMismatch},
		{"forged without the key", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			out := earlier
			out.Nonce = r.Nonce
			return out, nil
		}}, clock, errPresenceMismatch},
		{"malformed", &scriptedPresence{reply: func(r presenceRequest) (presenceReply, error) {
			return presenceReply{V: 1, Digest: r.Digest, Nonce: r.Nonce, Outcome: presenceConfirmed, MAC: "not-hex"}, nil
		}}, clock, errPresenceMalformed},
		{"helper error", &scriptedPresence{reply: func(presenceRequest) (presenceReply, error) {
			return presenceReply{}, context.Canceled
		}}, clock, context.Canceled},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := confirmPresence(context.Background(), c.p, exampleDigest, examplePresenceRequest(), c.clock)
			if !errors.Is(err, c.want) || (c.want != nil && err == nil) {
				t.Fatalf("got %v, want %v", err, c.want)
			}
			if c.p.asked != 1 {
				t.Fatal("asked", c.p.asked)
			}
			r := c.p.seen[0]
			if r.V != 1 || r.Digest != exampleDigest || !presenceHex64.MatchString(r.Nonce) || !presenceHex64.MatchString(r.Key) ||
				!strings.Contains(r.Reason, "example-coordinator") || !strings.Contains(r.Reason, exampleDigest[:16]) {
				t.Fatalf("request sent to the helper: %+v", r)
			}
		})
	}
	if cases[0].p.seen[0].Nonce == cases[1].p.seen[0].Nonce || cases[0].p.seen[0].Key == cases[1].p.seen[0].Key {
		t.Fatal("challenges are not fresh")
	}
}

func TestConfirmPresenceWithoutAHelperFailsClosedWithoutAsking(t *testing.T) {
	p := &scriptedPresence{unavailable: &presenceUnavailable{"the presence helper is not installed: example"}}
	err := confirmPresence(context.Background(), p, exampleDigest, examplePresenceRequest(), time.Now)
	var none *presenceUnavailable
	if !errors.As(err, &none) || p.asked != 0 {
		t.Fatalf("missing helper: %v asked=%d", err, p.asked)
	}
	msg := errNoPresenceGrant(err)
	if !strings.Contains(msg, "Touch ID") || !strings.Contains(msg, "not installed") || !strings.Contains(msg, "Nothing was changed") {
		t.Fatal(msg)
	}
	for _, n := range []presenceChecker{noPresence{}, platformPresence()} {
		if err := confirmPresence(context.Background(), n, exampleDigest, examplePresenceRequest(), time.Now); !errors.As(err, &none) {
			t.Fatalf("%T: an unpinned build must refuse: %v", n, err)
		}
	}
}

func TestPresenceChallengeIsSingleUseAndExpires(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	ch, err := newPresenceChallenge(exampleDigest, "example", now)
	if err != nil {
		t.Fatal(err)
	}
	good := signedPresenceReply(ch.req, exampleDigest, presenceConfirmed)
	if err := ch.verify(good, now); err != nil {
		t.Fatal(err)
	}
	if err := ch.verify(good, now); !errors.Is(err, errPresenceReplay) {
		t.Fatal("second use accepted:", err)
	}
	ch, _ = newPresenceChallenge(exampleDigest, "example", now)
	_ = ch.verify(signedPresenceReply(ch.req, exampleDigest, "cancelled"), now)
	if err := ch.verify(signedPresenceReply(ch.req, exampleDigest, presenceConfirmed), now); !errors.Is(err, errPresenceReplay) {
		t.Fatal("retry after refusal accepted:", err)
	}
	ch, _ = newPresenceChallenge(exampleDigest, "example", now)
	if err := ch.verify(signedPresenceReply(ch.req, exampleDigest, presenceConfirmed), now.Add(presenceTTL)); !errors.Is(err, errPresenceExpired) {
		t.Fatal("late reply accepted:", err)
	}
	if _, err := newPresenceChallenge("not-a-digest", "example", now); err == nil {
		t.Fatal("challenge for a non-digest")
	}
}

func TestPresenceReasonKeepsTheDigestWithALongRuntime(t *testing.T) {
	q := examplePresenceRequest()
	q.Coordinator.Runtime = "/example/" + strings.Repeat("é", 400) + "/loops/demo/runtime"
	q.Principal = strings.Repeat("ü", 300)
	r := presenceReason(q, exampleDigest)
	ch, err := newPresenceChallenge(exampleDigest, r, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	got := ch.req.Reason
	if len(got) > presenceReasonMax || !utf8.ValidString(got) || !strings.Contains(got, "(request "+exampleDigest[:16]+")") ||
		!strings.HasSuffix(got, "/loops/demo/runtime") || !strings.HasPrefix(got, "looptender: enroll ") {
		t.Fatalf("reason %d bytes: %q", len(got), got)
	}
	if s := cutRunes("aé", 2); s != "a" {
		t.Fatalf("cut split a rune: %q", s)
	}
	if s := tailRunes(strings.Repeat("é", 10), 8); !utf8.ValidString(s) || len(s) > 8 {
		t.Fatalf("tail split a rune or overran: %q", s)
	}
}

func TestParsePresencePinsTrustsNothingMalformed(t *testing.T) {
	a, b := strings.Repeat("a", 40), strings.Repeat("b", 40)
	if p := parsePresencePins(a + "," + b); len(p) != 2 || !presencePinned(b, p) || presencePinned(strings.Repeat("c", 40), p) {
		t.Fatal(p)
	}
	for _, s := range []string{"", a + ",", strings.ToUpper(a), a[:39], a + "," + "zz"} {
		if p := parsePresencePins(s); p != nil {
			t.Fatalf("%q pinned %v", s, p)
		}
	}
}

func TestNewPresenceChallengeRejectsInvalidReason(t *testing.T) {
	now := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	for _, reason := range []string{"", "   \t ", "grant\nnewline", "grant\x00nul"} {
		if _, err := newPresenceChallenge(exampleDigest, reason, now); err == nil {
			t.Fatalf("expected error for invalid reason %q", reason)
		}
	}
}

func TestPresenceExitCodeForOutcome(t *testing.T) {
	cases := []struct {
		outcome string
		want    int
		ok      bool
	}{
		{presenceConfirmed, 0, true},
		{"cancelled", 3, true},
		{"unavailable", 4, true},
		{"failed", 5, true},
		{"unknown", 0, false},
		{"", 0, false},
	}
	for _, tc := range cases {
		got, ok := presenceExitCodeForOutcome(tc.outcome)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("outcome %q: got (%d, %v), want (%d, %v)", tc.outcome, got, ok, tc.want, tc.ok)
		}
	}
}
