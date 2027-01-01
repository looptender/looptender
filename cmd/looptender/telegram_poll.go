package main

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/incident"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	telegramPollLock            = "telegram-poll"
	telegramPollerLastErrorFile = "poller-last-error.txt"
	telegramRestartFile         = "telegram-restart.json"
	telegramMinBackoff          = time.Second
	telegramMaxBackoff          = 30 * time.Second
	telegramMaxRetryAfter       = 60 * time.Second
	telegramDefaultPollSec      = 25 * time.Second
)

type telegramPollConfig struct {
	Dir         string
	RegistryDir string
	Client      *telegram.Client
	PollWait    time.Duration
	StaleAfter  time.Duration
	Offline     bool
	Once        bool
	Host        string
	Now         func() time.Time
	Sleep       func(context.Context, time.Duration) error
	DaemonQuery clientDaemonQuery
	Refresh     *telegramRefreshRuntime
}

func telegramPollCommand(e env, args []string) int {
	fs := flag.NewFlagSet("telegram poll", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	dirFlag := fs.String("dir", "", "private state directory for Telegram pairing (default: user state dir)")
	regFlag := fs.String("registry", "", "private loop registry directory (default: user registry dir)")
	apiURL := fs.String("api-url", "", "override Telegram Bot API base URL (https, or loopback http for tests)")
	pollWait := fs.Duration("poll-wait", telegramDefaultPollSec, "per-request getUpdates long-poll timeout (1s-50s)")
	staleAfter := fs.Duration("stale-after", telegram.DefaultStalenessWindow, "discard inbound commands or callbacks older than this duration")
	offline := fs.Bool("offline", false, "compatibility option; status cards always skip local daemon challenges")
	once := fs.Bool("once", false, "run one getUpdates poll cycle and exit")
	if err := fs.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() > 0 {
		e.errf("telegram poll takes no positional arguments")
		return exitUsage
	}
	if *pollWait <= 0 || *staleAfter <= 0 {
		e.errf("telegram poll: --poll-wait and --stale-after must be positive")
		return exitUsage
	}
	if !enrollByPerson() {
		e.errf("telegram poll refused: run it yourself in Terminal, not from a BB thread or a supervised session")
		return exitFailed
	}
	dir, err := resolveTelegramDir(*dirFlag)
	if err != nil {
		e.errf("telegram poll: %v", err)
		return exitFailed
	}
	regDir, err := registryDirectory(*regFlag)
	if err != nil {
		e.errf("telegram poll: %v", err)
		recordPollerExit(dir, "registry directory unavailable")
		return exitFailed
	}
	rec, paired, err := telegram.LoadPairing(dir)
	if err != nil {
		e.errf("telegram poll: %v", err)
		recordPollerExit(dir, "pairing record unavailable")
		return exitFailed
	}
	if !paired {
		e.errf("telegram poll: not paired; run `looptender telegram setup` first")
		recordPollerExit(dir, "not paired; run looptender telegram setup")
		return exitFailed
	}
	token, err := telegram.LoadToken(dir)
	if err != nil {
		e.errf("telegram poll: %v", err)
		recordPollerExit(dir, err.Error())
		return exitFailed
	}
	pollLock, err := lock.AcquireNamed(dir, telegramPollLock)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			e.errf("telegram poll: another Telegram poller is already running")
			recordPollerExit(dir, "another Telegram poller is already running")
			return exitSkipped
		}
		e.errf("telegram poll: failed to acquire poller lock")
		recordPollerExit(dir, "failed to acquire poller lock")
		return exitFailed
	}
	defer pollLock.Release()
	defer recordTelegramPollerBuild(dir, time.Now())()

	base := strings.TrimSpace(*apiURL)
	if base == "" {
		base = strings.TrimSpace(os.Getenv(telegram.APIURLEnv))
	}
	effectivePoll := *pollWait
	if effectivePoll < time.Second {
		effectivePoll = time.Second
	}
	if effectivePoll > 50*time.Second {
		effectivePoll = 50 * time.Second
	}
	client, err := telegram.NewNoticeClient(dir, rec.AllowedChatID, telegram.ClientConfig{
		Token:   token,
		BaseURL: base,
		Timeout: effectivePoll + 15*time.Second,
	})
	if err != nil {
		e.errf("telegram poll: %v", err)
		recordPollerExit(dir, err.Error())
		return exitUsage
	}
	clearPollerExit(dir)
	code := runTelegramPoller(e, telegramPollConfig{
		Dir:         dir,
		RegistryDir: regDir,
		Client:      client,
		PollWait:    effectivePoll,
		StaleAfter:  *staleAfter,
		Offline:     *offline,
		Once:        *once,
		Now:         time.Now,
		Sleep:       telegramSleepContext,
		DaemonQuery: inspectDaemon,
	})
	if code != exitOK {
		recordPollerExit(dir, "poller exited with an error")
	}
	return code
}

func telegramSleepContext(ctx context.Context, d time.Duration) error {
	if d <= 0 {
		return ctx.Err()
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func runTelegramPoller(e env, cfg telegramPollConfig) int {
	if cfg.Refresh == nil {
		cfg.Refresh = newTelegramRefreshRuntime()
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Sleep == nil {
		cfg.Sleep = telegramSleepContext
	}
	if cfg.DaemonQuery == nil {
		cfg.DaemonQuery = inspectDaemon
	}
	pollSec := int(cfg.PollWait.Seconds())
	if pollSec < 1 {
		pollSec = 1
	}
	if initialRec, ok, err := telegram.LoadPairing(cfg.Dir); err == nil && ok && initialRec.TopicsEnabled {
		if names := registeredLoopNames(cfg.RegistryDir); len(names) > 0 {
			_, _, _ = telegram.EnsureLoopTopics(e.ctx, cfg.Client, cfg.Dir, initialRec, names, cfg.Now().UTC())
		}
	}

	backoff := telegramMinBackoff

	for {
		if e.ctx.Err() != nil {
			return exitOK
		}
		rec, ok, err := telegram.LoadPairing(cfg.Dir)
		if err != nil || !ok {
			e.errf("telegram poll: pairing record unavailable")
			return exitFailed
		}
		updates, err := cfg.Client.GetUpdates(e.ctx, telegram.GetUpdatesRequest{
			Offset:         rec.LastUpdateOffset + 1,
			Limit:          20,
			TimeoutSeconds: pollSec,
			AllowedUpdates: []string{"message", "callback_query"},
		})
		if err != nil {
			if e.ctx.Err() != nil {
				return exitOK
			}
			e.errf("telegram poll: %v", err)
			if cfg.Once {
				return exitFailed
			}
			wait := backoff
			var apiErr *telegram.APIError
			if errors.As(err, &apiErr) && apiErr.RetryAfter > 0 {
				wait = time.Duration(apiErr.RetryAfter) * time.Second
				if wait > telegramMaxRetryAfter {
					wait = telegramMaxRetryAfter
				}
			} else {
				backoff *= 2
				if backoff > telegramMaxBackoff {
					backoff = telegramMaxBackoff
				}
			}
			if cfg.Sleep(e.ctx, wait) != nil {
				return exitOK
			}
			continue
		}
		backoff = telegramMinBackoff

		for _, u := range updates {
			if e.ctx.Err() != nil {
				return exitOK
			}
			prior := rec
			if u.UpdateID > rec.LastUpdateOffset {
				rec.LastUpdateOffset = u.UpdateID
				rec.UpdatedAt = cfg.Now().UTC()
				if err := telegram.SavePairing(cfg.Dir, rec); err != nil {
					e.errf("telegram poll: failed to persist update offset: %v", err)
					return exitFailed
				}
			}
			handleTelegramUpdate(e, cfg, prior, rec, u)
		}

		if cfg.Once {
			return exitOK
		}
	}
}

func sendTelegramReply(ctx context.Context, client *telegram.Client, req telegram.SendMessageRequest) (telegram.SentMessage, error) {
	msg, err := client.SendMessage(ctx, req)
	if err != nil && req.MessageThreadID > 0 {
		var apiErr *telegram.APIError
		if errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusBadRequest {
			req.MessageThreadID = 0
			return client.SendMessage(ctx, req)
		}
	}
	return msg, err
}

func pollerDeviceLabel(cfg telegramPollConfig, rec telegram.PairingRecord) string {
	if dev := strings.TrimSpace(cfg.Host); dev != "" {
		return dev
	}
	return telegram.EffectiveDeviceLabel(rec)
}

func handleTelegramUpdate(e env, cfg telegramPollConfig, prior, current telegram.PairingRecord, u telegram.Update) {
	now := cfg.Now().UTC()
	device := pollerDeviceLabel(cfg, current)
	if u.Message != nil {
		if !telegram.AuthorizeMessage(prior, u, now, 0) {
			return
		}
		if !telegram.AuthorizeMessage(prior, u, now, cfg.StaleAfter) {
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    u.Message.MessageThreadID,
				Text:               "That message was too old to act on: it arrived while " + device + " was asleep or offline. Send /status again.",
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
			})
			return
		}
		cmd, args, ok := telegram.ParseCommand(u.Message.Text, current.BotUsername)
		threadID := u.Message.MessageThreadID
		if !ok {
			sendTelegramHint(e, cfg, current, threadID)
			return
		}
		switch cmd {
		case "status", "loops":
			sendTelegramStatusCard(e, cfg, current, u.StatusMessage)

		case "help", "start":
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               telegram.FormatHelpMessage(current.Mode),
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
			})
		case "afk", "back":
			text := ""
			if cmd == "afk" {
				text = telegramAfk(e.ctx, cfg.RegistryDir, args)
			} else {
				text = telegramBack(e.ctx, cfg.RegistryDir)
			}
			if text != "" {
				_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
					ChatID:             current.AllowedChatID,
					MessageThreadID:    threadID,
					Text:               text,
					LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
				})
			}
		case "pause", "stop":
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               "Send /status, pick the loop and tap Pause or Stop.",
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
			})
		case "resume":
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               "Send /status, pick the held loop and tap Resume… to review it.",
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
			})
		default:
			sendTelegramHint(e, cfg, current, threadID)
		}
		return
	}

	if u.CallbackQuery != nil {
		if !telegram.AuthorizeCallback(prior, u) {
			return
		}
		cbID := u.CallbackQuery.ID
		if strings.HasPrefix(u.CallbackQuery.Data, "sl") {
			handleTelegramPick(e, cfg, current, u)
			return
		}
		if strings.HasPrefix(u.CallbackQuery.Data, "sf") {
			handleTelegramRefresh(e, cfg, current, u)
			return
		}
		if strings.HasPrefix(u.CallbackQuery.Data, awayPermissionPrefix) {
			toast, text := telegramPermissionAnswer(e.ctx, cfg.RegistryDir, u.CallbackQuery.Data)
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{CallbackQueryID: cbID, Text: toast})
			if text != "" {
				var threadID int64
				if u.CallbackQuery.Message != nil {
					threadID = u.CallbackQuery.Message.MessageThreadID
				}
				_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{ChatID: current.AllowedChatID, MessageThreadID: threadID, Text: text, LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true}})
			}
			return
		}
		if telegram.CallbackStale(u, now, cfg.StaleAfter) {
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
				CallbackQueryID: cbID,
				Text:            "Expired; send /status for fresh controls.",
			})
			return
		}
		action, ok := telegram.DecodeControlCallback(u.CallbackQuery.Data)
		if !ok {
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
				CallbackQueryID: cbID,
				Text:            "Unsupported control action.",
			})
			return
		}
		var threadID int64
		if u.CallbackQuery.Message != nil {
			threadID = u.CallbackQuery.Message.MessageThreadID
		}
		rawLoopName := action.RegistrationID
		if entry, found := clientEntry(cfg.RegistryDir, action.RegistrationID); found && entry.Loop != "" {
			rawLoopName = entry.Loop
		}
		if threadID == 0 && current.TopicsEnabled && current.LoopTopics != nil {
			if tid := current.LoopTopics[rawLoopName]; tid > 0 {
				threadID = tid
			}
		}
		loopName := telegram.RedactLoopName(rawLoopName)
		caller := os.Getenv("BB_THREAD_ID")

		switch action.Action {
		case telegram.ActionPrepareResume:
			if entry, found := clientEntry(cfg.RegistryDir, action.RegistrationID); found {
				clearTelegramRestartConfirmed(entry.StateDir)
			}
			expect := ""
			if action.ExpectPrefix != "" {
				expect = controlExpectPrefixTag + action.ExpectPrefix
			}
			report, code := clientResume(e.ctx, cfg.RegistryDir, action.RegistrationID, "prepare-resume", "", false, caller, "telegram", expect, cfg.Now, nil, false)
			if code != exitOK || report.Ticket == "" {
				toast, summary := formatTelegramPrepareResumeFailure(report, code)
				_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
					CallbackQueryID: cbID,
					Text:            toast,
				})
				text := telegram.FormatAlert(telegram.AlertSummary{
					Device:  device,
					Loop:    loopName,
					Event:   "control_prepare_resume",
					Summary: summary,
					At:      now,
				})
				_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
					ChatID:             current.AllowedChatID,
					MessageThreadID:    threadID,
					Text:               text,
					LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
				})
				return
			}
			rev := telegram.ResumeReview{
				Device:         device,
				Loop:           loopName,
				RegistrationID: action.RegistrationID,
				TicketID:       report.Ticket,
			}
			if entry, found := clientEntry(cfg.RegistryDir, action.RegistrationID); found {
				rev.SetBy = holdSetters(entry.StateDir)
				var ctl control.File
				if readTransferRecord(entry.StateDir, control.FileName, &ctl) == nil {
					rev.HasNote = strings.TrimSpace(ctl.Note) != ""
					rev.FreshProgressLimit = telegramFreshProgressLimit(entry, ctl)
				}
			}
			if report.ExpiresAt != nil {
				rev.ExpiresAt = *report.ExpiresAt
			}
			if report.Snapshot != nil {
				rev.ControlState = report.Snapshot.ControlState
				if report.Snapshot.Controls != nil {
					rev.Paused = report.Snapshot.Controls.Paused
					rev.Stop = report.Snapshot.Controls.Stop
					rev.AwaitingUser = report.Snapshot.Controls.AwaitingUser
					rev.Completed = report.Snapshot.Controls.Completed
				}
				if report.Snapshot.Runtime != nil {
					rev.Freshness = report.Snapshot.Runtime.Freshness
				}
				if report.Snapshot.LastCheck != nil {
					rev.LastAction = report.Snapshot.LastCheck.Action
					rev.LastOutcome = report.Snapshot.LastCheck.Outcome
				}
			}
			text, markup, err := telegram.FormatResumeReviewMessage(rev)
			if err != nil {
				_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
					CallbackQueryID: cbID,
					Text:            "Resume unavailable",
				})
				return
			}
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
				CallbackQueryID: cbID,
				Text:            "Review resume",
			})
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               text,
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
				ReplyMarkup:        markup,
			})
			return

		case telegram.ActionRestart:
			text, markup, ok := telegramRestartQuestion(cfg, device, action, loopName)
			toast := "Start again?"
			if !ok {
				toast = "Ticket expired; prepare again"
				text, markup = telegram.FormatAlert(telegram.AlertSummary{Device: device, Loop: loopName, Event: "control_resume",
					Summary: "The resume review expired or the loop changed. Send /status and tap Resume… again.", At: now}), nil
			}
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{CallbackQueryID: cbID, Text: toast})
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               text,
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
				ReplyMarkup:        markup,
			})
			return

		case telegram.ActionResume:
			if entry, found := clientEntry(cfg.RegistryDir, action.RegistrationID); found {
				var ctl control.File
				if readTransferRecord(entry.StateDir, control.FileName, &ctl) == nil && (ctl.Stop || ctl.Completed) {
					if loopCfg, ok := clientConfig(entry); ok {
						if binding, _, berr := clientResumeBinding(entry, loopCfg, caller); berr == nil {
							if t, terr := loadClientTicket(entry.StateDir); terr == nil && t.ID == action.TicketID && !t.Consumed && cfg.Now().UTC().Before(t.ExpiresAt) && binding == t.Binding {
								if !telegramRestartConfirmed(entry.StateDir, action.TicketID, now) {
									_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
										CallbackQueryID: cbID,
										Text:            "Confirm start again first",
									})
									text := telegram.FormatAlert(telegram.AlertSummary{
										Device:  device,
										Loop:    loopName,
										Event:   "control_resume",
										Summary: "This loop was stopped or marked finished. Send /status, tap Resume… on the loop, and confirm the start-again prompt first.",
										At:      now,
									})
									_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
										ChatID:             current.AllowedChatID,
										MessageThreadID:    threadID,
										Text:               text,
										LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
									})
									return
								}
							}
						}
					}
				}
				clearTelegramRestartConfirmed(entry.StateDir)
			}
			report, code := clientResume(e.ctx, cfg.RegistryDir, action.RegistrationID, "resume", action.TicketID, false, caller, "telegram", "", cfg.Now, nil, false)
			toast, summary := formatTelegramResumeOutcome(report, code)
			_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
				CallbackQueryID: cbID,
				Text:            toast,
			})
			text := telegram.FormatAlert(telegram.AlertSummary{
				Device:  device,
				Loop:    loopName,
				Event:   "control_resume",
				Summary: summary,
				At:      now,
			})
			_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
				ChatID:             current.AllowedChatID,
				MessageThreadID:    threadID,
				Text:               text,
				LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
			})
			return
		}

		expect := ""
		if action.ExpectPrefix != "" {
			expect = controlExpectPrefixTag + action.ExpectPrefix
		}
		report, code := applyClientHoldFrom(e.ctx, cfg.RegistryDir, action.RegistrationID, action.Action, "telegram", expect)
		toast, summary := formatTelegramHoldOutcome(action.Action, report, code)
		_ = cfg.Client.AnswerCallbackQuery(e.ctx, telegram.AnswerCallbackQueryRequest{
			CallbackQueryID: cbID,
			Text:            toast,
		})
		text := telegram.FormatAlert(telegram.AlertSummary{
			Device:  device,
			Loop:    loopName,
			Event:   "control_" + action.Action,
			Summary: summary,
			At:      now,
		})
		_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
			ChatID:             current.AllowedChatID,
			MessageThreadID:    threadID,
			Text:               text,
			LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
		})
	}
}

func readTelegramStatusItem(ctx context.Context, cfg telegramPollConfig, entry registry.Entry, now time.Time) telegram.LoopStatusItem {
	st := readClientStatus(ctx, cfg.RegistryDir, entry.ID, false, true, defaultStaleAfter, now, cfg.DaemonQuery)
	item := telegram.LoopStatusItem{
		RegistrationID: entry.ID,
		Loop:           entry.Loop,
		Outcome:        st.Outcome,
	}
	if st.Snapshot != nil {
		item.ControlState = st.Snapshot.ControlState
		if ctl, err := control.Load(entry.StateDir); err == nil && st.Snapshot.Archived == nil {
			if s := coordinatorStartOf(entry.Loop, entry.StateDir, ctl, now); s.unclear() {
				item.ControlState = "start unclear"
			}
		}
		if st.Snapshot.Target != nil && st.Snapshot.Target.Adapter == "sessionpipe" {
			item.Observed = true
		}
		if st.Snapshot.Controls != nil {
			item.Paused = st.Snapshot.Controls.Paused
			item.Stop = st.Snapshot.Controls.Stop
			item.AwaitingUser = st.Snapshot.Controls.AwaitingUser
			item.Completed = st.Snapshot.Controls.Completed
		}
		if st.Snapshot.Wait != nil {
			item.WaitUntil = st.Snapshot.Wait.Until
		}
		if u := st.Snapshot.UsageLimit; u != nil && u.Held == "" {
			if u.ResetPassed {
				item.LimitWait = "usage limit (reset passed)"
			} else if !u.ResetsAt.IsZero() {
				item.LimitWait = "usage limit until " + u.ResetsAt.UTC().Format(time.RFC3339)
			} else {
				item.LimitWait = "usage limit"
			}
		}
		if st.Snapshot.Runtime != nil {
			item.Freshness = st.Snapshot.Runtime.Freshness
			item.Overdue = st.Snapshot.Runtime.Overdue
		}
		if st.Snapshot.DiskSpace != nil {
			item.DiskLevel = st.Snapshot.DiskSpace.Level
		}
		if st.Snapshot.LastCheck != nil {
			item.LastAction = st.Snapshot.LastCheck.Action
			item.LastOutcome = st.Snapshot.LastCheck.Outcome
		}
	}
	item.NoResume = telegram.NoResumeUnavailable
	if st.Snapshot != nil {
		item.Archived = st.Snapshot.Archived != nil
	} else if ctl, err := control.Load(entry.StateDir); err == nil {
		item.Archived = registrationArchived(entry.StateDir, ctl)
	}
	if item.Archived {
		item.NoResume = telegram.NoResumeArchived
	}
	var ctl control.File
	if ctx.Err() == nil && st.Outcome != "unavailable" && readTransferRecord(entry.StateDir, control.FileName, &ctl) == nil {
		d := controlDigest(ctl)
		if len(d) >= telegram.ExpectDigestPrefixLen && d != "unavailable" {
			item.ExpectPrefix = d[:telegram.ExpectDigestPrefixLen]
		}
		if !ctl.Stop {
			item.CanStop = true
			if !ctl.Paused && !item.Archived {
				item.CanPause = true
			}
		}
		if !holdsOnly(st.Issues) {
			item.NoResume = telegramNoResume(ctl, item.Archived)
		}
		item.CanResume = item.NoResume == ""
	}
	if ctx.Err() == nil && st.holdsAnyway() {
		item.CanStop, item.CanPause = !st.stopOutside, !st.pauseOutside && !item.Archived
		item.Stop, item.Paused = st.stopOutside, st.pauseOutside
	}
	if (st.stopOutside || st.pauseOutside) && item.NoResume == telegram.NoResumeNotHeld {
		if st.why.other {
			item.CanResume, item.NoResume = true, ""
		} else {
			item.NoResume = telegram.NoResumeNextCheck
		}
	}
	if st.why.short != "" && !item.Archived {
		item.ControlState = cmp.Or(item.ControlState, "held") + "." + st.why.in(false)
	}
	if st.unread.text != "" && !item.Archived {
		item.ControlState, item.CanResume, item.NoResume = "held. "+st.unread.short, false, telegram.NoResumeSavedHold
	}
	return item
}

func telegramNoResume(ctl control.File, archived bool) string {
	switch {
	case archived:
		return telegram.NoResumeArchived
	case ctl.SupersededBy != "":
		return telegram.NoResumeSuperseded
	case !ctl.Enabled:
		return telegram.NoResumeDisabled
	case !ctl.Paused && !ctl.Stop && !ctl.AwaitingUser && !ctl.Completed:
		return telegram.NoResumeNotHeld
	}
	return ""
}

func formatTelegramHoldOutcome(action string, r clientHoldReport, code int) (toast, summary string) {
	if r.ControlSave == "confirmed" {
		if r.outside != "" && !r.TurnEnded && !r.TurnAsked {
			toast := map[string]string{telegram.ActionPause: "Pause saved", telegram.ActionStop: "Stop saved"}[action]
			return toast, outsideOutcome(action, r.outside)
		}
		if action == telegram.ActionPause {
			return "Paused", "Pause hold saved from Telegram. Provider action is not confirmed; send /status to inspect." + savedOutsideToo(r)
		}
		if r.TurnEnded {
			return "Stopped", stopTurnEnded + alsoOutside(r) + savedOutsideToo(r)
		}
		if r.LeftBecause == configChangedReason {
			return "Stop saved", strings.Join(stopChangedTurn(r.TurnAsked, false), " ") + alsoOutside(r) + savedOutsideToo(r)
		}
		if r.LeftBecause == targetChangedReason {
			return "Stop saved", stopTargetLine + " " + stopTargetEndIt
		}
		if r.CarriedOut == "saved_only" {
			return "Stop saved", stopLocalSaved + savedOutsideToo(r)
		}
		return "Stop saved", "Stop hold saved from Telegram and left to the loop's checks. Send /status to inspect."
	}
	if r.notSaved != nil {
		return "Not saved", "Hold not saved: neither the loop's own controls nor the place outside them could be written. Inspect the loop locally."
	}
	for _, issue := range r.Issues {
		switch issue {
		case outsideSaveIssue:
			return "Check the loop", "Hold saved in the state folder the loop registry names, but not outside it as well. Check the loop on the computer once its configuration loads."
		case "observation_changed":
			return "State changed; send /status", "Hold refused because loop controls changed since this status message was sent. Send /status to review fresh controls."
		case "busy":
			return "Loop busy; retry shortly", "Hold not saved because another command holds the control lock. Send /status and retry."
		case "registration_unavailable", "registration_changed", "binding_unavailable", "binding_changed":
			return "Registration unavailable", "Hold refused because the loop registration or configuration binding is unavailable or changed."
		}
	}
	if code == exitSkipped {
		return "Loop busy; retry shortly", "Hold not saved because the loop control lock is busy."
	}
	return "Control unavailable", "Hold could not be saved; inspect loop status locally."
}

func formatTelegramPrepareResumeFailure(r clientResumeReport, code int) (toast, summary string) {
	for _, issue := range r.Issues {
		switch issue {
		case "observation_changed":
			return "State changed; send /status", "Resume review refused because loop controls changed since this status message was sent. Send /status to review fresh controls."
		case "busy":
			return "Loop busy; retry shortly", "Resume review unavailable because another command holds the loop lock. Retry shortly."
		case "supervised_session":
			return "Resume refused", "Resume refused because a supervised session cannot clear its own hold."
		case "archived":
			return "Loop archived", "Resume refused because the loop is archived. A person unarchives it with looptender unarchive first; unarchiving resumes nothing."
		}
	}
	if code == exitSkipped {
		return "Loop busy; retry shortly", "Resume review unavailable because the loop lock is busy."
	}
	return "Resume unavailable", "Could not prepare a single-use resume ticket; inspect loop status locally."
}

func formatTelegramResumeOutcome(r clientResumeReport, code int) (toast, summary string) {
	if r.ControlSave == "confirmed" {
		if r.progressRenewal != "" {
			return "Resumed", "Resume saved from Telegram using the single-use ticket; " + r.progressRenewal + ". Other loop-wide limits are unchanged; send /status to inspect." + r.staysShort
		}
		return "Resumed", "Resume saved from Telegram using the single-use ticket. Loop-wide limits are unchanged; send /status to inspect." + r.staysShort
	}
	for _, issue := range r.Issues {
		switch issue {
		case "ticket_unavailable_or_expired":
			return "Ticket expired; prepare again", "Resume refused because the single-use ticket is expired, already used, or superseded. Send /status and tap Resume… again."
		case "observation_changed":
			return "State changed; prepare again", "Resume refused because loop state changed after the ticket was prepared. Send /status and tap Resume… again."
		case "busy":
			return "Loop busy; retry shortly", "Resume not saved because another command holds the loop lock. Retry shortly."
		case "supervised_session":
			return "Resume refused", "Resume refused because a supervised session cannot clear its own hold."
		}
	}
	if code == exitSkipped {
		return "Loop busy; retry shortly", "Resume not saved because the loop lock is busy."
	}
	return "Resume refused", "Resume could not be saved; inspect loop status locally."
}

func telegramFreshProgressLimit(entry registry.Entry, ctl control.File) string {
	cfg, ok := clientConfig(entry)
	if !ok {
		return ""
	}
	return progressLimitToRenew(cfg, ctl)
}

func telegramRestartQuestion(cfg telegramPollConfig, device string, action telegram.ControlCallback, loopName string) (string, *telegram.InlineKeyboardMarkup, bool) {
	entry, found := clientEntry(cfg.RegistryDir, action.RegistrationID)
	if !found {
		return "", nil, false
	}
	t, err := loadClientTicket(entry.StateDir)
	if err != nil || t.ID != action.TicketID || t.Consumed || !cfg.Now().UTC().Before(t.ExpiresAt) {
		clearTelegramRestartConfirmed(entry.StateDir)
		return "", nil, false
	}
	var ctl control.File
	if readTransferRecord(entry.StateDir, control.FileName, &ctl) != nil {
		return "", nil, false
	}
	r := telegram.ResumeReview{Device: device, Loop: loopName, RegistrationID: action.RegistrationID, TicketID: t.ID, ExpiresAt: t.ExpiresAt,
		Paused: ctl.Paused, Stop: ctl.Stop, AwaitingUser: ctl.AwaitingUser, Completed: ctl.Completed, SetBy: holdSetters(entry.StateDir), FreshProgressLimit: telegramFreshProgressLimit(entry, ctl)}
	if !r.Restarts() {
		return "", nil, false
	}
	text, markup, err := telegram.FormatRestartConfirmMessage(r)
	if err != nil {
		return "", nil, false
	}
	if err := saveTelegramRestartConfirmed(entry.StateDir, t.ID, t.ExpiresAt); err != nil {
		return "", nil, false
	}
	return text, markup, true
}

type telegramRestartRecord struct {
	TicketID  string    `json:"ticketId"`
	ExpiresAt time.Time `json:"expiresAt"`
}

func saveTelegramRestartConfirmed(stateDir, ticketID string, expiresAt time.Time) error {
	b, err := json.Marshal(telegramRestartRecord{TicketID: ticketID, ExpiresAt: expiresAt.UTC()})
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(stateDir, telegramRestartFile), append(b, '\n'), 0o600, true)
}

func telegramRestartConfirmed(stateDir, ticketID string, now time.Time) bool {
	if ticketID == "" {
		return false
	}
	var rec telegramRestartRecord
	if readTransferRecord(stateDir, telegramRestartFile, &rec) != nil {
		clearTelegramRestartConfirmed(stateDir)
		return false
	}
	if rec.TicketID != ticketID || rec.ExpiresAt.IsZero() || !now.UTC().Before(rec.ExpiresAt) {
		clearTelegramRestartConfirmed(stateDir)
		return false
	}
	return true
}

func clearTelegramRestartConfirmed(stateDir string) {
	_ = snapshot.Remove(filepath.Join(stateDir, telegramRestartFile))
}

func recordPollerExit(dir, msg string) {
	if dir == "" {
		return
	}
	clean := strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 0x20 || r == 0x7f {
			return ' '
		}
		return r
	}, msg))
	if clean == "" {
		return
	}
	if len(clean) > 200 {
		clean = clean[:197] + "..."
	}
	_ = snapshot.WriteFileAtomic(filepath.Join(dir, telegramPollerLastErrorFile), []byte(clean+"\n"), 0o600, false)
}

func clearPollerExit(dir string) {
	if dir == "" {
		return
	}
	_ = os.Remove(filepath.Join(dir, telegramPollerLastErrorFile))
}

func holdSetters(stateDir string) map[string]string {
	j, err := incident.Load(stateDir)
	if err != nil {
		return nil
	}
	on := func(c *incident.Controls, k string) bool {
		if c == nil {
			return false
		}
		switch k {
		case "paused":
			return c.Paused
		case "stop":
			return c.Stop
		case "awaiting-user":
			return c.AwaitingUser
		}
		return c.Completed
	}
	out := map[string]string{}
	for _, k := range []string{"paused", "stop", "awaiting-user", "completed"} {
		for i := len(j.Records) - 1; i >= 0; i-- {
			r := j.Records[i]
			if !on(r.ControlAfter, k) || on(r.ControlBefore, k) {
				continue
			}
			out[k] = holdSetterWords(r)
			break
		}
	}
	return out
}

func holdSetterWords(r incident.Record) string {
	if r.ControlChange == nil {
		if r.Kind == "tick" {
			return telegram.HoldSetterCheck
		}
		return telegram.HoldSetterUnknown
	}
	switch c := r.ControlChange; {
	case strings.HasPrefix(c.Operation, "telegram_"), strings.HasPrefix(c.Operation, "panel_"):
		return telegram.HoldSetterClient
	case awaitRequestedOperation(c.Operation):
		return telegram.HoldSetterRequest
	case c.Caller == "terminal":
		return telegram.HoldSetterPerson
	case c.Caller == "owner_thread":
		return telegram.HoldSetterAgent
	case c.Caller == "other_thread":
		return telegram.HoldSetterThread
	case c.Caller == "client":
		return telegram.HoldSetterClient
	}
	return telegram.HoldSetterUnknown
}
