package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/telegram"
)

func TestTelegramStatusSeparatesPairingFromPolling(t *testing.T) {
	for _, state := range []string{"off", "held", "current", "unknown", "unpaired", "invalid"} {
		t.Run(state, func(t *testing.T) {
			t.Setenv(telegram.TokenEnv, "")
			dir := t.TempDir()
			if state != "unpaired" {
				dir = setupPairedTelegramDir(t, "123456789:EXAMPLE_GUIDANCE_TOKEN", time.Now().UTC())
			}
			switch state {
			case "held", "current":
				l, err := lock.AcquireNamed(dir, telegramPollLock)
				if err != nil {
					t.Fatal(err)
				}
				defer l.Release()
				stubPollerBuild(t, "installed-digest")
				if state == "current" {
					writePollerBuild(t, dir, telegramPollerBuild{PID: os.Getpid(), Version: "main-0123456789ab", Digest: "installed-digest", StartedAt: time.Now().UTC()})
				}
			case "unknown":
				if err := os.Mkdir(filepath.Join(dir, telegramPollLock+".lock"), 0700); err != nil {
					t.Fatal(err)
				}
			case "invalid":
				if err := os.WriteFile(filepath.Join(dir, telegram.PairingFile), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out, errs bytes.Buffer
			code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"status", "--dir", dir})
			if state == "invalid" {
				if code != exitFailed || strings.Contains(out.String(), "paired to") {
					t.Fatalf("%d %s %s", code, &out, &errs)
				}
				return
			}
			if code != exitOK {
				t.Fatalf("%d %s", code, &errs)
			}
			want := map[string]string{"off": "Poller: not running; /status, /help and phone buttons receive no response", "held": "Poller: a poller from a different or unknown build is running", "current": "Poller: running on the installed build (poll lock held; Telegram connectivity and replies unverified)", "unknown": "Poller: unknown", "unpaired": "not paired"}[state]
			if !strings.Contains(out.String(), want) {
				t.Fatalf("missing %q: %s", want, &out)
			}
			if strings.Contains(out.String(), "from the phone work") {
				t.Fatal("lock evidence claimed delivery")
			}
			if state == "off" {
				for _, s := range []string{"Outgoing alerts", "run it yourself", "--dir", "/status again"} {
					if !strings.Contains(out.String(), s) {
						t.Fatalf("missing %q: %s", s, &out)
					}
				}
			}
			if state == "unknown" && strings.Contains(out.String(), "Poller: not running") {
				t.Fatal("unknown reported as off")
			}
		})
	}
}

func TestTelegramServiceStatusUnknownIsNotAbsent(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: a background service for the Telegram poller is not supported on Windows")
	}
	home := t.TempDir()
	t.Setenv("HOME", home)
	old := telegramServiceGOOS
	telegramServiceGOOS = "linux"
	t.Cleanup(func() { telegramServiceGOOS = old })
	if err := os.WriteFile(filepath.Join(home, ".config"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, errs bytes.Buffer
	code := telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, []string{"service", "status", "--dir", t.TempDir()})
	if code != exitOK || !strings.Contains(out.String(), "Service: unknown") || strings.Contains(out.String(), "Service: not installed") {
		t.Fatalf("%d %s %s", code, &out, &errs)
	}
}

func TestTelegramGuidanceCommandsExist(t *testing.T) {
	for _, args := range [][]string{{"poll", "--help"}, {"service", "install", "--help"}, {"service", "status", "--help"}} {
		var out, errs bytes.Buffer
		telegramCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args)
		for _, flag := range []string{"-dir", "-registry"} {
			if !strings.Contains(errs.String(), flag) {
				t.Fatalf("%v lacks %s: %s", args, flag, &errs)
			}
		}
	}
}
