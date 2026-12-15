package main

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

func layoutLabels(m *telegram.InlineKeyboardMarkup) string {
	if m == nil {
		return "none"
	}
	var rows []string
	for _, row := range m.InlineKeyboard {
		var labels []string
		for _, b := range row {
			labels = append(labels, b.Text)
		}
		rows = append(rows, "["+strings.Join(labels, " | ")+"]")
	}
	return strings.Join(rows, " ")
}

func (f *refreshFixture) say(t *testing.T, id int64, text string) {
	t.Helper()
	m := f.message(id, f.clock.Unix(), true)
	delete(m, "reply_markup")
	m["text"] = text
	f.handle(decodeRefreshUpdate(t, map[string]any{"update_id": id, "message": m}))
}

func (f *refreshFixture) tapCard(t *testing.T, id string, card *telegram.InlineKeyboardMarkup, data string) {
	t.Helper()
	m := f.message(44, 1795000000, false)
	m["reply_markup"] = card
	f.handle(decodeRefreshUpdate(t, map[string]any{"update_id": 11, "callback_query": map[string]any{"id": id, "from": map[string]any{"id": 7001, "is_bot": false}, "message": m, "data": data}}))
}

func buttonData(t *testing.T, m *telegram.InlineKeyboardMarkup, label string) string {
	t.Helper()
	for _, row := range m.InlineKeyboard {
		for _, b := range row {
			if b.Text == label {
				return b.CallbackData
			}
		}
	}
	t.Fatalf("no %q button in %s", label, layoutLabels(m))
	return ""
}

func withResume(f *refreshFixture) {
	read := f.cfg.Refresh.Read
	f.cfg.Refresh.Read = func(ctx context.Context, cfg telegramPollConfig, e registry.Entry, now time.Time) telegram.LoopStatusItem {
		item := read(ctx, cfg, e, now)
		item.CanResume = true
		return item
	}
}

func TestTheStatusCardKeepsButtonsInShortRows(t *testing.T) {
	for _, tc := range []struct {
		loops  int
		resume bool
		want   string
	}{
		{0, false, "[Refresh]"},
		{1, false, "[Pause] [Stop] [Refresh]"},
		{1, true, "[Pause | Resume…] [Stop] [Refresh]"},
		{2, false, "[1 example-000 | 2 example-001] [Refresh]"},
		{5, true, "[1 example-000 | 2 example-001 | 3 example-002] [4 example-003 | 5 example-004] [Refresh]"},
		{16, true, "[1 example-000 | 2 example-001 | 3 example-002] [4 example-003 | 5 example-004 | 6 example-005] [7 example-006 | 8 example-007 | 9 example-008] [10 example-009 | 11 example-010 | 12 example-011] [13 example-012 | 14 example-013 | 15 example-014] [16 example-015] [Refresh]"},
	} {
		t.Run(fmt.Sprint(tc.loops, tc.resume), func(t *testing.T) {
			f := newRefreshFixture(t, tc.loops)
			if tc.resume {
				withResume(f)
			}
			f.say(t, 30, "/status")
			if len(f.sent) != 1 {
				t.Fatalf("sends = %d", len(f.sent))
			}
			card := f.sent[0]
			if got := layoutLabels(card.ReplyMarkup); got != tc.want {
				t.Fatalf("keyboard = %s\nwant       %s", got, tc.want)
			}
			for _, row := range card.ReplyMarkup.InlineKeyboard {
				if len(row) > telegram.MaxButtonsPerRow {
					t.Fatalf("a row of %d buttons", len(row))
				}
				for _, b := range row {
					if len(strings.Fields(b.Text)) > 2 || (b.Text == "Stop" && len(row) != 1) {
						t.Fatalf("button %q in row %s", b.Text, layoutLabels(card.ReplyMarkup))
					}
				}
			}
			if tc.loops > 1 && (!strings.Contains(card.Text, "\n1. example-000: ") || !strings.Contains(card.Text, "Tap a loop for its buttons.")) {
				t.Fatalf("list text:\n%s", card.Text)
			}
		})
	}
}

func TestPickingALoopShowsItsOwnButtonsOnTheSameCard(t *testing.T) {
	f := newRefreshFixture(t, 3)
	withResume(f)
	f.say(t, 30, "/status")
	list := f.sent[0].ReplyMarkup
	f.tapCard(t, "example-pick", list, buttonData(t, list, "2 example-001"))
	if len(f.sent) != 1 || f.edits != 1 {
		t.Fatalf("a pick sent %d messages and made %d edits", len(f.sent), f.edits)
	}
	picked := f.editMarkups[0]
	if got := layoutLabels(picked); got != "[Pause | Resume…] [Stop] [Refresh | All loops]" {
		t.Fatalf("picked keyboard = %s", got)
	}
	if !strings.Contains(f.editTexts[0], "example-001") || strings.Contains(f.editTexts[0], "example-000") {
		t.Fatalf("picked text:\n%s", f.editTexts[0])
	}
	id := f.file.Entries[1].ID
	for label, action := range map[string]string{"Pause": telegram.ActionPause, "Stop": telegram.ActionStop, "Resume…": telegram.ActionPrepareResume} {
		want, _ := telegram.EncodeControlCallback(telegram.ControlCallback{Action: action, RegistrationID: id, ExpectPrefix: "0123456789abcdef"})
		if got := buttonData(t, picked, label); got != want {
			t.Fatalf("%s carries %q, want the same control as before, %q", label, got, want)
		}
	}
	if buttonData(t, picked, "Refresh") != telegram.RefreshData(f.rec, id) {
		t.Fatal("the picked card's Refresh is not scoped to its loop")
	}
	f.clock = f.clock.Add(3 * time.Second)
	f.tapCard(t, "example-refresh", picked, buttonData(t, picked, "Refresh"))
	if f.edits != 2 || layoutLabels(f.editMarkups[1]) != layoutLabels(picked) || f.texts[len(f.texts)-1] != "Status updated" {
		t.Fatalf("refresh of a picked card: edits=%d %s %v", f.edits, layoutLabels(f.editMarkups[len(f.editMarkups)-1]), f.texts)
	}
	f.clock = f.clock.Add(3 * time.Second)
	f.tapCard(t, "example-back", picked, buttonData(t, picked, "All loops"))
	if f.edits != 3 || layoutLabels(f.editMarkups[2]) != layoutLabels(list) {
		t.Fatalf("All loops = %s, want %s", layoutLabels(f.editMarkups[len(f.editMarkups)-1]), layoutLabels(list))
	}
}

func TestAPickIsRefusedOffAStatusCardOrFromAnotherPairing(t *testing.T) {
	for _, tc := range []struct {
		name   string
		mutate func(f *refreshFixture, m map[string]any, cb map[string]any)
	}{
		{"wrong pairing", func(f *refreshFixture, m, cb map[string]any) { cb["data"] = "sl1:000000000000:a" }},
		{"not a status card", func(f *refreshFixture, m, cb map[string]any) { delete(m, "reply_markup") }},
		{"a topic message", func(f *refreshFixture, m, cb map[string]any) {
			f.rec.TopicsEnabled = true
			f.rec.LoopTopics = map[string]int64{f.file.Entries[0].Loop: 9}
			m["message_thread_id"] = 9
			m["is_topic_message"] = true
		}},
		{"another user", func(f *refreshFixture, m, cb map[string]any) {
			cb["from"] = map[string]any{"id": 7002, "is_bot": false}
		}},
		{"a person's message", func(f *refreshFixture, m, cb map[string]any) {
			m["from"] = map[string]any{"id": 7001, "is_bot": false}
		}},
		{"an unknown loop", func(f *refreshFixture, m, cb map[string]any) {
			cb["data"] = telegram.PickData(f.rec, "loop_0000000000000000000000000000ffff")
		}},
		{"an ID two registry entries share", func(f *refreshFixture, m, cb map[string]any) {
			f.file.Entries[1].ID = f.file.Entries[0].ID
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newRefreshFixture(t, 2)
			m := f.message(44, 1795000000, false)
			cb := map[string]any{"id": "example-pick", "from": map[string]any{"id": 7001, "is_bot": false}, "message": m, "data": telegram.PickData(f.rec, f.file.Entries[0].ID)}
			tc.mutate(f, m, cb)
			f.handle(decodeRefreshUpdate(t, map[string]any{"update_id": 11, "callback_query": cb}))
			if f.reads != 0 || f.edits != 0 || len(f.sent) != 0 {
				t.Fatalf("reads=%d edits=%d sends=%d", f.reads, f.edits, len(f.sent))
			}
		})
	}
}

func TestAPickChecksTheCardsChatItself(t *testing.T) {
	f := newRefreshFixture(t, 2)
	m := f.message(44, 1795000000, false)
	cb := map[string]any{"id": "example-pick", "from": map[string]any{"id": 7001, "is_bot": false}, "message": m, "data": telegram.PickData(f.rec, f.file.Entries[0].ID)}
	u := decodeRefreshUpdate(t, map[string]any{"update_id": 11, "callback_query": cb})
	if u.CallbackStatus == nil {
		t.Fatal("the card did not parse")
	}
	pick := func() { handleTelegramPick(env{ctx: context.Background()}, f.cfg, f.rec, u) }
	other := *u.CallbackStatus
	other.ChatID = 7002
	u.CallbackStatus = &other
	pick()
	if f.reads != 0 || f.edits != 0 {
		t.Fatalf("a card in another chat: reads=%d edits=%d", f.reads, f.edits)
	}
	other.ChatID = f.rec.AllowedChatID
	pick()
	if f.reads != 1 || f.edits != 1 {
		t.Fatalf("the paired chat: reads=%d edits=%d", f.reads, f.edits)
	}
}

func TestLoopsSharingANameShowTheirProject(t *testing.T) {
	f := newRefreshFixture(t, 3)
	f.file.Entries[1].Loop = f.file.Entries[0].Loop
	read := f.cfg.Refresh.Read
	f.cfg.Refresh.Read = func(ctx context.Context, cfg telegramPollConfig, e registry.Entry, now time.Time) telegram.LoopStatusItem {
		item := read(ctx, cfg, e, now)
		item.Project = map[string]string{f.file.Entries[0].ID: "example-api", f.file.Entries[1].ID: "example-web", f.file.Entries[2].ID: "example-docs"}[e.ID]
		return item
	}
	f.say(t, 30, "/status")
	text := f.sent[0].Text
	for _, want := range []string{"\n1. example-000 (example-api): ", "\n2. example-000 (example-web): ", "\n3. example-002: "} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	list := f.sent[0].ReplyMarkup
	f.tapCard(t, "example-pick", list, buttonData(t, list, "2 example-000"))
	if !strings.Contains(f.editTexts[0], "example-000 (example-web): ") || strings.Contains(f.editTexts[0], "example-api") {
		t.Fatalf("the picked card does not say which project:\n%s", f.editTexts[0])
	}
	stop, _ := telegram.EncodeControlCallback(telegram.ControlCallback{Action: telegram.ActionStop, RegistrationID: f.file.Entries[1].ID, ExpectPrefix: "0123456789abcdef"})
	if buttonData(t, f.editMarkups[0], "Stop") != stop {
		t.Fatal("Stop on the picked card is not the picked loop's")
	}
}

func TestANewStatusCardTakesTheButtonsOffTheLastOne(t *testing.T) {
	f := newRefreshFixture(t, 1)
	f.say(t, 30, "/status")
	if len(f.cleared) != 0 {
		t.Fatalf("the first card cleared %v", f.cleared)
	}
	f.say(t, 31, "/status")
	if len(f.sent) != 2 || fmt.Sprint(f.cleared) != "[55]" {
		t.Fatalf("second card: sends=%d cleared=%v", len(f.sent), f.cleared)
	}
	f.clearError = true
	f.say(t, 32, "/loops")
	if len(f.sent) != 3 || fmt.Sprint(f.cleared) != "[55 56]" {
		t.Fatalf("third card: sends=%d cleared=%v", len(f.sent), f.cleared)
	}
	f.clearError = false
	f.say(t, 33, "/status")
	if len(f.sent) != 4 || fmt.Sprint(f.cleared) != "[55 56 57]" {
		t.Fatalf("a failed clear was retried or blocked the next card: sends=%d cleared=%v", len(f.sent), f.cleared)
	}
	if layoutLabels(f.sent[3].ReplyMarkup) != "[Pause] [Stop] [Refresh]" {
		t.Fatalf("live card = %s", layoutLabels(f.sent[3].ReplyMarkup))
	}
}

func TestPlainTextGetsOneSpacedPointerToHelp(t *testing.T) {
	f := newRefreshFixture(t, 1)
	hints := func() int {
		n := 0
		for _, s := range f.sent {
			if s.Text == telegramHintText {
				if s.ReplyMarkup != nil {
					t.Fatalf("the hint carries buttons: %s", layoutLabels(s.ReplyMarkup))
				}
				n++
			}
		}
		return n
	}
	f.say(t, 30, "hello there")
	f.say(t, 31, "a second line of the same long paste")
	if hints() != 1 || len(f.sent) != 1 {
		t.Fatalf("plain text: hints=%d sends=%d", hints(), len(f.sent))
	}
	f.say(t, 32, "/nosuchcommand")
	if hints() != 1 || len(f.sent) != 1 {
		t.Fatalf("hints=%d sends=%d", hints(), len(f.sent))
	}
	f.clock = f.clock.Add(telegramHintSpacing)
	f.say(t, 33, "/nosuchcommand")
	if hints() != 2 {
		t.Fatalf("hints after the spacing = %d", hints())
	}
	f.clock = f.clock.Add(telegramHintSpacing)
	m := f.message(34, f.clock.Unix(), true)
	delete(m, "reply_markup")
	m["text"] = "hello"
	m["from"] = map[string]any{"id": 7002, "is_bot": false}
	f.handle(decodeRefreshUpdate(t, map[string]any{"update_id": 34, "message": m}))
	if hints() != 2 {
		t.Fatal("a stranger got a reply")
	}
	f.say(t, 35, "/help")
	if len(f.sent) != 3 || f.sent[2].Text != telegram.FormatHelpMessage(telegram.ModeAlerts) || f.sent[2].ReplyMarkup != nil {
		t.Fatalf("help = %+v", f.sent[len(f.sent)-1])
	}
}
