package main

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/hostcheck"
	"github.com/looptender/looptender/internal/schedule"
	"github.com/looptender/looptender/internal/telegram"
)

var readerRelative = regexp.MustCompile(`(?i)\bthis (device|computer|machine)\b`)

func TestSentencesAPhoneCanShowAreTrueThere(t *testing.T) {
	now := time.Date(2030, 3, 4, 12, 0, 0, 0, time.UTC)
	gone := hostcheck.Session{Keychain: hostcheck.Unavailable, DNS: hostcheck.Unavailable, Console: hostcheck.Unavailable}
	busy := hostStatus{Session: gone, Load: hostcheck.Load{Level: hostcheck.LoadHigh, Load1: 40, Cores: 18, PerCore: 2.2, MemoryFreePercent: 50}}
	over := hostStatus{Session: gone, Load: hostcheck.Load{Level: hostcheck.LoadOverloaded, Load1: 150, Cores: 18, PerCore: 8.3, MemoryFreePercent: 4}}
	docs := map[string]any{
		"busy host":       buildStudioHostNotice(&busy, nil, nil, now),
		"overloaded host": buildStudioHostNotice(&over, nil, nil, now),
		"host notices":    hostNotices(&over, now),
		"never ran":       scheduleExecutorOf(&schedule.File{}, now),
		"updates":         studioUpdatesLabel,
		"account reasons": studioUpdatesOf(&accounts.UsageUpdating{State: "off", Reason: usageDefaultNoGrok}, accounts.Status{State: accounts.StatusSignedIn}, studioFixContext{}),
		"unknown account": studioUnknownReasonTexts(),
		"spend":           decide.GateMeteredTurn(decide.MeteredPolicy{LoopDailyCeilingUSD: 1, Routes: map[string]float64{"example": 1}}, "example", decide.SpendDay{ClockBehind: true, Latest: now}),
		"unknown load":    decide.Admit("", decide.LoadReading{}),
		"admission off":   decide.Admit(decide.DeferAtOff, decide.LoadReading{}),
	}
	for _, state := range []string{telegram.NoticesUnreachable, telegram.NoticesUnknown} {
		text, fix := telegramNoticesText(telegram.NoticeState{State: state, Since: now})
		docs["telegram "+state] = text + fix
	}
	for name, doc := range docs {
		b, err := json.Marshal(doc)
		if err != nil || len(b) < 20 {
			t.Fatalf("%s: %s %v", name, b, err)
		}
		if m := readerRelative.Find(b); m != nil {
			t.Errorf("%s says %q: %s", name, m, b)
		}
	}
}

func TestRemoteStudioDocumentsDoNotSayThisDevice(t *testing.T) {
	nameDevice(t, "example-laptop")
	h := newRemoteHarness(t)
	h.pairAndSignIn()
	for _, path := range []string{"/api/v2/settings", "/api/v2/schedules", "/api/v2/routes"} {
		rec := h.do(http.MethodGet, path, nil, nil)
		if rec.Code != http.StatusOK {
			t.Fatalf("%s = %d", path, rec.Code)
		}
		if m := readerRelative.FindString(rec.Body.String()); m != "" || strings.Contains(rec.Body.String(), "example-laptop") {
			t.Errorf("%s says %q or names the device: %s", path, m, rec.Body)
		}
	}
	snap, err := h.rs.studio.snapshot(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if m := readerRelative.Find(snap); m != nil || strings.Contains(string(snap), "example-laptop") {
		t.Errorf("the snapshot says %q or names the device: %s", m, snap)
	}
}

func studioUnknownReasonTexts() [2]string {
	return studioUnknownReasons[accountuse.ReasonBBSettingsUnverified]
}
