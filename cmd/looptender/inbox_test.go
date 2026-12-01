package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/inbox"
	"github.com/looptender/looptender/internal/userdir"
)

func TestInboxCommandListAndJSONIsolated(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	xdgCfg := filepath.Join(root, "xdg-cfg")
	xdgState := filepath.Join(root, "xdg-state")
	appData := filepath.Join(root, "appdata")
	localAppData := filepath.Join(root, "localappdata")
	regDir := filepath.Join(root, "registry")
	for _, d := range []string{home, xdgCfg, xdgState, appData, localAppData, regDir} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("XDG_CONFIG_HOME", xdgCfg)
	t.Setenv("XDG_STATE_HOME", xdgState)
	t.Setenv("APPDATA", appData)
	t.Setenv("LOCALAPPDATA", localAppData)
	t.Setenv("LOOPTENDER_REGISTRY_DIR", regDir)
	t.Setenv("KEEPGOING_REGISTRY_DIR", "")

	cfgHome, err := userdir.Config()
	if err != nil || !pathWithin(root, cfgHome) {
		t.Fatalf("userdir.Config escaped root: %q %v", cfgHome, err)
	}
	stHome, err := userdir.State()
	if err != nil || !pathWithin(root, stHome) {
		t.Fatalf("userdir.State escaped root: %q %v", stHome, err)
	}

	runCLI := func(args ...string) (int, string, string) {
		var out, errb bytes.Buffer
		code := run(context.Background(), args, &out, &errb)
		return code, out.String(), errb.String()
	}

	// Empty inbox.jsonl: returns 0 without creating files.
	if code, out, errs := runCLI("inbox", "--json"); code != exitOK {
		t.Fatalf("empty inbox failed (%d): %s %s", code, out, errs)
	} else {
		var parsed inboxOutput
		if err := json.Unmarshal([]byte(out), &parsed); err != nil || len(parsed.Items) != 0 {
			t.Fatalf("expected empty inbox JSON, got %q (%v)", out, err)
		}
	}

	now := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	if res, err := inbox.Claim(stHome, inbox.ClaimRequest{
		Kind:        inbox.KindPeerOverdue,
		Key:         "loop_0123456789abcdef0123456789abcdef",
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-one",
		Summary:     "peer loop peer-one overdue: no check for 30m (usual 5m)",
		Severity:    inbox.SeverityWarning,
	}, inbox.ClaimOptions{Now: now, WantNotify: true}); err != nil || !res.Recorded {
		t.Fatalf("seed inbox open: res=%+v err=%v", res, err)
	}
	if res, err := inbox.Claim(stHome, inbox.ClaimRequest{
		Kind:        inbox.KindPeerOverdue,
		Key:         "loop_fedcba9876543210fedcba9876543210",
		SourceLoop:  "observer-a",
		SubjectLoop: "peer-two",
		Summary:     "peer loop peer-two overdue: no check for 20m (usual 5m)",
		Severity:    inbox.SeverityWarning,
	}, inbox.ClaimOptions{Now: now, WantNotify: true}); err != nil || !res.Recorded {
		t.Fatalf("seed inbox two: res=%+v err=%v", res, err)
	}
	if _, err := inbox.Clear(stHome, inbox.KindPeerOverdue, "loop_fedcba9876543210fedcba9876543210", now.Add(time.Minute), "observer-a", "peer-two", now.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}

	// Active only omits cleared item.
	code, out, errs := runCLI("inbox", "list", "--json")
	if code != exitOK {
		t.Fatalf("inbox list --json failed (%d): %s %s", code, out, errs)
	}
	var active inboxOutput
	if err := json.Unmarshal([]byte(out), &active); err != nil || len(active.Items) != 1 || active.Items[0].SubjectLoop != "peer-one" {
		t.Fatalf("unexpected active inbox JSON: %q (%v)", out, err)
	}

	// --all includes cleared item.
	code, out, _ = runCLI("inbox", "list", "--all", "--json")
	var all inboxOutput
	if code != exitOK || json.Unmarshal([]byte(out), &all) != nil || len(all.Items) != 2 {
		t.Fatalf("unexpected all inbox JSON: %d %q", code, out)
	}

	// Text output shows active notices cleanly.
	code, textOut, _ := runCLI("inbox")
	if code != exitOK || !strings.Contains(textOut, "peer-one") || strings.Contains(textOut, "peer-two") {
		t.Fatalf("unexpected inbox text: %d %q", code, textOut)
	}
}
