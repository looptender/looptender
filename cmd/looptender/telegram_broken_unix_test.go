//go:build unix

package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/telegram"
)

const brokenTokenSecret = "example-token"

func telegramFile(t *testing.T, name string) string {
	t.Helper()
	dir, err := awayTelegramDir()
	if err != nil {
		t.Fatal(err)
	}
	return filepath.Join(dir, name)
}

func answerTelegram(status int, body string) func(http.ResponseWriter) {
	return func(w http.ResponseWriter) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}
}

type brokenTelegram struct {
	name  string
	words string
	local bool
	apply func(t *testing.T, tg *telegramCapture)
}

func brokenTelegrams() []brokenTelegram {
	rewrite := func(file, body string, mode os.FileMode) func(*testing.T, *telegramCapture) {
		return func(t *testing.T, _ *telegramCapture) {
			path := telegramFile(t, file)
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(path, mode); err != nil {
				t.Fatal(err)
			}
		}
	}
	remove := func(file string) func(*testing.T, *telegramCapture) {
		return func(t *testing.T, _ *telegramCapture) {
			if err := os.Remove(telegramFile(t, file)); err != nil {
				t.Fatal(err)
			}
		}
	}
	refuse := func(status int, body string) func(*testing.T, *telegramCapture) {
		return func(_ *testing.T, tg *telegramCapture) { tg.setFault(answerTelegram(status, body)) }
	}
	return []brokenTelegram{
		{"pairing lost", "no Telegram chat is paired", true, remove(telegram.PairingFile)},
		{"pairing unreadable", "pairing cannot be read", true, rewrite(telegram.PairingFile, "{", 0o600)},
		{"token lost", "bot token is missing", true, remove(telegram.TokenFile)},
		{"token empty", "bot token cannot be read", true, rewrite(telegram.TokenFile, "\n", 0o600)},
		{"token malformed", "is not a bot token", true, rewrite(telegram.TokenFile, telegram.TokenEnv+"=example-token\n", 0o600)},
		{"token readable by others", "can be read by others", true, rewrite(telegram.TokenFile, telegram.TokenEnv+"=123456:example-token\n", 0o644)},
		{"token refused", "Telegram refused the saved bot token (HTTP 401, code 401", false, refuse(401, `{"ok":false,"error_code":401}`)},
		{"token unknown", "Telegram refused the saved bot token (HTTP 404, code 404", false, refuse(404, `{"ok":false,"error_code":404}`)},
		{"bot blocked", "write to the paired chat (HTTP 403, code 403", false, refuse(403, `{"ok":false,"error_code":403}`)},
	}
}

func (s studioAwayWorld) telegramSurfaces(t *testing.T) map[string]string {
	t.Helper()
	s.w.h.changes.reader.now = time.Now
	out := map[string]string{}
	_, out["away status"], _ = s.cmd("away", "status")
	_, out["away status --json"], _ = s.cmd("away", "status", "--json")
	_, out["away summary"], _ = s.cmd("away", "summary")
	_, out["status"], _ = s.cmd("status", "-c", s.cfg)
	_, out["doctor"], _ = s.cmd("doctor", "-c", s.cfg, "--offline")
	s.w.h.studio.forget()
	rec := s.w.request(http.MethodGet, studioSnapshotPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("snapshot = %d %s", rec.Code, rec.Body)
	}
	studioValidateServed(t, "snapshot", rec.Body.Bytes())
	var snap struct {
		Host struct {
			Level   string   `json:"level"`
			Message string   `json:"message"`
			Notices []string `json:"notices"`
		} `json:"host"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &snap); err != nil {
		t.Fatal(err)
	}
	out["studio snapshot"] = strings.Join(snap.Host.Notices, "\n")
	set := s.w.request(http.MethodGet, studioSettingsPath, "", nil)
	studioValidateServed(t, "settingsDoc", set.Body.Bytes())
	var settings struct {
		Host          json.RawMessage `json:"host"`
		Notifications struct {
			Problem string `json:"problem"`
		} `json:"notifications"`
	}
	if err := json.Unmarshal(set.Body.Bytes(), &settings); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(settings.Host), "Telegram") {
		t.Errorf("the settings host card speaks of Telegram: %s", settings.Host)
	}
	out["studio settings"] = settings.Notifications.Problem
	var menu []string
	for _, n := range s.w.h.changes.reader.read(t.Context(), false).Notices {
		menu = append(menu, n.Text)
	}
	out["menu notices"] = strings.Join(menu, "\n")
	for name, text := range out {
		for _, private := range []string{brokenTokenSecret, "example_looptender_bot"} {
			if strings.Contains(text, private) {
				t.Fatalf("%s carries %q:\n%s", name, private, text)
			}
		}
	}
	return out
}

func reportRefusal(t *testing.T, cfg *config.Config) {
	t.Helper()
	_ = reporter(quietEnv(), cfg).Report(t.Context(), report.Event{Type: "await_user", Loop: cfg.Loop.Name, Text: "example", At: awayT0, Data: map[string]any{"hold": away.HoldRefused}})
}

func TestABrokenTelegramPairingOrTokenShowsWhereAPersonLooks(t *testing.T) {
	for _, broken := range brokenTelegrams() {
		t.Run(broken.name, func(t *testing.T) {
			s := newStudioAwayWorld(t, true, true, nil)
			s.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
			bb, tg, cfg := s.permissionSetup(t, onePrompt())
			s.afk(t, "--level", "routine", "--for", "2h")
			for name, text := range s.telegramSurfaces(t) {
				if strings.Contains(text, broken.words) {
					t.Fatalf("%s reports a working pairing as broken:\n%s", name, text)
				}
			}
			pairing, _ := os.ReadFile(telegramFile(t, telegram.PairingFile))
			token, _ := os.ReadFile(telegramFile(t, telegram.TokenFile))
			broken.apply(t, tg)
			sent := len(tg.all())
			s.checkAt(cfg, time.Minute)
			reportRefusal(t, cfg)
			if broken.local && len(tg.all()) != sent {
				t.Fatal("a notice was sent with a pairing or token that cannot be used")
			}
			surfaces := s.telegramSurfaces(t)
			for name, text := range surfaces {
				switch name {
				case "away status --json":
					if !strings.Contains(text, `"telegramNotices"`) {
						t.Errorf("%s hides it:\n%s", name, text)
					}
				default:
					if !strings.Contains(text, broken.words) {
						t.Errorf("%s hides it:\n%s", name, text)
					}
				}
			}
			if n, _ := s.record(t).ForwardsFailed(); n != 1 {
				t.Errorf("notices counted as failed = %d", n)
			}
			if text := surfaces["away status"]; !strings.Contains(text, "your phone") {
				t.Errorf("away status hides the prompt that was not sent:\n%s", text)
			}
			if !strings.Contains(surfaces["doctor"], "[error] telegram.notices") {
				t.Errorf("doctor does not call it an error:\n%s", surfaces["doctor"])
			}
			if len(bb.answered()) != 0 {
				t.Errorf("a prompt was answered: %v", bb.answered())
			}
			if t.Failed() {
				return
			}
			tg.setFault(nil)
			write(t, telegramFile(t, telegram.PairingFile), string(pairing), 0o600)
			write(t, telegramFile(t, telegram.TokenFile), string(token), 0o600)
			if err := os.Chmod(telegramFile(t, telegram.TokenFile), 0o600); err != nil {
				t.Fatal(err)
			}
			for i := 2; i < 8; i++ {
				s.checkAt(cfg, time.Duration(i)*time.Minute)
			}
			for name, text := range s.telegramSurfaces(t) {
				if strings.Contains(text, broken.words) || strings.Contains(text, "not sent to your phone") {
					t.Errorf("%s still reports it after the repair:\n%s", name, text)
				}
			}
			if len(tg.prompts()) == 0 {
				t.Error("the waiting prompt was not sent after the repair")
			}
		})
	}
}

func TestANetworkOutageIsNotABrokenTelegramPairing(t *testing.T) {
	for name, fault := range map[string]func(http.ResponseWriter){
		"no connection": nil,
		"dropped":       dropConnection,
		"server error":  answerTelegram(502, "bad gateway"),
		"proxy refusal": answerTelegram(403, "<html>example proxy</html>"),
	} {
		t.Run(name, func(t *testing.T) {
			s := newStudioAwayWorld(t, true, true, nil)
			s.useConfig(t, "  report: {events: [handoff, degraded, recovered, stop, await_user]}\n")
			_, tg, cfg := s.permissionSetup(t, onePrompt())
			s.afk(t, "--level", "routine", "--for", "2h")
			restore := func() {}
			if fault == nil {
				restore = refuseTelegram(t)
			}
			tg.setFault(fault)
			s.checkAt(cfg, time.Minute)
			surfaces := s.telegramSurfaces(t)
			for _, name := range []string{"away status", "away summary", "status", "doctor"} {
				if !strings.Contains(surfaces[name], "The pairing and token were not refused") {
					t.Errorf("%s hides the outage:\n%s", name, surfaces[name])
				}
			}
			for _, name := range []string{"studio snapshot", "menu notices"} {
				if strings.Contains(surfaces[name], "Telegram") {
					t.Errorf("%s raises an outage that just began:\n%s", name, surfaces[name])
				}
			}
			if strings.Contains(surfaces["doctor"], "[error] telegram.notices") || !strings.Contains(surfaces["doctor"], "[warning] telegram.notices") {
				t.Errorf("doctor calls an outage broken:\n%s", surfaces["doctor"])
			}
			tg.setFault(nil)
			restore()
			reportRefusal(t, cfg)
			if text := s.telegramSurfaces(t)["away status"]; strings.Contains(text, "could not be reached") {
				t.Errorf("the outage is still reported after an accepted notice:\n%s", text)
			}
		})
	}
}

func TestAnUnpairedReportLoopReachesStudioAndTheMenu(t *testing.T) {
	s := newStudioAwayWorld(t, true, true, nil)
	s.useConfig(t, "  report: {format: telegram, events: [await_user]}\n")
	cfg, err := config.Load(s.cfg)
	if err != nil {
		t.Fatal(err)
	}
	stateDir, err := canonicalFuturePath(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join(s.dir, "canonical-registry")
	if _, err := registry.Add(directory, cfg.Loop.Name, s.cfg, stateDir); err != nil {
		t.Fatal(err)
	}
	s.w.h.changes.reader.directory = directory
	if text := s.telegramSurfaces(t)["menu notices"]; strings.Contains(text, "Telegram") {
		t.Fatalf("a loop that sent nothing is reported: %s", text)
	}
	reportRefusal(t, cfg)
	surfaces := s.telegramSurfaces(t)
	for _, name := range []string{"status", "studio snapshot", "menu notices"} {
		if !strings.Contains(surfaces[name], "its last Telegram notice was not sent") {
			t.Errorf("%s hides a loop whose pairing is gone:\n%s", name, surfaces[name])
		}
	}
}

func TestAnUrgentQuestionSaysTheTelegramPairingIsBroken(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	enableAwayLoop(t, f.stateDir, nil)
	f.afk(t, "--level", "routine", "--for", "8h")
	pairAwayTelegram(t, f)
	if err := os.Remove(telegramFile(t, telegram.TokenFile)); err != nil {
		t.Fatal(err)
	}
	if code, out, errs := f.askUrgent(t, exampleQuestion); code != exitOK || !strings.Contains(out, "the Telegram pairing or token on this device cannot be used") {
		t.Fatalf("ask = %d %q %s", code, out, errs)
	}
	if n, _ := f.record(t).ForwardsFailed(); n != 1 {
		t.Fatalf("notices counted as failed = %d", n)
	}
}

func TestSettingsShowABrokenTelegramChannelAsOff(t *testing.T) {
	f := newAwayFixture(t, awayT0)
	pairAwayTelegram(t, f)
	dir, _ := awayTelegramDir()
	find := func() (studioNotificationChannel, bool) {
		channels, _ := readStudioNotificationChannels(filepath.Join(f.dir, "registry"), dir)
		i := slices.IndexFunc(channels, func(c studioNotificationChannel) bool { return c.Preset == "telegram" })
		if i < 0 {
			return studioNotificationChannel{}, false
		}
		return channels[i], true
	}
	if c, ok := find(); !ok || !c.Enabled {
		t.Fatalf("a working pairing = %+v %t", c, ok)
	}
	write(t, telegramFile(t, telegram.PairingFile), "{", 0o600)
	if c, ok := find(); !ok || c.Enabled {
		t.Fatalf("an unreadable pairing = %+v %t", c, ok)
	}
}
