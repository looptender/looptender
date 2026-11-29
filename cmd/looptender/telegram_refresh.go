package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	telegramRefreshBudget = 3 * time.Second
	telegramCollectBudget = 500 * time.Millisecond
	telegramReadBudget    = 400 * time.Millisecond // reserve revalidation/composition time
	telegramRefreshLimit  = 16
)

type telegramRefreshRuntime struct {
	Clock    func() time.Time
	Pairing  func(string) (telegram.PairingRecord, bool, error)
	Registry func(string) (registry.File, error)
	Binding  func(registry.Entry) bool
	Read     func(context.Context, telegramPollConfig, registry.Entry, time.Time) telegram.LoopStatusItem
	next     time.Time
	seen     []telegramRefreshSeen
}
type telegramRefreshSeen struct {
	id string
	at time.Time
}

func newTelegramRefreshRuntime() *telegramRefreshRuntime {
	return &telegramRefreshRuntime{Clock: time.Now, Pairing: telegram.LoadPairing, Registry: registry.Load, Read: readTelegramStatusItem, Binding: func(e registry.Entry) bool { _, ok := clientConfig(e); return ok }}
}
func (r *telegramRefreshRuntime) admit(id string, now time.Time) bool {
	if len(id) == 0 || len(id) > 256 {
		return false
	}
	kept := r.seen[:0]
	duplicate := false
	for _, s := range r.seen {
		if now.Sub(s.at) < 10*time.Minute {
			kept = append(kept, s)
			if s.id == id {
				duplicate = true
			}
		}
	}
	r.seen = kept
	if duplicate || now.Before(r.next) {
		return false
	}
	if len(r.seen) >= 256 {
		r.seen = r.seen[1:]
	}
	r.seen = append(r.seen, telegramRefreshSeen{id, now})
	r.next = now.Add(2 * time.Second)
	return true
}
func (r *telegramRefreshRuntime) rateLimit(err error) {
	var api *telegram.APIError
	if !errors.As(err, &api) || (api.ErrorCode != 429 && api.HTTPStatus != 429) || api.RetryAfter <= 0 {
		return
	}
	seconds := api.RetryAfter
	if seconds > int(telegramMaxRetryAfter/time.Second) {
		seconds = int(telegramMaxRetryAfter / time.Second)
	}
	until := r.Clock().Add(time.Duration(seconds) * time.Second)
	if until.After(r.next) {
		r.next = until
	}
}
func refreshRuntime(cfg telegramPollConfig) *telegramRefreshRuntime {
	if cfg.Refresh != nil {
		return cfg.Refresh
	}
	return newTelegramRefreshRuntime()
}
func sameTelegramEpisode(a, b telegram.PairingRecord) bool {
	return a.BotID == b.BotID && a.AllowedChatID == b.AllowedChatID && a.AllowedUserID == b.AllowedUserID && a.PairedAt.Equal(b.PairedAt)
}

type telegramStatusSelection struct {
	ID      string
	Entries []registry.Entry
	Known   bool
}

func selectTelegramStatus(rec telegram.PairingRecord, f registry.File, err error, thread int64) (telegramStatusSelection, bool) {
	if thread == 0 {
		s := telegramStatusSelection{Known: err == nil}
		if err == nil {
			s.Entries = append([]registry.Entry(nil), f.Entries...)
			sort.Slice(s.Entries, func(i, j int) bool {
				a, b := s.Entries[i], s.Entries[j]
				if a.Loop != b.Loop {
					return a.Loop < b.Loop
				}
				return a.ID < b.ID
			})
		}
		return s, true
	}
	if thread < 0 || err != nil || !rec.TopicsEnabled {
		return telegramStatusSelection{}, false
	}
	name := ""
	n := 0
	for loop, tid := range rec.LoopTopics {
		if tid == thread {
			name = loop
			n++
		}
	}
	if n != 1 {
		return telegramStatusSelection{}, false
	}
	var matches []registry.Entry
	for _, e := range f.Entries {
		if e.Loop == name {
			matches = append(matches, e)
		}
	}
	if len(matches) != 1 {
		return telegramStatusSelection{}, false
	}
	return telegramStatusSelection{ID: matches[0].ID, Entries: matches, Known: true}, true
}

type telegramStatusCard struct {
	Text   string
	Markup *telegram.InlineKeyboardMarkup
}

func collectTelegramStatus(ctx context.Context, cfg telegramPollConfig, r *telegramRefreshRuntime, rec telegram.PairingRecord, m telegram.StatusMessage, expectedScope *string) (telegramStatusCard, bool) {
	ctx, cancel := context.WithTimeout(ctx, telegramCollectBudget)
	defer cancel()
	start := r.Clock()
	expired := func() bool { return ctx.Err() != nil || r.Clock().Sub(start) >= telegramCollectBudget }
	if expired() {
		return telegramStatusCard{}, false
	}
	f, err := r.Registry(cfg.RegistryDir)
	selection, ok := selectTelegramStatus(rec, f, err, m.ThreadID)
	if !ok || expired() || (expectedScope != nil && *expectedScope != selection.ID) {
		return telegramStatusCard{}, false
	}
	var items []telegram.LoopStatusItem
	reason := "none"
	for _, entry := range selection.Entries {
		if expired() {
			return telegramStatusCard{}, false
		}
		if len(items) >= telegramRefreshLimit {
			reason = "work limit"
			break
		}
		if r.Clock().Sub(start) >= telegramReadBudget {
			reason = "time budget"
			break
		}
		item := r.Read(ctx, cfg, entry, cfg.Now().UTC())
		if expired() {
			return telegramStatusCard{}, false
		}
		items = append(items, item)
	}
	// All identity revalidation must finish before the deadline. Partial coverage
	// never authorizes an edit after expiration or with an unvalidated selection.
	if expired() {
		return telegramStatusCard{}, false
	}
	latest, paired, e := r.Pairing(cfg.Dir)
	if e != nil || !paired || !sameTelegramEpisode(rec, latest) || expired() {
		return telegramStatusCard{}, false
	}
	currentFile, currentErr := r.Registry(cfg.RegistryDir)
	current, valid := selectTelegramStatus(latest, currentFile, currentErr, m.ThreadID)
	if !valid || !reflect.DeepEqual(selection, current) || expired() {
		return telegramStatusCard{}, false
	}
	// Recheck the actual config binding for every usable examined row, not just
	// the registry's unchanged path. Unavailable rows need no new evidence.
	for i, item := range items {
		if item.Outcome == "available" || item.Outcome == "partial" {
			if expired() || !r.Binding(selection.Entries[i]) || expired() {
				return telegramStatusCard{}, false
			}
		}
	}
	now := cfg.Now().UTC()
	if m.Date <= 0 || m.Date > now.Unix() {
		return telegramStatusCard{}, false
	}
	controlsExpired := cfg.StaleAfter > 0 && now.Sub(time.Unix(m.Date, 0)) > cfg.StaleAfter
	card := formatTelegramStatusCard(pollerDeviceLabel(cfg, latest), selection, items, reason, telegram.RefreshData(latest, selection.ID), now, controlsExpired)
	if expired() {
		return telegramStatusCard{}, false
	}
	return card, true
}

func formatTelegramStatusCard(device string, selection telegramStatusSelection, items []telegram.LoopStatusItem, reason, data string, now time.Time, expired bool) telegramStatusCard {
	header, _ := telegram.FormatStatusMessage(device, nil, time.Time{})
	header = strings.SplitN(header, "\n", 2)[0]
	// The formatter's zero-loop header is replaced with an explicit coverage header.
	header = strings.SplitN(header, " — ", 2)[0] + "\nSaved local status; daemon connectivity unverified\nUpdated: " + now.UTC().Format(time.RFC3339)
	available, partial, unavailable := 0, 0, 0
	for _, item := range items {
		switch item.Outcome {
		case "available":
			available++
		case "partial":
			partial++
		default:
			unavailable++
		}
	}
	total := "unknown"
	missing := "unknown"
	if selection.Known {
		total = fmt.Sprint(len(selection.Entries))
		missing = fmt.Sprint(len(selection.Entries) - len(items))
	}
	footer := fmt.Sprintf("Coverage: %s registered; %d examined (%d available, %d partial, %d unavailable); %s not examined (%s).", total, len(items), available, partial, unavailable, missing, reason)
	if !selection.Known {
		footer = "Registry unavailable; total and not-examined coverage unknown; 0 examined."
	}
	if expired {
		footer += "\nControls expired; send /status for fresh controls."
	}
	// Reserve the longest footer before deciding which complete rows fit.
	reserve := utf8.RuneCountInString(header+footer) + 100
	var lines []string
	rows := [][]telegram.InlineKeyboardButton{}
	omitted := 0
	used := reserve
	for _, item := range items {
		if expired || item.Outcome == "unavailable" {
			item.CanPause = false
			item.CanStop = false
			item.CanResume = false
		}
		text, markup := telegram.FormatStatusMessage("", []telegram.LoopStatusItem{item}, time.Time{})
		parts := strings.SplitN(text, "\n", 2)
		if len(parts) != 2 {
			omitted++
			continue
		}
		line := parts[1]
		if used+utf8.RuneCountInString(line)+1 > telegram.MaxMessageRunes {
			omitted++
			continue
		}
		used += utf8.RuneCountInString(line) + 1
		lines = append(lines, line)
		if markup != nil {
			rows = append(rows, markup.InlineKeyboard...)
		}
	}
	footer += fmt.Sprintf("\n%d examined rows omitted for message length.", omitted)
	if len(items) == 0 && selection.Known && len(selection.Entries) == 0 {
		lines = append(lines, "No registered loops on this device.")
	}
	rows = append(rows, telegram.RefreshKeyboard(data))
	return telegramStatusCard{Text: header + "\n" + strings.Join(lines, "\n") + "\n" + footer, Markup: &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}}
}

func telegramRefreshAck(ctx context.Context, cfg telegramPollConfig, id, text string) {
	if ctx.Err() != nil || len(id) == 0 || len(id) > 256 {
		return
	}
	child, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	_ = cfg.Client.AnswerCallbackQuery(child, telegram.AnswerCallbackQueryRequest{CallbackQueryID: id, Text: text})
}

func handleTelegramRefresh(e env, cfg telegramPollConfig, rec telegram.PairingRecord, u telegram.Update) {
	ctx, cancel := context.WithTimeout(e.ctx, telegramRefreshBudget)
	defer cancel()
	cb := u.CallbackQuery
	m := u.CallbackStatus
	if cb == nil {
		return
	}
	scope, valid := telegram.DecodeRefresh(cb.Data)
	if !valid || m == nil || !m.AuthorBot || m.AuthorID != rec.BotID || m.ChatID != rec.AllowedChatID || m.Date > cfg.Now().Unix() || m.RefreshData != cb.Data || cb.Data != telegram.RefreshData(rec, scope) {
		telegramRefreshAck(ctx, cfg, cb.ID, "This card cannot be refreshed; send /status.")
		return
	}
	r := refreshRuntime(cfg)
	if !r.admit(cb.ID, r.Clock()) {
		telegramRefreshAck(ctx, cfg, cb.ID, "Wait before refreshing again.")
		return
	}
	card, ok := collectTelegramStatus(ctx, cfg, r, rec, *m, &scope)
	if !ok {
		telegramRefreshAck(ctx, cfg, cb.ID, "Status unavailable or changed; send /status again.")
		return
	}
	if ctx.Err() != nil {
		return
	}
	editCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	_, err := cfg.Client.EditMessageText(editCtx, telegram.EditMessageTextRequest{ChatID: m.ChatID, MessageID: m.MessageID, Text: card.Text, ReplyMarkup: card.Markup}, *m, cfg.Now())
	stop()
	text := "Status updated"
	if err != nil {
		text = "Update unconfirmed; tap Refresh again."
		var api *telegram.APIError
		if errors.As(err, &api) {
			text = "Could not update this card; send /status for a new one."
			r.rateLimit(err)
		}
	}
	telegramRefreshAck(ctx, cfg, cb.ID, text)
}

func sendTelegramStatusCard(e env, cfg telegramPollConfig, rec telegram.PairingRecord, m *telegram.StatusMessage) {
	if m == nil || m.AuthorBot || m.AuthorID != rec.AllowedUserID || m.ChatID != rec.AllowedChatID || m.Date > cfg.Now().Unix() {
		return
	}
	ctx, cancel := context.WithTimeout(e.ctx, telegramRefreshBudget)
	defer cancel()
	card, ok := collectTelegramStatus(ctx, cfg, refreshRuntime(cfg), rec, *m, nil)
	if !ok || ctx.Err() != nil {
		return
	}
	sendCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	defer stop()
	// Never redirect a scoped card into the main DM or retry an unknown send.
	_, _ = cfg.Client.SendMessage(sendCtx, telegram.SendMessageRequest{ChatID: rec.AllowedChatID, MessageThreadID: m.ThreadID, Text: card.Text, ReplyMarkup: card.Markup})
}
