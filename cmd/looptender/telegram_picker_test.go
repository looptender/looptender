package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/telegram"
)

func pickerLoop(t *testing.T, dir, name string, ctl control.File, archived bool) registry.Entry {
	t.Helper()
	cfg := filepath.Join(t.TempDir(), "looptender.yaml")
	body := "version: 1\nloop:\n  name: " + name + "\n  state_dir: state\n  adapter: bb\n  provider: example\n  bb: {thread: thr_example, cli: nonexistent-provider-fixture}\n  prompt_file: private-missing-task.txt\n"
	if err := os.WriteFile(cfg, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := registryRun(t, dir, "add", "-c", cfg); code != 0 {
		t.Fatalf("add: %d %s %s", code, out, errs)
	}
	f, err := registry.Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range f.Entries {
		if e.Loop != name {
			continue
		}
		if err := control.Save(e.StateDir, ctl); err != nil {
			t.Fatal(err)
		}
		if archived {
			if _, _, err := control.ArchiveLoop(e.StateDir, "", time.Now(), nil); err != nil {
				t.Fatal(err)
			}
		}
		return e
	}
	t.Fatalf("%s is not registered", name)
	return registry.Entry{}
}

func realPickerFixture(t *testing.T) (*refreshFixture, string) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "registry")
	f := newRefreshFixture(t, 0)
	f.cfg.RegistryDir = dir
	f.cfg.DaemonQuery = inspectDaemon
	r := f.cfg.Refresh
	r.Registry = registry.Load
	r.Read = readTelegramStatusItem
	r.Binding = func(e registry.Entry) bool { _, ok := clientConfig(e); return ok }
	return f, dir
}

func TestTelegramPickerAHeldLoopIsReachedPastItsArchivedPredecessor(t *testing.T) {
	f, dir := realPickerFixture(t)
	held := control.File{Enabled: true, Paused: true, AwaitingUser: true}
	old := pickerLoop(t, dir, "example-coordinator", held, true)
	pickerLoop(t, dir, "example-coordinator-2", held, false)

	f.say(t, 30, "/status")
	list := f.sent[0]
	live, archived := strings.Index(list.Text, "\n1. example-coordinator-2: paused ("), strings.Index(list.Text, "\n2. example-coordinator: archived (")
	if live < 0 || archived < live {
		t.Fatalf("list:\n%s", list.Text)
	}
	if strings.Contains(list.Text[archived:], "check: ") {
		t.Fatalf("an archived row speaks of its checks:\n%s", list.Text)
	}

	f.tapCard(t, "example-live", list.ReplyMarkup, list.ReplyMarkup.InlineKeyboard[0][0].CallbackData)
	if got := layoutLabels(f.editMarkups[0]); got != "[Resume…] [Stop] [Refresh | All loops]" {
		t.Fatalf("live card = %s", got)
	}
	if strings.Contains(f.editTexts[0], "No Resume") {
		t.Fatalf("live card:\n%s", f.editTexts[0])
	}

	f.clock = f.clock.Add(3 * time.Second)
	f.tapCard(t, "example-archived", list.ReplyMarkup, list.ReplyMarkup.InlineKeyboard[0][1].CallbackData)
	card := f.editMarkups[1]
	if got := layoutLabels(card); got != "[Stop] [Refresh | All loops]" {
		t.Fatalf("archived card = %s", got)
	}
	for _, want := range []string{"example-coordinator: archived (", telegram.NoResumeText(telegram.NoResumeArchived) + " Tap All loops to see the others."} {
		if !strings.Contains(f.editTexts[1], want) {
			t.Fatalf("archived card lacks %q:\n%s", want, f.editTexts[1])
		}
	}

	f.tapCard(t, "example-stop", card, buttonData(t, card, "Stop"))
	ctl, err := control.Load(old.StateDir)
	if err != nil || !ctl.Stop || !registrationArchived(old.StateDir, ctl) {
		t.Fatalf("Stop on an archived loop: %+v %v", ctl, err)
	}
}

func TestTelegramPickerOneLoopReadInTimeIsStillAList(t *testing.T) {
	f := newRefreshFixture(t, 2)
	f.afterRead = func() { f.clock = f.clock.Add(telegramReadBudget + 10*time.Millisecond) }
	f.say(t, 30, "/status")
	card := f.sent[0]
	if f.reads != 1 || layoutLabels(card.ReplyMarkup) != "[1 example-000] [Refresh]" {
		t.Fatalf("reads=%d keyboard=%s", f.reads, layoutLabels(card.ReplyMarkup))
	}
	if !strings.Contains(card.Text, "\n1. example-000: ") || !strings.Contains(card.Text, "1 not examined (time budget)") {
		t.Fatalf("text:\n%s", card.Text)
	}
}

func TestTelegramPickerArchivedLoopsNeverTakeALiveLoopsPlace(t *testing.T) {
	f := newRefreshFixture(t, 40)
	f.cfg.Refresh.Rank = func(e registry.Entry, _ time.Time) int {
		switch {
		case e.Loop < "example-020":
			return telegramRankArchived
		case e.Loop == "example-039":
			return telegramRankNeedsPerson
		}
		return telegramRankLive
	}
	f.say(t, 30, "/status")
	text := f.sent[0].Text
	if f.reads != telegramRefreshLimit || !strings.Contains(text, "\n1. example-039: ") {
		t.Fatalf("reads=%d\n%s", f.reads, text)
	}
	for i := 0; i < telegramRefreshLimit-1; i++ {
		if want := fmt.Sprintf("\n%d. example-%03d: ", i+2, i+20); !strings.Contains(text, want) {
			t.Fatalf("missing %q in:\n%s", want, text)
		}
	}
	f.say(t, 31, "/status")
	if f.sent[1].Text != text {
		t.Fatal("the order changed between two cards")
	}
}

func TestTelegramPickerSlowOrderingStopsAtItsBudget(t *testing.T) {
	f := newRefreshFixture(t, 6)
	ranked := 0
	f.cfg.Refresh.Rank = func(registry.Entry, time.Time) int {
		ranked++
		f.clock = f.clock.Add(telegramOrderBudget / 2)
		return telegramRankArchived
	}
	f.say(t, 30, "/status")
	if ranked != 2 || f.reads != 6 || !strings.Contains(f.sent[0].Text, "\n1. example-002: ") {
		t.Fatalf("ranked=%d reads=%d\n%s", ranked, f.reads, f.sent[0].Text)
	}
}

func TestTelegramPickerRank(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "registry")
	for i, tc := range []struct {
		name     string
		ctl      control.File
		archived bool
		want     int
	}{
		{"waiting for a person", control.File{Enabled: true, AwaitingUser: true}, false, telegramRankNeedsPerson},
		{"paused and waiting", control.File{Enabled: true, Paused: true, AwaitingUser: true}, false, telegramRankNeedsPerson},
		{"running", control.File{Enabled: true}, false, telegramRankLive},
		{"paused", control.File{Enabled: true, Paused: true}, false, telegramRankLive},
		{"stopped", control.File{Enabled: true, Stop: true, AwaitingUser: true}, false, telegramRankLive},
		{"superseded", control.File{Enabled: true, AwaitingUser: true, SupersededBy: "example-next"}, false, telegramRankLive},
		{"archived and waiting", control.File{Enabled: true, AwaitingUser: true}, true, telegramRankArchived},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := pickerLoop(t, dir, fmt.Sprintf("example-rank-%d", i), tc.ctl, tc.archived)
			if got := rankTelegramLoop(e, time.Now()); got != tc.want {
				t.Fatalf("rank = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestTelegramPickerCardSaysWhyThereIsNoResume(t *testing.T) {
	for i, tc := range []struct {
		name   string
		ctl    control.File
		reason string
	}{
		{"superseded", control.File{Enabled: true, Paused: true, SupersededBy: "example-next"}, telegram.NoResumeSuperseded},
		{"turned off", control.File{Paused: true}, telegram.NoResumeDisabled},
		{"turned off and stopped", control.File{Stop: true}, telegram.NoResumeDisabled},
		{"not held", control.File{Enabled: true}, telegram.NoResumeNotHeld},
		{"held", control.File{Enabled: true, Paused: true}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := realPickerFixture(t)
			name := fmt.Sprintf("example-a%d", i)
			e := pickerLoop(t, dir, name, tc.ctl, false)
			want := telegram.NoResumeText(tc.reason)
			f.say(t, 30, "/status")
			if text := f.sent[0].Text; (want != "" && !strings.Contains(text, want+"\n")) || strings.Contains(text, "All loops") || (want == "" && strings.Contains(text, "No Resume")) {
				t.Fatalf("the only loop's card:\n%s", text)
			}
			pickerLoop(t, dir, "example-z", control.File{Enabled: true}, false)
			f.say(t, 31, "/status")
			list := f.sent[1]
			if strings.Contains(list.Text, "No Resume") {
				t.Fatalf("list:\n%s", list.Text)
			}
			f.tapCard(t, "example-pick", list.ReplyMarkup, buttonData(t, list.ReplyMarkup, "1 "+name))
			if want != "" && !strings.Contains(f.editTexts[0], want+" Tap All loops to see the others.") {
				t.Fatalf("picked card:\n%s", f.editTexts[0])
			}
			f.rec.TopicsEnabled, f.rec.LoopTopics = true, map[string]int64{name: 9}
			card, ok := collectTelegramStatus(context.Background(), f.cfg, f.cfg.Refresh, f.rec, telegram.StatusMessage{Date: f.clock.Unix(), ThreadID: 9}, nil)
			if !ok || (want != "" && !strings.Contains(card.Text, want+" Send /status in the main chat to see all loops.")) {
				t.Fatalf("topic card for %s: %v\n%s", e.Loop, ok, card.Text)
			}
		})
	}
	item := readTelegramStatusItem(context.Background(), telegramPollConfig{RegistryDir: t.TempDir(), DaemonQuery: inspectDaemon}, registry.Entry{ID: "loop_00000000000000000000000000000001", Loop: "example-gone"}, time.Now())
	if item.NoResume != telegram.NoResumeUnavailable || item.CanResume || telegram.NoResumeText(item.NoResume) == "" {
		t.Fatalf("unreadable loop: %+v", item)
	}
}

func TestTelegramPickerAnArchivedLoopOffersOnlyAStopThatIsNotSavedYet(t *testing.T) {
	for _, tc := range []struct {
		name string
		ctl  control.File
		want string
	}{
		{"waiting for a person", control.File{Enabled: true, AwaitingUser: true}, "[Stop] [Refresh]"},
		{"turned off", control.File{}, "[Stop] [Refresh]"},
		{"stopped", control.File{Enabled: true, Stop: true}, "[Refresh]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, dir := realPickerFixture(t)
			pickerLoop(t, dir, "example-old", tc.ctl, true)
			f.say(t, 30, "/status")
			if got := layoutLabels(f.sent[0].ReplyMarkup); got != tc.want {
				t.Fatalf("keyboard = %s, want %s", got, tc.want)
			}
			if !strings.Contains(f.sent[0].Text, telegram.NoResumeText(telegram.NoResumeArchived)) {
				t.Fatalf("text:\n%s", f.sent[0].Text)
			}
		})
	}
}

func TestTelegramPickerAnArchivedLoopSaysSoWithoutItsConfiguration(t *testing.T) {
	f, dir := realPickerFixture(t)
	old := pickerLoop(t, dir, "example-old", control.File{Enabled: true, Paused: true}, true)
	if err := os.Remove(old.ConfigPath); err != nil {
		t.Fatal(err)
	}
	f.say(t, 30, "/status")
	card := f.sent[0]
	if !strings.Contains(card.Text, "example-old: archived\n"+telegram.NoResumeText(telegram.NoResumeArchived)) || layoutLabels(card.ReplyMarkup) != "[Refresh]" {
		t.Fatalf("%s\n%s", layoutLabels(card.ReplyMarkup), card.Text)
	}
}
