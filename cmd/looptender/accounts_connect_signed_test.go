package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/accounts"
	"github.com/looptender/looptender/internal/testexec"
)

func stubClaudeSignature(t *testing.T, check func(path string) error) *[]string {
	t.Helper()
	var seen []string
	accountClaudeSignature = func(_ context.Context, path string) error {
		seen = append(seen, path)
		return check(path)
	}
	t.Cleanup(func() { accountClaudeSignature = accountClaudeCodesign })
	return &seen
}

func TestAccountsConnectRunsTheSignInOnlyWithAVerifiedCopy(t *testing.T) {
	for _, tc := range []struct {
		name    string
		verdict error
	}{{"verified", nil}, {"refused", errors.New("unverified")}} {
		t.Run(tc.name, func(t *testing.T) {
			g := newConnectRig(t, "claude-code")
			var verified []string
			g.deps.verify = func(_ context.Context, e accounts.Entry, image string, env []string) error {
				verified = append(verified, image)
				if e.Provider != "claude-code" || e.Directory == "" {
					t.Fatalf("verified without the new login's directory: %+v", e)
				}
				dir := ""
				for _, pair := range env {
					if v, ok := strings.CutPrefix(pair, "CLAUDE_CONFIG_DIR="); ok {
						dir = v
					}
				}
				if dir != e.Directory {
					t.Fatalf("verified outside the new login's directory: %q", dir)
				}
				return tc.verdict
			}
			code := g.connect(accountConnectOptions{provider: "claude-code", label: "Example second"})
			if len(verified) != 1 || verified[0] != g.template.CLI+".staged" {
				t.Fatalf("verified %q, not the staged copy", verified)
			}
			if tc.verdict != nil {
				if code == exitOK || len(g.ran) != 0 || !strings.Contains(g.err.String()+g.out.String(), "signature and version") {
					t.Fatalf("an unverified copy signed in: %d %+v %s", code, g.ran, g.err.String())
				}
				if len(g.entries(t)) != 1 {
					t.Fatal("an unverified sign-in added an entry")
				}
				if left, _ := filepath.Glob(filepath.Join(g.dir, "connection-*")); len(left) != 0 {
					t.Fatalf("a refused sign-in left its folder behind: %q", left)
				}
				return
			}
			if code != exitOK || len(g.ran) != 1 || g.ran[0].CLI != verified[0] {
				t.Fatalf("signed in with %+v, verified %q: %d %s", g.ran, verified, code, g.err.String())
			}
		})
	}
}

func TestAccountConnectVerifyChecksTheCopyAndItsVersion(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix stand-in")
	}
	dir := t.TempDir()
	e := accounts.Entry{Provider: "claude-code", Workdir: dir, Directory: dir}
	for _, tc := range []struct {
		name, version string
		signed, ok    bool
	}{
		{"signed current", "2.1.341 (Claude Code)", true, true},
		{"signed minimum", "2.1.326 (Claude Code)", true, true},
		{"signed older", "2.1.325 (Claude Code)", true, false},
		{"signed unparseable", "Claude Code, latest", true, false},
		{"unsigned current", "2.1.341 (Claude Code)", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			image := filepath.Join(t.TempDir(), "claude")
			testexec.Script(t, image, "#!/bin/sh\n[ \"$1\" = --version ] || exit 9\nprintf '%s\\n' '"+tc.version+"'\n")
			seen := stubClaudeSignature(t, func(string) error {
				if tc.signed {
					return nil
				}
				return errors.New("unverified_cli")
			})
			err := accountConnectVerify(context.Background(), e, image, []string{"PATH=/usr/bin:/bin"})
			if (err == nil) != tc.ok {
				t.Fatalf("verify = %v, want ok=%v", err, tc.ok)
			}
			if len(*seen) != 1 || (*seen)[0] != image {
				t.Fatalf("signature checked on %q, not the copy", *seen)
			}
		})
	}
	if err := accountConnectVerify(context.Background(), accounts.Entry{Provider: "codex"}, "/nonexistent/example", nil); err != nil {
		t.Fatalf("codex sign-in gained a Claude check: %v", err)
	}
}

func TestAccountConnectAdmitsTheLaunchersBuildOnlyWhenSigned(t *testing.T) {
	c := newClaudeInstall(t)
	native := append([]byte{0xcf, 0xfa, 0xed, 0xfe}, []byte("fictional-native-image")...)
	target := filepath.Join(c.versions, "2.1.341")
	if err := os.WriteFile(target, native, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, c.launcher); err != nil {
		t.Fatal(err)
	}
	pruned := accounts.Entry{Provider: "claude-code", CLI: filepath.Join(c.versions, "2.1.326"), Workdir: c.root}
	launcher := accounts.Entry{Provider: "claude-code", CLI: c.launcher, Workdir: c.root}
	sum := sha256.Sum256(native)
	want := hex.EncodeToString(sum[:])
	seen := stubClaudeSignature(t, func(string) error { return nil })
	for _, e := range []accounts.Entry{launcher, pruned} {
		digest, err := accountConnectDigest(context.Background(), e)
		if err != nil || digest != want {
			t.Fatalf("%s not admitted through the launcher: %q %v", e.CLI, digest, err)
		}
	}
	for _, path := range *seen {
		if path != target {
			t.Fatalf("signature checked on %q, not the launcher's build", path)
		}
	}
	image, cleanup, err := accountConnectStage(context.Background(), pruned, want)
	if err != nil {
		t.Fatal(err)
	}
	staged, _ := os.ReadFile(image)
	cleanup()
	if string(staged) != string(native) {
		t.Fatal("staged bytes are not the launcher's build")
	}
	stubClaudeSignature(t, func(string) error { return errors.New("unverified_cli") })
	if _, err := accountConnectDigest(context.Background(), launcher); err == nil {
		t.Fatal("an unsigned build admitted for sign-in")
	}
	codex := accounts.Entry{Provider: "codex", CLI: target}
	if _, err := accountConnectDigest(context.Background(), codex); err != nil {
		t.Fatalf("codex admission gained a Claude signature check: %v", err)
	}
}

func TestAccountsConnectKeepsTheClaudeLauncher(t *testing.T) {
	c := newClaudeInstall(t)
	target := c.update(t, "2.1.341", "#!/bin/sh\n")
	for _, tc := range []struct{ provider, want string }{{"claude-code", c.launcher}, {"codex", target}} {
		e, err := accountConnectTemplate(accounts.File{}, accountConnectOptions{provider: tc.provider, cli: c.launcher, workdir: c.root})
		if err != nil || e.CLI != tc.want {
			t.Fatalf("%s template: %q %v", tc.provider, e.CLI, err)
		}
	}
}

func TestPanelAccountConnectClaudeRunsOnlyAVerifiedCopy(t *testing.T) {
	if runtime.GOOS != "darwin" || runtime.GOARCH != "arm64" {
		t.Skip("Claude sign-in from the panel is offered on macOS arm64 only")
	}
	for _, refuse := range []bool{false, true} {
		t.Run(map[bool]string{false: "verified", true: "refused"}[refuse], func(t *testing.T) {
			dir, e := accountFixture(t, "claude-code")
			ctx, cancel := context.WithCancel(context.Background())
			t.Cleanup(cancel)
			c, err := newPanelChanges(ctx, "", &dockReader{accountsDir: dir}, time.Now(), time.Now)
			if err != nil {
				t.Fatal(err)
			}
			c.quotaEnv = []string{"HOME=" + e.Workdir, "CLAUDE_CONFIG_DIR=" + filepath.Join(e.Workdir, "example-default")}
			c.caller = "thr_example_owner"
			c.connectAdmit = func(context.Context, accounts.Entry) (string, error) {
				raw, err := os.ReadFile(e.CLI)
				sum := sha256.Sum256(raw)
				return hex.EncodeToString(sum[:]), err
			}
			var verified, ran string
			c.connectVerify = func(_ context.Context, selected accounts.Entry, image string, env []string) error {
				verified = image
				configDir := ""
				for _, pair := range env {
					if v, ok := strings.CutPrefix(pair, "CLAUDE_CONFIG_DIR="); ok {
						configDir = v
					}
				}
				if selected.Directory == "" || configDir != selected.Directory || filepath.Dir(configDir) != dir || !strings.HasPrefix(filepath.Base(configDir), "connection-") {
					t.Errorf("verified outside the new login's folder: %q for %q", configDir, selected.Directory)
				}
				if refuse {
					return errors.New("unverified")
				}
				return nil
			}
			c.connectRun = func(_ context.Context, selected accounts.Entry, _ []string, _ func(string)) error {
				ran = selected.CLI
				return errors.New("fixture stops here")
			}
			a := connectStart(t, c, e, "Example second")
			connectWait(t, a)
			if verified == "" || verified == e.CLI {
				t.Fatalf("verified %q, not a private copy", verified)
			}
			if refuse {
				if ran != "" || a.view.Reason != "unverified_cli" {
					t.Fatalf("an unverified copy signed in: ran %q, reason %q", ran, a.view.Reason)
				}
				if left, _ := filepath.Glob(filepath.Join(dir, "connection-*")); len(left) != 0 {
					t.Fatalf("a refused sign-in left its folder behind: %q", left)
				}
				return
			}
			if ran != verified {
				t.Fatalf("signed in with %q, verified %q", ran, verified)
			}
		})
	}
}
