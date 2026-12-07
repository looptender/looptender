package schedule

import (
	"testing"
	"time"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Skipf("time zone %s not available: %v", name, err)
	}
	return loc
}

func utc(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		panic(err)
	}
	return t
}

func TestParseCronRefusesWhatItDoesNotSupport(t *testing.T) {
	for _, expr := range []string{
		"", "* * * *", "* * * * * *", "@daily", "60 * * * *", "* 24 * * *",
		"* * 0 * *", "* * * 13 *", "* * * * 8", "5-1 * * * *", "*/0 * * * *",
		"a * * * *", "* * * JAN *", "1,,2 * * * *",
	} {
		if _, err := ParseCron(expr); err == nil {
			t.Errorf("ParseCron(%q) was accepted", expr)
		}
	}
}

func TestCronNext(t *testing.T) {
	cases := []struct {
		name, expr, zone, after, want string
	}{
		{"weekday morning, winter offset", "0 9 * * 1-5", "Europe/Berlin", "2026-12-11T09:00:00Z", "2026-12-14T08:00:00Z"},
		{"strictly after", "0 9 * * *", "UTC", "2026-12-07T09:00:00Z", "2026-12-08T09:00:00Z"},
		{"steps", "*/20 * * * *", "UTC", "2026-12-07T09:41:30Z", "2026-12-07T10:00:00Z"},
		{"value with step runs to the maximum", "50/5 * * * *", "UTC", "2026-12-07T09:51:00Z", "2026-12-07T09:55:00Z"},
		{"7 is Sunday", "0 12 * * 7", "UTC", "2026-12-07T00:00:00Z", "2026-12-13T12:00:00Z"},
		{"either restricted day field matches (13th)", "0 0 13 * 5", "UTC", "2026-12-12T01:00:00Z", "2026-12-13T00:00:00Z"},
		{"either restricted day field matches (Friday)", "0 0 13 * 5", "UTC", "2026-12-13T01:00:00Z", "2026-12-18T00:00:00Z"},
		{"star day of week means day of month only", "0 0 13 * *", "UTC", "2026-12-13T01:00:00Z", "2027-01-13T00:00:00Z"},
		{"29 February", "0 0 29 2 *", "UTC", "2026-12-07T00:00:00Z", "2028-02-29T00:00:00Z"},
		{"half-hour zone", "0 9 * * *", "Asia/Kolkata", "2026-12-07T00:00:00Z", "2026-12-07T03:30:00Z"},
		// 02:30 does not exist in New York on 8 March 2026: no fire that day.
		{"daylight-saving gap is not fired", "30 2 * * *", "America/New_York", "2026-03-07T12:00:00Z", "2026-03-09T06:30:00Z"},
		// 01:30 occurs twice on 1 November 2026: fire at the first only.
		{"repeated hour fires first instant", "30 1 * * *", "America/New_York", "2026-10-31T12:00:00Z", "2026-11-01T05:30:00Z"},
		{"repeated hour does not fire again", "30 1 * * *", "America/New_York", "2026-11-01T05:30:00Z", "2026-11-02T06:30:00Z"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := ParseCron(tc.expr)
			if err != nil {
				t.Fatal(err)
			}
			got, ok := c.Next(utc(tc.after), zone(t, tc.zone))
			if !ok || !got.Equal(utc(tc.want)) {
				t.Fatalf("Next = %v %v, want %s", got.UTC(), ok, tc.want)
			}
		})
	}
}

func TestCronThatNeverFires(t *testing.T) {
	c, err := ParseCron("0 0 31 2 *")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := c.Next(utc("2026-12-07T00:00:00Z"), time.UTC); ok {
		t.Fatal("31 February fired")
	}
	if err := (Trigger{Kind: KindCron, Cron: "0 0 31 2 *", Timezone: "UTC"}).Validate(utc("2026-12-07T00:00:00Z")); err == nil {
		t.Fatal("a schedule that never fires was accepted")
	}
}

func TestTriggerValidation(t *testing.T) {
	now := utc("2026-12-07T10:00:00Z")
	bad := []Trigger{
		{Kind: KindCron, Cron: "*/5 * * * *", Timezone: "UTC"},            // too often
		{Kind: KindCron, Cron: "0,10 9 * * *", Timezone: "Europe/Berlin"}, // two fires 10 minutes apart
		{Kind: KindCron, Cron: "0 9 * * *"},                               // no zone
		{Kind: KindCron, Cron: "0 9 * * *", Timezone: "Local"},
		{Kind: KindCron, Cron: "0 9 * * *", Timezone: "EST"},
		{Kind: KindCron, Cron: "0 9 * * *", Timezone: "Mars/Olympus"},
		{Kind: KindEvery, Every: "10m", Anchor: now},
		{Kind: KindEvery, Every: "90s", Anchor: now},
		{Kind: KindEvery, Every: "1h"}, // no anchor
		{Kind: KindEvery, Every: "1h", Anchor: now, Timezone: "UTC"},
		{Kind: "sometimes"},
	}
	for _, tr := range bad {
		if err := tr.Validate(now); err == nil {
			t.Errorf("%+v was accepted", tr)
		}
	}
	good := []Trigger{
		{Kind: KindCron, Cron: "*/15 * * * *", Timezone: "UTC"},
		{Kind: KindCron, Cron: "0 9 * * 1-5", Timezone: "Europe/Berlin"},
		{Kind: KindEvery, Every: "15m", Anchor: now},
		{Kind: KindEvery, Every: "6h", Anchor: now},
	}
	for _, tr := range good {
		if err := tr.Validate(now); err != nil {
			t.Errorf("%+v: %v", tr, err)
		}
	}
}

func TestIntervalFiresAreAnchoredInAbsoluteTime(t *testing.T) {
	anchor := utc("2026-12-07T10:07:00Z")
	tr := Trigger{Kind: KindEvery, Every: "6h", Anchor: anchor}
	got, err := tr.NextFires(utc("2026-12-07T09:00:00Z"), 3)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"2026-12-07T10:07:00Z", "2026-12-07T16:07:00Z", "2026-12-07T22:07:00Z"}
	for i, w := range want {
		if !got[i].Equal(utc(w)) {
			t.Fatalf("fire %d = %s, want %s", i, got[i], w)
		}
	}
	// Exactly at a fire, the next is the one after.
	got, _ = tr.NextFires(utc("2026-12-07T16:07:00Z"), 1)
	if !got[0].Equal(utc("2026-12-07T22:07:00Z")) {
		t.Fatalf("next after a fire = %s", got[0])
	}
}
