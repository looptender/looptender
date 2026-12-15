package main

import (
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
)

func TestStudioUpdatesOf(t *testing.T) {
	for _, c := range []struct {
		name      string
		u         *accounts.UsageUpdating
		status    accounts.Status
		canReauth bool
		state     string
		reason    string
		label     string
		action    string
	}{
		{"no record", nil, accounts.Status{}, false, "unknown", "", "", ""},
		{"reads running", &accounts.UsageUpdating{State: "enabled"}, accounts.Status{}, false, "running", "", "", ""},
		{"granted, not started", &accounts.UsageUpdating{State: "default_pending"}, accounts.Status{}, false, "starting", "", "", ""},
		{"failed read, retrying", &accounts.UsageUpdating{State: "backoff"}, accounts.Status{}, false, "retrying", "read_failed", "last read failed", ""},
		{"CLI gives no quota, retrying", &accounts.UsageUpdating{State: "backoff", Reason: "quota_unavailable"}, accounts.Status{}, false, "retrying", "quota_unavailable", "no quota from the CLI", ""},
		{"menu and panel closed", &accounts.UsageUpdating{State: "waiting"}, accounts.Status{}, false, "not_running", "scheduler_not_running", "menu and panel closed", ""},
		{"sign-in not checked", &accounts.UsageUpdating{State: "off", Reason: "not_checked"}, accounts.Status{}, false, "not_running", "not_checked", "needs a sign-in check", "check_sign_in"},
		{"sign-in check failed", &accounts.UsageUpdating{State: "off", Reason: "check_failed"}, accounts.Status{}, true, "not_running", "check_failed", "sign-in check failed", "check_sign_in"},
		{"stopped after failures", &accounts.UsageUpdating{State: "stopped", Reason: "timeout"}, accounts.Status{}, false, "not_running", "timeout", "stopped after failed reads", "keep_usage_updated"},
		{"paused, program gone", &accounts.UsageUpdating{State: "paused", Reason: "program_missing"}, accounts.Status{State: "signed_in"}, false, "not_running", "program_missing", "program missing", ""},
		{"paused, sign-in check needed", &accounts.UsageUpdating{State: "paused", Reason: "not_checked"}, accounts.Status{}, true, "not_running", "not_checked", "needs a sign-in check", "check_sign_in"},
		{"paused, selection changed", &accounts.UsageUpdating{State: "paused"}, accounts.Status{}, false, "not_running", "selection_changed", "selection changed", "keep_usage_updated"},
		{"needs review", &accounts.UsageUpdating{State: "off", Reason: "needs_review"}, accounts.Status{State: "needs_review", Action: "review_selection"}, false, "not_running", "needs_review", "review needed", "review_selection"},
		{"not signed in, sign-in available", &accounts.UsageUpdating{State: "off", Reason: "not_signed_in"}, accounts.Status{}, true, "not_running", "not_signed_in", "not signed in", "reauth"},
		{"not signed in, no isolated sign-in", &accounts.UsageUpdating{State: "off", Reason: "not_signed_in"}, accounts.Status{}, false, "not_running", "not_signed_in", "not signed in", ""},
		{"turned off by a person", &accounts.UsageUpdating{State: "off", Reason: "account_off"}, accounts.Status{}, false, "off", "account_off", "turned off", "keep_usage_updated"},
		{"no reader", &accounts.UsageUpdating{State: "off", Reason: "no_usage_reader"}, accounts.Status{}, false, "none", "no_usage_reader", "no usage reading", ""},
		{"settings unreadable", &accounts.UsageUpdating{State: "unavailable"}, accounts.Status{}, false, "not_running", "settings_unavailable", "settings unavailable", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := studioUpdatesOf(c.u, c.status, studioFixContext{canReauth: c.canReauth})
			if got.State != c.state || got.Reason != c.reason || got.Label != c.label || got.Action != c.action {
				t.Fatalf("got %+v", got)
			}
		})
	}
}

func TestStudioReadingStale(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	at := func(d time.Duration) *time.Time { v := now.Add(-d); return &v }
	running := studioAccountUpdates{State: studioUpdatesRunning}
	stopped := studioAccountUpdates{State: studioUpdatesNotRunning}
	for _, c := range []struct {
		name     string
		observed *time.Time
		updates  studioAccountUpdates
		want     bool
	}{
		{"no reading", nil, stopped, false},
		{"recent, updating", at(5 * time.Minute), running, false},
		{"at the threshold, updating", at(studioReadingStaleAfter), running, false},
		{"past the threshold, updating", at(studioReadingStaleAfter + time.Second), running, true},
		{"recent, not updating", at(time.Minute), stopped, true},
		{"recent, updates off", at(time.Minute), studioAccountUpdates{State: studioUpdatesOff}, true},
		{"recent, update state unknown", at(time.Minute), studioAccountUpdates{State: studioUpdatesUnknown}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := studioReadingStale(c.observed, c.updates, now); got != c.want {
				t.Fatalf("stale = %v, want %v", got, c.want)
			}
		})
	}
}

func TestStudioAccountsOfMarksStaleReadings(t *testing.T) {
	now := time.Date(2026, 12, 7, 9, 0, 0, 0, time.UTC)
	read := now.Add(-time.Hour)
	recent := now.Add(-5 * time.Minute)
	uses := []accountuse.AccountUse{
		{Handle: "a1", Label: "claude-a", Provider: "claude-code", QuotaState: "reported", ReadAt: &read, Entries: []accountuse.AccountRef{{Handle: "a1"}},
			Windows: []accountuse.WindowUse{{Name: "week", Kind: "weekly", UsedPercent: 100}}},
		{Handle: "a2", Label: "codex-b", Provider: "codex", QuotaState: "reported", ReadAt: &recent, Entries: []accountuse.AccountRef{{Handle: "a2"}},
			Windows: []accountuse.WindowUse{{Name: "5h", Kind: "five_hour", UsedPercent: 40}}},
	}
	updating := map[string]dockAccountUpdating{
		"a1": {updating: &accounts.UsageUpdating{State: "paused", Reason: "program_missing"}, status: accounts.Status{State: "signed_in"}},
		"a2": {updating: &accounts.UsageUpdating{State: "enabled"}},
	}
	got := studioAccountsOf(uses, nil, false, nil, nil, updating, dockClaudeLauncher{}, now, nil, nil)
	if len(got.Items) != 2 {
		t.Fatalf("items = %+v", got.Items)
	}
	a, b := got.Items[0], got.Items[1]
	if !a.Stale || a.Updates.State != "not_running" || a.Updates.Label != "program missing" {
		t.Fatalf("frozen reading = %+v", a)
	}
	if b.Stale || b.Updates.State != "running" {
		t.Fatalf("current reading = %+v", b)
	}
}

func TestStudioKeepUpdatedOnlyForAStopThatCanHeal(t *testing.T) {
	fc := studioFixContext{provider: "claude-code", launcherVersion: "2.1.341", launcherSupported: true}
	for _, c := range []struct {
		reason, action, fix string
	}{
		{"quota_failed", studioActionAccountKeepUpdated, ""},
		{"timeout", studioActionAccountKeepUpdated, ""},
		{"unverified_cli", "", "Select a supported program"},
		{"isolation_unavailable", "", "did not confirm an isolated session"},
		{"api_key", "", "not a subscription"},
		{"no_account", "", "not a subscription"},
		{"account_type", "", "not a subscription"},
		{"unsupported", "", "a looptender that reads it"},
		{"unsupported_provider", "", "a looptender that reads it"},
		{"schema_unavailable", studioActionAccountKeepUpdated, ""},
		{"output_limit", "", "a looptender that reads it"},
		{"unknown_bucket", "", "a looptender that reads it"},
		{"unknown_windows", "", "a looptender that reads it"},
	} {
		got := studioUpdatesOf(&accounts.UsageUpdating{State: "stopped", Reason: c.reason}, accounts.Status{}, fc)
		if got.Action != c.action || (c.fix == "" && got.Fix != "") || !strings.Contains(got.Fix, c.fix) {
			t.Errorf("%s: %+v", c.reason, got)
		}
		if usageReadCannotHeal(c.reason) == (c.action == studioActionAccountKeepUpdated) {
			t.Errorf("%s: table disagrees with usageReadCannotHeal", c.reason)
		}
	}
}

func TestStudioFixForMissingProgram(t *testing.T) {
	paused := &accounts.UsageUpdating{State: "paused", Reason: "program_missing"}
	for _, c := range []struct {
		name   string
		fc     studioFixContext
		action string
		fix    string
	}{
		{"supported launcher", studioFixContext{provider: "claude-code", launcherVersion: "2.1.341", launcherSupported: true}, "use_current_program", ""},
		{"launcher on an older build", studioFixContext{provider: "claude-code", launcherVersion: "2.1.300"}, "", "2.1.300"},
		{"launcher on an unsigned build", studioFixContext{provider: "claude-code", launcherVersion: "2.1.341", launcherUnsigned: true}, "", "code signature"},
		{"launcher signature not checked yet", studioFixContext{provider: "claude-code", launcherVersion: "2.1.341", launcherUnchecked: true}, "", "once that check finishes"},
		{"no launcher", studioFixContext{provider: "claude-code"}, "", "~/.local/bin/claude"},
		{"another provider", studioFixContext{provider: "codex"}, "", "accounts update --cli"},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := studioUpdatesOf(paused, accounts.Status{}, c.fc)
			if got.Action != c.action || (c.fix == "" && got.Fix != "") || !strings.Contains(got.Fix, c.fix) {
				t.Fatalf("got %+v", got)
			}
		})
	}
	lapsed := studioUpdatesOf(&accounts.UsageUpdating{State: "backoff", Reason: "quota_unavailable"}, accounts.Status{}, studioFixContext{provider: "claude-code"})
	if lapsed.Action != "" || !strings.Contains(lapsed.Fix, "session lapsed") {
		t.Fatalf("lapsed = %+v", lapsed)
	}
	signedOut := studioUpdatesOf(&accounts.UsageUpdating{State: "off", Reason: "not_signed_in"}, accounts.Status{}, studioFixContext{provider: "claude-code"})
	if signedOut.Action != "" || !strings.Contains(signedOut.Fix, "claude auth login") {
		t.Fatalf("signed out = %+v", signedOut)
	}
}
