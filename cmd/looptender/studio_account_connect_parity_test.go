package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func TestMatchedAccountConnect(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("Codex account connection requires Darwin or Linux")
	}
	limit := strings.Repeat("ก", 40)
	for _, surface := range []string{"classic", "studio"} {
		for _, tc := range []struct {
			name, label, outcome string
			loseReply            bool
		}{
			{"120-bytes", limit, "connected", false},
			{"121-bytes", limit + "a", "refused", false},
			{"duplicate", "CODEX-B", "refused", false},
			{"lost-start-reply", "second", "connected", true},
			{"cancel", "second", "cancelled", false},
			{"runner-error", "second", "failed", false},
		} {
			t.Run(surface+"/"+tc.name, func(t *testing.T) {
				checkMatchedAccountConnect(t, surface, tc.label, tc.outcome, tc.loseReply)
			})
		}
	}
}

func checkMatchedAccountConnect(t *testing.T, surface, label, want string, loseReply bool) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TMPDIR", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, "state"))
	t.Setenv("KEEPGOING_ROUTES_FILE", "")
	t.Setenv("PATH", t.TempDir())
	w, dir, _, handle, _, admits, runs := setupStudioAccountCLIFixture(t, true, true)
	catalog := func() accounts.File {
		t.Helper()
		f, err := accounts.Load(dir)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	before := catalog()
	template := accountOrderResolve(before, handle)
	original := accounts.Find(&before, template)
	if original == nil {
		t.Fatal("missing fictional template")
	}
	const signIn = "https://example.com/oauth/authorize?state=fictional"
	started := make(chan string, 1)
	release := make(chan struct{})
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		return nil, errors.New("fixture check unavailable")
	}
	w.h.changes.connectRun = func(ctx context.Context, entry accounts.Entry, _ []string, progress func(string)) error {
		if runs.Add(1) != 1 {
			return errors.New("unexpected repeated sign-in")
		}
		progress(signIn)
		started <- entry.Directory
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-release:
			if want == "failed" {
				return errors.New("fictional provider unavailable")
			}
			return nil
		}
	}
	prefix, confirm, read, form := panelAccountConnectPrefix+template+"/", "start", "", ""
	prepare := fmt.Sprintf(`{"action":"connect_another_account","label":%q}`, label)
	accept := `{"action":"connect_account"}`
	query := `{"action":"connect_account","attemptId":%q}`
	key, action := template, "connect_account"
	if surface == "classic" {
		var v dockServed
		rec := w.request(http.MethodGet, dockServerPath, "", nil)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil || v.Changes != "on" || !slices.Contains(v.AccountConnectProviders, "codex") {
			t.Fatal("classic form unavailable")
		}
		form = v.Form
	} else {
		var v studioInfo
		rec := w.request(http.MethodGet, studioAPIPrefix, "", nil)
		if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &v) != nil || !v.Person || v.Changes != "all" {
			t.Fatal("studio form unavailable")
		}
		form = v.Form
		prefix, confirm, read = studioAccountsPrefix, "confirm", "connect/"
		prepare = fmt.Sprintf(`{"action":"connect_another_account","provider":"codex","label":%q}`, label)
		accept = `{"action":"connect_another_account"}`
		query = `{"provider":"codex","attemptId":%q}`
		key, action = "codex", "connect_another_account"
	}
	if form == "" {
		t.Fatal("no form")
	}
	send := func(step, body, value string) []byte {
		t.Helper()
		rec := w.request(http.MethodPost, prefix+step, body, func(r *http.Request) { r.Header.Set(panelFormHeader, value) })
		if rec.Code != http.StatusOK {
			t.Fatalf("%s status %d", step, rec.Code)
		}
		for _, hidden := range []string{dir, original.Directory, original.CLI, original.Workdir} {
			if hidden != "" && strings.Contains(rec.Body.String(), hidden) {
				t.Fatalf("unexpected local path at %s", step)
			}
		}
		return rec.Body.Bytes()
	}
	post := func(step, body, value string) panelChangeReply {
		t.Helper()
		var out panelChangeReply
		if json.Unmarshal(send(step, body, value), &out) != nil || out.SchemaVersion != 1 {
			t.Fatalf("invalid %s reply", step)
		}
		wantPreview := step == "prepare" && want != "refused"
		wantResult := step == "prepare" && want == "refused" || surface == "studio" && step == "confirm"
		if (out.Preview != nil) != wantPreview || (out.Result != nil) != wantResult || (out.Connect != nil) != (step != "prepare") {
			t.Fatalf("unexpected %s reply shape at %s", surface, step)
		}
		if out.Result != nil && strings.TrimSpace(out.Result.Text) == "" {
			t.Fatal("missing result text")
		}
		if c := out.Connect; c != nil && (c.AccountID != template || c.Provider != "codex" || c.ExpiresAt.IsZero()) {
			t.Fatal("attempt does not match template or has no expiry")
		}
		return out
	}
	review := post("prepare", prepare, form)
	if runs.Load() != 0 || !reflect.DeepEqual(before, catalog()) {
		t.Fatal("prepare changed fixture")
	}
	if want == "refused" {
		if admits.Load() != 0 || review.Result.Outcome != "refused" {
			t.Fatal("expected refusal")
		}
		return
	}
	p := review.Preview
	if !panelAccountID.MatchString(p.AttemptID) || len(p.Form) != 64 || p.Form == form || p.ExpiresAt.IsZero() || p.Confirm == "" || p.Refused == "" ||
		p.Action != action || p.Key != key || !strings.Contains(p.Title, label) || admits.Load() != 1 {
		t.Fatal("review must bind one admitted template, the label, a distinct form and an attempt ID")
	}

	lines := p.Lines
	if surface == "studio" {
		if !strings.Contains(p.Summary, label) || len(p.Lines) == 0 {
			t.Fatal("missing Studio CLI review")
		}
		lines = p.Details
	}
	details := strings.Join(reviewTexts(lines), " ")
	if !strings.Contains(details, original.Label) || !strings.Contains(details, label) || p.Lost == "" {
		t.Fatal("review omitted template, new label or lost reply guidance")
	}
	if loseReply {
		send(confirm, accept, p.Form)
	} else {
		res := post(confirm, accept, p.Form)
		if res.Connect.ID != p.AttemptID || res.Connect.State != "waiting" {
			t.Fatal("start did not return the reviewed waiting attempt")
		}
		if surface == "studio" && res.Result.Outcome != "done" {
			t.Fatal("Studio did not acknowledge start")
		}
	}
	var contextDir string
	select {
	case contextDir = <-started:
	case <-time.After(3 * time.Second):
		t.Fatal("fixture runner did not start")
	}
	if filepath.Dir(contextDir) != dir || contextDir == original.Directory {
		t.Fatal("runner did not receive a fresh private directory")
	}
	body := fmt.Sprintf(query, p.AttemptID)
	inspect := func(step, state string) *panelAccountConnectState {
		t.Helper()
		v := post(read+step, body, form).Connect
		if v.ID != p.AttemptID || v.State != state {
			t.Fatalf("%s did not return the reviewed %s attempt", step, state)
		}
		return v
	}
	pending := inspect("status", "waiting")
	if pending.SignInURL != signIn || pending.AuthorizationURL != "" || pending.ConnectedAccountID != "" || !reflect.DeepEqual(before, catalog()) {
		t.Fatal("waiting must expose the sign-in address without publishing an account")
	}
	w.h.changes.mu.Lock()
	attempt := w.h.changes.connectAttempts[p.AttemptID]
	w.h.changes.mu.Unlock()
	if attempt == nil {
		t.Fatal("missing reviewed attempt")
	}
	if want == "cancelled" {
		cancelled := inspect("cancel", want)
		if cancelled.Reason != "cancelled" || cancelled.SignInURL != "" || cancelled.AuthorizationURL != "" {
			t.Fatal("cancel did not clear sign-in addresses")
		}
	} else {
		close(release)
	}
	connectWait(t, attempt)
	end := inspect("status", want)
	if end.SignInURL != "" || end.AuthorizationURL != "" || runs.Load() != 1 {
		t.Fatal("terminal status retained a sign-in address or ran sign-in more than once")
	}
	after := catalog()
	if want != "connected" {
		if !reflect.DeepEqual(before, after) || end.ConnectedAccountID != "" {
			t.Fatal("failed or cancelled sign-in published an account")
		}
		return
	}
	n := len(before.Entries)
	if len(after.Entries) != n+1 || !reflect.DeepEqual(after.Entries[:n], before.Entries) {
		t.Fatal("expected one append with all prior accounts unchanged")
	}
	added := after.Entries[n]
	if added.ID == "" || added.ID != end.ConnectedAccountID || added.Provider != "codex" || added.Label != label ||
		added.Mode != "explicit_directory" || added.Directory != contextDir || added.CLI != original.CLI || added.Workdir != original.Workdir {
		t.Fatal("appended account did not match the reviewed template and isolated sign-in")
	}
}
