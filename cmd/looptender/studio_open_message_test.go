package main

import (
	"bytes"
	"context"
	"net/http"
	"regexp"
	"runtime"
	"strings"
	"testing"
	"time"
)

var studioLinkLine = regexp.MustCompile(`^\s*http://127\.0\.0\.1:\d+/open/[0-9a-f]{64}$`)

func checkStudioMessage(t *testing.T, text string, link bool, wants ...string) {
	t.Helper()
	full, links := 0, 0
	for i, line := range strings.Split(text, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		full++
		if !strings.Contains(line, "http://") {
			continue
		}
		links++
		if !studioLinkLine.MatchString(line) || i > 2 {
			t.Errorf("the link is not alone and early, on line %d: %q", i+1, line)
		}
	}
	if (links == 1) != link || links > 1 || full > 6 {
		t.Errorf("%d links in %d lines:\n%s", links, full, text)
	}
	if words := len(strings.Fields(text)); words > 75 {
		t.Errorf("%d words:\n%s", words, text)
	}
	for _, want := range wants {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q:\n%s", want, text)
		}
	}
}

func TestStudioOpenMessageEveryPath(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: Studio runs in the terminal on Windows")
	}
	for mode, tc := range map[string]struct {
		changes, controls bool
		flag, can         string
	}{
		"read-only": {false, false, "--read-only", "This page is read-only.\n"},
		"controls":  {false, true, "", "This page can pause, stop, resume and start loops."},
		"changes":   {true, false, "--allow-changes", "This page can change loops, accounts and settings."},
	} {
		t.Run(mode, func(t *testing.T) {
			dir, rec, _ := panelServeInProcessMode(t, time.Hour, tc.changes, tc.controls)
			if tc.changes || tc.controls {
				var out, errs bytes.Buffer
				if code := panelCommand(env{context.Background(), &out, &errs}, []string{"status", "--panel-directory", dir}); code != exitOK {
					t.Fatal(code, errs.String())
				}
				for _, phrase := range []string{"record deny or interrupt", "does not deliver", "Ask settings"} {
					if !strings.Contains(out.String(), phrase) {
						t.Errorf("status missing %q", phrase)
					}
				}
			}
			base := []string{"--panel-directory", dir, "--directory", rec.Registry, "--offline"}
			if tc.flag != "" {
				base = append(base, tc.flag)
			}
			for _, name := range []string{"studio", "panel"} {
				other := map[string]string{"studio": "looptender panel", "panel": "looptender studio"}[name]
				open := func(extra ...string) string {
					var out, errs bytes.Buffer
					if code := runPanelCommand(env{context.Background(), &out, &errs}, append(append([]string{}, base...), extra...), name); code != exitOK || errs.Len() != 0 {
						t.Fatalf("%s: %d %s", name, code, errs.String())
					}
					if strings.Contains(out.String(), other) {
						t.Errorf("%s names %q:\n%s", name, other, out.String())
					}
					return out.String()
				}
				again := "looptender " + name + " "
				if tc.changes {
					again += tc.flag + " "
				}
				again += "--directory " + studioWord(rec.Registry) + " --offline --panel-directory " + studioWord(dir)
				if !tc.changes && !tc.controls {
					again += " " + tc.flag
				}
				again += " --no-open"
				stop := "Close Studio: looptender " + name + " stop --panel-directory " + studioWord(dir) + "\n"

				standInLookups(t, "darwin", nil)
				t.Setenv(panelOpenerEnv, "")
				checkStudioMessage(t, open("--no-open"), true, "Studio is ready.", tc.can, "New link: "+again, stop, "Anyone who can read this terminal can use the link until then.")
				checkStudioMessage(t, open(), true, "No browser was started: ", tc.can, "New link: "+again, stop)
				t.Setenv(panelOpenerEnv, "/usr/bin/true")
				checkStudioMessage(t, open(), false, "Opened Studio in your browser.", tc.can, "If no page opened: "+again, stop)
			}
		})
	}
}

func TestStudioTerminalMessageEveryPath(t *testing.T) {
	address := "http://127.0.0.1:47613/open/" + strings.Repeat("a", 64)
	keys := "press Enter"
	checkStudioMessage(t, studioTerminalText(address, "", true), true, "read-only, apart from Ask.", "New link: "+keys, "Close Studio: press Ctrl-C")
	checkStudioMessage(t, studioTerminalText(address, "No browser was started: example.", false), true, "No browser was started: example.\n", "This page is read-only.\n", keys)
	checkStudioMessage(t, studioTerminalText("", "", true), false, "Opened it in your browser.", "If no page opened: "+keys, "Close Studio: press Ctrl-C")

	studioTerminalStartedBy(t, false)
	out, stop := runStudioTerminal(t, panelOptions{noOpen: true})
	defer stop()
	checkStudioMessage(t, out.String(), true, "Studio is running in this terminal.", "New link: "+keys)
	used := studioTerminalAddressesPrinted(t, out, 1)[0]
	panelRedeem(t, used)
	resp, body := dockRequest(t, http.MethodGet, used, nil)
	if resp.StatusCode != http.StatusGone || !strings.Contains(body, "Press Enter in the terminal that runs Studio") || strings.Contains(body, `id="command"`) {
		t.Errorf("a used link in the terminal: %d %s", resp.StatusCode, body)
	}
}

func TestStudioAgainCommandQuotesOnlyWhatNeedsIt(t *testing.T) {
	if got := studioWord("example-api"); got != "example-api" {
		t.Error(got)
	}
	if got := studioWord("Example API; rm"); got != commandQuote("Example API; rm") {
		t.Error(got)
	}
}

func TestStudioExpiredLinkNamesOneCommand(t *testing.T) {
	dir, rec, _ := panelServeInProcess(t, time.Hour)
	address := panelOpenAddress(t, dir, rec, "")
	panelRedeem(t, address)
	resp, body := dockRequest(t, http.MethodGet, address, nil)
	if resp.StatusCode != http.StatusGone || !strings.Contains(body, `id="command">looptender studio</code>`) || strings.Contains(body, "looptender panel") || !strings.Contains(body, "--no-open") {
		t.Errorf("%d %s", resp.StatusCode, body)
	}
}

func TestStudioHelpKeepsWhatTheMessageNoLongerSays(t *testing.T) {
	flat := func(s string) string { return strings.Join(strings.Fields(s), " ") }
	for _, name := range []string{"studio", "panel"} {
		var out, errs strings.Builder
		if code := run(context.Background(), []string{name, "--help"}, &out, &errs); code != exitOK {
			t.Fatal(code, errs.String())
		}
		help := flat(out.String())
		for _, phrase := range []string{"record deny or interrupt", "does not deliver", "Ask settings"} {
			if strings.Count(help, phrase) < 2 {
				t.Errorf("%s help must explain %q for both writable modes", name, phrase)
			}
		}
		for _, want := range []string{panelControlsExposure, panelExposure, panelFullModeNotice, "looptender " + name + " stop turns changes off", "Anyone who can read the terminal can use it until then", "Supervision is not affected"} {
			if !strings.Contains(help, flat(want)) {
				t.Errorf("%s --help is missing %q", name, want)
			}
		}
	}
	for _, text := range []string{panelControlsExposure, panelExposure} {
		if !strings.Contains(text, "start lanes and coordinators") {
			t.Errorf("starting work is not named: %s", text)
		}
	}
}
