package telegram

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestControlCallbackCodec(t *testing.T) {
	const validID = "loop_0123456789abcdef0123456789abcdef"
	const validPrefix = "0123456789abcdef"

	cases := []struct {
		name    string
		in      ControlCallback
		want    string
		wantErr bool
	}{
		{
			name: "pause_with_digest_prefix",
			in:   ControlCallback{Action: ActionPause, RegistrationID: validID, ExpectPrefix: validPrefix},
			want: "p:" + validID + ":" + validPrefix,
		},
		{
			name: "stop_without_digest_prefix",
			in:   ControlCallback{Action: ActionStop, RegistrationID: validID},
			want: "s:" + validID,
		},
		{
			name:    "unsupported_resume_rejected",
			in:      ControlCallback{Action: "resume", RegistrationID: validID, ExpectPrefix: validPrefix},
			wantErr: true,
		},
		{
			name:    "invalid_registration_id",
			in:      ControlCallback{Action: ActionPause, RegistrationID: "loop_short"},
			wantErr: true,
		},
		{
			name:    "uppercase_id_rejected",
			in:      ControlCallback{Action: ActionPause, RegistrationID: "loop_0123456789ABCDEF0123456789abcdef"},
			wantErr: true,
		},
		{
			name:    "bad_digest_prefix_length",
			in:      ControlCallback{Action: ActionPause, RegistrationID: validID, ExpectPrefix: "01234567"},
			wantErr: true,
		},
		{
			name:    "non_hex_digest_prefix",
			in:      ControlCallback{Action: ActionPause, RegistrationID: validID, ExpectPrefix: "0123456789abcdeg"},
			wantErr: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := EncodeControlCallback(tc.in)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("expected error, got %q", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if len(got) > MaxCallbackDataBytes {
				t.Fatalf("callback payload exceeds %d bytes: %d", MaxCallbackDataBytes, len(got))
			}
			decoded, ok := DecodeControlCallback(got)
			if !ok || decoded != tc.in {
				t.Fatalf("round-trip decode got (%+v, %t), want (%+v, true)", decoded, ok, tc.in)
			}
		})
	}

	for _, bad := range []string{
		"",
		"x:" + validID,
		"p:" + validID + ":bad",
		"p:" + validID + ":" + validPrefix + ":extra",
		strings.Repeat("a", MaxCallbackDataBytes+1),
	} {
		if _, ok := DecodeControlCallback(bad); ok {
			t.Fatalf("expected DecodeControlCallback(%q) to fail", bad)
		}
	}
}

func TestParseCommand(t *testing.T) {
	cases := []struct {
		text    string
		bot     string
		wantCmd string
		wantArg string
		wantOK  bool
	}{
		{"/status", "example_bot", "status", "", true},
		{"  /STATUS@Example_Bot  extra arg ", "example_bot", "status", "extra arg", true},
		{"/help", "example_bot", "help", "", true},
		{"/status@other_bot", "example_bot", "", "", false},
		{"/status@example_bot", "", "", "", false},
		{"status", "example_bot", "", "", false},
		{"/", "example_bot", "", "", false},
		{"/bad-cmd", "example_bot", "", "", false},
	}
	for _, tc := range cases {
		cmd, arg, ok := ParseCommand(tc.text, tc.bot)
		if ok != tc.wantOK || cmd != tc.wantCmd || arg != tc.wantArg {
			t.Fatalf("ParseCommand(%q, %q) = (%q, %q, %t), want (%q, %q, %t)",
				tc.text, tc.bot, cmd, arg, ok, tc.wantCmd, tc.wantArg, tc.wantOK)
		}
	}
}

func TestAuthorizeCallbackAtAndStaleness(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	rec := PairingRecord{
		SchemaVersion:    PairingSchemaVersion,
		Mode:             ModeAlerts,
		BotID:            100001,
		BotUsername:      "example_looptender_bot",
		AllowedUserID:    7001,
		AllowedChatID:    7001,
		LastUpdateOffset: 50,
		PairedAt:         now.Add(-time.Hour),
		UpdatedAt:        now.Add(-time.Hour),
	}
	fresh := Update{
		UpdateID: 51,
		CallbackQuery: &CallbackQuery{
			ID:      "cb_fresh",
			From:    User{ID: 7001, IsBot: false},
			Message: &Message{MessageID: 10, Date: now.Add(-2 * time.Minute).Unix(), Chat: Chat{ID: 7001, Type: "private"}},
			Data:    "p:loop_0123456789abcdef0123456789abcdef",
		},
	}
	if !AuthorizeCallbackAt(rec, fresh, now, DefaultStalenessWindow) {
		t.Fatal("expected fresh owner callback to be authorized")
	}
	if CallbackStale(fresh, now, DefaultStalenessWindow) {
		t.Fatal("expected fresh callback not to be stale")
	}

	stale := fresh
	stale.CallbackQuery = &CallbackQuery{
		ID:      "cb_stale",
		From:    User{ID: 7001, IsBot: false},
		Message: &Message{MessageID: 10, Date: now.Add(-15 * time.Minute).Unix(), Chat: Chat{ID: 7001, Type: "private"}},
		Data:    fresh.CallbackQuery.Data,
	}
	if !AuthorizeCallback(rec, stale) {
		t.Fatal("expected stale owner callback to still pass identity check")
	}
	if !CallbackStale(stale, now, DefaultStalenessWindow) {
		t.Fatal("expected 15m old callback to be marked stale")
	}
	if AuthorizeCallbackAt(rec, stale, now, DefaultStalenessWindow) {
		t.Fatal("expected stale callback to be rejected by AuthorizeCallbackAt")
	}

	stranger := fresh
	stranger.CallbackQuery = &CallbackQuery{
		ID:      "cb_stranger",
		From:    User{ID: 9999, IsBot: false},
		Message: fresh.CallbackQuery.Message,
		Data:    fresh.CallbackQuery.Data,
	}
	if AuthorizeCallbackAt(rec, stranger, now, DefaultStalenessWindow) {
		t.Fatal("stranger callback must be rejected")
	}
}

func TestFormatStatusMessage(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	emptyText, emptyMarkup := FormatStatusMessage("example-host", nil, now)
	if !strings.Contains(emptyText, "No registered loops") || emptyMarkup != nil {
		t.Fatalf("empty status: text=%q markup=%+v", emptyText, emptyMarkup)
	}

	const idA = "loop_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	const idB = "loop_bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	text, markup := FormatStatusMessage("example-host", []LoopStatusItem{
		{
			RegistrationID: idA,
			Loop:           "alpha-loop\x00",
			Outcome:        "available",
			ControlState:   "enabled",
			Freshness:      "fresh",
			LastAction:     "wake",
			LastOutcome:    "sent",
			ExpectPrefix:   "0123456789abcdef",
			CanPause:       true,
			CanStop:        true,
		},
		{
			RegistrationID: idB,
			Loop:           "stopped-loop",
			Outcome:        "available",
			ControlState:   "stopped",
			Stop:           true,
			ExpectPrefix:   "fedcba9876543210",
			CanPause:       false,
			CanStop:        false,
		},
	}, now)
	if strings.Contains(text, "\x00") {
		t.Fatalf("status leaked control byte: %q", text)
	}
	if utf8.RuneCountInString(text) > MaxMessageRunes {
		t.Fatalf("status exceeded Telegram message limit")
	}
	if !strings.Contains(text, "alpha-loop: enabled") || !strings.Contains(text, "holds: stop") {
		t.Fatalf("unexpected status text:\n%s", text)
	}
	if markup != nil {
		t.Fatalf("a card with two loops carries action buttons: %+v", markup)
	}
	_, markup = FormatStatusMessage("example-host", []LoopStatusItem{{
		RegistrationID: idA,
		Loop:           "alpha-loop",
		ControlState:   "paused",
		ExpectPrefix:   "0123456789abcdef",
		CanPause:       true,
		CanStop:        true,
		CanResume:      true,
	}}, now)
	if got := keyboardLabels(markup); fmt.Sprint(got) != "[[Pause Resume…] [Stop]]" {
		t.Fatalf("one loop's keyboard = %v", got)
	}
	for i, want := range [][]string{{ActionPause, ActionPrepareResume}, {ActionStop}} {
		for j, action := range want {
			cb, ok := DecodeControlCallback(markup.InlineKeyboard[i][j].CallbackData)
			if !ok || cb.Action != action || cb.RegistrationID != idA || cb.ExpectPrefix != "0123456789abcdef" {
				t.Fatalf("button %d,%d callback = %+v (%t)", i, j, cb, ok)
			}
		}
	}
}

func keyboardLabels(markup *InlineKeyboardMarkup) [][]string {
	if markup == nil {
		return nil
	}
	var out [][]string
	for _, row := range markup.InlineKeyboard {
		var labels []string
		for _, b := range row {
			labels = append(labels, b.Text)
		}
		out = append(out, labels)
	}
	return out
}

func TestLoopActionRowsKeepStopOnItsOwnRow(t *testing.T) {
	const id = "loop_aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	cases := []struct {
		item LoopStatusItem
		want string
	}{
		{LoopStatusItem{RegistrationID: id, CanPause: true, CanStop: true}, "[[Pause] [Stop]]"},
		{LoopStatusItem{RegistrationID: id, CanStop: true, CanResume: true}, "[[Resume…] [Stop]]"},
		{LoopStatusItem{RegistrationID: id, CanResume: true}, "[[Resume…]]"},
		{LoopStatusItem{RegistrationID: id}, "[]"},
		{LoopStatusItem{RegistrationID: "loop_bad", CanPause: true, CanStop: true}, "[]"},
	}
	for _, c := range cases {
		if got := fmt.Sprint(keyboardLabels(&InlineKeyboardMarkup{InlineKeyboard: LoopActionRows(c.item)})); got != c.want {
			t.Errorf("%+v: rows = %s, want %s", c.item, got, c.want)
		}
	}
}

func TestButtonRowsHoldAtMostThree(t *testing.T) {
	for n, want := range map[int]string{0: "[]", 1: "[[1]]", 3: "[[1 2 3]]", 4: "[[1 2 3] [4]]", 7: "[[1 2 3] [4 5 6] [7]]"} {
		var buttons []InlineKeyboardButton
		for i := 1; i <= n; i++ {
			buttons = append(buttons, InlineKeyboardButton{Text: fmt.Sprint(i)})
		}
		if got := fmt.Sprint(keyboardLabels(&InlineKeyboardMarkup{InlineKeyboard: ButtonRows(buttons)})); got != want {
			t.Errorf("%d buttons: rows = %s, want %s", n, got, want)
		}
	}
}

func TestHelpIsOneShortLinePerCommand(t *testing.T) {
	lines := strings.Split(FormatHelpMessage(""), "\n")
	if lines[0] != "looptender commands (mode: alerts)" {
		t.Fatalf("first line = %q", lines[0])
	}
	var commands []string
	for _, line := range lines[1:] {
		if utf8.RuneCountInString(line) > 40 || !strings.HasPrefix(line, "/") {
			t.Fatalf("help line is not one short command line: %q", line)
		}
		commands = append(commands, strings.SplitN(line, ":", 2)[0])
	}
	if !strings.Contains(FormatHelpMessage(""), "\n/afk: away 12h; /afk --24h, /afk quiet\n") {
		t.Fatalf("help does not name the length = %q", lines)
	}
	if fmt.Sprint(commands) != "[/status /afk /back /resume /help]" {
		t.Fatalf("help commands = %v", commands)
	}
}

func TestResumeCallbackCodecAndReviewFormat(t *testing.T) {
	const regID = "loop_0123456789abcdef0123456789abcdef"
	const ticketID = "resume_fedcba9876543210fedcba9876543210"
	const prefix = "abcdef0123456789"

	prData, err := EncodeControlCallback(ControlCallback{
		Action:         ActionPrepareResume,
		RegistrationID: regID,
		ExpectPrefix:   prefix,
	})
	if err != nil {
		t.Fatalf("encode prepare_resume: %v", err)
	}
	if len(prData) > MaxCallbackDataBytes {
		t.Fatalf("prepare_resume exceeded 64 bytes: %d", len(prData))
	}
	gotPR, ok := DecodeControlCallback(prData)
	if !ok || gotPR.Action != ActionPrepareResume || gotPR.RegistrationID != regID || gotPR.ExpectPrefix != prefix {
		t.Fatalf("decode prepare_resume: got %+v (%v)", gotPR, ok)
	}

	rData, err := EncodeControlCallback(ControlCallback{
		Action:         ActionResume,
		RegistrationID: regID,
		TicketID:       ticketID,
	})
	if err != nil {
		t.Fatalf("encode resume: %v", err)
	}
	if len(rData) != 47 || len(rData) > MaxCallbackDataBytes {
		t.Fatalf("resume payload length = %d, want 47", len(rData))
	}
	gotR, ok := DecodeControlCallback(rData)
	if !ok || gotR.Action != ActionResume || gotR.RegistrationID != regID || gotR.TicketID != ticketID {
		t.Fatalf("decode resume: got %+v (%v)", gotR, ok)
	}

	invalid := []string{
		"r:",
		"r:short:short",
		"r:AAAAAAAAAAAAAAAAAAAAAA:BBBBBBBBBBBBBBBBBBBBBB:extra",
		"r:!!!!!!!!!!!!!!!!!!!!!!:!!!!!!!!!!!!!!!!!!!!!!",
		"r:AAAAAAAAAAAAAAAAAAAAAB:AAAAAAAAAAAAAAAAAAAAAA",
	}
	for _, raw := range invalid {
		if _, ok := DecodeControlCallback(raw); ok {
			t.Errorf("expected invalid payload %q to be rejected", raw)
		}
	}
	if _, err := EncodeControlCallback(ControlCallback{Action: ActionResume, RegistrationID: regID, TicketID: "bad"}); err == nil {
		t.Fatal("expected bad ticket id to be rejected")
	}
	if _, err := EncodeControlCallback(ControlCallback{Action: ActionResume, RegistrationID: regID, TicketID: ticketID, ExpectPrefix: prefix}); err == nil {
		t.Fatal("expected ExpectPrefix on ActionResume to be rejected")
	}
	if _, err := EncodeControlCallback(ControlCallback{Action: ActionPause, RegistrationID: regID, TicketID: ticketID}); err == nil {
		t.Fatal("expected TicketID on ActionPause to be rejected")
	}

	exp := time.Date(2026, 11, 20, 12, 5, 0, 0, time.UTC)
	text, markup, err := FormatResumeReviewMessage(ResumeReview{
		Device:         "example-host",
		Loop:           "alpha-loop",
		RegistrationID: regID,
		TicketID:       ticketID,
		ExpiresAt:      exp,
		ControlState:   "paused",
		Paused:         true,
		AwaitingUser:   true,
		Freshness:      "fresh",
		LastAction:     "hold",
		LastOutcome:    "ok",
		SetBy:          map[string]string{"paused": HoldSetterPerson, "awaiting-user": HoldSetterAgent},
		HasNote:        true,
	})
	if err != nil {
		t.Fatalf("FormatResumeReviewMessage: %v", err)
	}
	for _, want := range []string{"resume review — alpha-loop", "- paused, set by a person", "- waiting for a person, set by the loop's own agent", "see it on your computer", "2026-11-20T12:05:00Z", "Loop-wide limits are unchanged"} {
		if !strings.Contains(text, want) {
			t.Errorf("review message missing %q:\n%s", want, text)
		}
	}
	if markup == nil || len(markup.InlineKeyboard) != 1 || len(markup.InlineKeyboard[0]) != 1 {
		t.Fatalf("expected 1 Confirm resume button, got %+v", markup)
	}
	btn := markup.InlineKeyboard[0][0]
	if btn.Text != "Confirm resume alpha-loop" {
		t.Fatalf("unexpected button label %q", btn.Text)
	}
	decoded, ok := DecodeControlCallback(btn.CallbackData)
	if !ok || decoded.Action != ActionResume || decoded.RegistrationID != regID || decoded.TicketID != ticketID {
		t.Fatalf("Confirm resume callback mismatch: %+v (%v)", decoded, ok)
	}
}

func TestStopOrCompletionHasItsOwnConfirmation(t *testing.T) {
	regID := "loop_0123456789abcdef0123456789abcdef"
	ticketID := "resume_fedcba9876543210fedcba9876543210"
	r := ResumeReview{Loop: "alpha-loop", RegistrationID: regID, TicketID: ticketID, Stop: true, AwaitingUser: true,
		SetBy: map[string]string{"stop": HoldSetterPerson, "awaiting-user": HoldSetterCheck}}
	text, markup, err := FormatResumeReviewMessage(r)
	if err != nil {
		t.Fatal(err)
	}
	cb, ok := DecodeControlCallback(markup.InlineKeyboard[0][0].CallbackData)
	if !ok || cb.Action != ActionRestart || cb.TicketID != ticketID || !strings.Contains(text, "Nothing is cleared yet") {
		t.Fatalf("review: %+v %v\n%s", cb, ok, text)
	}
	text, markup, err = FormatRestartConfirmMessage(r)
	if err != nil {
		t.Fatal(err)
	}
	cb, ok = DecodeControlCallback(markup.InlineKeyboard[0][0].CallbackData)
	if !ok || cb.Action != ActionResume || cb.TicketID != ticketID || !strings.Contains(text, "This loop was stopped. Start it again?") || !strings.Contains(text, "- stopped, set by a person") {
		t.Fatalf("restart: %+v %v\n%s", cb, ok, text)
	}
	r.Stop, r.Completed = false, true
	if strings.Contains(text, "fresh limit") {
		t.Fatalf("restart without a renewal: %s", text)
	}
	r.FreshProgressLimit = "1 h"
	if text, _, _ := FormatRestartConfirmMessage(r); !strings.Contains(text, "The time without Git progress starts over: a fresh limit of 1 h.") {
		t.Fatalf("restart with a renewal: %s", text)
	}
	if text, _, _ := FormatRestartConfirmMessage(r); !strings.Contains(text, "This loop was marked finished. Start it again?") {
		t.Fatalf("finished: %s", text)
	}
	if strings.Contains(text, "note") {
		t.Fatal("a note in the message")
	}
}

func TestRedactLoopNameAcrossTelegramSurfaces(t *testing.T) {
	for _, raw := range []string{"bb-thr-example000", "thr_example000"} {
		if got := RedactLoopName(raw); got != "A loop" {
			t.Fatalf("RedactLoopName(%q) = %q, want %q", raw, got, "A loop")
		}
		if got := TopicNameForLoop(raw); got != "A loop" {
			t.Fatalf("TopicNameForLoop(%q) = %q, want %q", raw, got, "A loop")
		}
		alert := FormatAlert(AlertSummary{Loop: raw, Event: "control_resume", Summary: "done"})
		if strings.Contains(alert, raw) || !strings.Contains(alert, "A loop") {
			t.Fatalf("FormatAlert(%q) leaked raw name: %s", raw, alert)
		}
		regID := "loop_0123456789abcdef0123456789abcdef"
		ticketID := "resume_fedcba9876543210fedcba9876543210"
		statusText, markup := FormatStatusMessage("dev", []LoopStatusItem{{RegistrationID: regID, Loop: raw, ControlState: "paused", CanPause: true}}, time.Time{})
		if strings.Contains(statusText, raw) || !strings.Contains(statusText, "A loop") {
			t.Fatalf("FormatStatusMessage(%q) leaked raw name: %s", raw, statusText)
		}
		if markup == nil || strings.Contains(fmt.Sprint(keyboardLabels(markup)), raw) {
			t.Fatalf("FormatStatusMessage(%q) button leaked raw name: %+v", raw, markup)
		}
		revText, revMarkup, err := FormatResumeReviewMessage(ResumeReview{Loop: raw, RegistrationID: regID, TicketID: ticketID, Paused: true})
		if err != nil || strings.Contains(revText, raw) || !strings.Contains(revText, "A loop") || strings.Contains(revMarkup.InlineKeyboard[0][0].Text, raw) {
			t.Fatalf("FormatResumeReviewMessage(%q) leaked raw name: %v %s", raw, err, revText)
		}
		restText, restMarkup, err := FormatRestartConfirmMessage(ResumeReview{Loop: raw, RegistrationID: regID, TicketID: ticketID, Stop: true})
		if err != nil || strings.Contains(restText, raw) || !strings.Contains(restText, "A loop") || strings.Contains(restMarkup.InlineKeyboard[0][0].Text, raw) {
			t.Fatalf("FormatRestartConfirmMessage(%q) leaked raw name: %v %s", raw, err, restText)
		}
	}
	if got := RedactLoopName("my-thr-loop"); got != "my-thr-loop" {
		t.Fatalf("RedactLoopName(my-thr-loop) = %q", got)
	}
}

func TestFormatStatusMessageEnrichedFields(t *testing.T) {
	now := time.Date(2026, 11, 20, 12, 0, 0, 0, time.UTC)
	text, _ := FormatStatusMessage(DefaultDeviceLabel, []LoopStatusItem{
		{
			RegistrationID: "loop_cccccccccccccccccccccccccccccccc",
			Loop:           "observed-loop",
			Outcome:        "available",
			ControlState:   "enabled",
			Observed:       true,
			Overdue:        true,
			LimitWait:      "usage limit until 2026-11-28T05:00:00Z",
			WaitUntil:      "limit-reset",
			DiskLevel:      "low",
			Freshness:      "stale",
		},
	}, now)
	for _, want := range []string{
		"looptender status (the computer running Looptender) — 1 registered loop(s)",
		"observed",
		"wait: limit-reset",
		"usage limit until 2026-11-28T05:00:00Z",
		"checks overdue",
		"disk: low",
		"check: stale",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("status missing %q:\n%s", want, text)
		}
	}
}

func TestTheFinalConfirmButtonNamesTheLoop(t *testing.T) {
	const regID = "loop_0123456789abcdef0123456789abcdef"
	const ticketID = "resume_fedcba9876543210fedcba9876543210"
	for _, tc := range []struct {
		loop, resume, start string
	}{
		{"alpha-loop", "[[Confirm resume alpha-loop]]", "[[Yes, start alpha-loop again]]"},
		{"example-very-long-loop-name", "[[Confirm resume example-very-lo…]]", "[[Yes, start example-very-lo… again]]"},
	} {
		_, m, err := FormatResumeReviewMessage(ResumeReview{Loop: tc.loop, RegistrationID: regID, TicketID: ticketID, Paused: true})
		if err != nil || fmt.Sprint(keyboardLabels(m)) != tc.resume {
			t.Fatalf("resume confirm = %v %v", keyboardLabels(m), err)
		}
		_, m, err = FormatRestartConfirmMessage(ResumeReview{Loop: tc.loop, RegistrationID: regID, TicketID: ticketID, Stop: true})
		if err != nil || fmt.Sprint(keyboardLabels(m)) != tc.start {
			t.Fatalf("start confirm = %v %v", keyboardLabels(m), err)
		}
	}
}
