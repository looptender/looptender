//go:build unix

package report

import (
	"context"
	"errors"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/testexec"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func bbPushFixture(t *testing.T) (config.Report, string, string) {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "bb-fixture")
	t.Setenv("EXAMPLE_PUSH_DIR", dir)
	t.Setenv("BB_CLI", cli)
	testexec.Script(t, cli, `#!/bin/sh
printf '%s\n' "$*" >> "$EXAMPLE_PUSH_DIR/calls"
case "$1 $2" in
 'thread show') cat "$EXAMPLE_PUSH_DIR/meta";;
 'push-notifications thread') cat "$EXAMPLE_PUSH_DIR/level"
  if [ -f "$EXAMPLE_PUSH_DIR/before" ]; then printf 'broken' > "$EXAMPLE_PUSH_DIR/deliveries.json"; fi;;
 'push-notifications send')
  cat "$EXAMPLE_PUSH_DIR/deliveries.json" > "$EXAMPLE_PUSH_DIR/intent-at-send"
  printf '%s\n' "$BB_THREAD_ID" > "$EXAMPLE_PUSH_DIR/identity"
  printf 'send\n' >> "$EXAMPLE_PUSH_DIR/sends"
  if [ -f "$EXAMPLE_PUSH_DIR/corrupt" ]; then printf 'broken' > "$EXAMPLE_PUSH_DIR/deliveries.json"; fi
  if [ -f "$EXAMPLE_PUSH_DIR/hang" ]; then exec sleep 30; fi
  cat "$EXAMPLE_PUSH_DIR/reply"
  if [ -f "$EXAMPLE_PUSH_DIR/fail" ]; then exit 1; fi;;
 *) exit 90;;
esac
`)
	for name, raw := range map[string]string{"meta": bbPushMetaFixture, "level": bbPushLevelFixture, "reply": `{"ok":true,"channels":["web"]}`} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
	}
	pins := bbPushPins()
	pins.CLI = cli
	return config.Report{Format: "bb-push", Scheme: "bb-push", BBPush: &pins, Events: []string{"await_user", "child_error", "complete"}, Source: "Example device", Timeout: config.Duration{Duration: 3 * time.Second}}, dir, cli
}
func bbPushCount(dir string) int {
	b, _ := os.ReadFile(filepath.Join(dir, "sends"))
	return strings.Count(string(b), "send\n")
}
func TestBBPushConnectedTransportControls(t *testing.T) {
	for _, tc := range []struct {
		name, level, event string
		send               bool
	}{
		{"valid", "all", "complete", true}, {"input allowed", "input-only", "await_user", true}, {"error allowed", "input-only", "child_error", true}, {"muted", "muted", "await_user", false}, {"input completion", "input-only", "complete", false}, {"unselected", "all", "wake", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg, dir, _ := bbPushFixture(t)
			t.Setenv("BB_THREAD_ID", "thr_example_caller")
			os.WriteFile(filepath.Join(dir, "level"), []byte(strings.Replace(bbPushLevelFixture, `"all"`, `"`+tc.level+`"`, 1)), 0600)
			r, err := NewRecorded(cfg, dir)
			if err != nil {
				t.Fatal(err)
			}
			err = r.Report(context.Background(), Event{Type: tc.event, Loop: "Example loop", Text: "PRIVATE_TEXT", Data: map[string]any{"private": "PRIVATE_DATA"}})
			if tc.send {
				intent, _ := os.ReadFile(filepath.Join(dir, "intent-at-send"))
				if !strings.Contains(string(intent), "attempt_started") {
					t.Fatal("send before persisted intent")
				}
				if err != nil || bbPushCount(dir) != 1 {
					t.Fatalf("%v count %d", err, bbPushCount(dir))
				}
				h, e := LoadDeliveries(dir)
				if e != nil || h.SchemaVersion != 2 || !DeliveryAccepted(h.Records[0]) || h.Records[0].Receipt != "unverified" {
					t.Fatalf("%+v %v", h, e)
				}
				id, _ := os.ReadFile(filepath.Join(dir, "identity"))
				if string(id) != "thr_example_caller\n" {
					t.Fatal("caller identity changed")
				}
			} else if bbPushCount(dir) != 0 {
				t.Fatal("forbidden send")
			}
			calls, _ := os.ReadFile(filepath.Join(dir, "calls"))
			if tc.event == "wake" && len(calls) != 0 {
				t.Fatal("unselected event started a process")
			}
			if strings.Contains(string(calls), "PRIVATE") {
				t.Fatal("private payload leaked")
			}
		})
	}
}
func TestBBPushUncertainDeliveryOneAttempt(t *testing.T) {
	for _, mode := range []string{"fail", "malformed", "empty", "oversized", "hang", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			cfg, dir, _ := bbPushFixture(t)
			switch mode {
			case "malformed":
				os.WriteFile(filepath.Join(dir, "reply"), []byte(`{"ok":true}`), 0600)
			case "oversized":
				os.WriteFile(filepath.Join(dir, "reply"), []byte(strings.Repeat(" ", maxBBPushReply+1)), 0600)
			case "empty":
				os.WriteFile(filepath.Join(dir, "reply"), []byte(`{"ok":true,"channels":[]}`), 0600)
			default:
				os.WriteFile(filepath.Join(dir, mode), nil, 0600)
			}
			if mode == "hang" {
				cfg.Timeout.Duration = 500 * time.Millisecond
			}
			r, err := NewRecorded(cfg, dir)
			if err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			err = r.Report(context.Background(), Event{Type: "complete"})
			if !errors.Is(err, ErrNoRetry) || bbPushCount(dir) != 1 || time.Since(start) > 4*time.Second {
				t.Fatalf("%v count=%d", err, bbPushCount(dir))
			}
			if mode != "corrupt" {
				h, e := LoadDeliveries(dir)
				if e != nil || len(h.Records) != 1 || len(h.Records[0].Attempts) != 1 || DeliveryAccepted(h.Records[0]) {
					t.Fatalf("%+v %v", h, e)
				}
			}
		})
	}
}
func TestBBPushBindingAndPreSendHistoryFailure(t *testing.T) {
	for _, mode := range []string{"history", "before", "host", "thread", "level", "cli"} {
		t.Run(mode, func(t *testing.T) {
			cfg, dir, _ := bbPushFixture(t)
			switch mode {
			case "before":
				os.WriteFile(filepath.Join(dir, "before"), nil, 0600)
			case "history":
				os.WriteFile(filepath.Join(dir, DeliveryFile), []byte("broken"), 0600)
			case "host":
				os.WriteFile(filepath.Join(dir, "meta"), []byte(strings.Replace(bbPushMetaFixture, "host_example", "host_wrong", 1)), 0600)
			case "thread":
				os.WriteFile(filepath.Join(dir, "meta"), []byte(strings.Replace(bbPushMetaFixture, "thr_example", "thr_wrong", 1)), 0600)
			case "level":
				os.WriteFile(filepath.Join(dir, "level"), []byte(`{"effective":"all"}`), 0600)
			case "cli":
				t.Setenv("BB_CLI", filepath.Join(dir, "missing"))
			}
			r, _ := NewRecorded(cfg, dir)
			if r.Report(context.Background(), Event{Type: "complete"}) == nil || bbPushCount(dir) != 0 {
				t.Fatal("unsafe send")
			}
			if mode == "history" {
				if _, e := os.Stat(filepath.Join(dir, "calls")); !os.IsNotExist(e) {
					t.Fatal("process before history persistence")
				}
			}
		})
	}
}
