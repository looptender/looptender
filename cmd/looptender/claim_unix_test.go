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
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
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
		return claim.Change{Next: &claim.Record{Loop: "example-loop", Since: now, At: now, Until: now.Add(time.Hour), By: claim.By{Kind: claim.ByPerson}}}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if waitSignature(dir) == before {
		t.Fatal("a claim did not change the daemon's wait signature")
	}
}

func TestClaimSessionForBounds(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	withClaimClock(t, time.Now().UTC())
	asPerson(t)
	withReplyChain(t, false)
	for _, d := range []string{"0s", "59s", "-1h", "12h1m"} {
		if code, out, errs := f.run("claim", "session", "--for", d); code != exitUsage || out != "" || !strings.Contains(errs, "--for must be between 1m0s and 12h0m0s") {
			t.Fatalf("--for %s: %d %s %s", d, code, out, errs)
		}
	}
	if storedClaim(t, dir) != nil {
		t.Fatal("a refused --for stored a claim")
	}
	for _, d := range []string{"1m", "12h"} {
		if code, out, errs := f.run("claim", "session", "--for", d); code != exitOK || !strings.Contains(out, "a person is in this session until") {
			t.Fatalf("--for %s: %d %s %s", d, code, out, errs)
		}
	}
	if code, _, _ := f.run("claim", "session", "--release", "--for", "1h"); code != exitUsage {
		t.Fatal("--release with --for accepted")
	}
}

func TestClaimSessionWaitsForARunningCheckAndSaysSo(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	withClaimClock(t, time.Now().UTC())
	asPerson(t)
	withReplyChain(t, false)
	oldWait, oldPoll := claimCheckWait, claimPoll
	claimCheckWait, claimPoll = 300*time.Millisecond, 20*time.Millisecond
	t.Cleanup(func() { claimCheckWait, claimPoll = oldWait, oldPoll })
	l, err := lock.AcquireNamed(dir, lock.Tick)
	if err != nil {
		t.Fatal(err)
	}
	code, out, _ := f.run("claim", "session")
	l.Release()
	if code != exitOK || !strings.Contains(out, "a check of this loop is running; waiting up to 300ms") || !strings.Contains(out, "the check is still running after 300ms") {
		t.Fatalf("held check: %s", out)
	}
	if !strings.Contains(out, "a BB thread shows in BB whether a turn is running; the claim does not stop a turn that is already running") {
		t.Fatalf("turn line: %s", out)
	}
	code, out, _ = f.run("claim", "session")
	if code != exitOK || strings.Contains(out, "a check of this loop is running") {
		t.Fatalf("no check running: %s", out)
	}
}

func TestClaimSessionDoesNotTakeTheCheckLock(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	withClaimClock(t, time.Now().UTC())
	asPerson(t)
	withReplyChain(t, false)
	os.Remove(filepath.Join(dir, lock.Tick+".lock"))
	if code, out, errs := f.run("claim", "session"); code != exitOK {
		t.Fatalf("%s %s", out, errs)
	}
	if _, err := os.Stat(filepath.Join(dir, lock.Tick+".lock")); !os.IsNotExist(err) {
		t.Fatalf("claim session took the check lock: %v", err)
	}
}

func TestClaimExtendKeepsTheLongNotice(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	now := time.Now().UTC().Truncate(time.Second)
	withClaimClock(t, now)
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.run("claim", "session"); code != exitOK {
		t.Fatal(errs)
	}
	noticed := now.Add(-time.Minute)
	if _, err := claim.Update(claim.Dir(dir), claim.KindSession, func(cur *claim.Record, _ bool) (claim.Change, error) {
		next := *cur
		next.LongNotice = noticed
		return claim.Change{Next: &next}, nil
	}); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := f.run("claim", "session", "--for", "3h"); code != exitOK {
		t.Fatal(errs)
	}
	if r, err := claim.Load(claim.Dir(dir), claim.KindSession); err != nil || r == nil || !r.LongNotice.Equal(noticed) {
		t.Fatalf("extend dropped the notice: %+v %v", r, err)
	}
}

func TestClaimStatusOmitsTheDeviceName(t *testing.T) {
	f := newFixture(t)
	withClaimClock(t, time.Now().UTC())
	asPerson(t)
	withReplyChain(t, false)
	if code, _, errs := f.run("claim", "session"); code != exitOK {
		t.Fatal(errs)
	}
	_, js, _ := f.run("status", "--json")
	if !strings.Contains(js, `"claims"`) || strings.Contains(js, "example-device") {
		t.Fatalf("status json: %s", js)
	}
	if _, out, _ := f.run("claim", "list", "--json"); !strings.Contains(out, "example-device") {
		t.Fatalf("claim list: %s", out)
	}
}

func TestClaimStatusTextGivesTheFixForEachFault(t *testing.T) {
	for _, tc := range []struct {
		name string
		make func(t *testing.T, dir string)
		want string
	}{
		{"unreadable", func(t *testing.T, dir string) {
			os.MkdirAll(claim.Dir(dir), 0o700)
			os.WriteFile(filepath.Join(claim.Dir(dir), "session.json"), []byte("{"), 0o600)
		}, decide.PersonClaimUnreadableReason},
		{"open folder", func(t *testing.T, dir string) {
			os.MkdirAll(claim.Dir(dir), 0o700)
			os.Chmod(claim.Dir(dir), 0o755)
		}, decide.PersonClaimUnsafeReason},
		{"no end", func(t *testing.T, dir string) {
			os.MkdirAll(claim.Dir(dir), 0o700)
			now := time.Now().UTC().Format(time.RFC3339)
			os.WriteFile(filepath.Join(claim.Dir(dir), "session.json"), []byte(`{"version":1,"kind":"session","loop":"example-loop","scope":"","since":"`+now+`","at":"`+now+`","by":{"kind":"person"},"generation":1}`), 0o600)
		}, decide.PersonClaimNotInForceReason},
	} {
		f := newFixture(t)
		dir := archiveFixtureDir(t, f)
		tc.make(t, dir)
		if _, out, _ := f.run("status"); !strings.Contains(out, "claim:     "+tc.want) {
			t.Errorf("%s: %s", tc.name, out)
		}
	}
}

func TestClaimSessionSaysATurnIsAlreadyRunning(t *testing.T) {
	f := newOpenFixture(t, "codex", nil)
	cfg, err := config.Load(f.config)
	if err != nil {
		t.Fatal(err)
	}
	if got := claimTurnText(cfg); got != "no turn is running in this session now" {
		t.Fatalf("idle: %s", got)
	}
	release := f.holdTurn(t)
	defer release()
	if got := claimTurnText(cfg); !strings.Contains(got, "a turn the loop started is still running in this session, and the claim does not stop it") {
		t.Fatalf("running: %s", got)
	}
}
