package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
)

func studioLauncherHome(t *testing.T, root, build string) (home, launcher string) {
	t.Helper()
	home = filepath.Join(root, "home")
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	bin := filepath.Join(home, ".local", "bin")
	for _, d := range []string{versions, bin} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(versions, build), []byte("example"), 0o700); err != nil {
		t.Fatal(err)
	}
	launcher = filepath.Join(bin, "claude")
	if err := os.Symlink(filepath.Join(versions, build), launcher); err != nil {
		t.Fatal(err)
	}
	return home, launcher
}

func studioSignedClaude(t *testing.T, signed bool) *atomic.Int64 {
	t.Helper()
	var calls atomic.Int64
	accountClaudeSignature = func(context.Context, string) error {
		calls.Add(1)
		if signed {
			return nil
		}
		return errors.New("unverified_cli")
	}
	t.Cleanup(func() { accountClaudeSignature = accountClaudeCodesign })
	return &calls
}

func studioPost(t *testing.T, w studioWorld, path, body, form string) panelChangeReply {
	t.Helper()
	rec := w.request(http.MethodPost, path, body, func(r *http.Request) { r.Header.Set(panelFormHeader, form) })
	var reply panelChangeReply
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &reply) != nil {
		t.Fatalf("%s %s: %d %s", path, body, rec.Code, rec.Body)
	}
	return reply
}

func TestStudioUseCurrentClaudeCodeRepointsOnlyTheProgram(t *testing.T) {
	w, acctDir, _, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	root := filepath.Dir(acctDir)
	home, launcher := studioLauncherHome(t, root, "2.1.341")
	signatures := studioSignedClaude(t, true)
	w.h.changes.quotaEnv = []string{"HOME=" + home, "PATH=" + filepath.Join(root, "empty")}
	var checks atomic.Int64
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		checks.Add(1)
		return nil, errors.New("example")
	}
	gone := filepath.Join(root, "opt", "claude-code", "2.1.326")
	var id, handle string
	var before accounts.Entry
	err := accounts.Update(acctDir, func(f *accounts.File) error {
		for i := range f.Entries {
			if f.Entries[i].Provider == "claude-code" {
				f.Entries[i].CLI = gone
				id, handle, before = f.Entries[i].ID, f.Handle(f.Entries[i].ID), f.Entries[i]
			}
		}
		return nil
	})
	if err != nil || id == "" {
		t.Fatalf("fixture: %v", err)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	prepBody := fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle)
	prep := studioPost(t, w, studioAccountsPrefix+"prepare", prepBody, info.Form)
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep.Result)
	}
	raw, _ := json.Marshal(prep)
	for _, private := range []string{home, root, before.Directory, before.Workdir} {
		if strings.Contains(string(raw), private) {
			t.Fatalf("preview exposes %q: %s", private, raw)
		}
	}
	if !strings.Contains(string(raw), "2.1.326, no longer installed") || !strings.Contains(string(raw), "now 2.1.341") {
		t.Fatalf("preview lacks old and new program: %s", raw)
	}
	if f, _ := accounts.Load(acctDir); accounts.Find(&f, id).CLI != gone {
		t.Fatal("prepare changed the selection")
	}
	conf := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form)
	if conf.Result == nil || conf.Result.Outcome != "done" || signatures.Load() < 2 {
		t.Fatalf("confirm: %+v", conf.Result)
	}
	f, _ := accounts.Load(acctDir)
	after := accounts.Find(&f, id)
	if after.CLI != launcher || after.Label != before.Label || after.Mode != before.Mode || after.Directory != before.Directory || after.Workdir != before.Workdir || after.Revision == before.Revision {
		t.Fatalf("after = %+v", after)
	}
	if checks.Load() != 1 {
		t.Fatalf("sign-in checks = %d, want 1", checks.Load())
	}
	if again := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form); again.Result == nil || again.Result.Outcome != "review_again" {
		t.Fatalf("replay: %+v", again.Result)
	}
	if same := studioPost(t, w, studioAccountsPrefix+"prepare", prepBody, info.Form); same.Result == nil || same.Result.Outcome != "unchanged" {
		t.Fatalf("second prepare: %+v", same)
	}
}

func TestStudioUseCurrentClaudeCodeRefusesABuildTheReaderWouldNotRun(t *testing.T) {
	for _, c := range []struct {
		name, build string
		signed      bool
		offer       dockClaudeLauncher
		want        string
	}{
		{"older than the reader supports", "2.1.300", true, dockClaudeLauncher{version: "2.1.300"}, "older than the usage reader supports"},
		{"not signed by Anthropic", "2.1.341", false, dockClaudeLauncher{version: "2.1.341", unsigned: true}, "code signature"},
	} {
		t.Run(c.name, func(t *testing.T) {
			w, acctDir, hClaude, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
			root := filepath.Dir(acctDir)
			home, _ := studioLauncherHome(t, root, c.build)
			studioSignedClaude(t, c.signed)
			w.h.changes.quotaEnv = []string{"HOME=" + home}
			var info studioInfo
			if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
				t.Fatal(rec.Body)
			}
			got := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"use_current_program","account":%q}`, hClaude), info.Form)
			if got.Preview != nil || got.Result == nil || got.Result.Outcome != "refused" || !strings.Contains(got.Result.Text, c.want) || !strings.Contains(got.Result.Text, c.build) {
				t.Fatalf("offered: %+v", got)
			}
			if got := studioClaudeLauncherOffer(context.Background(), w.h.changes.quotaEnv); got != c.offer {
				t.Fatalf("offer = %+v", got)
			}
		})
	}
}

func TestStudioLauncherOfferChecksTheSignatureOncePerBuild(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("documented in docs/windows.md: Looptender Studio does not start on Windows")
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home, launcher := studioLauncherHome(t, root, "2.1.341")
	env := []string{"HOME=" + home}
	target, _ := filepath.EvalSymlinks(launcher)
	calls := studioSignedClaude(t, true)
	want := dockClaudeLauncher{version: "2.1.341", supported: true}
	for range 3 {
		if got := studioClaudeLauncherOffer(context.Background(), env); got != want {
			t.Fatalf("offer = %+v", got)
		}
	}
	if calls.Load() != 1 {
		t.Fatalf("signature checked %d times for one build", calls.Load())
	}
	later := time.Now().Add(time.Minute)
	if err := os.Chtimes(target, later, later); err != nil {
		t.Fatal(err)
	}
	studioSignedClaude(t, false)
	if got := studioClaudeLauncherOffer(context.Background(), env); got != (dockClaudeLauncher{version: "2.1.341", unsigned: true}) {
		t.Fatalf("offer after the build changed = %+v", got)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := os.Chtimes(target, later.Add(time.Minute), later.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	accountClaudeSignature = func(ctx context.Context, _ string) error { return ctx.Err() }
	if got := studioClaudeLauncherOffer(ctx, env); got != (dockClaudeLauncher{version: "2.1.341", unchecked: true}) {
		t.Fatalf("offer on a cancelled check = %+v", got)
	}
	calls = studioSignedClaude(t, true)
	if got := studioClaudeLauncherOffer(context.Background(), env); got != want || calls.Load() != 1 {
		t.Fatalf("a cancelled check was cached: %+v after %d calls", got, calls.Load())
	}
	info, err := os.Stat(target)
	if err != nil {
		t.Fatal(err)
	}
	swap := target + ".new"
	if err := os.WriteFile(swap, []byte("example"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(swap, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(swap, target); err != nil {
		t.Fatal(err)
	}
	calls = studioSignedClaude(t, false)
	if got := studioClaudeLauncherOffer(context.Background(), env); got != (dockClaudeLauncher{version: "2.1.341", unsigned: true}) || calls.Load() != 1 {
		t.Fatalf("a replaced build with the same size and time kept its result: %+v after %d calls", got, calls.Load())
	}
}

func TestStudioCheckSignInAndKeepUsageUpdated(t *testing.T) {
	w, _, _, hCodex, quotaCalls, _, _ := setupStudioAccountCLIFixture(t, true, true)
	var checks atomic.Int64
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		checks.Add(1)
		return nil, errors.New("example")
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	prep := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"check_sign_in","account":%q}`, hCodex), info.Form)
	lines, _ := json.Marshal(prep.Preview)
	if prep.Preview == nil || checks.Load() != 0 || !strings.Contains(string(lines), "login status") {
		t.Fatalf("check prepare: %s checks=%d", lines, checks.Load())
	}
	studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"check_sign_in"}`, prep.Preview.Form)
	if checks.Load() != 1 {
		t.Fatalf("checks = %d", checks.Load())
	}
	keep := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"keep_usage_updated","account":%q}`, hCodex), info.Form)
	if keep.Preview == nil || keep.Preview.Action != "keep_usage_updated" {
		t.Fatalf("keep prepare: %+v", keep)
	}
	done := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"keep_usage_updated"}`, keep.Preview.Form)
	if done.Result == nil || done.Result.Outcome != "done" {
		t.Fatalf("keep confirm: %+v", done.Result)
	}
	if quotaCalls.Load() != 0 {
		t.Fatalf("keep usage updated read quota %d times", quotaCalls.Load())
	}
}
