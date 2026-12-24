package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	telegramSetupFix        = "Run looptender telegram setup yourself, or looptender telegram disconnect if you no longer want Telegram notices."
	telegramUnreachableFor  = 10 * time.Minute
	telegramNoticeLoopLimit = 4
)

var errAwayTelegramBroken = errors.New("the Telegram pairing or token on this device cannot be used, so nothing was sent")

func awayTelegramNotices() telegram.NoticeState {
	dir, err := awayTelegramDir()
	if err != nil {
		return telegram.NoticeState{State: telegram.NoticesUnknown}
	}
	return telegram.InspectNotices(dir)
}

func telegramFaultWhen(s telegram.NoticeState) string {
	var parts []string
	if s.HTTPStatus > 0 {
		parts = append(parts, fmt.Sprintf("HTTP %d", s.HTTPStatus))
	}
	if s.ErrorCode > 0 {
		parts = append(parts, fmt.Sprintf("code %d", s.ErrorCode))
	}
	return strings.Join(append(parts, "last at "+s.At.Local().Format("2006-01-02 15:04")), ", ")
}

func telegramNoticesText(s telegram.NoticeState) (text, fix string) {
	switch s.State {
	case telegram.NoticesPairingMissing:
		return "A bot token is saved but no Telegram chat is paired, so no notice reaches Telegram.", telegramSetupFix
	case telegram.NoticesPairingUnreadable:
		return "The saved Telegram pairing cannot be read, so no notice reaches Telegram.", telegramSetupFix
	case telegram.NoticesTokenMissing:
		return "The saved Telegram bot token is missing, so no notice reaches Telegram unless the sending process has the token in its environment.", telegramSetupFix
	case telegram.NoticesTokenUnreadable:
		return "The saved Telegram bot token cannot be read, so no notice reaches Telegram.", telegramSetupFix
	case telegram.NoticesTokenNotPrivate:
		return "The saved Telegram bot token can be read by others or is not owned by this user, so it is not used and no notice reaches Telegram.", "Run chmod 600 on token.env in the Telegram state directory, or looptender telegram setup again."
	case telegram.NoticesTokenMalformed:
		if s.Environment {
			return "The Telegram bot token set in this environment is not a bot token, so no notice reaches Telegram from here.", "Unset " + telegram.TokenEnv + " to use the saved token."
		}
		return "The saved Telegram bot token is not a bot token, so no notice reaches Telegram.", telegramSetupFix
	case telegram.NoticesTokenRefused:
		if s.Environment {
			return "Telegram refused a bot token that a looptender process has in its environment (" + telegramFaultWhen(s) + "), so that process's notices do not arrive.", "Unset " + telegram.TokenEnv + " where that process starts, or give it the current token; then run looptender telegram test."
		}
		return "Telegram refused the saved bot token (" + telegramFaultWhen(s) + "), so no notice reaches Telegram.", telegramSetupFix
	case telegram.NoticesChatRefused:
		if s.ErrorCode == http.StatusForbidden {
			return "Telegram refused to let the bot write to the paired chat (" + telegramFaultWhen(s) + "), so no notice reaches Telegram.", "Open the bot's chat in Telegram and start or unblock it, then run looptender telegram test. If that fails, run looptender telegram setup yourself."
		}
		return "Telegram rejected the last message to the paired chat (" + telegramFaultWhen(s) + "), so notices may not arrive.", "Run looptender telegram test. If that fails, run looptender telegram setup yourself."
	case telegram.NoticesUnreachable:
		return "Telegram could not be reached or gave no usable answer since " + s.Since.Local().Format("2006-01-02 15:04") + " (" + telegramFaultWhen(s) + "). The pairing and token were not refused; a notice from that time may not have arrived.", "Check the network connection of the computer running Looptender. The pairing needs no change."
	case telegram.NoticesUnknown:
		return "Whether Telegram accepts Looptender's notices cannot be read.", "Check the Telegram state directory, then run looptender telegram test."
	}
	return "", ""
}

func telegramNoticesLine(s telegram.NoticeState) string {
	text, fix := telegramNoticesText(s)
	if text == "" {
		return ""
	}
	return "telegram:  " + text + " " + fix
}

func telegramNoticesProblem(s telegram.NoticeState) *telegram.NoticeState {
	if !s.Problem() {
		return nil
	}
	return &s
}

func doctorTelegramNotices(r *doctorReport, s telegram.NoticeState) {
	text, fix := telegramNoticesText(s)
	switch {
	case text == "":
	case s.Broken():
		r.add("telegram.notices", "error", text, fix)
	default:
		r.add("telegram.notices", "warning", text, fix)
	}
}

func telegramHostNotices(s telegram.NoticeState, now time.Time) []panelNotice {
	text, fix := telegramNoticesText(s)
	if text == "" || (s.State == telegram.NoticesUnreachable && now.Sub(s.Since) < telegramUnreachableFor) {
		return nil
	}
	severity := sevNormal
	if s.Broken() {
		severity = sevHigh
	}
	since := s.Since
	if since.IsZero() {
		since = now
	}
	what := "telegram." + s.State
	return []panelNotice{{ID: noticeID(noticeHost, "computer", time.Time{}, what), Kind: noticeHost, Severity: severity, Since: since, Text: text + " " + fix, Group: noticeHost + "." + what, GroupText: text}}
}

func telegramLoopRefused(cfg *config.Config) (string, bool) {
	if cfg == nil || cfg.Loop.Report == nil || cfg.Loop.Report.Format != "telegram" {
		return "", false
	}
	d := report.InspectDeliveries(cfg.Loop.StateDir).Latest
	if d == nil {
		return "", false
	}
	if d.Outcome == "setup_failed" {
		return "its last Telegram notice was not sent, because no usable pairing or token was found.", true
	}
	if len(d.Attempts) == 0 {
		return "", false
	}
	a := d.Attempts[len(d.Attempts)-1]
	if a.Outcome != "http_rejected" || !slices.Contains([]int{http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound}, a.HTTPStatus) {
		return "", false
	}
	return fmt.Sprintf("Telegram refused its last notice (HTTP %d), so its notices do not arrive.", a.HTTPStatus), true
}

func telegramLoopNotices(loops []dockLoop, configs map[string]*config.Config, now time.Time) []panelNotice {
	var out []panelNotice
	for _, l := range loops {
		if archivedLoop(l) || len(out) >= telegramNoticeLoopLimit {
			continue
		}
		why, refused := telegramLoopRefused(configs[l.Key])
		if !refused {
			continue
		}
		name := noticeName(l)
		out = append(out, panelNotice{ID: noticeID(noticeHost, l.Key, time.Time{}, "telegram"), Kind: noticeHost, Severity: sevHigh, Loop: l.Key, Name: name, Since: now,
			Text: name + ": " + why + " " + telegramSetupFix, unnamedText: noticeUnnamed + ": " + why + " " + telegramSetupFix, Group: noticeHost + ".telegram.loop", GroupText: "{n} loops cannot send their Telegram notices."})
	}
	return out
}

func awayTelegramForward() (tg awayChannel, state telegram.NoticeState, ok bool) {
	if tg, ok := awayTelegramChannel(); ok {
		state := awayTelegramNotices()
		if !state.CannotSend() {
			return tg, telegram.NoticeState{State: telegram.NoticesReady}, true
		}
		return tg, state, true
	}
	state = awayTelegramNotices()
	if !state.CannotSend() {
		return awayChannel{}, state, false
	}
	return awayChannel{Name: "Telegram", Send: func(context.Context, awayPush) error { return errAwayTelegramBroken }}, state, true
}
