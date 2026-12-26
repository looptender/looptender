package main

import (
	"context"
	"io"
	"net/http"
	"os"
	"regexp"
	"strings"
	"testing"
	"time"
)

var studioTerminalOpening = regexp.MustCompile(`http://127\.0\.0\.1:\d+/open/[0-9a-f]{64}`)

func studioTerminalPlatform(t *testing.T) {
	t.Helper()
	previous := panelSupported
	panelSupported = func() bool { return false }
	t.Cleanup(func() { panelSupported = previous })
}

func studioTerminalAddressesPrinted(t *testing.T, out interface{ String() string }, want int) []string {
	t.Helper()
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if found := studioTerminalOpening.FindAllString(out.String(), -1); len(found) >= want {
			return found
		}
		if time.Now().After(deadline) {
			t.Fatalf("Studio did not print %d addresses:\n%s", want, out.String())
		}
	}
}

func studioTerminalPost(t *testing.T, page, origin, rest string, cookie *http.Cookie) (int, string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, page+rest, strings.NewReader("{}"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Sec-Fetch-Mode", "same-origin")
	req.Header.Set("Sec-Fetch-Dest", "empty")
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set(panelFormHeader, "example-form")
	withCookie(cookie)(req)
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	return resp.StatusCode, string(body)
}

func checkStudioTerminal(t *testing.T, address, noAsk string) (string, *http.Cookie) {
	t.Helper()
	target, cookie := panelRedeem(t, address)
	origin := address[:strings.Index(address, "/open/")]
	segment, found := strings.CutSuffix(target, studioPagePrefix)
	if !found {
		t.Fatalf("the address leads to %q, not Studio", target)
	}
	page := origin + segment
	if resp, _ := dockRequest(t, http.MethodGet, address, nil); resp.StatusCode != http.StatusGone || len(resp.Cookies()) != 0 {
		t.Errorf("the address worked twice: %d", resp.StatusCode)
	}
	for name, tc := range map[string]struct {
		status int
		edit   func(*http.Request)
	}{
		"with the session":  {http.StatusOK, withCookie(cookie)},
		"without a session": {http.StatusForbidden, nil},
		"another session":   {http.StatusForbidden, withCookie(&http.Cookie{Name: cookie.Name, Value: strings.Repeat("0", len(cookie.Value))})},
		"another origin": {http.StatusForbidden, func(r *http.Request) {
			withCookie(cookie)(r)
			r.Header.Set("Origin", "https://example.com")
		}},
		"another host": {http.StatusForbidden, func(r *http.Request) {
			withCookie(cookie)(r)
			r.Host = "example.com"
		}},
		"a cross-site request": {http.StatusForbidden, func(r *http.Request) {
			withCookie(cookie)(r)
			r.Header.Set("Sec-Fetch-Site", "cross-site")
		}},
	} {
		for path, marker := range map[string]string{"studio/": "Overview", studioSnapshotPath: `"loops"`} {
			resp, body := dockRequest(t, http.MethodGet, page+path, tc.edit)
			if resp.StatusCode != tc.status || strings.Contains(body, marker) != (tc.status == http.StatusOK) {
				t.Errorf("%s, %s: status %d, want %d", path, name, resp.StatusCode, tc.status)
			}
		}
	}
	for _, path := range []string{"studio/accounts", "studio/routes", "studio/work", "studio/memory", "studio/skills", "studio/schedules", "studio/settings"} {
		if resp, _ := dockRequest(t, http.MethodGet, page+path, withCookie(cookie)); resp.StatusCode != http.StatusOK {
			t.Errorf("%s: %d", path, resp.StatusCode)
		}
	}
	if resp, body := dockRequest(t, http.MethodGet, page+studioAPIPrefix, withCookie(cookie)); resp.StatusCode != http.StatusOK || !strings.Contains(body, `"changes":"off"`) || (noAsk != "") != strings.Contains(body, "askUnavailableReason") || !strings.Contains(body, noAsk) || (noAsk == "") != strings.Contains(body, `"ask":{`) {
		t.Errorf("Studio does not say what it cannot do: %d %s", resp.StatusCode, body)
	}
	if resp, body := dockRequest(t, http.MethodGet, page+studioScheduleAddOptions, withCookie(cookie)); strings.Contains(body, "Finder") {
		t.Errorf("schedule choices name a macOS program: %d %s", resp.StatusCode, body)
	}
	for _, rest := range []string{
		studioLoopsPrefix + "l0123456789ab/pause/prepare", studioLoopsPrefix + "l0123456789ab/resume/confirm",
		studioAccountsPrefix + "connect/prepare", studioSettingsPath + "/confirm", studioApprovalsPath + "/confirm", studioAwayPath + "/confirm",
		studioRoutesPath + "/confirm", studioScheduleAddPrepare, studioWorkPrefix + "new/confirm", studioWorkPrefix + "example/confirm",
		studioSkillsPath + "/confirm", studioMemoryImportsPrefix + "confirm",
	} {
		if status, body := studioTerminalPost(t, page, origin, rest, cookie); status != http.StatusForbidden || !strings.Contains(body, studioTerminalRefusal) {
			t.Errorf("POST %s: %d %q", rest, status, body)
		}
	}
	for _, rest := range []string{studioAskPath, studioAskPrefix + "settings", studioAskPrefix + "clear"} {
		if status, body := studioTerminalPost(t, page, origin, rest, cookie); status != http.StatusForbidden || !strings.Contains(body, "refused") {
			t.Errorf("POST %s without the form value: %d %q", rest, status, body)
		}
	}
	if resp, body := dockRequest(t, http.MethodGet, page+studioAskPrefix+"settings", withCookie(cookie)); (resp.StatusCode == http.StatusOK) != (noAsk == "") || !strings.Contains(body, noAsk) {
		t.Errorf("Ask's settings: %d %s", resp.StatusCode, body)
	}
	if status, body := studioTerminalPost(t, page, origin, studioSettingsPath+"/confirm", nil); status != http.StatusForbidden || strings.Contains(body, studioTerminalRefusal) {
		t.Errorf("POST without a session: %d %q", status, body)
	}
	return page, cookie
}

func studioTerminalStartedBy(t *testing.T, agent bool) {
	t.Helper()
	previous := studioTerminalAncestors
	studioTerminalAncestors = func() bool { return agent }
	t.Cleanup(func() { studioTerminalAncestors = previous })
	for _, marker := range completionMarkers {
		if value, set := os.LookupEnv(marker); set {
			os.Unsetenv(marker)
			t.Cleanup(func() { os.Setenv(marker, value) })
		}
	}
}

func TestStudioTerminalServesReadOnlyUntilCancelled(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	root := t.TempDir()
	directory := dockScratch(t, root, dockNow)
	runsClock(t, dockNow)
	studioTerminalPlatform(t)
	studioTerminalStartedBy(t, false)
	before := treeDigest(t, root)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	input, enter := io.Pipe()
	defer enter.Close()
	out, errs, done := &dockBuffer{}, &dockBuffer{}, make(chan int, 1)
	go func() {
		o := panelOptions{registry: directory, idle: time.Hour, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, offline: true, noOpen: true}
		done <- studioInTerminal(env{ctx, out, errs}, "studio", o, studioOpenKey, input)
	}()
	checkStudioTerminal(t, studioTerminalAddressesPrinted(t, out, 1)[0], "")
	if _, err := io.WriteString(enter, "\n"); err != nil {
		t.Fatal(err)
	}
	addresses := studioTerminalAddressesPrinted(t, out, 2)
	if addresses[0] == addresses[1] {
		t.Fatal("Enter printed the used address again")
	}
	if target, _ := panelRedeem(t, addresses[1]); !strings.HasSuffix(target, studioPagePrefix) {
		t.Fatalf("the new address leads to %q", target)
	}
	cancel()
	select {
	case code := <-done:
		if code != exitOK || errs.String() != "" {
			t.Fatalf("stopping: %d %s", code, errs.String())
		}
	case <-time.After(20 * time.Second):
		t.Fatal("Studio did not stop")
	}
	if after := treeDigest(t, root); after != before {
		t.Fatal("reading Studio changed the registry or a loop's files")
	}
}

func TestStudioTerminalStopsWhenUnused(t *testing.T) {
	isolateTestUserDir(t, t.TempDir())
	directory := dockScratch(t, t.TempDir(), dockNow)
	studioTerminalPlatform(t)
	out, errs := &dockBuffer{}, &dockBuffer{}
	o := panelOptions{registry: directory, idle: 200 * time.Millisecond, refresh: dockDefaultRefresh, staleAfter: defaultStaleAfter, offline: true, noOpen: true}
	if code := studioInTerminal(env{context.Background(), out, errs}, "studio", o, studioOpenKey, nil); code != exitOK || !strings.Contains(out.String(), "without use") || errs.String() != "" {
		t.Fatalf("%d %s %s", code, out.String(), errs.String())
	}
}

func TestStudioTerminalRefusesWhatWindowsLacks(t *testing.T) {
	studioTerminalPlatform(t)
	for _, name := range []string{"studio", "panel"} {
		for _, tc := range []struct {
			args []string
			code int
			want string
		}{
			{[]string{"--allow-changes"}, exitUsage, studioTerminalNoChanges},
			{[]string{"--panel-directory", t.TempDir()}, exitUsage, studioTerminalNoPanel},
			{[]string{"status"}, exitFailed, studioTerminalNoProcess},
			{[]string{"stop"}, exitFailed, studioTerminalNoProcess},
		} {
			var out, errs strings.Builder
			if code := run(context.Background(), append([]string{name}, tc.args...), &out, &errs); code != tc.code || out.Len() != 0 || !strings.Contains(errs.String(), tc.want) {
				t.Errorf("%s %v: %d %q %q", name, tc.args, code, out.String(), errs.String())
			}
		}
	}
	var out, errs strings.Builder
	if code := run(context.Background(), []string{"panel", "--classic"}, &out, &errs); code != exitUsage || out.Len() != 0 || !strings.Contains(errs.String(), "looptender dock") {
		t.Errorf("panel --classic: %d %q %q", code, out.String(), errs.String())
	}
}
