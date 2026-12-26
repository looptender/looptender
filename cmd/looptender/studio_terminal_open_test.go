package main

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/testnpm"
)

var studioTerminalLaunchFile = regexp.MustCompile(`open-[0-9a-f]{32}\.html$`)

func studioTerminalOpener(t *testing.T) testnpm.Program {
	t.Helper()
	program := testnpm.Install(t, filepath.Join(t.TempDir(), "Example Browser & co"), "browser", "", false)
	t.Setenv("LOOPTENDER_PANEL_OPENER", program.Path)
	return program
}

func runStudioTerminal(t *testing.T, o panelOptions) (*dockBuffer, func() string) {
	t.Helper()
	isolateTestUserDir(t, t.TempDir())
	o.registry = dockScratch(t, t.TempDir(), dockNow)
	o.idle, o.refresh, o.staleAfter, o.offline = time.Hour, dockDefaultRefresh, defaultStaleAfter, true
	studioTerminalPlatform(t)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	out, errs, done := &dockBuffer{}, &dockBuffer{}, make(chan int, 1)
	go func() { done <- studioInTerminal(env{ctx, out, errs}, "studio", o, studioOpenKey, nil) }()
	for end := time.Now().Add(30 * time.Second); !strings.Contains(out.String(), "Press Ctrl-C"); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("Studio did not start: %s %s", out.String(), errs.String())
		}
	}
	return out, func() string {
		cancel()
		select {
		case code := <-done:
			if code != exitOK {
				t.Errorf("stopping: %d", code)
			}
		case <-time.After(20 * time.Second):
			t.Fatal("Studio did not stop")
		}
		return errs.String()
	}
}

func studioTerminalLaunched(t *testing.T, program testnpm.Program) (page, address string) {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if calls := program.Calls(t); len(calls) == 1 {
			if len(calls[0].Args) != 1 || !studioTerminalLaunchFile.MatchString(calls[0].Args[0]) {
				t.Fatalf("the browser was started with %q", calls[0].Args)
			}
			page = calls[0].Args[0]
			return page, studioTerminalOpening.FindString(calls[0].Files[page])
		}
		if time.Now().After(end) {
			t.Fatal("the browser was not started")
		}
	}
}

func TestStudioTerminalOpensTheBrowserWithoutShowingTheAddress(t *testing.T) {
	studioTerminalStartedBy(t, false)
	program := studioTerminalOpener(t)
	out, stop := runStudioTerminal(t, panelOptions{})
	page, address := studioTerminalLaunched(t, program)
	if address == "" || studioTerminalOpening.MatchString(out.String()) {
		t.Fatalf("address %q, printed:\n%s", address, out.String())
	}
	resp, _ := dockRequest(t, http.MethodGet, address, func(r *http.Request) {
		r.Header.Del("Origin")
		r.Header.Set("Sec-Fetch-Site", "cross-site")
		r.Header.Set("Sec-Fetch-Mode", "navigate")
		r.Header.Set("Sec-Fetch-Dest", "document")
	})
	if resp.StatusCode != http.StatusOK || len(resp.Cookies()) != 1 {
		t.Fatalf("the page the browser opened leads nowhere: %d", resp.StatusCode)
	}
	if resp, _ := dockRequest(t, http.MethodGet, address, nil); resp.StatusCode != http.StatusGone {
		t.Errorf("the address worked twice: %d", resp.StatusCode)
	}
	if _, err := os.Stat(page); !os.IsNotExist(err) {
		t.Errorf("the used page is still there: %v", err)
	}
	if errs := stop(); errs != "" {
		t.Error(errs)
	}
	if _, err := os.Stat(filepath.Dir(page)); !os.IsNotExist(err) {
		t.Errorf("Studio left its folder: %v", err)
	}
}

func TestStudioTerminalStartsNoBrowserAndNoAskForAnAgent(t *testing.T) {
	for name, tc := range map[string]struct {
		marker string
		agent  bool
	}{
		"a BB thread":               {"BB_THREAD_ID", false},
		"a supervised session":      {"LOOPTENDER_SUPERVISED_LOOP", false},
		"a program one of them ran": {"", true},
	} {
		t.Run(name, func(t *testing.T) {
			studioTerminalStartedBy(t, tc.agent)
			if tc.marker != "" {
				t.Setenv(tc.marker, "example")
			}
			program := studioTerminalOpener(t)
			out, stop := runStudioTerminal(t, panelOptions{})
			if !strings.Contains(out.String(), "No browser was started: this command was started from") {
				t.Errorf("no reason given:\n%s", out.String())
			}
			checkStudioTerminal(t, studioTerminalAddressesPrinted(t, out, 1)[0], "this Studio was started from")
			if errs := stop(); errs != "" {
				t.Error(errs)
			}
			if calls := program.Calls(t); len(calls) != 0 {
				t.Errorf("a browser was started: %q", calls)
			}
		})
	}
}

func TestStudioTerminalFallsBackToTheAddress(t *testing.T) {
	studioTerminalStartedBy(t, false)
	t.Setenv("LOOPTENDER_PANEL_OPENER", filepath.Join(t.TempDir(), "missing-browser.exe"))
	out, stop := runStudioTerminal(t, panelOptions{})
	defer stop()
	if !strings.Contains(out.String(), "No browser was started: the default web browser did not start.") {
		t.Errorf("no reason given:\n%s", out.String())
	}
	checkStudioTerminal(t, studioTerminalAddressesPrinted(t, out, 1)[0], "")
}

func TestStudioTerminalAskNeedsTheBuiltInPages(t *testing.T) {
	studioTerminalStartedBy(t, false)
	_, stop := runStudioTerminal(t, panelOptions{noOpen: true, studioDir: t.TempDir()})
	defer stop()
	terminal := &studioTerminal{secret: []byte("example"), filesServed: true}
	h := &panelHandler{terminal: terminal, state: &panelState{filesServed: true}}
	if studioAskPerson(h, "example") || !strings.Contains(studioAskRefusalText(h, "example"), "--studio-dir") {
		t.Errorf("Ask was offered on pages from a folder: %s", studioAskRefusalText(h, "example"))
	}
}

func TestStudioTerminalFileAddress(t *testing.T) {
	if got := panelWindowsFileURL("C:/Example Person/lt & co/open-0.html"); got != "file:///C:/Example%20Person/lt%20&%20co/open-0.html" {
		t.Error(got)
	}
}
