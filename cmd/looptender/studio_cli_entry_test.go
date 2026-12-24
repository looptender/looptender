package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
)

func TestStudioCLIHelpDocumentsStudioAndRemote(t *testing.T) {
	var out, errs strings.Builder
	if code := studioCommand(env{context.Background(), &out, &errs}, []string{"--help"}); code != exitOK || errs.Len() != 0 {
		t.Fatalf("studio --help: code=%d out=%q err=%q", code, out.String(), errs.String())
	}
	help := out.String()
	for _, want := range []string{
		"Usage: looptender studio",
		"looptender studio status",
		"looptender studio stop",
		"looptender studio list",
		"looptender studio remote <status|enable|serve|pair|devices|revoke|off|forget>",
		"The old panel page is gone",
		"-allow-changes",
		"-no-open",
		"-panel-directory",
	} {
		if !strings.Contains(help, want) {
			t.Fatalf("studio --help missing %q:\n%s", want, help)
		}
	}
	if strings.Contains(help, "\n  -classic") {
		t.Fatalf("studio --help should not advertise -classic flag:\n%s", help)
	}

	out.Reset()
	errs.Reset()
	if code := run(context.Background(), []string{"--help"}, &out, &errs); code != exitUsage {
		t.Fatalf("top-level --help: code=%d err=%q", code, errs.String())
	}
	if !strings.Contains(errs.String(), "  studio                   Open Looptender Studio") || !strings.Contains(errs.String(), "  studio remote            ") {
		t.Fatalf("top-level usage missing studio entry:\n%s", errs.String())
	}

	out.Reset()
	errs.Reset()
	if code := panelCommand(env{context.Background(), &out, &errs}, []string{"--help"}); code != exitOK || errs.Len() != 0 {
		t.Fatalf("panel --help: code=%d err=%q", code, errs.String())
	}
	if !strings.Contains(out.String(), "Usage: looptender panel") || !strings.Contains(out.String(), "-classic") {
		t.Fatalf("panel --help regressed:\n%s", out.String())
	}
}

func TestStudioCLIRemoteUntouched(t *testing.T) {
	short := panelShortDir(t)
	prev := remoteDirFor
	remoteDirFor = func() (string, error) { return short, nil }
	t.Cleanup(func() { remoteDirFor = prev })

	for _, tc := range []struct {
		name string
		args []string
	}{
		{"bare", []string{}},
		{"help", []string{"--help"}},
		{"status-help", []string{"status", "--help"}},
		{"unknown", []string{"bogus"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sOut, sErr, rOut, rErr strings.Builder
			sCode := studioCommand(env{context.Background(), &sOut, &sErr}, append([]string{"remote"}, tc.args...))
			rCode := remoteCommand(env{context.Background(), &rOut, &rErr}, tc.args)
			if sCode != rCode || sOut.String() != rOut.String() || sErr.String() != rErr.String() {
				t.Fatalf("studio remote %v diverged from remoteCommand:\nstudio: %d %q %q\nremote: %d %q %q",
					tc.args, sCode, sOut.String(), sErr.String(), rCode, rOut.String(), rErr.String())
			}
		})
	}

	t.Setenv("BB_THREAD_ID", "thr_example_agent")
	var out, errs strings.Builder
	if code := studioCommand(env{context.Background(), &out, &errs}, []string{"remote", "enable"}); code != exitFailed || !strings.Contains(errs.String(), remotePersonRefuse) {
		t.Fatalf("studio remote enable did not preserve person-only guard: code=%d out=%q err=%q", code, out.String(), errs.String())
	}
}

func TestStudioCLIRefusesClassicAndBadPositional(t *testing.T) {
	for _, args := range [][]string{
		{"--classic"},
		{"-classic"},
		{"--no-open", "--classic"},
		{"--classic=true"},
		{"--classic=false"},
	} {
		var out, errs strings.Builder
		code := studioCommand(env{context.Background(), &out, &errs}, args)
		if code != exitUsage || out.Len() != 0 || !strings.Contains(errs.String(), panelClassicGone) {
			t.Fatalf("studio %v: code=%d out=%q err=%q", args, code, out.String(), errs.String())
		}
	}

	wantCode, wantMessage := exitUsage, "status, stop, list or remote"
	if !panelSupported() {
		wantCode, wantMessage = exitFailed, "studio: "+panelUnsupported
	}
	var out, errs strings.Builder
	if code := studioCommand(env{context.Background(), &out, &errs}, []string{"bogus"}); code != wantCode || out.Len() != 0 || !strings.Contains(errs.String(), wantMessage) {
		t.Fatalf("studio bogus: code=%d out=%q err=%q", code, out.String(), errs.String())
	}
}

func TestStudioCLIDelegatesOfflineList(t *testing.T) {
	d, _ := dockFixtureReader(t)
	var sOut, sErr, pOut, pErr strings.Builder
	if code := studioCommand(env{context.Background(), &sOut, &sErr}, []string{"list", "--json", "--directory", d.directory, "--offline"}); code != exitOK {
		t.Fatalf("studio list --json: code=%d err=%q", code, sErr.String())
	}
	if code := panelCommand(env{context.Background(), &pOut, &pErr}, []string{"list", "--json", "--directory", d.directory, "--offline"}); code != exitOK {
		t.Fatalf("panel list --json: code=%d err=%q", code, pErr.String())
	}
	var sList, pList panelList
	if err := json.Unmarshal([]byte(sOut.String()), &sList); err != nil {
		t.Fatalf("studio list json: %v", err)
	}
	if err := json.Unmarshal([]byte(pOut.String()), &pList); err != nil {
		t.Fatalf("panel list json: %v", err)
	}
	if len(sList.Loops) == 0 || len(sList.Loops) != len(pList.Loops) || sList.Loops[0].Key != pList.Loops[0].Key {
		t.Fatalf("studio list diverged from panel list: %+v vs %+v", sList.Loops, pList.Loops)
	}
}

func TestStudioCLIDelegatesStatusStop(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("status/stop socket delegation runs on Unix")
	}

	dir := filepath.Join(panelShortDir(t), "panel")
	var sOut, sErr strings.Builder
	if code := studioCommand(env{context.Background(), &sOut, &sErr}, []string{"status", "--json", "--panel-directory", dir}); code != exitOK {
		t.Fatalf("studio status: code=%d err=%q", code, sErr.String())
	}
	var st panelStatus
	if err := json.Unmarshal([]byte(sOut.String()), &st); err != nil || st.Running {
		t.Fatalf("studio status not-running: err=%v st=%+v", err, st)
	}

	sOut.Reset()
	sErr.Reset()
	long := filepath.Join(t.TempDir(), strings.Repeat("a", panelSocketLimit()+10))
	if code := studioCommand(env{context.Background(), &sOut, &sErr}, []string{"status", "--panel-directory", long}); code != exitUsage || !strings.Contains(sErr.String(), "too long for a local socket") {
		t.Fatalf("studio status long socket path: code=%d err=%q", code, sErr.String())
	}

	liveDir, _, _ := panelServeInProcessWith(t, time.Minute, false)
	sOut.Reset()
	sErr.Reset()
	if code := studioCommand(env{context.Background(), &sOut, &sErr}, []string{"status", "--json", "--panel-directory", liveDir}); code != exitOK {
		t.Fatalf("studio status running: code=%d err=%q", code, sErr.String())
	}
	if err := json.Unmarshal([]byte(sOut.String()), &st); err != nil || !st.Running || !st.Answering {
		t.Fatalf("studio status running json: err=%v st=%+v", err, st)
	}

	sOut.Reset()
	sErr.Reset()
	if code := studioCommand(env{context.Background(), &sOut, &sErr}, []string{"stop", "--panel-directory", liveDir}); code != exitOK || !strings.Contains(sOut.String(), "Stopped") {
		t.Fatalf("studio stop: code=%d out=%q err=%q", code, sOut.String(), sErr.String())
	}
	if panelServerHeld(liveDir) {
		t.Fatal("studio stop left server running")
	}
}

func TestStudioCLICallerIdentityAndStudioModePreserved(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("panel server socket runs on Unix")
	}
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	dir, rec, root := panelServeInProcessWith(t, time.Minute, true)
	if rec.BuildAuthority != "person" {
		t.Fatalf("expected person build authority, got %+v", rec)
	}
	regDir := filepath.Join(root, "registry")

	for _, tc := range []struct {
		name, envKey, envVal string
	}{
		{"bb-thread", "BB_THREAD_ID", "thr_example_agent"},
		{"supervised-loop", control.SupervisedLoopVar, "example-loop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv(tc.envKey, tc.envVal)
			var out, errs strings.Builder
			code := studioCommand(env{context.Background(), &out, &errs}, []string{"--allow-changes", "--no-open", "--panel-directory", dir, "--directory", regDir})
			if code != exitFailed || !strings.Contains(errs.String(), "authority") {
				t.Fatalf("studio allowed mismatched caller (%s): code=%d out=%q err=%q", tc.name, code, out.String(), errs.String())
			}
		})
	}

	var out, errs strings.Builder
	code := studioCommand(env{context.Background(), &out, &errs}, []string{"--allow-changes", "--no-open", "--panel-directory", dir, "--directory", regDir})
	if code != exitOK || errs.Len() != 0 {
		t.Fatalf("studio person open: code=%d out=%q err=%q", code, out.String(), errs.String())
	}
	var address string
	for _, line := range strings.Split(out.String(), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "http://127.0.0.1:") {
			address = trimmed
			break
		}
	}
	if address == "" {
		t.Fatalf("studio --no-open did not print an opening address:\n%s", out.String())
	}
	page, _ := panelRedeem(t, address)
	if !strings.Contains(page, "/studio/") {
		t.Fatalf("studio opening did not land on Studio: %q", page)
	}
}

func TestStudioCLIWindowsUnsupported(t *testing.T) {
	if runtime.GOOS != "windows" {
		prev := panelSupported
		panelSupported = func() bool { return false }
		t.Cleanup(func() { panelSupported = prev })
	}
	if panelSupported() {
		t.Fatal("expected local Studio to be unavailable on Windows")
	}

	for _, args := range [][]string{{}, {"--no-open"}, {"status"}, {"stop"}} {
		var out, errs strings.Builder
		code := studioCommand(env{context.Background(), &out, &errs}, args)
		if code != exitFailed || !strings.Contains(errs.String(), "has not been verified on Windows yet") || !strings.Contains(errs.String(), "looptender dock") || out.Len() != 0 {
			t.Fatalf("studio %v on unsupported platform: code=%d out=%q err=%q", args, code, out.String(), errs.String())
		}
	}

	var out, errs strings.Builder
	if code := studioCommand(env{context.Background(), &out, &errs}, []string{"--help"}); code != exitOK || !strings.Contains(out.String(), "Usage: looptender studio") {
		t.Fatalf("studio --help on unsupported platform: code=%d out=%q err=%q", code, out.String(), errs.String())
	}

	d, _ := dockFixtureReader(t)
	out.Reset()
	errs.Reset()
	if code := studioCommand(env{context.Background(), &out, &errs}, []string{"list", "--directory", d.directory, "--offline"}); code != exitOK {
		t.Fatalf("studio list on unsupported platform: code=%d err=%q", code, errs.String())
	}
}

func TestStudioCLIClassicGuidance(t *testing.T) {
	for _, name := range []string{"studio", "panel"} {
		var out, errs strings.Builder
		if code := run(context.Background(), []string{name, "--help"}, &out, &errs); code != exitOK || errs.Len() != 0 {
			t.Fatalf("%s --help: code=%d err=%q", name, code, errs.String())
		}
		help := out.String()
		for _, want := range []string{"--loop NAME [--work]", "looptender build replace", "looptender build undo", "Studio's Accounts"} {
			if !strings.Contains(help, want) {
				t.Errorf("%s --help missing %q", name, want)
			}
		}
		for _, stale := range []string{"connect a new account with a label", "connect an account with a label", "replace a loop’s own build", "replace a loop's own build"} {
			if strings.Contains(help, stale) || strings.Contains(panelClassicGone, stale) {
				t.Errorf("%s still gives outdated guidance about %q", name, stale)
			}
		}
	}
	for _, want := range []string{"is gone", "nothing was opened", "looptender studio --allow-changes", "your own terminal", "looptender build list"} {
		if !strings.Contains(panelClassicGone, want) {
			t.Errorf("--classic refusal missing %q", want)
		}
	}
}
