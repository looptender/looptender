//go:build unix

package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/router/pointer"
	"github.com/looptender/looptender/internal/router/standin"
)

func shortLimitStep(reset time.Time) standin.Step {
	return standin.Step{Status: http.StatusTooManyRequests, Header: map[string]string{
		"Retry-After":                                fmt.Sprint(int(time.Until(reset).Seconds()) + 1),
		"anthropic-ratelimit-unified-status":         "rejected",
		"anthropic-ratelimit-unified-5h-status":      "rejected",
		"anthropic-ratelimit-unified-5h-utilization": "1.0",
		"anthropic-ratelimit-unified-5h-reset":       fmt.Sprint(reset.Unix()),
	}, Body: `{"type":"error","error":{"type":"rate_limit_error"}}`}
}

func roomStep() standin.Step {
	return standin.Step{Events: 2, Header: map[string]string{
		"anthropic-ratelimit-unified-status":         "allowed",
		"anthropic-ratelimit-unified-5h-utilization": "0.10",
		"anthropic-ratelimit-unified-5h-reset":       fmt.Sprint(time.Now().Add(5 * time.Hour).Unix()),
	}}
}

func TestRouterBBThreadAcrossALimit(t *testing.T) {
	main := claudeSub{id: "0123456789abcdef0123456789abcdef", label: "main", account: "11111111-2222-4333-8444-555555555555", token: "sk-ant-oat01-fictional-main"}
	spare := claudeSub{id: "fedcba9876543210fedcba9876543210", label: "spare", account: "aaaaaaaa-bbbb-4ccc-8ddd-eeeeeeeeeeee", token: "sk-ant-oat01-fictional-spare"}
	h := newClaudeRouterHarness(t, main, spare)
	main, spare = h.subs[0], h.subs[1]
	userHome := t.TempDir()
	bbDir := filepath.Join(userHome, ".claude")
	if err := os.Symlink(main.dir, bbDir); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", userHome)

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	writeTestServiceRecord(t, h.routerDir, h.accountsDir, port)
	router := h.startRouter()
	h.startFront(strconv.Itoa(port))

	reset := time.Now().Add(3 * time.Second)
	h.up.Script(main.token, shortLimitStep(reset), roomStep())
	h.up.Script(spare.token, roomStep())

	if code, out, errOut := runRouterCLI(t, "on", "--dir", h.routerDir); code != exitOK {
		t.Fatalf("one-step on for BB's directory: %d %q %q", code, out, errOut)
	}
	env := readPointedSettingsEnv(t, filepath.Join(bbDir, "settings.json"))
	baseURL, secret := env[pointer.KeyBaseURL], extractClientSecret(t, env[pointer.KeyHeaders])

	const threadA = "a0a0a0a0-2222-4333-8444-555555555555"
	const threadB = "b0b0b0b0-2222-4333-8444-555555555555"
	const threadC = "c0c0c0c0-2222-4333-8444-555555555555"
	const threadD = "d0d0d0d0-2222-4333-8444-555555555555"
	turn := func(session string) int {
		t.Helper()
		code, _ := sendTurn(t, baseURL, secret, main.token, main.account, session)
		return code
	}
	served := func() (int, int) { return h.up.Served(main.token), h.up.Served(spare.token) }

	if code := turn(threadA); code != http.StatusOK {
		t.Fatalf("turn at the limit: %d", code)
	}
	if m, s := served(); m != 1 || s != 1 {
		t.Fatalf("at the limit: main=%d spare=%d, want the 429 on main then the same request on spare", m, s)
	}
	if code := turn(threadA); code != http.StatusOK {
		t.Fatalf("next turn: %d", code)
	}
	if m, s := served(); m != 1 || s != 2 {
		t.Fatalf("next turn: main=%d spare=%d, want straight to spare", m, s)
	}
	if code := turn(threadB); code != http.StatusOK {
		t.Fatalf("new thread while main is held: %d", code)
	}
	if m, s := served(); m != 1 || s != 3 {
		t.Fatalf("new thread while main is held: main=%d spare=%d", m, s)
	}

	time.Sleep(time.Until(reset) + 1500*time.Millisecond)
	if code := turn(threadC); code != http.StatusOK {
		t.Fatalf("new thread after the reset: %d", code)
	}
	if m, s := served(); m != 2 || s != 3 {
		t.Fatalf("after the reset: main=%d spare=%d, want a new thread back on main", m, s)
	}

	router.stop()
	h.up.Script(main.token, roomStep())
	if code := turn(threadD); code != http.StatusOK {
		t.Fatalf("router down: %d", code)
	}
	if m, s := served(); m != 3 || s != 3 {
		t.Fatalf("router down: main=%d spare=%d, want pass-through on the thread's own login", m, s)
	}
	h.up.Script(main.token, shortLimitStep(time.Now().Add(time.Hour)))
	if code := turn("e0e0e0e0-2222-4333-8444-555555555555"); code != http.StatusTooManyRequests {
		t.Fatalf("router down and own login at its limit: %d, want the provider's own 429", code)
	}
	if code, out, _ := runRouterCLI(t, "off", "--dir", h.routerDir); code != exitOK {
		t.Fatalf("off: %d %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(bbDir, "settings.json")); !os.IsNotExist(err) {
		t.Fatal("off left BB's settings pointed")
	}
}
