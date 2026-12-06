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

// TestPresenceHelperVerification runs the real signed helper built by
// integrations/macos/scripts/build-presence-helper.sh. It never sends a
// request the helper would act on, so nothing is ever asked of a person:
// the only request that reaches the helper is version 2, which it refuses
// before touching LocalAuthentication. CI sets both variables; elsewhere
// the test is skipped.
func TestPresenceHelperVerification(t *testing.T) {
	helper, pin := os.Getenv("LOOPTENDER_PRESENCE_HELPER"), os.Getenv("LOOPTENDER_PRESENCE_HELPER_CDHASH")
	if helper == "" || pin == "" {
		t.Skip("LOOPTENDER_PRESENCE_HELPER and LOOPTENDER_PRESENCE_HELPER_CDHASH not set")
	}
	pins := parsePresencePins(pin)
	if pins == nil {
		t.Fatal("malformed pin", pin)
	}
	// Version 2: refused by the helper with exit 2 and no reply, no prompt.
	inert := presenceRequest{V: 2, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: "looptender test: never shown"}
	ask := func(path string, pins []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := helperPresence{pins: pins, locate: func() (string, error) { return path, nil }}.Ask(ctx, inert)
		return err
	}

	// The pinned helper passes verification and receives the request.
	if err := ask(helper, pins); !errors.Is(err, errPresenceMalformed) {
		t.Fatalf("pinned helper: %v", err)
	}
	// The same helper under another pin is refused before it runs.
	if err := ask(helper, []string{strings.Repeat("0", 40)}); !errors.Is(err, errPresenceHelperUntrusted) {
		t.Fatalf("unpinned helper: %v", err)
	}

	dir := t.TempDir()
	// A spoofed helper: a script that would answer "confirmed" and leave a
	// mark. It is killed at exec, before it can run, fork or read anything.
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

	// Without the codesign screen, as if each file were swapped in after
	// it: the check of the process stopped at exec still refuses, and the
	// spoof still never runs.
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

	// A link to the real helper is refused by the file screen.
	link := filepath.Join(t.TempDir(), presenceHelperName)
	if err := os.Symlink(helper, link); err != nil {
		t.Fatal(err)
	}
	var none *presenceUnavailable
	if err := ask(link, pins); !errors.As(err, &none) {
		t.Fatalf("linked helper: %v", err)
	}

	// A tampered copy of the real helper no longer matches its signature.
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
