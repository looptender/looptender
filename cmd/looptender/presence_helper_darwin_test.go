//go:build darwin

package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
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

	pinned := helperPresence{pins: pins, locate: func() (string, error) { return helper, nil }}
	if err := pinned.Available(); err != nil {
		t.Fatalf("pinned helper Available(): %v", err)
	}

	writable := filepath.Join(t.TempDir(), presenceHelperName)
	rawGood, err := os.ReadFile(helper)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(writable, rawGood, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(writable, 0o775); err != nil {
		t.Fatal(err)
	}
	if err := (helperPresence{pins: pins, locate: func() (string, error) { return writable, nil }}).Available(); !errors.As(err, &none) {
		t.Fatalf("group-writable helper must be refused: %v", err)
	}

	invalidRequests := []presenceRequest{
		{V: 1, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: ""},
		{V: 1, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: "   \t "},
		{V: 1, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: "grant\nnewline"},
		{V: 1, Digest: exampleDigest, Nonce: exampleDigest, Key: exampleDigest, Reason: strings.Repeat("a", presenceReasonMax+1)},
		{V: 1, Digest: "not-hex", Nonce: exampleDigest, Key: exampleDigest, Reason: "looptender test: never shown"},
		{V: 1, Digest: exampleDigest, Nonce: strings.ToUpper(exampleDigest), Key: exampleDigest, Reason: "looptender test: never shown"},
	}
	for i, req := range invalidRequests {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err := pinned.Ask(ctx, req)
		cancel()
		if !errors.Is(err, errPresenceMalformed) {
			t.Fatalf("invalid request %d: got %v, want errPresenceMalformed", i, err)
		}
	}

	cliOut, cliErr := exec.Command(helper, "--unexpected").CombinedOutput()
	var exitErr *exec.ExitError
	if !errors.As(cliErr, &exitErr) || exitErr.ExitCode() != 2 || len(cliOut) != 0 {
		t.Fatalf("unexpected CLI args: err=%v out=%q", cliErr, string(cliOut))
	}

	w, _, _ := newStudioApprovalsWorld(t, true, true, pinned)
	rec := w.request(http.MethodGet, "api/v2/", "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("api/v2/ status=%d", rec.Code)
	}
	var info studioInfo
	if err := json.Unmarshal(rec.Body.Bytes(), &info); err != nil {
		t.Fatal(err)
	}
	if !info.Person || !info.Presence {
		t.Fatalf("expected person=true presence=true with pinned helper, got %+v", info)
	}
	rec = w.request(http.MethodGet, studioApprovalsPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("api/v2/approvals status=%d", rec.Code)
	}
	var doc studioApprovalsDocument
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if !doc.CanApprove || !doc.CanGrant || !doc.PresenceAvailable || doc.PresenceReason != "" {
		t.Fatalf("expected approvals grantable with pinned helper, got %+v", doc)
	}

	w.h.changes.presence = helperPresence{pins: pins, locate: func() (string, error) { return writable, nil }}
	rec = w.request(http.MethodGet, studioApprovalsPath, "", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("api/v2/approvals writable status=%d", rec.Code)
	}
	doc = studioApprovalsDocument{}
	if err := json.Unmarshal(rec.Body.Bytes(), &doc); err != nil {
		t.Fatal(err)
	}
	if doc.CanGrant || doc.PresenceAvailable || !strings.Contains(doc.PresenceReason, "writable") {
		t.Fatalf("expected fail-closed on writable helper, got %+v", doc)
	}
}
