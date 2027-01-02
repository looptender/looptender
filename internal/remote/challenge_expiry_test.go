package remote

import (
	"testing"

	"github.com/looptender/looptender/internal/remote/remotetest"
)

func TestAbandonedChallengesAreDroppedOnceExpired(t *testing.T) {
	s, c, _ := newTestService(t)
	pair(t, s, remotetest.New(t, testHost), "Example phone")
	for range 3 {
		if _, _, err := s.SignInBegin(phone); err != nil {
			t.Fatal(err)
		}
	}
	c.advance(ChallengeTTL)
	id, _, err := s.SignInBegin(phone)
	if err != nil {
		t.Fatal(err)
	}
	if len(s.challenges) != 1 || s.challenges[id] == nil {
		t.Fatalf("%d challenges held, want only the new one", len(s.challenges))
	}
}
