package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/claim"
)

func seedPersonClaim(t *testing.T, stateDir string) {
	t.Helper()
	now := time.Now().UTC()
	if _, err := claim.Update(claim.Dir(stateDir), claim.KindSession, func(*claim.Record, bool) (claim.Change, error) {
		return claim.Change{Next: &claim.Record{Loop: "example-loop", Since: now, At: now, Until: now.Add(time.Hour), By: claim.By{Kind: claim.ByPerson}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
}

func claimReleasedByArchive(t *testing.T, stateDir string) {
	t.Helper()
	r, err := claim.Load(claim.Dir(stateDir), claim.KindSession)
	if err != nil || r == nil || r.ReleasedBy == nil || r.ReleasedBy.Kind != claim.ByArchive || r.State(time.Now()) != claim.Released {
		t.Fatalf("the person's claim was not released by the archive: %+v %v", r, err)
	}
}

func TestStudioAndMenuDataCarryTheClaim(t *testing.T) {
	until := time.Date(2030, 1, 2, 5, 4, 5, 0, time.UTC)
	st := &statusOut{Claims: []claimView{{Kind: claim.KindSession, State: claim.Active, Until: until, By: claim.By{Kind: claim.ByPerson}, Text: "a person is in this session"}}}
	l, _ := projectDockLoop(dockInput{Status: st}, dockNow, time.Hour, false)
	if len(l.Claims) != 1 || !l.Claims[0].Until.Equal(until) || l.Claims[0].State != claim.Active {
		t.Fatalf("%+v", l.Claims)
	}
	b, _ := json.Marshal(l)
	if !strings.Contains(string(b), `"claims":[{"kind":"session"`) || !strings.Contains(string(b), `"by":{"kind":"person"},"text"`) {
		t.Fatalf("%s", b)
	}
	none, _ := projectDockLoop(dockInput{Status: &statusOut{}}, dockNow, time.Hour, false)
	if b, _ := json.Marshal(none); strings.Contains(string(b), `"claims"`) {
		t.Fatalf("claims without a claim: %s", b)
	}
}
