package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
)

const grokDaemonFixture = `{"status":"ok","plan":"Example Plus","period":"monthly","usedPercent":41.26,"resetsAt":"2031-03-14T09:30:00Z","payAsYouGo":{"mode":"disabled"},"partialFailure":null}`

const grokRefusalFixture = "Error: `grok usage` can't show your plan's usage here yet. Run /usage inside grok instead."

func grokFixture(body string) string {
	return strings.Replace(grokDaemonFixture, `"period":"monthly","usedPercent":41.26`, body, 1)
}

func TestAccountGrokQuotaParse(t *testing.T) {
	reset := time.Date(2031, 3, 14, 9, 30, 0, 0, time.UTC)
	for _, tc := range []struct {
		name   string
		raw    string
		key    string
		used   float64
		weekly bool
		reset  *time.Time
		reason string
	}{
		{"daemon route monthly", grokDaemonFixture, accounts.GrokMonthlyBucket, 41.3, false, &reset, ""},
		{"daemon route weekly", grokFixture(`"period":"weekly","usedPercent":7`), accounts.GrokWeeklyBucket, 7, true, &reset, ""},
		{"used up with a reset", grokFixture(`"period":"weekly","usedPercent":100`), accounts.GrokWeeklyBucket, 100, true, &reset, ""},
		{"over the limit counts as used up", grokFixture(`"period":"monthly","usedPercent":112.5`), accounts.GrokMonthlyBucket, 100, false, &reset, ""},
		{"offset reset", strings.Replace(grokDaemonFixture, "2031-03-14T09:30:00Z", "2031-03-14T11:30:00+02:00", 1), accounts.GrokMonthlyBucket, 41.3, false, &reset, ""},
		{"no reset", strings.Replace(grokDaemonFixture, `"2031-03-14T09:30:00Z"`, "null", 1), accounts.GrokMonthlyBucket, 41.3, false, nil, ""},
		{"no partialFailure field", strings.Replace(grokDaemonFixture, `,"partialFailure":null`, "", 1), accounts.GrokMonthlyBucket, 41.3, false, &reset, ""},
		{"partialFailure set", strings.Replace(grokDaemonFixture, `"partialFailure":null`, `"partialFailure":"meter"`, 1), "", 0, false, nil, "partial_reading"},
		{"partialFailure object", strings.Replace(grokDaemonFixture, `"partialFailure":null`, `"partialFailure":{"part":"plan"}`, 1), "", 0, false, nil, "partial_reading"},
		{"malformed JSON", `{"status":"ok","period":`, "", 0, false, nil, "schema_unavailable"},
		{"two values", grokDaemonFixture + grokDaemonFixture, "", 0, false, nil, "schema_unavailable"},
		{"duplicate key", strings.Replace(grokDaemonFixture, `"status":"ok"`, `"status":"ok","status":"ok"`, 1), "", 0, false, nil, "schema_unavailable"},
		{"unknown field", strings.Replace(grokDaemonFixture, `"status":"ok"`, `"status":"ok","windows":[]`, 1), "", 0, false, nil, "schema_unavailable"},
		{"empty output", "", "", 0, false, nil, "schema_unavailable"},
		{"refusal on stdout", grokRefusalFixture, "", 0, false, nil, "schema_unavailable"},
		{"array", `[` + grokDaemonFixture + `]`, "", 0, false, nil, "schema_unavailable"},
		{"unknown status", strings.Replace(grokDaemonFixture, `"status":"ok"`, `"status":"fine"`, 1), "", 0, false, nil, "schema_unavailable"},
		{"status missing", strings.Replace(grokDaemonFixture, `"status":"ok",`, "", 1), "", 0, false, nil, "schema_unavailable"},
		{"api key login", `{"status":"apiKey"}`, "", 0, false, nil, "api_key"},
		{"managed by a team", `{"status":"managedByTeam"}`, "", 0, false, nil, "account_type"},
		{"self metered", `{"status":"selfMetered"}`, "", 0, false, nil, "account_type"},
		{"model endpoint", `{"status":"modelEndpoint"}`, "", 0, false, nil, "account_type"},
		{"no billing data", `{"status":"noBillingData"}`, "", 0, false, nil, "no_windows"},
		{"unknown period", grokFixture(`"period":"daily","usedPercent":7`), "", 0, false, nil, "schema_unavailable"},
		{"period missing", grokFixture(`"usedPercent":7`), "", 0, false, nil, "schema_unavailable"},
		{"percent missing", grokFixture(`"period":"weekly"`), "", 0, false, nil, "schema_unavailable"},
		{"percent text", grokFixture(`"period":"weekly","usedPercent":"7"`), "", 0, false, nil, "schema_unavailable"},
		{"percent negative", grokFixture(`"period":"weekly","usedPercent":-1`), "", 0, false, nil, "schema_unavailable"},
		{"reset without zone", strings.Replace(grokDaemonFixture, "2031-03-14T09:30:00Z", "2031-03-14T09:30:00", 1), "", 0, false, nil, "schema_unavailable"},
		{"reset prose", strings.Replace(grokDaemonFixture, `"2031-03-14T09:30:00Z"`, `"soon"`, 1), "", 0, false, nil, "schema_unavailable"},
		{"plan not text", strings.Replace(grokDaemonFixture, `"Example Plus"`, "7", 1), "", 0, false, nil, "schema_unavailable"},
		{"pay-as-you-go unknown field", strings.Replace(grokDaemonFixture, `{"mode":"disabled"}`, `{"mode":"disabled","cap":1}`, 1), "", 0, false, nil, "schema_unavailable"},
		{"pay-as-you-go limited", strings.Replace(grokDaemonFixture, `{"mode":"disabled"}`, `{"mode":"limited","usedCents":250,"limitCents":1000}`, 1), accounts.GrokMonthlyBucket, 41.3, false, &reset, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, reason := accountGrokQuotaParse([]byte(tc.raw), nil)
			if reason != tc.reason {
				t.Fatalf("reason %q, want %q (details %+v)", reason, tc.reason, d)
			}
			if tc.reason != "" {
				if d != nil {
					t.Fatalf("a refused reading still carried details %+v", d)
				}
				return
			}
			if d == nil || len(d.Buckets) != 1 || d.Partial || d.Omitted != 0 {
				t.Fatalf("details %+v", d)
			}
			b := d.Buckets[0]
			if b.Key != tc.key || len(b.Windows) != 1 || b.Credits != nil || b.Individual != nil {
				t.Fatalf("bucket %+v", b)
			}
			w := b.Windows[0]
			if w.UsedPercent != tc.used || (w.DurationMinutes != nil) != tc.weekly || (tc.weekly && *w.DurationMinutes != 10080) {
				t.Fatalf("window %+v", w)
			}
			if (w.ResetsAt == nil) != (tc.reset == nil) || (w.ResetsAt != nil && !w.ResetsAt.Equal(*tc.reset)) {
				t.Fatalf("reset %v, want %v", w.ResetsAt, tc.reset)
			}
		})
	}
}

func TestAccountGrokQuotaParseErrors(t *testing.T) {
	exit := exec.Command("sh", "-c", "exit 1").Run()
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{errGrokShellRoute, "shell_route"},
		{exit, "quota_unavailable"},
		{errAntigravityUnverifiedCLI, "unverified_cli"},
		{errGrokProgramAbsent, "unverified_cli"},
		{errAntigravityQuotaOutputLimit, "schema_unavailable"},
		{context.DeadlineExceeded, "timeout"},
		{context.Canceled, "cancelled"},
		{errors.New("fictional"), "status_unavailable"},
	} {
		if d, reason := accountGrokQuotaParse([]byte(grokDaemonFixture), tc.err); d != nil || reason != tc.reason {
			t.Fatalf("%v: %+v %q, want %q", tc.err, d, reason, tc.reason)
		}
	}
}

func TestAccountGrokQuotaReadRoutes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	for _, tc := range []struct {
		name    string
		version string
		usage   string
		reason  string
		log     string
	}{
		{"daemon route", "grok 1.0.106 (0a1b2c3d4e5f)", "printf '%s\\n' '" + grokDaemonFixture + "'", "", "--version\nusage --json\n"},
		{"daemon route on a unified build", "grok 2.0.7 (0a1b2c3d4e5f, public 1.0.98) [unified]", "printf '%s\\n' '" + grokDaemonFixture + "'", "", "--version\nusage --json\n"},
		{"refusal exit 1", "grok 1.0.106 (0a1b2c3d4e5f)", "printf '%s\\n' \"" + strings.ReplaceAll(grokRefusalFixture, "`", "\\`") + "\" >&2; exit 1", "shell_route", "--version\nusage --json\n"},
		{"refusal exit 0", "grok 1.0.106 (0a1b2c3d4e5f)", "printf '%s\\n' \"" + strings.ReplaceAll(grokRefusalFixture, "`", "\\`") + "\"; exit 0", "shell_route", "--version\nusage --json\n"},
		{"exit 0 with no JSON", "grok 1.0.106 (0a1b2c3d4e5f)", "exit 0", "schema_unavailable", "--version\nusage --json\n"},
		{"exit 0 with prose", "grok 1.0.106 (0a1b2c3d4e5f)", "printf 'Monthly usage: 41%%\\n'", "schema_unavailable", "--version\nusage --json\n"},
		{"other failure", "grok 1.0.106 (0a1b2c3d4e5f)", "printf 'fictional failure\\n' >&2; exit 1", "quota_unavailable", "--version\nusage --json\n"},
		{"output too large", "grok 1.0.106 (0a1b2c3d4e5f)", "head -c 70000 /dev/zero | tr '\\0' 'a'", "schema_unavailable", "--version\nusage --json\n"},
		{"another program", "agent 2026.09.18", "printf '%s\\n' '" + grokDaemonFixture + "'", "unverified_cli", "--version\n"},
		{"two version lines", "grok 1.0.106\nextra", "printf '%s\\n' '" + grokDaemonFixture + "'", "unverified_cli", "--version\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			logPath := filepath.Join(dir, "invocations.log")
			envPath := filepath.Join(dir, "environment.log")
			script := filepath.Join(dir, "grok")
			body := "#!/bin/sh\nprintf '%s\\n' \"$*\" >> '" + logPath + "'\nprintf '%s\\n' \"${GROK_SHARED_DAEMON-unset}\" >> '" + envPath + "'\ncase \"$1\" in\n  --version) printf '%s\\n' '" + tc.version + "'; exit 0 ;;\n  *) " + tc.usage + " ;;\nesac\n"
			if err := os.WriteFile(script, []byte(body), 0700); err != nil {
				t.Fatal(err)
			}
			env := []string{}
			for _, pair := range os.Environ() {
				if !strings.HasPrefix(pair, "GROK_") {
					env = append(env, pair)
				}
			}
			raw, err := accountGrokQuotaRead(context.Background(), script, env, dir)
			d, reason := accountGrokQuotaParse(raw, err)
			if reason != tc.reason || (reason == "") != (d != nil) {
				t.Fatalf("reason %q (err %v), want %q; details %+v", reason, err, tc.reason, d)
			}
			invocations, _ := os.ReadFile(logPath)
			if string(invocations) != tc.log {
				t.Fatalf("invocations %q, want %q", invocations, tc.log)
			}
			seen, _ := os.ReadFile(envPath)
			for _, line := range strings.Split(strings.TrimSpace(string(seen)), "\n") {
				if line != "unset" {
					t.Fatalf("the reader set GROK_SHARED_DAEMON=%q", line)
				}
			}
		})
	}
}

func grokAccountFixture(t *testing.T) (string, accounts.Entry, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(root, "grok")
	if err := os.WriteFile(program, []byte("fictional stand-in"), 0700); err != nil {
		t.Fatal(err)
	}
	old := accountGrokLookPath
	accountGrokLookPath = func([]string) (string, error) { return program, nil }
	t.Cleanup(func() { accountGrokLookPath = old })
	dir := filepath.Join(root, "catalog")
	var e accounts.Entry
	if err := accounts.Update(dir, func(f *accounts.File) error {
		e = accounts.NewEntry(*f, accounts.Entry{Label: "Example builder", Provider: "cursor", Mode: "externally_managed"}, "thr_example_actual", time.Now().UTC(), os.Environ())
		f.Entries = append(f.Entries, e)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return dir, e, program
}

func TestGrokQuotaReadingFillsTheAccountsRow(t *testing.T) {
	dir, e, program := grokAccountFixture(t)
	at := time.Date(2031, 3, 10, 12, 0, 0, 0, time.UTC)
	reply := grokFixture(`"period":"weekly","usedPercent":100`)
	ran := ""
	run := func(_ context.Context, provider, cli string, _ []string, _ string) ([]byte, error) {
		ran = provider + " " + cli
		return []byte(reply), nil
	}
	v, err := accountQuotaRefresh(context.Background(), dir, e.ID, nil, run, os.Environ(), func() time.Time { return at })
	if err != nil {
		t.Fatal(err)
	}
	if ran != "cursor "+program {
		t.Fatalf("ran %q", ran)
	}
	if v.State != "reported" || v.Source != accounts.GrokQuotaSource || v.Freshness != "provider_unknown" || v.RetrievedAt == nil || v.ObservedAt != nil {
		t.Fatalf("view %+v", v)
	}
	s := accounts.SummarizeQuota(v, at)
	if s.State != "reported" || len(s.Rows) != 2 || s.Rows[1].UsedPercent != nil || s.Rows[0].Name != "Grok Build · 7-day" || *s.Rows[0].UsedPercent != 100 || s.Rows[0].ResetsAt == nil {
		t.Fatalf("summary %+v", s)
	}
	f, err := accounts.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	view := accounts.Project(f, at)
	accounts.AttachQuota(&view, accounts.QuotaViews(dir, f, os.Environ(), at))
	if q := view.Cards[0].Quota; q == nil || q.State != "reported" {
		t.Fatalf("card quota %+v", view.Cards[0].Quota)
	}
	uses := accountuse.Summarize(f, accountuse.QuotaCache{Views: accounts.QuotaViews(dir, f, os.Environ(), at)}, nil, at)
	if len(uses) != 1 || len(uses[0].Windows) != 1 || uses[0].Windows[0].Projection.State != accountuse.ProjectionExhausted || !uses[0].Windows[0].Projection.BeforeReset {
		t.Fatalf("a used-up Grok Build window with a reset is not at its limit: %+v", uses)
	}

	run = func(context.Context, string, string, []string, string) ([]byte, error) { return nil, errGrokShellRoute }
	v, err = accountQuotaRefresh(context.Background(), dir, e.ID, nil, run, os.Environ(), func() time.Time { return at.Add(time.Hour) })
	if err != nil {
		t.Fatal(err)
	}
	if v.FailedRefreshReason != "shell_route" || !strings.Contains(accounts.QuotaReasonText(v.FailedRefreshReason), "shell route") {
		t.Fatalf("view after a refusal %+v", v)
	}
}

func TestGrokQuotaWithoutAReadingShowsNoNumber(t *testing.T) {
	dir, e, _ := grokAccountFixture(t)
	at := time.Date(2031, 3, 10, 12, 0, 0, 0, time.UTC)
	for _, reply := range []string{
		strings.Replace(grokDaemonFixture, `"partialFailure":null`, `"partialFailure":"meter"`, 1),
		`{"status":"ok","period":`,
		"",
	} {
		run := func(context.Context, string, string, []string, string) ([]byte, error) { return []byte(reply), nil }
		v, err := accountQuotaRefresh(context.Background(), dir, e.ID, nil, run, os.Environ(), func() time.Time { return at })
		if err != nil {
			t.Fatal(err)
		}
		if v.State == "reported" || len(accounts.SummarizeQuota(v, at).Rows) != 0 {
			t.Fatalf("%q gave a reading: %+v", reply, v)
		}
		at = at.Add(time.Minute)
	}
}

func TestGrokShellRouteIsCheckedDaily(t *testing.T) {
	at := time.Date(2031, 3, 10, 12, 0, 0, 0, time.UTC)
	if !usageDefaultStops(1, usageReadShellRoute) || usageReadCannotHeal(usageReadShellRoute) {
		t.Fatal("a refusal should stop default reads at once and still be retried")
	}
	if usageDefaultRetryDue(usageReadShellRoute, at, at.Add(23*time.Hour)) || !usageDefaultRetryDue(usageReadShellRoute, at, at.Add(24*time.Hour)) {
		t.Fatal("a refusal is checked again after a day, not before")
	}

	dir, e, program := grokAccountFixture(t)
	w := &usageWorkerFixture{t: t, dir: dir, ticks: make(chan time.Time)}
	w.clock.Store(at.UnixNano())
	run := func(context.Context, string, string, []string, string) ([]byte, error) {
		w.calls.Add(1)
		return nil, errGrokShellRoute
	}
	w.stop = startAccountUsageSchedulerWith(context.Background(), dir, false, w.now, run, w.ticks)
	t.Cleanup(w.stop)
	waitUsage(t, func() bool { p, _ := accounts.LoadUsagePolling(dir); return len(p.Entries) == 1 })
	w.advance(accountUsageDefaultJitter + time.Second)
	waitUsage(t, func() bool { _, r := usageRecords(t, dir); return len(r.Stopped) == 1 })
	_, r := usageRecords(t, dir)
	if r.Stopped[0].Reason != usageReadShellRoute || w.calls.Load() != 1 {
		t.Fatalf("stop %+v after %d reads", r.Stopped, w.calls.Load())
	}
	f, _ := accounts.Load(dir)
	view := accounts.Project(f, w.now())
	accounts.AttachQuota(&view, accounts.QuotaViews(dir, f, os.Environ(), w.now()))
	attachAccountUsageUpdating(&view, dir, os.Environ(), w.now())
	u := view.Cards[0].UsageUpdating
	if u.State != "stopped" || u.Reason != usageReadShellRoute || u.NextAt == nil || !u.NextAt.Equal(r.Stopped[0].At.Add(24*time.Hour)) || !strings.Contains(u.Text, "No usage reading on this install") {
		t.Fatalf("card %+v", u)
	}
	if got := studioUpdatesOf(u, view.Cards[0].Status, studioFixContext{provider: e.Provider}); got.State != studioUpdatesNone || got.Label != "no reading on this install" || got.Action != "" || !strings.Contains(got.Fix, "once a day") {
		t.Fatalf("studio %+v", got)
	}
	for range 12 {
		w.advance(time.Hour)
	}
	if n := w.calls.Load(); n != 1 {
		t.Fatalf("a refusal was read again within the day: %d reads", n)
	}

	later := w.now().Add(time.Minute)
	if err := os.WriteFile(program, []byte("fictional stand-in, updated"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(program, later, later); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		w.advance(accountUsageDefaultJitter + time.Second)
	}
	waitUsage(t, func() bool { return w.calls.Load() == 2 })

	for range 11 {
		w.advance(time.Hour)
	}
	if n := w.calls.Load(); n != 2 {
		t.Fatalf("read again within a day of the second refusal: %d reads", n)
	}
	for range 14 {
		w.advance(time.Hour)
	}
	waitUsage(t, func() bool { return w.calls.Load() == 3 })
}

func TestGrokMissingNamesTheProgram(t *testing.T) {
	dir, _, _ := grokAccountFixture(t)
	accountGrokLookPath = func([]string) (string, error) { return "", exec.ErrNotFound }
	at := time.Date(2031, 3, 10, 12, 0, 0, 0, time.UTC)
	f, _ := accounts.Load(dir)
	view := accounts.Project(f, at)
	attachAccountUsageUpdating(&view, dir, os.Environ(), at)
	if u := view.Cards[0].UsageUpdating; u.Reason != usageDefaultNoGrok || !strings.Contains(u.Text, "grok command was not found") {
		t.Fatalf("card %+v", u)
	}
	if accountUsageDefaultWork(dir, os.Environ(), at) {
		t.Fatal("no grok on PATH is work for a worker")
	}
}
