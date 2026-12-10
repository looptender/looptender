package main

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestUsageReadThatWorksClearsTheStop(t *testing.T) {
	at := time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)
	now := func() time.Time { return at }
	unread := `not a reply the reader understands`
	for _, c := range []struct {
		name, stopReason, reply string
		cleared                 bool
	}{
		{"a read that works clears a stop waiting cannot change", "unknown_bucket", quotaResponse, true},
		{"a read that works clears a stop that retries", "timeout", quotaResponse, true},
		{"a read that works clears a schema stop", "schema_unavailable", quotaResponse, true},
		{"a failed read keeps the stop", "unknown_bucket", unread, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir, e := signedInFixture(t, "codex")
			s, err := accountQuotaCapture(dir, e.ID, os.Environ())
			if err != nil {
				t.Fatal(err)
			}
			if err := grantAccountUsageDefault(dir, s, at.Add(-time.Hour)); err != nil {
				t.Fatal(err)
			}
			p, _ := usageRecords(t, dir)
			grant := p.Entries[0].Grant
			if err := accounts.UpdateUsageRefresh(dir, func(f *accounts.UsageRefresh) error {
				f.Stopped = append(f.Stopped, accounts.UsageStopped{ID: e.ID, Grant: grant, Reason: c.stopReason, At: at.Add(-time.Minute)})
				return nil
			}); err != nil {
				t.Fatal(err)
			}
			if v, err := accountQuotaRefresh(context.Background(), dir, e.ID, &s, func(context.Context, string, string, []string, string) ([]byte, error) {
				return []byte(c.reply), nil
			}, os.Environ(), now); err != nil || accountUsageReadWorked(v, nil) != c.cleared {
				t.Fatalf("read %+v %v", v, err)
			}
			_, r := usageRecords(t, dir)
			if _, stopped := r.StoppedFor(e.ID, grant); stopped == c.cleared {
				t.Fatalf("stopped %v, want cleared %v: %+v", stopped, c.cleared, r.Stopped)
			}
			f, _ := accounts.Load(dir)
			view := accounts.Project(f, at)
			accounts.AttachQuota(&view, accounts.QuotaViews(dir, f, os.Environ(), at))
			attachAccountUsageUpdating(&view, dir, os.Environ(), at)
			if u := view.Cards[0].UsageUpdating; (u.State == "stopped") == c.cleared {
				t.Fatalf("card %+v", u)
			}
			calls := 0
			accountUsagePollDue(context.Background(), dir, os.Environ(), now, func(context.Context, string, string, []string, string) ([]byte, error) {
				calls++
				return []byte(quotaResponse), nil
			})
			want := 0
			if c.cleared {
				want = 1
			}
			if calls != want {
				t.Fatalf("default reads after the read: %d, want %d", calls, want)
			}
		})
	}
}

func TestUsageStoppedTextIsPlain(t *testing.T) {
	for _, reason := range []string{"unknown_bucket", "schema_unavailable", "timeout", "unverified_cli"} {
		text := usageStoppedText(accounts.UsageStopped{Reason: reason})
		if strings.Contains(text, reason) || strings.Contains(text, "(") || !strings.HasSuffix(text, ".") {
			t.Errorf("%s: %q", reason, text)
		}
		if want := usageReadCannotHeal(reason); strings.Contains(text, "Waiting will not change this.") != want {
			t.Errorf("%s: cannot heal %v, text %q", reason, want, text)
		}
	}
}

func TestStudioUpdatesTextEndsAsASentence(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"", ""},
		{"Keep usage updated: off", "Keep usage updated: off."},
		{"Usage updates stopped after failed reads.", "Usage updates stopped after failed reads."},
		{"Is it running? ", "Is it running?"},
	} {
		if got := studioUpdatesOf(&accounts.UsageUpdating{State: "off", Text: c.in}, accounts.Status{}, studioFixContext{}).Text; got != c.want {
			t.Errorf("%q: got %q, want %q", c.in, got, c.want)
		}
	}
	got := studioUpdatesOf(&accounts.UsageUpdating{State: "stopped", Reason: "unknown_bucket", Text: usageStoppedText(accounts.UsageStopped{Reason: "unknown_bucket"})}, accounts.Status{}, studioFixContext{})
	note := got.Text + " " + got.Fix
	if strings.Contains(note, "(") || strings.Contains(note, "unknown_bucket") || strings.Contains(note, "here This") || strings.Contains(note, "update looptender instead") {
		t.Fatalf("note %q", note)
	}
}
