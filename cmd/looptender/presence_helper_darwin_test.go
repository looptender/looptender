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
	"unicode/utf8"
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
	valid := presenceRequest{V: 1, Digest: strings.Repeat("ab", 32), Nonce: strings.Repeat("cd", 32), Key: strings.Repeat("ef", 32), Reason: "looptender test: never shown"}
	if !helperWouldAccept(valid) {
		t.Fatalf("the valid example must be one the helper accepts: %+v", valid)
	}
	inert := valid
	inert.V = 2
	ask := func(path string, pins []string) error {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		_, err := malformedOnlyHelper{fail: t.Errorf, helperPresence: helperPresence{pins: pins, locate: func() (string, error) { return path, nil }}}.Ask(ctx, inert)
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

	pinned := malformedOnlyHelper{fail: t.Errorf, helperPresence: helperPresence{pins: pins, locate: func() (string, error) { return helper, nil }}}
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

	malformed := []struct {
		name   string
		mutate func(*presenceRequest)
	}{
		{"version 2", func(r *presenceRequest) { r.V = 2 }},
		{"version 0", func(r *presenceRequest) { r.V = 0 }},
		{"empty reason", func(r *presenceRequest) { r.Reason = "" }},
		{"whitespace reason", func(r *presenceRequest) { r.Reason = "   \t " }},
		{"newline in reason", func(r *presenceRequest) { r.Reason = "grant\nnewline" }},
		{"oversized reason", func(r *presenceRequest) { r.Reason = strings.Repeat("a", presenceReasonMax+1) }},
		{"non-hex digest", func(r *presenceRequest) { r.Digest = "not-hex" }},
		{"uppercase digest", func(r *presenceRequest) { r.Digest = strings.ToUpper(r.Digest) }},
		{"uppercase nonce", func(r *presenceRequest) { r.Nonce = strings.ToUpper(r.Nonce) }},
		{"uppercase key", func(r *presenceRequest) { r.Key = strings.ToUpper(r.Key) }},
		{"short nonce", func(r *presenceRequest) { r.Nonce = r.Nonce[1:] }},
		{"non-hex key", func(r *presenceRequest) { r.Key = strings.Repeat("g", 64) }},
	}
	for _, c := range malformed {
		req := valid
		c.mutate(&req)
		if req == valid {
			t.Fatalf("malformed case %q is identical to the valid request", c.name)
		}
		if helperWouldAccept(req) {
			t.Fatalf("malformed case %q is one the helper would accept and act on: %+v", c.name, req)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		_, err := pinned.Ask(ctx, req)
		cancel()
		if !errors.Is(err, errPresenceMalformed) {
			t.Fatalf("malformed case %q: got %v, want errPresenceMalformed", c.name, err)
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

	w.h.changes.presence = malformedOnlyHelper{fail: t.Errorf, helperPresence: helperPresence{pins: pins, locate: func() (string, error) { return writable, nil }}}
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

type malformedOnlyHelper struct {
	fail func(format string, args ...any)
	helperPresence
}

var errWellFormedToRealHelper = errors.New("refused to send a well-formed request to a real presence helper")

func (m malformedOnlyHelper) Ask(ctx context.Context, req presenceRequest) (presenceReply, error) {
	if helperWouldAccept(req) {
		m.fail("%v: %+v", errWellFormedToRealHelper, req)
		return presenceReply{}, errWellFormedToRealHelper
	}
	return m.helperPresence.Ask(ctx, req)
}

func helperWouldAccept(req presenceRequest) bool {
	return req.V == 1 &&
		presenceHex64.MatchString(req.Digest) &&
		presenceHex64.MatchString(req.Nonce) &&
		presenceHex64.MatchString(req.Key) &&
		strings.TrimSpace(req.Reason) != "" &&
		utf8.RuneCountInString(req.Reason) <= presenceReasonMax &&
		!hasControlRune(req.Reason)
}

func TestHelperWouldAcceptMatchesHelperValidation(t *testing.T) {
	valid := presenceRequest{V: 1, Digest: strings.Repeat("ab", 32), Nonce: strings.Repeat("cd", 32), Key: strings.Repeat("ef", 32), Reason: "looptender test: never shown"}
	if !helperWouldAccept(valid) {
		t.Fatal("valid request rejected")
	}
	allDigits := valid
	allDigits.Nonce = exampleDigest
	if !helperWouldAccept(allDigits) || !helperWouldAccept(presenceRequest{V: 1, Digest: exampleDigest, Nonce: strings.ToUpper(exampleDigest), Key: exampleDigest, Reason: "looptender test: never shown"}) {
		t.Fatal("an uppercased all-digit nonce is still valid and must count as accepted")
	}
	var asked, reported bool
	guarded := malformedOnlyHelper{
		fail:           func(string, ...any) { reported = true },
		helperPresence: helperPresence{locate: func() (string, error) { asked = true; return "", errors.New("unreachable") }},
	}
	if _, err := guarded.Ask(context.Background(), valid); !errors.Is(err, errWellFormedToRealHelper) || asked || !reported {
		t.Fatalf("guard let a well-formed request through: err=%v asked=%v reported=%v", err, asked, reported)
	}
}

func TestHelperParkedAtExecNeedsAWaitingThread(t *testing.T) {
	cases := []struct {
		name   string
		args   []string
		parked bool
	}{
		{"running", []string{"/bin/sh", "-c", "while :; do :; done"}, false},
		{"sleeping", []string{"/bin/sleep", "30"}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cmd := exec.Command(c.args[0], c.args[1:]...)
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			})
			deadline := time.Now().Add(5 * time.Second)
			for {
				parked, err := helperParkedAtExec(cmd.Process.Pid)
				if err != nil {
					t.Fatal(err)
				}
				if parked == c.parked {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("parked=%v, want %v", parked, c.parked)
				}
				time.Sleep(10 * time.Millisecond)
			}
		})
	}
}

func TestHelperParkedAtExecRefusesASecondThread(t *testing.T) {
	if os.Getenv("LOOPTENDER_TEST_PARKED_CHILD") != "" {
		if err := os.WriteFile(os.Getenv("LOOPTENDER_TEST_PARKED_CHILD"), nil, 0o600); err != nil {
			os.Exit(1)
		}
		time.Sleep(30 * time.Second)
		os.Exit(0)
	}
	ready := filepath.Join(t.TempDir(), "ready")
	cmd := exec.Command(os.Args[0], "-test.run=^TestHelperParkedAtExecRefusesASecondThread$")
	cmd.Env = append(os.Environ(), "LOOPTENDER_TEST_PARKED_CHILD="+ready)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(ready); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the multi-threaded child never became ready")
		}
		time.Sleep(10 * time.Millisecond)
	}
	for i := 0; i < 20; i++ {
		parked, err := helperParkedAtExec(cmd.Process.Pid)
		if err != nil {
			t.Fatal(err)
		}
		if parked {
			t.Fatal("a process with more than one thread was reported parked at exec")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
