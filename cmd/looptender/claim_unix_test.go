//go:build unix

package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/decide"
)

func withClaimClock(t *testing.T, at time.Time) {
	t.Helper()
	old, oldDevice := claimNow, claimDevice
	claimNow = func() time.Time { return at }
	claimDevice = func() string { return "example-device" }
	t.Cleanup(func() { claimNow, claimDevice = old, oldDevice })
}

func storedClaim(t *testing.T, dir string) *claim.Record {
	t.Helper()
	r, err := claim.Load(claim.Dir(dir), claim.KindSession)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestClaimSessionRefusedForAgentsAndSupervisedSessions(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	for _, marker := range completionMarkers {
		asPerson(t)
		withReplyChain(t, false)
		t.Setenv(marker, "")
		if code, _, errs := f.run("claim", "session"); code != exitFailed || !strings.Contains(errs, "claiming a session is a person's step") {
			t.Fatalf("%s: %d %s", marker, code, errs)
		}
	}
	asPerson(t)
	withReplyChain(t, true)
	for _, args := range [][]string{{"claim", "session"}, {"claim", "session", "--for", "1h"}} {
		if code, _, errs := f.run(args...); code != exitFailed || !strings.Contains(errs, "person's step") {
			t.Fatalf("parent with a marker %v: %d %s", args, code, errs)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, claim.DirName, "session.json")); !os.IsNotExist(err) {
		t.Fatalf("a refused claim was stored: %v", err)
	}
}

func TestClaimSessionWithholdsWakesUntilReleased(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if code, _, errs := f.run("enable"); code != exitOK {
		t.Fatal(errs)
	}
	at := time.Now().UTC()
	withClaimClock(t, at)
	asPerson(t)
	withReplyChain(t, false)
	if code, out, errs := f.run("claim", "session", "--for", "13h"); code != exitUsage || out != "" {
		t.Fatalf("over the maximum: %d %s %s", code, out, errs)
	}
	code, out, errs := f.run("claim", "session")
	if code != exitOK || !strings.HasPrefix(out, "claimed: a person is in this session until ") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	r := storedClaim(t, dir)
	if r == nil || r.By.Kind != claim.ByPerson || r.By.Device != "example-device" || !r.Until.Equal(r.Since.Add(claim.DefaultFor)) || r.Generation != 1 || r.Loop != "example-loop" {
		t.Fatalf("%+v", r)
	}
	info, err := os.Stat(filepath.Join(dir, claim.DirName, "session.json"))
	if err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v %v", info, err)
	}
	if d, err := os.Stat(filepath.Join(dir, claim.DirName)); err != nil || d.Mode().Perm() != 0o700 {
		t.Fatalf("dir mode %v %v", d, err)
	}
	if tick := f.tick(); tick["action"] != "none" || tick["reason"] != decide.PersonInSessionReason {
		t.Fatalf("tick: %v", tick)
	}
	if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "claim:     a person is in this session since ") {
		t.Fatalf("status: %s", out)
	}
	_, js, _ := f.run("status", "--json")
	var st struct {
		Claims []claimView `json:"claims"`
	}
	if err := json.Unmarshal([]byte(js), &st); err != nil || len(st.Claims) != 1 || st.Claims[0].State != claim.Active {
		t.Fatalf("status json: %v %s", err, js)
	}
	if code, out, _ := f.run("context"); code != exitOK || !strings.Contains(out, "A person is in this session until ") {
		t.Fatalf("context: %s", out)
	}
	withClaimClock(t, at.Add(time.Hour))
	if code, out, _ := f.run("claim", "session", "--for", "3h"); code != exitOK || !strings.HasPrefix(out, "extended:") {
		t.Fatalf("extend: %s", out)
	}
	if r := storedClaim(t, dir); !r.Since.Equal(at) || !r.Until.Equal(at.Add(4*time.Hour)) || r.Generation != 2 {
		t.Fatalf("extended %+v", r)
	}
	withReplyChain(t, true)
	if code, out, errs := f.run("claim", "session", "--release"); code != exitOK || !strings.HasPrefix(out, "released:") {
		t.Fatalf("release from the session: %d %s %s", code, out, errs)
	}
	if r := storedClaim(t, dir); r.ReleasedBy == nil || r.ReleasedBy.Kind != claim.BySession || r.State(at.Add(time.Hour)) != claim.Released {
		t.Fatalf("released %+v", r)
	}
	if code, out, _ := f.run("claim", "session", "--release"); code != exitOK || !strings.Contains(out, "no claim") {
		t.Fatalf("second release: %s", out)
	}
	if code, out, _ := f.run("claim", "list", "--json"); code != exitOK || !strings.Contains(out, `"state": "released"`) {
		t.Fatalf("list: %s", out)
	}
	if code, out, _ := f.run("status"); code != exitOK || strings.Contains(out, "claim:") {
		t.Fatalf("status after release: %s", out)
	}
	if tick := f.tick(); tick["reason"] == decide.PersonInSessionReason {
		t.Fatalf("tick after release: %v", tick)
	}
}

func TestClaimSessionReleasedByArchive(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	withClaimClock(t, time.Now().UTC())
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.run("claim", "session"); code != exitOK {
		t.Fatal(errs)
	}
	if code, _, errs := f.run("archive"); code != exitOK {
		t.Fatal(errs)
	}
	if r := storedClaim(t, dir); r.ReleasedBy == nil || r.ReleasedBy.Kind != claim.ByArchive {
		t.Fatalf("%+v", r)
	}
	if code, _, errs := f.run("claim", "session"); code != exitFailed || !strings.Contains(errs, "archived") {
		t.Fatalf("claim on an archived loop: %d %s", code, errs)
	}
}

func TestClaimReleaseClearsAnUnreadableRecord(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	if err := os.MkdirAll(claim.Dir(dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(claim.Dir(dir), "session.json"), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	asPerson(t)
	withReplyChain(t, false)
	if code, out, _ := f.run("status"); code != exitOK || !strings.Contains(out, "could not be read") {
		t.Fatalf("status: %s", out)
	}
	if code, out, errs := f.run("claim", "session", "--release"); code != exitOK || !strings.HasPrefix(out, "released:") {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	if storedClaim(t, dir) != nil {
		t.Fatal("unreadable record kept")
	}
}

func TestDaemonWaitSignatureFollowsTheClaim(t *testing.T) {
	dir := t.TempDir()
	before := waitSignature(dir)
	now := time.Now().UTC()
	if _, err := claim.Update(claim.Dir(dir), claim.KindSession, func(*claim.Record, bool) (claim.Change, error) {
		return claim.Change{Next: &claim.Record{Loop: "example-loop", Since: now, Until: now.Add(time.Hour), By: claim.By{Kind: claim.ByPerson}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if waitSignature(dir) == before {
		t.Fatal("a claim did not change the daemon's wait signature")
	}
}
