package main

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

const (
	telegramRefreshBudget = 3 * time.Second
	telegramCollectBudget = 500 * time.Millisecond
	telegramReadBudget    = 400 * time.Millisecond
	telegramOrderBudget   = 150 * time.Millisecond
	telegramRefreshLimit  = 16
	telegramHintSpacing   = time.Minute
	telegramHintText      = "I only answer commands. Send /help for the list."
)

const (
	telegramRankNeedsPerson = iota
	telegramRankLive
	telegramRankArchived
)

type telegramRefreshRuntime struct {
	Clock    func() time.Time
	Pairing  func(string) (telegram.PairingRecord, bool, error)
	Registry func(string) (registry.File, error)
	Binding  func(registry.Entry) bool
	Read     func(context.Context, telegramPollConfig, registry.Entry, time.Time) telegram.LoopStatusItem
	Describe func(registry.Entry) (project string, live bool)
	Rank     func(registry.Entry, time.Time) int
	next     time.Time
	seen     []telegramRefreshSeen
	cards    map[telegramCardPlace]int64
	hintNext time.Time
}
type telegramCardPlace struct {
	chat, thread int64
}
type telegramRefreshSeen struct {
	id string
	at time.Time
}

func newTelegramRefreshRuntime() *telegramRefreshRuntime {
	return &telegramRefreshRuntime{Clock: time.Now, Pairing: telegram.LoadPairing, Registry: registry.Load, Read: readTelegramStatusItem, Describe: describeTelegramLoop, Rank: rankTelegramLoop, Binding: func(e registry.Entry) bool { _, ok := clientHoldConfig(e); return ok }}
}

func rankTelegramLoop(entry registry.Entry, now time.Time) int {
	ctl, err := control.Load(entry.StateDir)
	if err != nil {
		return telegramRankLive
	}
	if registrationArchived(entry.StateDir, ctl) {
		return telegramRankArchived
	}
	if coordinatorStartOf(entry.Loop, entry.StateDir, ctl, now).unclear() {
		return telegramRankNeedsPerson
	}
	if ctl.Gate().Enabled && ctl.AwaitingUser && !ctl.Stop && !ctl.Completed && waitOf(entry.StateDir, ctl) == nil {
		return telegramRankNeedsPerson
	}
	return telegramRankLive
}

func (r *telegramRefreshRuntime) order(ctx context.Context, entries []registry.Entry, now time.Time) []registry.Entry {
	start := r.Clock()
	groups := make([][]registry.Entry, telegramRankArchived+1)
	for _, e := range entries {
		rank := telegramRankLive
		if len(entries) > 1 && ctx.Err() == nil && r.Clock().Sub(start) < telegramOrderBudget {
			rank = r.Rank(e, now)
		}
		groups[rank] = append(groups[rank], e)
	}
	return slices.Concat(groups...)
}

func describeTelegramLoop(entry registry.Entry) (string, bool) {
	if a, err := control.LoadArchive(entry.StateDir); err == nil && a != nil {
		if ctl, cerr := control.Load(entry.StateDir); cerr == nil && control.Archived(a, ctl) {
			return "", false
		}
	}
	cfg, err := config.Load(entry.ConfigPath)
	if err != nil {
		return "", true
	}
	project, _, _ := awayProjectOf(cfg.Loop)
	return project, true
}

func telegramNameTags(entries []registry.Entry, describe func(registry.Entry) (string, bool)) map[string]string {
	count := map[string]int{}
	for _, e := range entries {
		count[e.Loop]++
	}
	type live struct {
		entry   registry.Entry
		project string
	}
	byName := map[string][]live{}
	for _, e := range entries {
		if count[e.Loop] < 2 || describe == nil {
			continue
		}
		if project, ok := describe(e); ok {
			byName[e.Loop] = append(byName[e.Loop], live{e, project})
		}
	}
	tags := map[string]string{}
	for _, group := range byName {
		projects := map[string]int{}
		for _, l := range group {
			projects[l.project]++
		}
		short := map[string]int{}
		for _, l := range group {
			for _, o := range group {
				if o.entry.ID == l.entry.ID || o.project != l.project {
					continue
				}
				a, b := strings.TrimPrefix(l.entry.ID, "loop_"), strings.TrimPrefix(o.entry.ID, "loop_")
				n := 6
				for n < len(a) && n < len(b) && a[:n] == b[:n] {
					n++
				}
				short[l.project] = max(short[l.project], n)
			}
		}
		for _, l := range group {
			var parts []string
			if len(projects) > 1 && l.project != "" {
				parts = append(parts, telegram.RedactLoopName(l.project))
			}
			if n := short[l.project]; projects[l.project] > 1 && n > 0 {
				id := strings.TrimPrefix(l.entry.ID, "loop_")
				parts = append(parts, "#"+id[:min(n, len(id))])
			}
			if len(parts) > 0 {
				tags[l.entry.ID] = strings.Join(parts, " ")
			}
		}
	}
	return tags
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
	Picked  bool
}

func (s telegramStatusSelection) list() bool { return s.ID == "" && len(s.Entries) > 1 }

func selectTelegramStatus(rec telegram.PairingRecord, f registry.File, err error, thread int64, want string) (telegramStatusSelection, bool) {
	if thread == 0 && want != "" {
		if err != nil {
			return telegramStatusSelection{}, false
		}
		var matches []registry.Entry
		for _, e := range f.Entries {
			if e.ID == want {
				matches = append(matches, e)
			}
		}
		if len(matches) != 1 {
			return telegramStatusSelection{}, false
		}
		return telegramStatusSelection{ID: want, Entries: matches, Known: true, Picked: true}, true
	}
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
	want := ""
	if expectedScope != nil && m.ThreadID == 0 {
		want = *expectedScope
	}
	f, err := r.Registry(cfg.RegistryDir)
	selection, ok := selectTelegramStatus(rec, f, err, m.ThreadID, want)
	if !ok || expired() || (expectedScope != nil && *expectedScope != selection.ID) {
		return telegramStatusCard{}, false
	}
	var items []telegram.LoopStatusItem
	reason := "none"
	entries := r.order(ctx, selection.Entries, cfg.Now().UTC())
	for _, entry := range entries {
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
	if expired() {
		return telegramStatusCard{}, false
	}
	latest, paired, e := r.Pairing(cfg.Dir)
	if e != nil || !paired || !sameTelegramEpisode(rec, latest) || expired() {
		return telegramStatusCard{}, false
	}
	currentFile, currentErr := r.Registry(cfg.RegistryDir)
	current, valid := selectTelegramStatus(latest, currentFile, currentErr, m.ThreadID, want)
	if !valid || !reflect.DeepEqual(selection, current) || expired() {
		return telegramStatusCard{}, false
	}
	for i, item := range items {
		if item.Outcome == "available" || item.Outcome == "partial" {
			if expired() || !r.Binding(entries[i]) || expired() {
				return telegramStatusCard{}, false
			}
		}
	}
	now := cfg.Now().UTC()
	if m.Date <= 0 || m.Date > now.Unix() {
		return telegramStatusCard{}, false
	}
	controlsExpired := cfg.StaleAfter > 0 && now.Sub(time.Unix(m.Date, 0)) > cfg.StaleAfter
	var tags map[string]string
	if currentErr == nil {
		tags = telegramNameTags(currentFile.Entries, r.Describe)
	}
	if expired() {
		return telegramStatusCard{}, false
	}
	card := formatTelegramStatusCard(pollerDeviceLabel(cfg, latest), selection, items, reason, latest, now, controlsExpired, tags)
	if expired() {
		return telegramStatusCard{}, false
	}
	return card, true
}

func formatTelegramStatusCard(device string, selection telegramStatusSelection, items []telegram.LoopStatusItem, reason string, rec telegram.PairingRecord, now time.Time, expired bool, tags map[string]string) telegramStatusCard {
	header, _ := telegram.FormatStatusMessage(device, nil, time.Time{})
	header = strings.SplitN(header, "\n", 2)[0]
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
	reserve := utf8.RuneCountInString(header+footer) + 250
	var lines []string
	var rows, picks [][]telegram.InlineKeyboardButton
	var pickButtons []telegram.InlineKeyboardButton
	omitted := 0
	used := reserve
	for _, item := range items {
		if expired {
			item.CanPause, item.CanStop = false, false
		}
		if expired || item.Outcome == "unavailable" {
			item.CanResume = false
		}
		name := telegram.RedactLoopName(item.Loop)
		if name == "" {
			name = "loop"
		}
		shown := item
		if tag := tags[item.RegistrationID]; tag != "" {
			shown.Loop = name + " (" + tag + ")"
		}
		text, markup := telegram.FormatStatusMessage("", []telegram.LoopStatusItem{shown}, time.Time{})
		parts := strings.SplitN(text, "\n", 2)
		if len(parts) != 2 {
			omitted++
			continue
		}
		line := parts[1]
		if selection.list() {
			line = fmt.Sprintf("%d. %s", len(lines)+1, strings.TrimPrefix(line, "- "))
		}
		if used+utf8.RuneCountInString(line)+1 > telegram.MaxMessageRunes {
			omitted++
			continue
		}
		used += utf8.RuneCountInString(line) + 1
		lines = append(lines, line)
		if !selection.list() {
			if markup != nil {
				rows = append(rows, markup.InlineKeyboard...)
			}
			if why := telegram.NoResumeText(item.NoResume); why != "" {
				lines = append(lines, why+otherTelegramLoops(selection))
			}
			continue
		}
		if markup == nil && (expired || item.Archived || item.Outcome == "unavailable" || telegram.NoResumeText(item.NoResume) == "") {
			continue
		}
		if data := telegram.PickData(rec, item.RegistrationID); data != "" {
			pickButtons = append(pickButtons, telegram.InlineKeyboardButton{Text: fmt.Sprintf("%d %s", len(lines), telegram.TruncateRunes(name, 12)), CallbackData: data})
		}
	}
	picks = telegram.ButtonRows(pickButtons)
	rows = append(rows, picks...)
	footer += fmt.Sprintf("\n%d examined rows omitted for message length.", omitted)
	if len(items) == 0 && selection.Known && len(selection.Entries) == 0 {
		lines = append(lines, telegram.NoLoopsText(device))
	}
	if len(pickButtons) > 0 {
		lines = append(lines, "Tap a loop for its buttons.")
	}
	nav := telegram.RefreshKeyboard(telegram.RefreshData(rec, selection.ID))
	if selection.Picked {
		nav = append(nav, telegram.InlineKeyboardButton{Text: "All loops", CallbackData: telegram.PickData(rec, "")})
	}
	rows = append(rows, nav)
	return telegramStatusCard{Text: header + "\n" + strings.Join(lines, "\n") + "\n" + footer, Markup: &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}}
}

func otherTelegramLoops(s telegramStatusSelection) string {
	switch {
	case s.Picked:
		return " Tap All loops to see the others."
	case s.ID != "":
		return " Send /status in the main chat to see all loops."
	}
	return ""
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
	editTelegramStatusCard(ctx, cfg, rec, *m, cb.ID, scope)
}

func handleTelegramPick(e env, cfg telegramPollConfig, rec telegram.PairingRecord, u telegram.Update) {
	ctx, cancel := context.WithTimeout(e.ctx, telegramRefreshBudget)
	defer cancel()
	cb := u.CallbackQuery
	m := u.CallbackStatus
	if cb == nil {
		return
	}
	scope, valid := telegram.DecodePick(cb.Data)
	if !valid || m == nil || m.ThreadID != 0 || !m.AuthorBot || m.AuthorID != rec.BotID || m.ChatID != rec.AllowedChatID || m.Date > cfg.Now().Unix() || cb.Data != telegram.PickData(rec, scope) {
		telegramRefreshAck(ctx, cfg, cb.ID, "This card cannot change; send /status.")
		return
	}
	shown, shownValid := telegram.DecodeRefresh(m.RefreshData)
	if !shownValid || m.RefreshData != telegram.RefreshData(rec, shown) {
		telegramRefreshAck(ctx, cfg, cb.ID, "This card cannot change; send /status.")
		return
	}
	editTelegramStatusCard(ctx, cfg, rec, *m, cb.ID, scope)
}

func editTelegramStatusCard(ctx context.Context, cfg telegramPollConfig, rec telegram.PairingRecord, m telegram.StatusMessage, callbackID, scope string) {
	r := refreshRuntime(cfg)
	if !r.admit(callbackID, r.Clock()) {
		telegramRefreshAck(ctx, cfg, callbackID, "Wait before refreshing again.")
		return
	}
	card, ok := collectTelegramStatus(ctx, cfg, r, rec, m, &scope)
	if !ok {
		telegramRefreshAck(ctx, cfg, callbackID, "Status unavailable or changed; send /status again.")
		return
	}
	if ctx.Err() != nil {
		return
	}
	editCtx, stop := context.WithTimeout(ctx, 2*time.Second)
	_, err := cfg.Client.EditMessageText(editCtx, telegram.EditMessageTextRequest{ChatID: m.ChatID, MessageID: m.MessageID, Text: card.Text, ReplyMarkup: card.Markup}, m, cfg.Now())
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
	telegramRefreshAck(ctx, cfg, callbackID, text)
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
	sent, err := cfg.Client.SendMessage(sendCtx, telegram.SendMessageRequest{ChatID: rec.AllowedChatID, MessageThreadID: m.ThreadID, Text: card.Text, ReplyMarkup: card.Markup})
	if err != nil || sent.MessageID <= 0 {
		return
	}
	r := refreshRuntime(cfg)
	place := telegramCardPlace{rec.AllowedChatID, m.ThreadID}
	previous := r.cards[place]
	if r.cards == nil {
		r.cards = map[telegramCardPlace]int64{}
	}
	r.cards[place] = sent.MessageID
	if previous > 0 && previous != sent.MessageID {
		_ = cfg.Client.ClearKeyboard(sendCtx, rec.AllowedChatID, previous)
	}
}

func sendTelegramHint(e env, cfg telegramPollConfig, rec telegram.PairingRecord, threadID int64) {
	r := refreshRuntime(cfg)
	now := r.Clock()
	if now.Before(r.hintNext) {
		return
	}
	r.hintNext = now.Add(telegramHintSpacing)
	_, _ = sendTelegramReply(e.ctx, cfg.Client, telegram.SendMessageRequest{
		ChatID:             rec.AllowedChatID,
		MessageThreadID:    threadID,
		Text:               telegramHintText,
		LinkPreviewOptions: &telegram.LinkPreviewOptions{IsDisabled: true},
	})
}
