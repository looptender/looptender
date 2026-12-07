//go:build darwin

package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestPresenceHelperVerification(t *testing.T) {
	helper, pin := os.Getenv("LOOPTENDER_PRESENCE_HELPER"), os.Getenv("LOOPTENDER_PRESENCE_HELPER_CDHASH")
	if helper == "" || pin == "" {
		t.Skip("LOOPTENDER_PRESENCE_HELPER and LOOPTENDER_PRESENCE_HELPER_CDHASH not set")
	}
	pins := parsePresencePins(pin)
	if pins == nil {
		t.Fatal("malformed pin", pin)
	}
	inert := presenceRequest{V: 2, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: "looptender test: never shown"}
	ask := func(path string, pins []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := helperPresence{pins: pins, locate: func() (string, error) { return path, nil }}.Ask(ctx, inert)
		return err
	}

	if err := ask(helper, pins); !errors.Is(err, errPresenceMalformed) {
		t.Fatalf("pinned helper: %v", err)
	}
	if err := ask(helper, []string{strings.Repeat("0", 40)}); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("unpinned helper: %v", err)
	}

	dir := t.TempDir()
	mark := filepath.Join(dir, "ran")
	spoof := filepath.Join(dir, presenceHelperName)
	if err := os.WriteFile(spoof, []byte("#!/bin/sh\ntouch '"+mark+"'\necho '{\"v\":1,\"outcome\":\"confirmed\"}'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ask(spoof, pins); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("spoofed helper: %v", err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the spoofed helper ran")
	}

	presenceScreen = func(context.Context, string, []string) error { return nil }
	t.Cleanup(func() { presenceScreen = screenPresenceHelper })
	if err := ask(spoof, pins); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("spoofed helper past the screen: %v", err)
	}
	if _, err := os.Stat(mark); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("the spoofed helper ran past the screen")
	}
	if err := ask(helper, []string{strings.Repeat("0", 40)}); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("unpinned helper past the screen: %v", err)
	}
	if err := ask(helper, pins); !errors.Is(err, errPresenceMalformed) {
		t.Fatalf("pinned helper past the screen: %v", err)
	}
	presenceScreen = screenPresenceHelper

	link := filepath.Join(t.TempDir(), presenceHelperName)
	if err := os.Symlink(helper, link); err != nil {
		t.Fatal(err)
	}
	var none *presenceUnavailable
	if err := ask(link, pins); !errors.As(err, &none) {
		t.Fatalf("linked helper: %v", err)
	}

	raw, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	tampered := filepath.Join(t.TempDir(), presenceHelperName)
	raw[100] ^= 0xff
	if err := os.WriteFile(tampered, raw, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ask(tampered, pins); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("tampered helper was not refused: %v", err)
	}
}
