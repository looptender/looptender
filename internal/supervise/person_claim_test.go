package supervise

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/claim"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
)

func writeClaimRecord(t *testing.T, stateDir, body string) {
	t.Helper()
	dir := filepath.Join(stateDir, claim.DirName)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "session.json"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func claimBody(since, at, until string) string {
	b := `{"version":1,"kind":"session","loop":"example-loop","scope":"","since":"` + since + `"`
	if at != "" {
		b += `,"at":"` + at + `"`
	}
	if until != "" {
		b += `,"until":"` + until + `"`
	}
	return b + `,"by":{"kind":"person"},"generation":1}`
}

func setClaim(t *testing.T, stateDir string, at, until time.Time) {
	t.Helper()
	writeClaimRecord(t, stateDir, claimBody(at.UTC().Format(time.RFC3339), at.UTC().Format(time.RFC3339), until.UTC().Format(time.RFC3339)))
}

func TestClaimSetWhileACheckObservesIsHonouredBeforeTheSend(t *testing.T) {
	for _, claimed := range []bool{true, false} {
		w := newWorld(t, true, false)
		f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
		w.adapters["primary"] = f
		if claimed {
			f.onObserve = func() { setClaim(t, w.dir, t0, t0.Add(time.Hour)) }
		}
		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatal(err)
		}
		if !claimed {
			if res.Action != "wake" || len(f.sent) != 1 {
				t.Fatalf("control: %+v sent=%d", res, len(f.sent))
			}
			continue
		}
		if res.Action != "none" || !strings.HasPrefix(res.Reason, decide.PersonInSessionReason) || len(f.sent) != 0 {
			t.Fatalf("claimed mid-check: %+v sent=%d", res, len(f.sent))
		}
		if n, _ := os.ReadFile(filepath.Join(w.dir, "sends.json")); strings.Contains(string(n), `"wake"`) {
			t.Fatalf("a send was reserved: %s", n)
		}
	}
}

func TestClaimSetDuringHandoffObservationStopsTheHandoff(t *testing.T) {
	for _, claimed := range []bool{true, false} {
		w := newWorld(t, true, true)
		w.probeOK["claude-other"], w.probeOK["codex-main"] = true, true
		f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Error, ErrorClass: decide.ErrRateLimit}}
		w.adapters["primary"] = f
		if claimed {
			f.onObserve = func() { setClaim(t, w.dir, t0, t0.Add(time.Hour)) }
		}
		res, err := Tick(context.Background(), w.cfg, w.opts(t0))
		if err != nil {
			t.Fatal(err)
		}
		sent := 0
		for _, a := range w.adapters {
			sent += len(a.sent)
		}
		if !claimed {
			if sent == 0 {
				t.Fatalf("control: no handoff: %+v", res)
			}
			continue
		}
		if sent != 0 || res.Action != "none" || !strings.HasPrefix(res.Reason, decide.PersonInSessionReason) {
			t.Fatalf("claimed mid-check: %+v sent=%d", res, sent)
		}
	}
}

func TestClaimRecordsNotInForce(t *testing.T) {
	now := t0
	day := now.Add(24 * time.Hour).Format(time.RFC3339)
	start := now.Add(-time.Hour).Format(time.RFC3339)
	for name, tc := range map[string]struct {
		body string
		want decide.PersonClaim
	}{
		"no end":                {claimBody(start, start, ""), decide.PersonClaimNotInForce},
		"no time of setting":    {claimBody(start, "", now.Add(time.Hour).Format(time.RFC3339)), decide.PersonClaimNotInForce},
		"ten years":             {claimBody(start, start, now.AddDate(10, 0, 0).Format(time.RFC3339)), decide.PersonClaimNotInForce},
		"thirteen hours":        {claimBody(start, start, now.Add(12*time.Hour).Format(time.RFC3339)), decide.PersonClaimNotInForce},
		"a start in the future": {claimBody(day, day, now.Add(30*time.Hour).Format(time.RFC3339)), decide.PersonClaimNotInForce},
		"twelve hours":          {claimBody(start, start, now.Add(11*time.Hour).Format(time.RFC3339)), decide.PersonClaimHeld},
		"extended within 12h":   {claimBody(now.Add(-20*time.Hour).Format(time.RFC3339), start, now.Add(11*time.Hour).Format(time.RFC3339)), decide.PersonClaimHeld},
		"not json":              {"{", decide.PersonClaimUnreadable},
	} {
		dir := t.TempDir()
		writeClaimRecord(t, dir, tc.body)
		if got := PersonClaimOf(dir, now); got != tc.want {
			t.Errorf("%s: %s", name, got)
		}
	}
}

func TestClaimNotInForceIsAVisibleHold(t *testing.T) {
	w := newWorld(t, true, false)
	f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
	w.adapters["primary"] = f
	start := t0.Add(-time.Hour).Format(time.RFC3339)
	writeClaimRecord(t, w.dir, claimBody(start, start, ""))
	res, err := Tick(context.Background(), w.cfg, w.opts(t0.AddDate(1, 0, 0)))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "await_user" || res.Reason != decide.PersonClaimNotInForceReason || len(f.sent) != 0 || w.reportTypes() != "await_user" {
		t.Fatalf("%+v sent=%d reports=%s", res, len(f.sent), w.reportTypes())
	}
}

func TestClaimFolderOpenToOthersNamesTheFolderFix(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: Looptender does not check who can open the claims folder on Windows")
	}
	w := newWorld(t, true, false)
	f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
	w.adapters["primary"] = f
	dir := filepath.Join(w.dir, claim.DirName)
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	res, err := Tick(context.Background(), w.cfg, w.opts(t0))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "await_user" || res.Reason != decide.PersonClaimUnsafeReason || !strings.Contains(res.Reason, "chmod 700") || len(f.sent) != 0 {
		t.Fatalf("%+v", res)
	}
	if ctl, _ := control.Load(w.dir); !ctl.AwaitingUser {
		t.Fatal("not held")
	}
}

func TestDeadlineIsReportedUnderAClaim(t *testing.T) {
	w := newWorld(t, true, false)
	f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
	w.adapters["primary"] = f
	w.cfg.Loop.Limits.Deadline = t0.Add(-time.Minute).Format(time.RFC3339)
	setClaim(t, w.dir, t0.Add(-time.Hour), t0.Add(time.Hour))
	res, err := Tick(context.Background(), w.cfg, w.opts(t0))
	if err != nil {
		t.Fatal(err)
	}
	if res.Action != "await_user" || !strings.Contains(res.Reason, "deadline") || w.reportTypes() != "await_user" || len(f.sent) != 0 {
		t.Fatalf("%+v reports=%s", res, w.reportTypes())
	}
}

func TestPersonMoveUnderAClaimNamesThePersonsClaim(t *testing.T) {
	w, p, f := newThreadWorld(t)
	p.obs = decide.Observation{State: decide.Idle}
	setClaim(t, w.dir, t0.Add(-time.Minute), t0.Add(time.Hour))
	askMove(t, w, "codex-main", t0)
	res := mustThreadTick(t, w, f, t0)
	if res.Action != "none" || res.Reason != decide.PersonInSessionReason {
		t.Fatalf("%+v", res)
	}
	moveRequestGone(t, w)
	moveOutcomeIs(t, w, "refused", "person_claim", "codex-main", t0)
	if got := moveReports(w); !strings.Contains(got[len(got)-1], "a person's claim on this loop's session") {
		t.Fatalf("reports %v", got)
	}
}

func TestAClaimExtendedPastTwelveHoursRaisesOneNotice(t *testing.T) {
	w := newWorld(t, true, false)
	f := &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
	w.adapters["primary"] = f
	rfc := func(d time.Duration) string { return t0.Add(d).UTC().Format(time.RFC3339) }
	writeClaimRecord(t, w.dir, claimBody(rfc(-13*time.Hour), rfc(-time.Hour), rfc(time.Hour)))
	for i := 0; i < 2; i++ {
		res, err := Tick(context.Background(), w.cfg, w.opts(t0.Add(time.Duration(i)*time.Minute)))
		if err != nil {
			t.Fatal(err)
		}
		if res.Action != "none" || res.Reason != decide.PersonInSessionReason || len(f.sent) != 0 {
			t.Fatalf("check %d: %+v", i, res)
		}
	}
	if w.reportTypes() != "await_user" || !strings.Contains(w.reports[0].Text, "more than 12h0m0s through extensions") || w.reports[0].Data["personClaim"] != "long" {
		t.Fatalf("reports=%s %+v", w.reportTypes(), w.reports)
	}
	r, err := claim.Load(claim.Dir(w.dir), claim.KindSession)
	if err != nil || r == nil || !r.LongNotice.Equal(t0) || r.State(t0) != claim.Active || r.By.Kind != claim.ByPerson {
		t.Fatalf("record %+v %v", r, err)
	}
}

func TestAClaimUnderTwelveHoursRaisesNoNotice(t *testing.T) {
	w := newWorld(t, true, false)
	w.adapters["primary"] = &fakeAdapter{name: "primary", obs: decide.Observation{State: decide.Idle}}
	rfc := func(d time.Duration) string { return t0.Add(d).UTC().Format(time.RFC3339) }
	writeClaimRecord(t, w.dir, claimBody(rfc(-11*time.Hour), rfc(-time.Hour), rfc(time.Hour)))
	if _, err := Tick(context.Background(), w.cfg, w.opts(t0)); err != nil {
		t.Fatal(err)
	}
	if w.reportTypes() != "" {
		t.Fatalf("reports=%s", w.reportTypes())
	}
}
