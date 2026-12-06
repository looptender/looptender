package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
)

// Every reason a default grant is or is not issued.
func TestUsageDefaultGrantTable(t *testing.T) {
	ok := usageDefaultCandidate{Status: accounts.StatusSignedIn, Bound: true, Supported: true, ByDefault: true, Stamped: true}
	with := func(change func(*usageDefaultCandidate)) usageDefaultCandidate { c := ok; change(&c); return c }
	for _, c := range []struct {
		name   string
		off    bool
		c      usageDefaultCandidate
		grant  bool
		reason string
		keeps  bool // an existing default grant stays
	}{
		{"signed in, bound, supported, no grant: granted", false, ok, true, "", false},
		{"the device switch off", true, ok, false, "device_off", false},
		{"the account's switch off", false, with(func(c *usageDefaultCandidate) { c.AccountOff = true }), false, "account_off", false},
		{"both switches off: the device's is said", true, with(func(c *usageDefaultCandidate) { c.AccountOff = true }), false, "device_off", false},
		{"no model-free reader for the provider here", false, with(func(c *usageDefaultCandidate) { c.Supported = false }), false, "unsupported_provider", false},
		{"the selection needs review", false, with(func(c *usageDefaultCandidate) { c.Status = accounts.StatusNeedsReview }), false, "needs_review", false},
		{"the binding does not hold here, whatever the last check said", false, with(func(c *usageDefaultCandidate) { c.Bound = false }), false, "needs_review", false},
		{"not signed in", false, with(func(c *usageDefaultCandidate) { c.Status = accounts.StatusNotSignedIn }), false, "not_signed_in", false},
		{"never checked", false, with(func(c *usageDefaultCandidate) { c.Status = accounts.StatusNotChecked }), false, "not_checked", false},
		{"no status at all", false, with(func(c *usageDefaultCandidate) { c.Status = "" }), false, "not_checked", false},
		{"the last sign-in check failed", false, with(func(c *usageDefaultCandidate) { c.Status = accounts.StatusCheckFailed }), false, "check_failed", false},
		{"a status this build does not know", false, with(func(c *usageDefaultCandidate) { c.Status = "example_new_state" }), false, "example_new_state", false},
		{"a provider with no sign-in check, though its usage read is supported: never by default", false, with(func(c *usageDefaultCandidate) { c.Status = accounts.StatusUnsupported }), false, accounts.StatusUnsupported, false},
		{"an opt-in provider whose reader cannot run by default, even reported signed in", false, with(func(c *usageDefaultCandidate) { c.ByDefault = false }), false, "opt_in_provider", false},
		{"such an opt-in provider with no sign-in check either", false, with(func(c *usageDefaultCandidate) { c.ByDefault, c.Status = false, accounts.StatusUnsupported }), false, "opt_in_provider", false},
		{"a default grant on record for such an opt-in provider: revoked", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.ByDefault = true, true, true, false
		}), false, "opt_in_provider", false},
		{"a person's grant for such an opt-in provider: theirs, and left alone", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.GrantMatches, c.ByDefault = true, true, false
		}), false, "opt_in_provider", false},
		{"Antigravity (SignInOptional) not checked yet: granted by default", false, with(func(c *usageDefaultCandidate) { c.SignInOptional, c.Status = true, accounts.StatusNotChecked }), true, "", false},
		{"Antigravity (SignInOptional) checked (unsupported sign-in): granted by default", false, with(func(c *usageDefaultCandidate) { c.SignInOptional, c.Status = true, accounts.StatusUnsupported }), true, "", false},
		{"Antigravity (SignInOptional) needing review: never granted", false, with(func(c *usageDefaultCandidate) { c.SignInOptional, c.Status = true, accounts.StatusNeedsReview }), false, "needs_review", false},
		{"Antigravity (SignInOptional) unbound: never granted", false, with(func(c *usageDefaultCandidate) {
			c.SignInOptional, c.Status, c.Bound = true, accounts.StatusUnsupported, false
		}), false, "needs_review", false},
		{"Antigravity (SignInOptional) explicitly not signed in: refused", false, with(func(c *usageDefaultCandidate) { c.SignInOptional, c.Status = true, accounts.StatusNotSignedIn }), false, "not_signed_in", false},
		{"Antigravity (SignInOptional) with failed check: refused", false, with(func(c *usageDefaultCandidate) { c.SignInOptional, c.Status = true, accounts.StatusCheckFailed }), false, "check_failed", false},
		{"no sign-in check and no usage read", false, with(func(c *usageDefaultCandidate) { c.Status, c.Supported = accounts.StatusUnsupported, false }), false, "unsupported_provider", false},
		{"Grok Build, BB or another agent: no usage reading at all", false, with(func(c *usageDefaultCandidate) { c.Supported, c.Reader = false, usageDefaultNoReader }), false, "no_usage_reader", false},
		{"Claude Code where only a paid probe reads usage: stays off", false, with(func(c *usageDefaultCandidate) { c.Supported, c.Reader = false, usageDefaultPaidOnly }), false, "paid_probe_only", false},
		{"no reader outranks a missing sign-in check", false, with(func(c *usageDefaultCandidate) {
			c.Supported, c.Reader, c.Status = false, usageDefaultNoReader, accounts.StatusUnsupported
		}), false, "no_usage_reader", false},
		{"a stopped default grant whose wait is over: granted again", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Stopped, c.RetryDue = true, true, true, true, true
		}), true, "", false},
		{"a stopped default grant whose selection changed after the wait: a fresh grant, not the retry", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.Stopped = true, true, true
		}), true, "", false},
		{"a stopped default grant whose wait is over, device off: not granted", true, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Stopped, c.RetryDue = true, true, true, true, true
		}), false, "device_off", false},
		{"a stopped default grant whose wait is over, now needing review: revoked", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Stopped, c.RetryDue, c.Bound = true, true, true, true, true, false
		}), false, "needs_review", false},
		{"the program or a directory could not be verified", false, with(func(c *usageDefaultCandidate) { c.Stamped = false }), false, "selection_unverifiable", false},
		{"a grant a person made, matching", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.GrantMatches = true, true }), false, "granted_by_person", false},
		{"a grant a person made, no longer matching while eligible: re-issued by default", false, with(func(c *usageDefaultCandidate) { c.HasGrant = true }), true, "", false},
		{"a grant a person made, no longer matching, with account_off: kept off", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.AccountOff = true, true }), false, "account_off", false},
		{"a grant a person made, no longer matching, with device_off: kept off", true, with(func(c *usageDefaultCandidate) { c.HasGrant = true }), false, "device_off", false},
		{"a grant a person made, no longer matching while needs_review: not granted", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.Bound = true, false }), false, "needs_review", false},
		{"a default grant already in place", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.DefaultGrant, c.GrantMatches = true, true, true }), false, "already_granted", true},
		{"a default grant whose program was updated in place: granted again", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.DefaultGrant = true, true }), true, "", false},
		{"a default grant that stopped after failures: not granted again", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Stopped = true, true, true, true
		}), false, "stopped_after_failures", true},
		{"a stopped default grant whose selection changed: granted again", false, with(func(c *usageDefaultCandidate) { c.HasGrant, c.DefaultGrant, c.Stopped = true, true, true }), true, "", false},
		{"a default grant, then the device switch off: revoked", true, with(func(c *usageDefaultCandidate) { c.HasGrant, c.DefaultGrant, c.GrantMatches = true, true, true }), false, "device_off", false},
		{"a default grant, then not signed in: revoked", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Status = true, true, true, accounts.StatusNotSignedIn
		}), false, "not_signed_in", false},
		{"a default grant, then needs review: revoked", false, with(func(c *usageDefaultCandidate) {
			c.HasGrant, c.DefaultGrant, c.GrantMatches, c.Bound = true, true, true, false
		}), false, "needs_review", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			grant, reason := usageDefaultGrant(c.off, c.c)
			if grant != c.grant || reason != c.reason {
				t.Fatalf("grant=%v reason=%q, want %v %q", grant, reason, c.grant, c.reason)
			}
			if !grant && usageDefaultKeeps(reason) != c.keeps {
				t.Fatalf("keeps an existing default grant: %v, want %v", usageDefaultKeeps(reason), c.keeps)
			}
			// Every reason a card can show has words.
			if !grant && reason != usageDefaultAlready && reason != usageDefaultByPerson && reason != "example_new_state" && usageDefaultIdleText[reason] == "" {
				t.Fatalf("no words for %q", reason)
			}
		})
	}
}

func TestUsageDefaultCadenceAndStops(t *testing.T) {
	id := strings.Repeat("a", 32)
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	// The jitter is never negative, never over its bound, and repeatable.
	seen := map[time.Duration]bool{}
	for i := range 500 {
		j := usageDefaultJitter(id, at.Add(time.Duration(i)*time.Second))
		if j < 0 || j > accountUsageDefaultJitter || j != usageDefaultJitter(id, at.Add(time.Duration(i)*time.Second)) {
			t.Fatalf("jitter %v", j)
		}
		seen[j] = true
	}
	if len(seen) < 50 {
		t.Fatalf("jitter takes only %d values", len(seen))
	}
	if usageDefaultJitter(id, at) == usageDefaultJitter(strings.Repeat("b", 32), at) && usageDefaultJitter(id, at.Add(time.Second)) == usageDefaultJitter(strings.Repeat("b", 32), at.Add(time.Second)) {
		t.Fatal("two accounts share their jitter")
	}
	// The wait is the cadence, doubled per failure up to an hour, plus the
	// jitter: never under the cadence, never over an hour and the jitter.
	for failures, base := range []time.Duration{15 * time.Minute, 30 * time.Minute, time.Hour, time.Hour, time.Hour} {
		d := usageDefaultDelay(failures, id, at)
		if d < base || d > base+accountUsageDefaultJitter || d < accountUsageDefaultCadence {
			t.Fatalf("%d failures: %v, base %v", failures, d, base)
		}
	}
	if d := usageDefaultDelay(1000, id, at); d > time.Hour+accountUsageDefaultJitter {
		t.Fatalf("unbounded: %v", d)
	}
	if accountUsageDefaultCadence < accountUsageCadence {
		t.Fatal("the default reads more often than a person's own grant")
	}
	for _, c := range []struct {
		failures int
		reason   string
		stops    bool
	}{
		{1, "timeout", false},
		{5, "timeout", false},
		{6, "timeout", true}, // the budget, whatever the reason
		{9, "status_unavailable", true},
		{1, "status_unavailable", false}, // may be a refusal or an outage: it gets the budget, not for ever
		{1, "cancelled", false},
		{1, "unverified_cli", true}, // waiting cannot change these
		{1, "isolation_unavailable", true},
		{1, "schema_unavailable", true},
		{1, "unsupported_provider", true},
		{1, "api_key", true},
		{1, "account_type", true},
		{1, "no_account", true},
		{1, "output_limit", true},
		{1, "", false},
	} {
		if got := usageDefaultStops(c.failures, c.reason); got != c.stops {
			t.Errorf("%d failures, %q: stops=%v, want %v", c.failures, c.reason, got, c.stops)
		}
	}
}

// signedInFixture is a catalog with one account whose sign-in check reported
// a login in this environment.
func signedInFixture(t *testing.T, provider string) (string, accounts.Entry) {
	t.Helper()
	dir, e := accountFixture(t, provider)
	if err := accounts.Update(dir, func(f *accounts.File) error {
		o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "reported_present", Plan: "plus"}
		f.Entries[0].Last, f.Entries[0].Attempt = &o, &o
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir, e
}

type usageWorkerFixture struct {
	t     *testing.T
	dir   string
	clock atomic.Int64
	calls atomic.Int32
	fail  atomic.Bool  // the reader fails
	reply atomic.Value // string
	ticks chan time.Time
	stop  func()
}

func (w *usageWorkerFixture) now() time.Time { return time.Unix(0, w.clock.Load()).UTC() }

// advance moves the clock and lets the worker run one pass, twice, so a pass
// that started before the clock moved cannot be the only one.
func (w *usageWorkerFixture) advance(d time.Duration) {
	w.clock.Add(int64(d))
	w.ticks <- w.now()
	w.ticks <- w.now()
}

func startUsageWorker(t *testing.T, dir string, at time.Time) *usageWorkerFixture {
	t.Helper()
	w := &usageWorkerFixture{t: t, dir: dir, ticks: make(chan time.Time)}
	w.clock.Store(at.UnixNano())
	w.reply.Store(quotaResponse)
	run := func(ctx context.Context, provider, cli string, env []string, wd string) ([]byte, error) {
		w.calls.Add(1)
		if w.fail.Load() {
			return nil, errors.New("exit status 1")
		}
		return []byte(w.reply.Load().(string)), nil
	}
	w.stop = startAccountUsageSchedulerWith(context.Background(), dir, false, w.now, run, w.ticks)
	t.Cleanup(w.stop)
	return w
}

func usageRecords(t *testing.T, dir string) (accounts.UsagePolling, accounts.UsageRefresh) {
	t.Helper()
	p, err := accounts.LoadUsagePolling(dir)
	if err != nil {
		t.Fatal(err)
	}
	r, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		t.Fatal(err)
	}
	return p, r
}

// A signed-in account is read without anyone enabling anything: the worker
// grants it by default, reads it with the model-free reader, records the
// read, and reads again only after the default cadence. The saved quota then
// carries the reading and its retrieval time.
func TestUsageDefaultReadsASignedInAccountWithoutAGrant(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	w := startUsageWorker(t, dir, at)
	waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
	p, r := usageRecords(t, dir)
	if !r.DefaultGrant(e.ID, p.Entries[0].Grant) || p.Entries[0].NextAt.Before(at) || p.Entries[0].NextAt.After(at.Add(accountUsageDefaultJitter)) {
		t.Fatalf("grant %+v %+v", p.Entries, r.Granted)
	}
	// Nothing is read before the grant's first time is due.
	if w.calls.Load() != 0 && p.Entries[0].NextAt.After(at) {
		t.Fatalf("read before due: %d", w.calls.Load())
	}
	w.advance(accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 1 })
	waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Reads) == 1 })
	_, r = usageRecords(t, dir)
	if got := r.Reads[0]; got.ID != e.ID || !got.Default || got.Outcome != accounts.UsageReadReported || got.Reason != "" {
		t.Fatalf("read %+v", got)
	}
	f, _ := accounts.Load(dir)
	v := accounts.QuotaViews(dir, f, os.Environ(), w.now())[e.ID]
	if v.State != "reported" || len(v.Windows) == 0 {
		t.Fatalf("saved quota %+v", v)
	}
	// Not again inside the cadence: five minutes, a person's cadence, is too soon.
	w.advance(accountUsageCadence + time.Second)
	w.advance(accountUsageCadence)
	if w.calls.Load() != 1 {
		t.Fatalf("read again after %v: %d calls", 2*accountUsageCadence, w.calls.Load())
	}
	// Again once the cadence and its jitter have passed.
	w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter)
	waitUsage(t, func() bool { return w.calls.Load() == 2 })
}

// What the worker never grants or reads by default, each through the worker
// itself: no provider call is made and no polling entry appears.
func TestUsageDefaultNeverReadsAnIneligibleAccount(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for name, setup := range map[string]func(t *testing.T) string{
		"never checked": func(t *testing.T) string { dir, _ := accountFixture(t, "codex"); return dir },
		"not signed in": func(t *testing.T) string {
			dir, e := accountFixture(t, "codex")
			_ = accounts.Update(dir, func(f *accounts.File) error {
				o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "reported_absent"}
				f.Entries[0].Last, f.Entries[0].Attempt = &o, &o
				return nil
			})
			return dir
		},
		"the last check failed": func(t *testing.T) string {
			dir, e := accountFixture(t, "codex")
			_ = accounts.Update(dir, func(f *accounts.File) error {
				o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: time.Now().UTC(), Auth: "unavailable", Reason: "timeout"}
				f.Entries[0].Attempt = &o
				return nil
			})
			return dir
		},
		"the device switch off": func(t *testing.T) string {
			dir, _ := signedInFixture(t, "codex")
			if err := setAccountUsageDeviceOff(dir, true); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"the account's switch off": func(t *testing.T) string {
			dir, e := signedInFixture(t, "codex")
			if err := setAccountUsageOff(dir, e.ID, true); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"the selected program replaced by a link": func(t *testing.T) string {
			dir, e := signedInFixture(t, "codex")
			moved := e.CLI + "-moved"
			if err := os.Rename(e.CLI, moved); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(moved, e.CLI); err != nil {
				t.Fatal(err)
			}
			return dir
		},
		"a refresh record that cannot be read": func(t *testing.T) string {
			dir, _ := signedInFixture(t, "codex")
			if err := os.WriteFile(filepath.Join(dir, accounts.UsageRefreshName), []byte("{"), 0o600); err != nil {
				t.Fatal(err)
			}
			return dir
		},
	} {
		t.Run(name, func(t *testing.T) {
			dir := setup(t)
			w := startUsageWorker(t, dir, at)
			for range 4 {
				w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter)
			}
			p, err := accounts.LoadUsagePolling(dir)
			if err != nil || len(p.Entries) != 0 || w.calls.Load() != 0 {
				t.Fatalf("entries %+v, calls %d, %v", p.Entries, w.calls.Load(), err)
			}
			if accountUsageDefaultWork(dir, os.Environ(), w.now()) {
				t.Fatal("reported as work for a worker")
			}
		})
	}
}

// An account whose context changed since it was reviewed needs review and is
// not read: no grant is issued for it, and a default grant it had is revoked.
func TestUsageDefaultNeverReadsAnAccountWhoseContextChanged(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at); err != nil {
		t.Fatal(err)
	}
	// The same catalog seen from an environment that selects another login.
	other := append(os.Environ(), "CODEX_HOME="+t.TempDir())
	_, cands, _, refresh, ok := accountUsageDefaultCandidates(dir, other, at)
	if !ok {
		t.Fatal("candidates unavailable")
	}
	grant, reason := usageDefaultGrant(refresh.Off, cands[e.ID])
	if grant || reason != usageDefaultNeedsReview {
		t.Fatalf("grant=%v reason=%q for %+v", grant, reason, cands[e.ID])
	}
	accountUsageDefaultReviewGrants(dir, other, func() time.Time { return at })
	p, r := usageRecords(t, dir)
	if len(p.Entries) != 0 || len(r.Granted) != 0 {
		t.Fatalf("default grant kept for a changed context: %+v %+v", p.Entries, r.Granted)
	}
	// And the poller, given the entry anyway, makes no call from there.
	if err := grantAccountUsageDefault(dir, s, at); err != nil {
		t.Fatal(err)
	}
	calls := 0
	accountUsagePollDue(context.Background(), dir, other, func() time.Time { return at.Add(time.Hour) },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			calls++
			return []byte(quotaResponse), nil
		})
	if calls != 0 {
		t.Fatalf("read from a changed context: %d", calls)
	}
}

// A failed read shows as failed with its reason, never as a reading; it
// backs off; and after the budget, or at once for a failure waiting cannot
// change, default updates stop until a person turns them on again.
func TestUsageDefaultFailuresBackOffStopAndAreNeverZero(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	t.Run("a reader that keeps failing stops after the budget", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		w := startUsageWorker(t, dir, at)
		w.fail.Store(true)
		waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
		for i := 1; i <= accountUsageDefaultStopAfter+4; i++ {
			w.advance(time.Hour + accountUsageDefaultJitter + time.Second)
			want := int32(min(i, accountUsageDefaultStopAfter))
			waitUsage(t, func() bool { return w.calls.Load() == want })
		}
		if n := w.calls.Load(); n != accountUsageDefaultStopAfter {
			t.Fatalf("%d reads, want the budget of %d", n, accountUsageDefaultStopAfter)
		}
		p, r := usageRecords(t, dir)
		stopped, ok := r.StoppedFor(e.ID, p.Entries[0].Grant)
		if !ok || stopped.Reason == "" || len(r.Reads) != accountUsageDefaultStopAfter {
			t.Fatalf("stopped %+v %v reads %d", stopped, ok, len(r.Reads))
		}
		for _, read := range r.Reads {
			if read.Outcome != accounts.UsageReadFailed || read.Reason == "" || strings.Contains(read.Reason, " ") {
				t.Fatalf("read %+v", read)
			}
		}
		// No reading was invented: the account has none, and says why.
		f, _ := accounts.Load(dir)
		v := accounts.QuotaViews(dir, f, os.Environ(), w.now())[e.ID]
		if v.State == "reported" || len(v.Windows) != 0 || v.Reason == "" {
			t.Fatalf("a failed read shows as a reading: %+v", v)
		}
		view := accounts.Project(f, w.now())
		accounts.AttachQuota(&view, accounts.QuotaViews(dir, f, os.Environ(), w.now()))
		attachAccountUsageUpdating(&view, dir, os.Environ(), w.now())
		if u := view.Cards[0].UsageUpdating; u.State != "stopped" || u.Reason != stopped.Reason || !strings.HasPrefix(u.Text, "Usage updates stopped after failed reads (") ||
			!strings.Contains(u.Text, "six hours") || u.NextAt == nil || !u.NextAt.Equal(stopped.At.Add(accountUsageDefaultRetryAfter)) {
			t.Fatalf("card %+v", u)
		}
		// A person turning it on again clears the stop and reads resume.
		w.fail.Store(false)
		if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), w.now); err != nil {
			t.Fatal(err)
		}
		before := w.calls.Load()
		w.advance(time.Hour + time.Second)
		waitUsage(t, func() bool { return w.calls.Load() == before+1 })
		_, r = usageRecords(t, dir)
		if len(r.Stopped) != 0 || r.Reads[len(r.Reads)-1].Default {
			t.Fatalf("after a person enabled it: %+v", r)
		}
	})
	t.Run("a reply the reader does not understand stops at once", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		w := startUsageWorker(t, dir, at)
		w.reply.Store(`not a reply the reader understands`)
		waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
		for range 5 {
			w.advance(time.Hour + accountUsageDefaultJitter + time.Second)
		}
		waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Stopped) == 1 })
		p, r := usageRecords(t, dir)
		if s, _ := r.StoppedFor(e.ID, p.Entries[0].Grant); w.calls.Load() != 1 || !usageReadCannotHeal(s.Reason) {
			t.Fatalf("calls %d, stopped %+v", w.calls.Load(), r.Stopped)
		}
	})
}

// The two switches, and what they leave alone: a grant a person made keeps
// running with its own cadence when the device default is off, and turning an
// account off outlives the next review.
func TestUsageDefaultSwitches(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	w := startUsageWorker(t, dir, at)
	waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
	// Device off: the default grant goes and stays gone.
	if err := setAccountUsageDeviceOff(dir, true); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter)
	}
	if p, r := usageRecords(t, dir); len(p.Entries) != 0 || len(r.Granted) != 0 || !r.Off || w.calls.Load() != 0 {
		t.Fatalf("device off: %+v %+v calls %d", p.Entries, r, w.calls.Load())
	}
	// A person's own grant is read while the device default is off, at its
	// own five-minute cadence, and is recorded as theirs.
	if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), w.now); err != nil {
		t.Fatal(err)
	}
	w.advance(time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 1 })
	w.advance(accountUsageCadence + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == 2 })
	waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Reads) == 2 })
	if _, r := usageRecords(t, dir); r.Reads[0].Default || r.Reads[1].Default || len(r.Granted) != 0 {
		t.Fatalf("a person's grant recorded as default: %+v", r)
	}
	// Turned off for the account, with the device default back on: no grant
	// returns, however many reviews pass.
	if err := setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), w.now); err != nil {
		t.Fatal(err)
	}
	if err := setAccountUsageDeviceOff(dir, false); err != nil {
		t.Fatal(err)
	}
	calls := w.calls.Load()
	for range 3 {
		w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter)
	}
	if p, r := usageRecords(t, dir); len(p.Entries) != 0 || !r.AccountOff(e.ID) || r.Off || w.calls.Load() != calls {
		t.Fatalf("account off: %+v %+v", p.Entries, r)
	}
}

// The device command: the setting, its counts and the reads on record, with
// an account named by its handle and never its catalog ID.
func TestUsagePollingDeviceCommand(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := accountsCommand(env{context.Background(), &out, &errb}, append([]string{"usage-polling", "--directory", dir}, args...), nil)
		return code, out.String(), errb.String()
	}
	code, out, _ := run()
	if code != exitOK || !strings.Contains(out, "Usage updates by default: on for this device") || !strings.Contains(out, "Automatic reads on record: none") {
		t.Fatalf("%d %s", code, out)
	}
	noteAccountUsageRead(dir, accounts.UsageRead{At: time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC), ID: e.ID, Default: true, Outcome: accounts.UsageReadFailed, Reason: "timeout"})
	code, out, _ = run("--json")
	var got struct {
		Default string `json:"default"`
		Reads   []struct {
			Account, Outcome, Reason string
			Default                  bool
		} `json:"reads"`
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || code != exitOK || got.Default != "on" || len(got.Reads) != 1 ||
		got.Reads[0].Outcome != "failed" || got.Reads[0].Reason != "timeout" || !got.Reads[0].Default || got.Reads[0].Account == "" {
		t.Fatalf("%d %s", code, out)
	}
	if strings.Contains(out, e.ID) {
		t.Fatalf("catalog ID in output: %s", out)
	}
	if code, out, _ = run("--default", "off"); code != exitOK || !strings.Contains(out, "Usage updates by default: off for this device") {
		t.Fatalf("%d %s", code, out)
	}
	if r, _ := accounts.LoadUsageRefresh(dir); !r.Off {
		t.Fatal("not saved")
	}
	if code, out, _ = run("--default", "on"); code != exitOK || !strings.Contains(out, ": on for this device") {
		t.Fatalf("%d %s", code, out)
	}
	for _, bad := range [][]string{{"--default", "maybe"}, {"--enable"}, {"--disable"}, {"--id", e.ID, "--default", "off"}} {
		if code, _, _ := run(bad...); code != exitUsage {
			t.Fatalf("%v: exit %d", bad, code)
		}
	}
}

// With only the menu running and no grant on record, its owned worker starts
// for a signed-in account, grants it by default and reads it; with nothing
// eligible it exits at once, as before; and it ends when its owner goes.
func TestUsageDefaultMenuOwnedWorkerStartsWithoutAGrant(t *testing.T) {
	t.Run("an eligible account", func(t *testing.T) {
		dir, _ := signedInFixture(t, "codex")
		input, owner := io.Pipe()
		defer owner.Close()
		var clock atomic.Int64
		clock.Store(time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC).UnixNano())
		now := func() time.Time { return time.Unix(0, clock.Load()).UTC() }
		ticks := make(chan time.Time)
		entered := make(chan struct{}, 1)
		done := make(chan int, 1)
		go func() {
			done <- runAccountUsageOwnedWorker(context.Background(), dir, os.Environ(), input, now, func(context.Context, string, string, []string, string) ([]byte, error) {
				select {
				case entered <- struct{}{}:
				default:
				}
				return []byte(quotaResponse), nil
			}, ticks)
		}()
		if _, err := io.WriteString(owner, accountUsageOwnerHello); err != nil {
			t.Fatal(err)
		}
		waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
		clock.Add(int64(accountUsageDefaultJitter + time.Second))
		ticks <- now()
		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("the menu's worker did not read a default-granted account")
		}
		owner.Close()
		select {
		case code := <-done:
			if code != exitOK {
				t.Fatal(code)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the owned worker did not exit with its owner")
		}
	})
	t.Run("nothing eligible", func(t *testing.T) {
		dir, _ := accountFixture(t, "codex") // never checked
		input, owner := io.Pipe()
		defer owner.Close()
		done := make(chan int, 1)
		go func() {
			done <- runAccountUsageOwnedWorker(context.Background(), dir, os.Environ(), input, time.Now, func(context.Context, string, string, []string, string) ([]byte, error) {
				t.Error("provider called with nothing eligible")
				return nil, errors.New("unexpected")
			}, nil)
		}()
		select {
		case code := <-done:
			if code != exitOK {
				t.Fatal(code)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("the worker stayed with nothing to do")
		}
	})
}

// What a card and the menu's saved read say, from local files only: the
// default about to start, the reasons it will not, and a default grant in
// place. The menu's worker is offered work only when there is some.
func TestUsageDefaultCardAndMenuWording(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	card := func(t *testing.T, dir string) (*accounts.UsageUpdating, bool) {
		t.Helper()
		f, err := accounts.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		view := accounts.Project(f, at)
		accounts.AttachQuota(&view, accounts.QuotaViews(dir, f, os.Environ(), at))
		attachAccountUsageUpdating(&view, dir, os.Environ(), at)
		summary := panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at})
		return view.Cards[0].UsageUpdating, summary.WorkerEligible
	}
	t.Run("signed in, nothing granted yet", func(t *testing.T) {
		dir, _ := signedInFixture(t, "codex")
		u, eligible := card(t, dir)
		if u.State != "default_pending" || u.Text != "Keep usage updated: on by default · starts while the menu or a non-offline panel/dock is running" || !eligible {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
		// Reading the card granted nothing and wrote nothing.
		if p, _ := accounts.LoadUsagePolling(dir); len(p.Entries) != 0 {
			t.Fatal("a read granted")
		}
		if _, err := os.Stat(filepath.Join(dir, accounts.UsageRefreshName)); !os.IsNotExist(err) {
			t.Fatal("a read wrote the refresh record")
		}
	})
	t.Run("never checked", func(t *testing.T) {
		dir, _ := accountFixture(t, "codex")
		if u, eligible := card(t, dir); u.State != "off" || u.Text != "Usage updates not running: check this account once to turn them on" || eligible {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
	})
	t.Run("the device switch off", func(t *testing.T) {
		dir, _ := signedInFixture(t, "codex")
		if err := setAccountUsageDeviceOff(dir, true); err != nil {
			t.Fatal(err)
		}
		if u, eligible := card(t, dir); u.State != "off" || u.Text != "Keep usage updated: off for this device" || eligible {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
	})
	t.Run("the account's switch off", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		if err := setAccountUsageOff(dir, e.ID, true); err != nil {
			t.Fatal(err)
		}
		if u, eligible := card(t, dir); u.State != "off" || u.Text != "Keep usage updated: off for this account" || eligible {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
	})
	t.Run("a default grant in place with a worker running", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		s, err := accountQuotaCapture(dir, e.ID, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		if err := grantAccountUsageDefault(dir, s, at); err != nil {
			t.Fatal(err)
		}
		if err := accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error { f.SchedulerAt = &at; return nil }); err != nil {
			t.Fatal(err)
		}
		if u, eligible := card(t, dir); u.State != "enabled" || u.Text != "Keep usage updated: on by default · checks about every 15 minutes" || !eligible || u.NextAt == nil {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
	})
	t.Run("a refresh record that cannot be read", func(t *testing.T) {
		dir, _ := signedInFixture(t, "codex")
		if err := os.WriteFile(filepath.Join(dir, accounts.UsageRefreshName), []byte("{"), 0o600); err != nil {
			t.Fatal(err)
		}
		if u, eligible := card(t, dir); u.State != "unavailable" || u.Text != "Usage update settings unavailable" || eligible {
			t.Fatalf("%+v eligible=%v", u, eligible)
		}
	})
}

// Before the provider is called, the next read of a default grant is already
// reserved a full default cadence away, so a crash or a lost reply waits
// that long instead of reading again at once.
func TestUsageDefaultReservesItsCadenceBeforeTheRead(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	var during time.Time
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			p, _ := accounts.LoadUsagePolling(dir)
			during = p.Entries[0].NextAt
			return nil, errors.New("the reply was lost")
		})
	if !during.Equal(at.Add(accountUsageDefaultCadence)) {
		t.Fatalf("reserved until %v during the read, want %v", during, at.Add(accountUsageDefaultCadence))
	}
}

// With the refresh record unreadable nothing is read automatically, not even
// under a grant a person made: a stop, or a switch that is off, could not be
// seen. The polling record and the unreadable file are left as they are.
func TestUsageDefaultUnreadableRecordReadsNothing(t *testing.T) {
	dir, e := signedInFixture(t, "codex")
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	enableUsageFixture(t, dir, e, at.Add(-time.Hour))
	path := filepath.Join(dir, accounts.UsageRefreshName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			calls++
			return []byte(quotaResponse), nil
		})
	raw, _ := os.ReadFile(path)
	if p, _ := accounts.LoadUsagePolling(dir); calls != 0 || len(p.Entries) != 1 || p.Entries[0].AttemptAt != nil || string(raw) != "{" {
		t.Fatalf("calls %d, entries %+v, file %q", calls, p.Entries, raw)
	}
	// Readable again, the person's grant is read as before.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			calls++
			return []byte(quotaResponse), nil
		})
	if calls != 1 {
		t.Fatalf("calls %d once the record is gone", calls)
	}
}

// Antigravity verifies the binary via --version before running --print /usage
// and has no separate sign-in check, so bound and stamped Antigravity
// accounts (both newly added not_checked and checked unsupported) are granted
// by default alongside Codex and Claude Code, while changed contexts and
// explicit off switches stay off, and a person's own grant stays theirs.
func TestUsageDefaultAntigravity(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	for provider, want := range map[string]bool{"codex": true, "claude-code": true, "antigravity": true, "cursor": false, "": false} {
		if usageDefaultProvider(provider) != want {
			t.Fatalf("%q on the default list: %v", provider, !want)
		}
	}
	for _, tc := range []struct {
		name    string
		checked bool
	}{
		{"unchecked_after_add", false},
		{"checked_unsupported", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, e := accountFixture(t, "antigravity")
			if tc.checked {
				if err := accounts.Update(dir, func(f *accounts.File) error {
					o := accounts.Observation{Revision: e.Revision, Context: e.Context, At: at, Auth: "unavailable", Reason: "unsupported"}
					f.Entries[0].Attempt = &o
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			f, err := accounts.Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			view := accounts.Project(f, at)
			attachAccountUsageUpdating(&view, dir, os.Environ(), at)
			if u := view.Cards[0].UsageUpdating; u.State != "default_pending" {
				t.Fatalf("before worker: %+v", u)
			}
			if summary := panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at}); !summary.WorkerEligible {
				t.Fatal("bound Antigravity account must offer work to the worker")
			}

			w := startUsageWorker(t, dir, at)
			w.reply.Store(antigravityUsageFixture)
			waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
			p, r := usageRecords(t, dir)
			if !r.DefaultGrant(e.ID, p.Entries[0].Grant) {
				t.Fatalf("expected default grant, got %+v %+v", p.Entries, r)
			}
			w.advance(accountUsageDefaultJitter + time.Second)
			waitUsage(t, func() bool { return w.calls.Load() == 1 })
			waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Reads) == 1 })
			if _, r := usageRecords(t, dir); !r.Reads[0].Default || r.Reads[0].Outcome != accounts.UsageReadReported {
				t.Fatalf("unexpected read record: %+v", r.Reads[0])
			}

			// A context change puts it into needs_review and revokes the default grant.
			// The worker may still hold the polling lock for its post-read
			// save, and a review that finds it held changes nothing until it
			// runs again, as the scheduler's next review does. So review until
			// the grant goes; one that never goes still fails.
			other := append(os.Environ(), "AGY_EXAMPLE=changed")
			waitUsage(t, func() bool {
				accountUsageDefaultReviewGrants(dir, other, w.now)
				p, r := usageRecords(t, dir)
				return len(p.Entries) == 0 && len(r.Granted) == 0
			})
		})
	}

	t.Run("person_grant_and_off_switch_respected", func(t *testing.T) {
		dir, e := accountFixture(t, "antigravity")
		w := startUsageWorker(t, dir, at)
		w.reply.Store(antigravityUsageFixture)
		waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
		if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), w.now); err != nil {
			t.Fatal(err)
		}
		// Person's matching grant stays theirs across reviews and keeps 5m cadence.
		accountUsageDefaultReviewGrants(dir, os.Environ(), w.now)
		if p, r := usageRecords(t, dir); len(p.Entries) != 1 || r.DefaultGrant(e.ID, p.Entries[0].Grant) {
			t.Fatalf("person grant lost to review: %+v %+v", p.Entries, r)
		}
		// Account off switch stays off and revokes any grant.
		if err := setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), w.now); err != nil {
			t.Fatal(err)
		}
		accountUsageDefaultReviewGrants(dir, os.Environ(), w.now)
		if p, r := usageRecords(t, dir); len(p.Entries) != 0 || !r.AccountOff(e.ID) {
			t.Fatalf("account off failed to hold: %+v %+v", p.Entries, r)
		}
	})
}

// When a CLI updates in place on an eligible account that holds an older manual
// grant, default polling re-issues it as a default grant instead of leaving the
// account stranded in "updates paused", while still respecting explicit
// device/account off switches and untouched matching person grants.
func TestUsageDefaultReissuesStaleManualGrant(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	rewriteCLI := func(t *testing.T, cli string, content string) {
		t.Helper()
		if err := os.WriteFile(cli, []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}

	t.Run("eligible_reissues_without_stranding", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
		// Matching person grant stays theirs across reviews.
		accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
		if p, r := usageRecords(t, dir); len(p.Entries) != 1 || r.DefaultGrant(e.ID, p.Entries[0].Grant) {
			t.Fatalf("matching person grant replaced prematurely: %+v %+v", p.Entries, r)
		}
		oldGrant := func() string { p, _ := usageRecords(t, dir); return p.Entries[0].Grant }()

		// Simulate an in-place CLI binary update (different size/digest, same path & context).
		rewriteCLI(t, e.CLI, "updated codex binary v2 with longer content so size changes")

		// Even before the worker reviews, projection reports default_pending instead of paused.
		f, err := accounts.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		beforeView := accounts.Project(f, at)
		attachAccountUsageUpdating(&beforeView, dir, os.Environ(), at)
		if u := beforeView.Cards[0].UsageUpdating; u.State != "default_pending" {
			t.Fatalf("before review after in-place CLI update: %+v, want default_pending", u)
		}
		if summary := panelQuotaSummary(dockReport{Accounts: &beforeView, ReadAt: at}); !summary.WorkerEligible {
			t.Fatal("stale manual grant eligible for default re-issue must offer work")
		}

		// Review re-issues a fresh default grant in place of the stale manual entry.
		accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
		p, r := usageRecords(t, dir)
		if len(p.Entries) != 1 || p.Entries[0].Grant == oldGrant || !r.DefaultGrant(e.ID, p.Entries[0].Grant) {
			t.Fatalf("expected re-issued default grant replacing %q, got %+v %+v", oldGrant, p.Entries, r)
		}

		// After review, card shows waiting (with NextAt set) until a scheduler heartbeat,
		// and enabled ("on by default") once a scheduler is running; poll succeeds cleanly.
		afterView := accounts.Project(f, at)
		attachAccountUsageUpdating(&afterView, dir, os.Environ(), at)
		if u := afterView.Cards[0].UsageUpdating; u.State != "waiting" || u.NextAt == nil {
			t.Fatalf("after re-issue before scheduler heartbeat: %+v", u)
		}
		if err := accounts.UpdateUsagePolling(dir, func(f *accounts.UsagePolling) error { f.SchedulerAt = &at; return nil }); err != nil {
			t.Fatal(err)
		}
		afterView = accounts.Project(f, at)
		attachAccountUsageUpdating(&afterView, dir, os.Environ(), at)
		if u := afterView.Cards[0].UsageUpdating; u.State != "enabled" || !strings.Contains(u.Text, "on by default") {
			t.Fatalf("after re-issue with active scheduler: %+v", u)
		}
		calls := 0
		accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at.Add(accountUsageDefaultJitter + time.Second) },
			func(context.Context, string, string, []string, string) ([]byte, error) {
				calls++
				return []byte(quotaResponse), nil
			})
		if calls != 1 {
			t.Fatalf("expected 1 poll on re-issued grant, got %d", calls)
		}
	})

	t.Run("device_off_does_not_reissue", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
		if err := setAccountUsageDeviceOff(dir, true); err != nil {
			t.Fatal(err)
		}
		rewriteCLI(t, e.CLI, "updated binary v2 with longer content")
		accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
		p, r := usageRecords(t, dir)
		if len(p.Entries) != 1 || r.DefaultGrant(e.ID, p.Entries[0].Grant) || len(r.Granted) != 0 {
			t.Fatalf("device off re-issued grant: %+v %+v", p.Entries, r)
		}
		f, _ := accounts.Load(dir)
		view := accounts.Project(f, at)
		attachAccountUsageUpdating(&view, dir, os.Environ(), at)
		if u := view.Cards[0].UsageUpdating; u.State != "paused" || u.Reason != usageDefaultDeviceOff || u.Text != "Usage updates paused: the selection changed, and default updates are off for this device; review and enable again" {
			t.Fatalf("with device off, expected paused stale grant with its reason, got %+v", u)
		}
	})

	t.Run("account_off_stays_off", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
		if err := setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
		rewriteCLI(t, e.CLI, "updated binary v2 with longer content")
		accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
		if p, r := usageRecords(t, dir); len(p.Entries) != 0 || !r.AccountOff(e.ID) || len(r.Granted) != 0 {
			t.Fatalf("account off re-issued grant: %+v %+v", p.Entries, r)
		}
	})
}

// A switch turned off cannot be lost to a grant in progress. While a default
// grant is being written a person's switch cannot get in between its two
// writes; it lands after, and finds the grant with its note and removes it.
// A switch that landed first is seen by the grant, which then writes nothing.
func TestUsageDefaultGrantAndOffSwitchInterleaved(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	capture := func(t *testing.T, dir string, e accounts.Entry) accountQuotaSelection {
		t.Helper()
		s, err := accountQuotaCapture(dir, e.ID, os.Environ())
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for _, c := range []struct {
		name string
		off  func(dir, id string) error // one attempt, no retry
		isOn func(accounts.UsageRefresh, string) bool
	}{
		{"device", func(dir, _ string) error { return setAccountUsageDeviceOffOnce(dir, true) }, func(r accounts.UsageRefresh, _ string) bool { return !r.Off }},
		{"account", func(dir, id string) error { return setAccountUsageOffOnce(dir, id, true) }, func(r accounts.UsageRefresh, id string) bool { return !r.AccountOff(id) }},
	} {
		t.Run(c.name+" switch during the grant", func(t *testing.T) {
			dir, e := signedInFixture(t, "codex")
			s := capture(t, dir, e)
			var during error
			usageDefaultGrantStep = func() { during = c.off(dir, e.ID) }
			t.Cleanup(func() { usageDefaultGrantStep = nil })
			err := grantAccountUsageDefault(dir, s, at)
			usageDefaultGrantStep = nil
			if err != nil || !errors.Is(during, lock.ErrHeld) {
				t.Fatalf("grant %v; the switch inside the grant: %v", err, during)
			}
			if p, r := usageRecords(t, dir); len(p.Entries) != 1 || !r.DefaultGrant(e.ID, p.Entries[0].Grant) || !c.isOn(r, e.ID) {
				t.Fatalf("after the grant: %+v %+v", p.Entries, r)
			}
			// The person's switch, tried again as the command does, now lands.
			if err := c.off(dir, e.ID); err != nil {
				t.Fatal(err)
			}
			if c.name == "account" { // the second half of a person's pause
				if err := setAccountUsagePollingGrant(dir, e.ID, false, nil, os.Environ(), func() time.Time { return at }, func(string, string) bool { return false }); err != nil {
					t.Fatal(err)
				}
			}
			if p, r := usageRecords(t, dir); len(p.Entries) != 0 || len(r.Granted) != 0 || c.isOn(r, e.ID) {
				t.Fatalf("the grant outlived the switch: %+v %+v", p.Entries, r)
			}
		})
		t.Run(c.name+" switch before a grant decided earlier", func(t *testing.T) {
			dir, e := signedInFixture(t, "codex")
			s := capture(t, dir, e) // the worker looked: eligible, switch on
			if err := c.off(dir, e.ID); err != nil {
				t.Fatal(err)
			}
			if err := grantAccountUsageDefault(dir, s, at); !errors.Is(err, accounts.ErrChanged) {
				t.Fatalf("grant after the switch: %v", err)
			}
			if p, r := usageRecords(t, dir); len(p.Entries) != 0 || len(r.Granted) != 0 || c.isOn(r, e.ID) {
				t.Fatalf("%+v %+v", p.Entries, r)
			}
		})
	}
	// A person's pause is recorded before the grant is removed. Stopped
	// between the two, the entry is still there and is not read, and no
	// default grant is written over it.
	t.Run("a pause stopped between its two writes reads nothing", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		enableUsageFixture(t, dir, e, at.Add(-time.Hour))
		if err := setAccountUsageOff(dir, e.ID, true); err != nil {
			t.Fatal(err)
		}
		calls := 0
		accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
		accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
			func(context.Context, string, string, []string, string) ([]byte, error) {
				calls++
				return []byte(quotaResponse), nil
			})
		if p, r := usageRecords(t, dir); calls != 0 || len(p.Entries) != 1 || p.Entries[0].AttemptAt != nil || len(r.Granted) != 0 || len(r.Reads) != 0 {
			t.Fatalf("calls %d, %+v %+v", calls, p.Entries, r)
		}
	})
	// A refused turn-on leaves the account off, as it was.
	t.Run("a refused turn-on keeps the pause", func(t *testing.T) {
		dir, e := signedInFixture(t, "codex")
		if err := setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), func() time.Time { return at }); err != nil {
			t.Fatal(err)
		}
		stale := capture(t, dir, e)
		stale.Entry.Revision = strings.Repeat("0", len(stale.Entry.Revision))
		if err := setAccountUsagePolling(dir, e.ID, true, &stale, os.Environ(), func() time.Time { return at }); !errors.Is(err, accounts.ErrChanged) {
			t.Fatalf("turn-on against a changed selection: %v", err)
		}
		if p, r := usageRecords(t, dir); len(p.Entries) != 0 || !r.AccountOff(e.ID) {
			t.Fatalf("%+v %+v", p.Entries, r)
		}
	})
}

// A record that cannot be read never locks a person out of "off":
// --default off replaces it. Nothing else does, and nothing is read while it
// is damaged. Which grants were default ones is not known any more, so every
// automatic grant goes with it.
func TestUsageDefaultOffReplacesAnUnreadableRecord(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	enableUsageFixture(t, dir, e, at.Add(-time.Hour))
	path := filepath.Join(dir, accounts.UsageRefreshName)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := accountsCommand(env{context.Background(), &out, &errb}, append([]string{"usage-polling", "--directory", dir}, args...), nil)
		return code, out.String(), errb.String()
	}
	for _, refused := range [][]string{{"--default", "on"}, {}} {
		code, _, _ := run(refused...)
		if raw, _ := os.ReadFile(path); code != exitFailed || string(raw) != "{" {
			t.Fatalf("%v: exit %d, file %q", refused, code, raw)
		}
	}
	if _, _, errs := run("--default", "on"); !strings.Contains(errs, "--default off replaces them") {
		t.Fatalf("no way out named: %s", errs)
	}
	if err := setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), func() time.Time { return at }); err == nil {
		t.Fatal("a per-account switch wrote over a record it could not read")
	}
	code, out, errs := run("--default", "off")
	if code != exitOK || !strings.Contains(out, "Usage updates by default: off for this device") || errs != "" {
		t.Fatalf("%d %s %s", code, out, errs)
	}
	p, r := usageRecords(t, dir)
	if !r.Off || len(r.Granted) != 0 || len(r.AccountsOff) != 0 || len(p.Entries) != 0 {
		t.Fatalf("%+v %+v", p.Entries, r)
	}
	if info, err := os.Stat(path); err != nil || !config.PrivateFile(info) {
		t.Fatalf("%v %v", info, err)
	}
	// Off holds: a worker grants and reads nothing.
	w := startUsageWorker(t, dir, at)
	for range 2 {
		w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter)
	}
	if p, _ := usageRecords(t, dir); len(p.Entries) != 0 || w.calls.Load() != 0 {
		t.Fatalf("after off: %+v calls %d", p.Entries, w.calls.Load())
	}
	if code, out, _ := run("--default", "on"); code != exitOK || !strings.Contains(out, ": on for this device") {
		t.Fatalf("%d %s", code, out)
	}
}

// --default off says what happened. When the switch was saved and only the
// removal of a default grant failed, it does not say "nothing changed": off
// is on record, is reported, and nothing is read under it.
func TestUsageDefaultOffSavedThoughAGrantCouldNotBeRemoved(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The polling settings are held by another process for the whole command.
	held, err := lock.AcquireNamed(dir, "usage-polling")
	if err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	code := accountsCommand(env{context.Background(), &out, &errb}, []string{"usage-polling", "--directory", dir, "--default", "off"}, nil)
	held.Release()
	if code != exitOK || strings.Contains(errb.String(), "nothing changed") || !strings.Contains(errb.String(), "off is saved") ||
		!strings.Contains(out.String(), "Usage updates by default: off for this device") {
		t.Fatalf("%d out %q err %q", code, out.String(), errb.String())
	}
	calls := 0
	read := func(context.Context, string, string, []string, string) ([]byte, error) {
		calls++
		return []byte(quotaResponse), nil
	}
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at }, read)
	if p, r := usageRecords(t, dir); calls != 0 || !r.Off || len(p.Entries) != 1 {
		t.Fatalf("calls %d, %+v %+v", calls, p.Entries, r)
	}
	// The next review removes what the command could not.
	accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
	if p, r := usageRecords(t, dir); len(p.Entries) != 0 || len(r.Granted) != 0 {
		t.Fatalf("after the review: %+v %+v", p.Entries, r)
	}
}

// The macOS menu rejects a whole panel list reply that carries a
// usage-updating state it does not know, so panel list sends only the states
// in the menu's own source, whatever states the dock has. An account that is
// eligible by default with no grant yet goes out as waiting, and still
// counts as work for the menu's worker.
func TestPanelListSendsOnlyUsageStatesTheMenuAccepts(t *testing.T) {
	src, err := os.ReadFile(filepath.Join("..", "..", "integrations", "macos", "Sources", "KeepgoingMenuCore", "Quota.swift"))
	if err != nil {
		t.Fatal(err)
	}
	quoted := make([]string, len(menuUsageStates))
	for i, s := range menuUsageStates {
		quoted[i] = `"` + s + `"`
	}
	if want := "guard [" + strings.Join(quoted, ", ") + "].contains(u.state)"; !strings.Contains(string(src), want) {
		t.Fatalf("the menu's accepted states are no longer %s; menuUsageStates must stay what released menus accept", want)
	}
	accepted := map[string]bool{}
	for _, s := range menuUsageStates {
		accepted[s] = true
	}
	// Every state the cards can carry, and one no build knows.
	for _, state := range []string{"off", "unavailable", "paused", "waiting", "enabled", "backoff", "default_pending", "stopped", "example_future_state"} {
		view := accounts.View{State: "available", Cards: []accounts.Card{{Provider: "codex", Label: "Example", UsageUpdating: &accounts.UsageUpdating{State: state, Text: "Fixture " + state}}}}
		raw, err := json.Marshal(panelQuotaSummary(dockReport{Accounts: &view}))
		if err != nil {
			t.Fatal(err)
		}
		var got struct {
			WorkerEligible bool `json:"workerEligible"`
			Accounts       []struct {
				UsageUpdating *struct{ State, Text string } `json:"usageUpdating"`
			} `json:"accounts"`
		}
		if err := json.Unmarshal(raw, &got); err != nil || len(got.Accounts) != 1 {
			t.Fatalf("%s: %v %s", state, err, raw)
		}
		u := got.Accounts[0].UsageUpdating
		switch {
		case u != nil && !accepted[u.State]:
			t.Fatalf("%s sent to the menu as %q: %s", state, u.State, raw)
		case state == "default_pending" && (u == nil || u.State != "waiting" || u.Text != "Fixture default_pending" || !got.WorkerEligible):
			t.Fatalf("default_pending: %s", raw)
		case state == "stopped" && (u == nil || u.State != "backoff" || u.Text != "Fixture stopped" || !got.WorkerEligible):
			t.Fatalf("stopped: %s", raw)
		case state == "example_future_state" && u != nil:
			t.Fatalf("an unknown state was sent: %s", raw)
		case accepted[state] && (u == nil || u.State != state):
			t.Fatalf("%s changed on the way: %s", state, raw)
		}
		if view.Cards[0].UsageUpdating.State != state {
			t.Fatalf("the dock's own card was changed to %q", view.Cards[0].UsageUpdating.State)
		}
	}
	// End to end: a signed-in account with nothing granted is default_pending
	// on the dock's card and waiting in what panel list sends.
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, _ := signedInFixture(t, "codex")
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	view := accounts.Project(f, at)
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	summary := panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at})
	if card, sent := view.Cards[0].UsageUpdating, summary.Accounts[0].UsageUpdating; card.State != "default_pending" || sent.State != "waiting" || sent.Text != card.Text || !summary.WorkerEligible {
		t.Fatalf("card %+v, sent %+v", card, sent)
	}
}

// A pause records "off" before it removes the grant. With the removal
// impossible (the polling settings are held throughout), the pause fails,
// but the account is already marked off: its grant is not read, its card
// says off and not enabled, and it keeps no worker running.
func TestUsagePauseRecordsOffBeforeRemovingTheGrant(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	enableUsageFixture(t, dir, e, at.Add(-time.Hour))
	if err := accounts.UpdateUsagePolling(dir, func(p *accounts.UsagePolling) error { p.SchedulerAt = &at; return nil }); err != nil {
		t.Fatal(err)
	}
	held, err := lock.AcquireNamed(dir, "usage-polling")
	if err != nil {
		t.Fatal(err)
	}
	err = setAccountUsagePolling(dir, e.ID, false, nil, os.Environ(), func() time.Time { return at })
	held.Release()
	if err == nil {
		t.Fatal("the grant was removed under a held lock")
	}
	p, r := usageRecords(t, dir)
	if len(p.Entries) != 1 || !r.AccountOff(e.ID) {
		t.Fatalf("off was not recorded before the removal was tried: %+v %+v", p.Entries, r)
	}
	calls := 0
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			calls++
			return []byte(quotaResponse), nil
		})
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	view := accounts.Project(f, at)
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	u := view.Cards[0].UsageUpdating
	if calls != 0 || u.State != "off" || u.Text != "Keep usage updated: off for this account" || panelQuotaSummary(dockReport{Accounts: &view, ReadAt: at}).WorkerEligible {
		t.Fatalf("calls %d, card %+v", calls, u)
	}
}

// Turning updates on makes the grant the person's own by its token, so the
// change is real, and reported as made, even if the tidying of the default
// note after it never happens: a default grant that had stopped is replaced,
// is no longer a default one, and is read.
func TestUsageEnableOverADefaultGrantIsThePersonsWithoutTheTidying(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	before, _ := usageRecords(t, dir)
	old := before.Entries[0].Grant
	if err := accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		f.Stopped = append(f.Stopped, accounts.UsageStopped{ID: e.ID, Grant: old, Reason: "schema_unavailable", At: at.Add(-time.Minute)})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// The grant step alone, as if the tidying after it failed.
	refresh, err := accounts.LoadUsageRefresh(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := setAccountUsagePollingGrant(dir, e.ID, true, nil, os.Environ(), func() time.Time { return at }, refresh.DefaultGrant); err != nil {
		t.Fatal(err)
	}
	p, r := usageRecords(t, dir)
	if len(p.Entries) != 1 || p.Entries[0].Grant == old || r.DefaultGrant(e.ID, p.Entries[0].Grant) {
		t.Fatalf("the grant is not the person's own: %+v %+v", p.Entries, r)
	}
	if _, stopped := r.StoppedFor(e.ID, p.Entries[0].Grant); stopped {
		t.Fatal("the person's grant inherited the stop")
	}
	calls := 0
	accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return at })
	accountUsagePollDue(context.Background(), dir, os.Environ(), func() time.Time { return at },
		func(context.Context, string, string, []string, string) ([]byte, error) {
			calls++
			return []byte(quotaResponse), nil
		})
	p, r = usageRecords(t, dir)
	if calls != 1 || len(p.Entries) != 1 || p.Entries[0].Grant == old || len(r.Reads) != 1 || r.Reads[0].Default {
		t.Fatalf("calls %d, %+v %+v", calls, p.Entries, r)
	}
	// The whole switch, tidying included, leaves no default note or stop.
	if err := setAccountUsagePolling(dir, e.ID, true, nil, os.Environ(), func() time.Time { return at }); err != nil {
		t.Fatal(err)
	}
	if _, r := usageRecords(t, dir); len(r.Granted) != 0 || len(r.Stopped) != 0 {
		t.Fatalf("%+v", r)
	}
}

// Default updates that stopped after failures waiting can change are tried
// again on their own: one read after six hours, which stops them again at
// once if it fails and clears the stop if it works. A stop for a failure
// waiting cannot change is never retried by waiting.
func TestUsageDefaultStopRetriesOnItsOwn(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	w := startUsageWorker(t, dir, at)
	w.fail.Store(true)
	waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
	for i := 1; i <= accountUsageDefaultStopAfter; i++ {
		w.advance(time.Hour + accountUsageDefaultJitter + time.Second)
		waitUsage(t, func() bool { return w.calls.Load() == int32(i) })
	}
	waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Stopped) == 1 })
	_, r := usageRecords(t, dir)
	first := r.Stopped[0]
	if usageReadCannotHeal(first.Reason) {
		t.Fatalf("fixture failure should be one waiting can change: %+v", first)
	}
	// Nothing is read before the wait is over.
	for w.now().Before(first.At.Add(accountUsageDefaultRetryAfter - time.Hour)) {
		w.advance(time.Hour)
	}
	if n := w.calls.Load(); n != accountUsageDefaultStopAfter {
		t.Fatalf("read during the wait: %d", n)
	}
	// After it, exactly one read; it fails, so they stop again at once.
	w.advance(2*time.Hour + accountUsageDefaultJitter)
	w.advance(accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == accountUsageDefaultStopAfter+1 })
	waitUsage(t, func() bool {
		p, r := usageRecords(t, dir)
		_, ok := r.StoppedFor(e.ID, p.Entries[0].Grant)
		return len(p.Entries) == 1 && ok
	})
	_, r = usageRecords(t, dir)
	again := r.Stopped[0]
	if again.Grant == first.Grant || !again.At.After(first.At) {
		t.Fatalf("the retry did not stop again on its one failure: %+v then %+v", first, again)
	}
	for range 4 {
		w.advance(time.Hour)
	}
	if n := w.calls.Load(); n != accountUsageDefaultStopAfter+1 {
		t.Fatalf("a failed retry read again within its wait: %d", n)
	}
	// The provider answers again: the next retry works, the stop is
	// cleared and reads go on at the default cadence.
	w.fail.Store(false)
	w.advance(2*time.Hour + accountUsageDefaultJitter)
	w.advance(accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == accountUsageDefaultStopAfter+2 })
	waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Stopped) == 0 })
	w.advance(accountUsageDefaultCadence + accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { return w.calls.Load() == accountUsageDefaultStopAfter+3 })
	p, r := usageRecords(t, dir)
	if len(p.Entries) != 1 || !r.DefaultGrant(e.ID, p.Entries[0].Grant) || r.Reads[len(r.Reads)-1].Outcome != accounts.UsageReadReported {
		t.Fatalf("after recovery: %+v %+v", p.Entries, r)
	}

	t.Run("a stop waiting cannot change is not retried", func(t *testing.T) {
		dir, _ := signedInFixture(t, "codex")
		w := startUsageWorker(t, dir, at)
		w.reply.Store(`not a reply the reader understands`)
		waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
		w.advance(accountUsageDefaultJitter + time.Second)
		waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Stopped) == 1 })
		for range 12 {
			w.advance(time.Hour)
		}
		if n := w.calls.Load(); n != 1 {
			t.Fatalf("retried a stop waiting cannot change: %d reads", n)
		}
		f, _ := accounts.Load(dir)
		view := accounts.Project(f, w.now())
		attachAccountUsageUpdating(&view, dir, os.Environ(), w.now())
		if u := view.Cards[0].UsageUpdating; u.State != "stopped" || u.NextAt != nil || !strings.Contains(u.Text, "waiting will not change this") {
			t.Fatalf("card %+v", u)
		}
	})
}

// A card for a provider with no free usage reader says why, by provider, and
// is never "Updates off" as though a person turned it off: Grok Build
// (formerly Cursor) has no usage reading at all; Claude Code off macOS arm64
// has only a paid probe.
func TestUsageDefaultCardsSayWhyThereIsNoReader(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	if usageDefaultReader("cursor") != usageDefaultNoReader || usageDefaultReader("bb") != usageDefaultNoReader ||
		usageDefaultReader("other") != usageDefaultNoReader || usageDefaultReader("claude-code") != usageDefaultPaidOnly {
		t.Fatal("reader kinds by provider")
	}
	dir := filepath.Join(t.TempDir(), "catalog")
	if err := accounts.Update(dir, func(f *accounts.File) error {
		f.Entries = append(f.Entries, accounts.NewEntry(*f, accounts.Entry{Label: "Example builder", Provider: "cursor", Mode: "externally_managed"}, "thr_example_actual", at, os.Environ()))
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	view := accounts.Project(f, at)
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	u := view.Cards[0].UsageUpdating
	if u.State != "off" || u.Reason != usageDefaultNoReader || !strings.Contains(u.Text, "Grok Build (formerly Cursor) offers no structured usage or quota reading") {
		t.Fatalf("Grok Build card %+v", u)
	}
	if accountUsageDefaultWork(dir, os.Environ(), at) {
		t.Fatal("a provider with no reader is work for a worker")
	}
	// Every card that is not running says why.
	for _, c := range view.Cards {
		if c.UsageUpdating.State == "off" && c.UsageUpdating.Reason == "" {
			t.Fatalf("off without a reason: %+v", c.UsageUpdating)
		}
	}
	if usageDefaultIdleText[usageDefaultPaidOnly] == "" || !strings.Contains(usageDefaultIdleText[usageDefaultPaidOnly], "paid request") {
		t.Fatal("no words for a paid-probe-only provider")
	}
}

// A retry whose wait is over is shown as on by default and pending, and is
// work for the menu's worker, so a stopped account does not wait for a person.
func TestUsageDefaultRetryDueIsPendingWork(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at); err != nil {
		t.Fatal(err)
	}
	p, _ := usageRecords(t, dir)
	if err := accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		f.Stopped = append(f.Stopped, accounts.UsageStopped{ID: e.ID, Grant: p.Entries[0].Grant, Reason: "timeout", At: at})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	card := func(now time.Time) (*accounts.UsageUpdating, bool) {
		f, _ := accounts.Load(dir)
		view := accounts.Project(f, now)
		attachAccountUsageUpdating(&view, dir, os.Environ(), now)
		return view.Cards[0].UsageUpdating, panelQuotaSummary(dockReport{Accounts: &view, ReadAt: now}).WorkerEligible
	}
	if u, _ := card(at.Add(time.Hour)); u.State != "stopped" || u.Reason != "timeout" {
		t.Fatalf("during the wait: %+v", u)
	}
	if accountUsageDefaultWork(dir, os.Environ(), at.Add(time.Hour)) {
		t.Fatal("work during the wait")
	}
	later := at.Add(accountUsageDefaultRetryAfter)
	if u, eligible := card(later); u.State != "default_pending" || !eligible || !strings.Contains(u.Text, "one more read after an earlier stop (timeout)") {
		t.Fatalf("after the wait: %+v eligible=%v", u, eligible)
	}
	if !accountUsageDefaultWork(dir, os.Environ(), later) {
		t.Fatal("a due retry is not work")
	}
	// The review issues the retry, keeping the stop on record until a read works.
	accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return later })
	p2, r := usageRecords(t, dir)
	if len(p2.Entries) != 1 || p2.Entries[0].Grant == p.Entries[0].Grant || !r.DefaultGrant(e.ID, p2.Entries[0].Grant) || len(r.Stopped) != 1 ||
		!usageDefaultRetrying(r, e.ID, p2.Entries[0].Grant) {
		t.Fatalf("retry grant: %+v %+v", p2.Entries, r)
	}
}

// A stopped default grant whose program changed after the wait gets a fresh
// grant with the full failure budget, the same as one changed before it:
// the stop is cleared, not kept for a one-read retry.
func TestUsageDefaultChangedSelectionAfterTheWaitIsNotARetry(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	dir, e := signedInFixture(t, "codex")
	s, err := accountQuotaCapture(dir, e.ID, os.Environ())
	if err != nil {
		t.Fatal(err)
	}
	if err := grantAccountUsageDefault(dir, s, at); err != nil {
		t.Fatal(err)
	}
	p, _ := usageRecords(t, dir)
	if err := accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
		f.Stopped = append(f.Stopped, accounts.UsageStopped{ID: e.ID, Grant: p.Entries[0].Grant, Reason: "timeout", At: at})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(e.CLI, []byte("updated binary v2 with longer content"), 0o700); err != nil {
		t.Fatal(err)
	}
	later := at.Add(accountUsageDefaultRetryAfter + time.Hour)
	accountUsageDefaultReviewGrants(dir, os.Environ(), func() time.Time { return later })
	p2, r := usageRecords(t, dir)
	if len(p2.Entries) != 1 || p2.Entries[0].Grant == p.Entries[0].Grant || !r.DefaultGrant(e.ID, p2.Entries[0].Grant) ||
		len(r.Stopped) != 0 || usageDefaultRetrying(r, e.ID, p2.Entries[0].Grant) {
		t.Fatalf("a changed selection after the wait was treated as a retry: %+v %+v", p2.Entries, r)
	}
}
