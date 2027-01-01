package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/accountuse"
)

func studioBundleHome(t *testing.T, root, build, folder string) (home, launcher, program string) {
	t.Helper()
	home, launcher = studioLauncherHome(t, root, build)
	versions := filepath.Join(home, ".local", "share", "claude", "versions")
	program = filepath.Join(versions, "bundles", folder, "claude.app", "Contents", "MacOS", "claude")
	if err := os.MkdirAll(filepath.Dir(program), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(versions, build), program); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(program, filepath.Join(versions, build)); err != nil {
		t.Fatal(err)
	}
	return home, launcher, program
}

func TestStudioUseCurrentClaudeCodeWithAnAppBundle(t *testing.T) {
	w, acctDir, handle, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
	root := filepath.Dir(acctDir)
	home, launcher, _ := studioBundleHome(t, root, "2.1.354", "2.1.354@example")
	studioSignedClaude(t, true)
	w.h.changes.quotaEnv = []string{"HOME=" + home, "PATH=" + filepath.Join(root, "empty")}
	w.h.changes.checkRun = func(context.Context, string, []string, []string, string) ([]byte, error) {
		return nil, errors.New("example")
	}
	gone := filepath.Join(root, "opt", "2.1.351@example", "claude.app", "Contents", "MacOS", "claude")
	var id string
	if err := accounts.Update(acctDir, func(f *accounts.File) error {
		for i := range f.Entries {
			if f.Entries[i].Provider == "claude-code" {
				f.Entries[i].CLI, id = gone, f.Entries[i].ID
			}
		}
		return nil
	}); err != nil || id == "" {
		t.Fatalf("fixture: %v", err)
	}
	if got := studioClaudeLauncherOffer(context.Background(), w.h.changes.quotaEnv); got != (dockLauncher{version: "2.1.354", supported: true}) {
		t.Errorf("offer = %+v", got)
	}
	var info studioInfo
	if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
		t.Fatal(rec.Body)
	}
	prep := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle), info.Form)
	if prep.Preview == nil {
		t.Fatalf("prepare: %+v", prep.Result)
	}
	raw, _ := json.Marshal(prep)
	if !strings.Contains(string(raw), "Claude Code 2.1.351, no longer installed") || !strings.Contains(string(raw), "now 2.1.354") {
		t.Fatalf("preview lacks old and new version: %s", raw)
	}
	conf := studioPost(t, w, studioAccountsPrefix+"confirm", `{"action":"use_current_program"}`, prep.Preview.Form)
	if conf.Result == nil || conf.Result.Outcome != "done" || !strings.Contains(conf.Result.Text, "(2.1.354)") {
		t.Fatalf("confirm: %+v", conf.Result)
	}
	f, _ := accounts.Load(acctDir)
	if after := accounts.Find(&f, id); after.CLI != launcher {
		t.Fatalf("recorded %q", after.CLI)
	}
	if got := studioProgramName(*accounts.Find(&f, id)); got != "the Claude Code launcher (now 2.1.354)" {
		t.Fatalf("named %q", got)
	}
}

func TestStudioSaysWhenTheClaudeCodeVersionCannotBeRead(t *testing.T) {
	for _, folder := range []string{"example", "example@2.1.354", "@2.1.354"} {
		t.Run(folder, func(t *testing.T) {
			w, acctDir, handle, _, _, _, _ := setupStudioAccountCLIFixture(t, true, true)
			home, launcher, _ := studioBundleHome(t, filepath.Dir(acctDir), "2.1.354", folder)
			signatures := studioSignedClaude(t, true)
			w.h.changes.quotaEnv = []string{"HOME=" + home}
			var info studioInfo
			if rec := w.request(http.MethodGet, studioAPIPrefix, "", nil); json.Unmarshal(rec.Body.Bytes(), &info) != nil {
				t.Fatal(rec.Body)
			}
			got := studioPost(t, w, studioAccountsPrefix+"prepare", fmt.Sprintf(`{"action":"use_current_program","account":%q}`, handle), info.Form)
			if got.Preview != nil || got.Result == nil || got.Result.Outcome != "refused" || got.Result.Text != studioClaudeUnversioned+" Nothing was changed." {
				t.Fatalf("prepare: %+v", got.Result)
			}
			offer := studioClaudeLauncherOffer(context.Background(), w.h.changes.quotaEnv)
			if offer != (dockLauncher{unversioned: true}) || signatures.Load() != 0 {
				t.Fatalf("offer = %+v after %d signature checks", offer, signatures.Load())
			}
			use := accountuse.AccountUse{Handle: "example", Provider: "claude-code"}
			updating := map[string]dockAccountUpdating{"example": {updating: &accounts.UsageUpdating{State: "off", Reason: usageDefaultNoProgram}}}
			row := studioAccountUpdatesFor(use, updating, nil, map[string]dockLauncher{"claude-code": offer})
			if row.Action != "" || row.Fix != studioClaudeUnversioned {
				t.Fatalf("row offers %q %q", row.Action, row.Fix)
			}
			if got := studioProgramName(accounts.Entry{Provider: "claude-code", CLI: launcher}); got != "the Claude Code launcher (now a version that could not be read)" {
				t.Fatalf("named %q", got)
			}
		})
	}
}
