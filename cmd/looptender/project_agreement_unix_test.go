//go:build unix

package main

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func agreementTree(t *testing.T, dir string) map[string]string {
	t.Helper()
	got := map[string]string{}
	_ = filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err == nil && info.Mode().IsRegular() {
			b, _ := os.ReadFile(p)
			got[p] = string(b)
		}
		return nil
	})
	return got
}

func TestProjectAgreementRefusesLinksAndCheckouts(t *testing.T) {
	for _, tc := range []struct {
		name    string
		arrange func(t *testing.T, f agreementFixture, outside string)
		showErr bool
	}{
		{"linked digest directory", func(t *testing.T, f agreementFixture, outside string) {
			link := filepath.Join(f.root, "digest-link")
			if err := os.Symlink(outside, link); err != nil {
				t.Fatal(err)
			}
			agreementDigestDir = func() (string, error) { return link, nil }
		}, false},
		{"linked slug folder", func(t *testing.T, f agreementFixture, outside string) {
			if err := os.RemoveAll(f.projectDir); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, f.projectDir); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"linked agreement file", func(t *testing.T, f agreementFixture, outside string) {
			target := filepath.Join(outside, "target.json")
			if err := os.WriteFile(target, []byte("outside\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, f.agreementPath()); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"linked digest file", func(t *testing.T, f agreementFixture, outside string) {
			target := filepath.Join(outside, "digest.json")
			if err := os.WriteFile(target, []byte("outside\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(f.agreementPath(), []byte("{}\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			digests := filepath.Join(f.root, "agreement-digests")
			if err := os.MkdirAll(digests, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(target, filepath.Join(digests, "example-app.json")); err != nil {
				t.Fatal(err)
			}
		}, true},
		{"nested checkout", func(t *testing.T, f agreementFixture, outside string) {
			if err := os.Mkdir(filepath.Join(f.projectDir, ".git"), 0o700); err != nil {
				t.Fatal(err)
			}
		}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			outside := filepath.Join(f.root, "outside")
			if err := os.MkdirAll(outside, 0o700); err != nil {
				t.Fatal(err)
			}
			tc.arrange(t, f, outside)
			beforeOutside := agreementTree(t, outside)
			beforeProject := agreementTree(t, filepath.Dir(f.projectDir))
			code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard")
			if code != exitFailed || !strings.Contains(errOut, "nothing written") {
				t.Fatalf("set (%d): %s", code, errOut)
			}
			if after := agreementTree(t, outside); len(after) != len(beforeOutside) || !sameAgreementTree(after, beforeOutside) {
				t.Fatalf("set wrote outside: %v", after)
			}
			if after := agreementTree(t, filepath.Dir(f.projectDir)); !sameAgreementTree(after, beforeProject) {
				t.Fatalf("set changed the Cortex root: %v", after)
			}
			code, out, _ := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app")
			if tc.showErr && (code != exitFailed || !strings.Contains(out, "unavailable")) {
				t.Fatalf("show (%d): %s", code, out)
			}
		})
	}
}

func sameAgreementTree(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for k, v := range a {
		if b[k] != v {
			return false
		}
	}
	return true
}

func agreementPaths(t *testing.T, dir string) []string {
	t.Helper()
	var got []string
	err := filepath.Walk(dir, func(p string, info os.FileInfo, err error) error {
		if err != nil {
			return err
		}
		entry := p + " " + info.Mode().String()
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			entry += fmt.Sprintf(" %d %x", len(b), sha256.Sum256(b))
		}
		got = append(got, entry)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func makeAgreementTestCheckout(t *testing.T, dir string) {
	t.Helper()
	for _, d := range []string{".git/objects/info", ".git/objects/pack", ".git/refs/heads", ".git/refs/tags", ".git/info", ".git/hooks"} {
		if err := os.MkdirAll(filepath.Join(dir, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for name, body := range map[string]string{
		".git/HEAD":         "ref: refs/heads/main\n",
		".git/config":       "[core]\n\trepositoryformatversion = 0\n\tbare = false\n",
		".git/description":  "example\n",
		".git/info/exclude": "",
		"README.md":         "example\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func agreementPathsDiff(before, after []string) string {
	was := map[string]bool{}
	for _, p := range before {
		was[p] = true
	}
	now := map[string]bool{}
	for _, p := range after {
		now[p] = true
	}
	var lines []string
	for _, p := range before {
		if !now[p] {
			lines = append(lines, "- "+p)
		}
	}
	for _, p := range after {
		if !was[p] {
			lines = append(lines, "+ "+p)
		}
	}
	return strings.Join(lines, "\n")
}

func TestProjectAgreementRefusesADigestFolderInACheckout(t *testing.T) {
	for _, tc := range []struct{ name, under string }{
		{"leaf", ""},
		{"nested", filepath.Join("example", "agreements")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			checkout := filepath.Join(f.root, "checkout")
			makeAgreementTestCheckout(t, checkout)
			digests := filepath.Join(checkout, tc.under)
			agreementDigestDir = func() (string, error) { return digests, nil }
			before := agreementPaths(t, checkout)
			code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard")
			if code != exitFailed || !strings.Contains(errOut, "Git checkout") || !strings.Contains(errOut, "nothing written") {
				t.Fatalf("set (%d): %s", code, errOut)
			}
			if diff := agreementPathsDiff(before, agreementPaths(t, checkout)); diff != "" {
				t.Fatalf("set wrote into the checkout:\n%s", diff)
			}
			if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
				t.Fatalf("agreement.json written: %v", err)
			}
		})
	}
}

func TestAgreementCheckoutListingSeesEveryChange(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(dir string) error
	}{
		{"file in the checkout", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "example-app.json"), nil, 0o600)
		}},
		{"file inside .git", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, ".git", "objects", "example.lock"), nil, 0o600)
		}},
		{"folder inside .git", func(dir string) error {
			return os.Mkdir(filepath.Join(dir, ".git", "refs", "example"), 0o700)
		}},
		{"removed file inside .git", func(dir string) error {
			return os.Remove(filepath.Join(dir, ".git", "description"))
		}},
		{"same-size content change", func(dir string) error {
			return os.WriteFile(filepath.Join(dir, "README.md"), []byte("changed\n"), 0o644)
		}},
		{"mode change", func(dir string) error {
			head := filepath.Join(dir, ".git", "HEAD")
			info, err := os.Stat(head)
			if err != nil {
				return err
			}
			return os.Chmod(head, info.Mode().Perm()^0o100)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "checkout")
			makeAgreementTestCheckout(t, dir)
			before := agreementPaths(t, dir)
			if diff := agreementPathsDiff(before, agreementPaths(t, dir)); diff != "" {
				t.Fatalf("an unchanged checkout lists differently:\n%s", diff)
			}
			if err := tc.change(dir); err != nil {
				t.Fatal(err)
			}
			if agreementPathsDiff(before, agreementPaths(t, dir)) == "" {
				t.Fatal("the listing missed the change")
			}
		})
	}
}

func TestProjectAgreementRefusesALinkedLockFile(t *testing.T) {
	f := setupAgreementTest(t)
	digests := filepath.Join(f.root, "agreement-digests")
	if err := os.MkdirAll(digests, 0o700); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(f.root, "outside", "lock-target")
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(digests, "example-app.lock")); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard")
	if code != exitFailed || !strings.Contains(errOut, "nothing written") {
		t.Fatalf("set (%d): %s", code, errOut)
	}
	if _, err := os.Lstat(target); !os.IsNotExist(err) {
		t.Fatalf("the lock was created through the link: %v", err)
	}
	if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
		t.Fatalf("agreement.json written: %v", err)
	}
}

func TestProjectAgreementDigestBaseBoundary(t *testing.T) {
	f := setupAgreementTest(t)
	realHome := filepath.Join(f.root, "real-home")
	realState := filepath.Join(f.root, "real-state")
	for _, d := range []string{realHome, realState} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(realHome, filepath.Join(f.root, "home-link")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(realState, filepath.Join(f.root, "state-link")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(f.root, "home-link"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(f.root, "state-link"))
	dir, err := productionAgreementDigestDir()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(dir, realHome+string(filepath.Separator)) && !strings.HasPrefix(dir, realState+string(filepath.Separator)) {
		t.Fatalf("the state base was not resolved once: %s", dir)
	}
	agreementDigestDir = productionAgreementDigestDir
	outside := filepath.Join(f.root, "outside")
	if err := os.MkdirAll(outside, 0o700); err != nil {
		t.Fatal(err)
	}
	named := filepath.Dir(dir)
	if err := os.MkdirAll(filepath.Dir(named), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, named); err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard")
	if code != exitFailed || !strings.Contains(errOut, "nothing written") {
		t.Fatalf("set through a linked folder below the state base (%d): %s", code, errOut)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("set wrote through the link: %v", entries)
	}
}

func TestInitAgreementReadsTheSameStateAsShow(t *testing.T) {
	f := setupAgreementTest(t)
	if code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard"); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errOut)
	}
	record := filepath.Join(f.root, "agreement-digests", "example-app.json")
	if err := os.Remove(record); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(f.root, "missing-target.json"), record); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app", "--json")
	if code != exitFailed || !strings.Contains(out, `"status":"unavailable"`) {
		t.Fatalf("show (%d): %s", code, out)
	}
	code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, "loop-dangling")...)
	if code != exitOK {
		t.Fatalf("init (%d): %s", code, errOut)
	}
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.WorkingAgreement != initAgreementUnavailable || rep.WorkingAgreementReason == "" {
		t.Fatalf("init workingAgreement = %q %q (%v)", rep.WorkingAgreement, rep.WorkingAgreementReason, err)
	}
}

func readOnlyAgreementDigests(t *testing.T, f agreementFixture) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	digests := filepath.Join(f.root, "agreement-digests")
	if err := os.MkdirAll(digests, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(digests, "example-app.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(digests, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(digests, 0o700) })
}

func TestInitAgreementJSONSaysUnconfirmedWhenOnlyTheConfirmationFailed(t *testing.T) {
	f := setupAgreementTest(t)
	readOnlyAgreementDigests(t, f)
	code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, "loop-unconfirmed-first", "--agreement-preset", "local")...)
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); code != exitOK || err != nil {
		t.Fatalf("init (%d): %v %s %s", code, err, out, errOut)
	}
	if rep.WorkingAgreement != initAgreementUnconfirmed {
		t.Fatalf("workingAgreement = %q, want %q", rep.WorkingAgreement, initAgreementUnconfirmed)
	}
	if rec := f.record(t); rec.Preset != agreementPresetLocal {
		t.Fatalf("record = %+v", rec)
	}
}

func TestInitAgreementSaysWhenOnlyTheConfirmationFailed(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("a read-only folder does not stop root")
	}
	f := setupAgreementTest(t)
	digests := filepath.Join(f.root, "agreement-digests")
	if err := os.MkdirAll(digests, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(digests, "example-app.lock"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(digests, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(digests, 0o700) })
	dir := filepath.Join(f.root, "loops", "loop-unconfirmed")
	args := []string{"init", "--non-interactive", "--name", "loop-unconfirmed", "--agent", "bb", "--thread", "thr_example_unconfirmed", "--provider", "codex", "--project", f.repo, "--directory", dir, "--task", "Fictional agreement task.", "--agreement-preset", "local"}
	code, out, errOut := runCLIForCortexInitTest(args...)
	if code != exitOK {
		t.Fatalf("init (%d): %s", code, errOut)
	}
	if !strings.Contains(out, "agreement.json written, but not confirmed") || strings.Contains(out, "not written") {
		t.Fatalf("text output:\n%s", out)
	}
	if rec := f.record(t); rec.Preset != agreementPresetLocal {
		t.Fatalf("record = %+v", rec)
	}
	code, out, _ = runCLIForCortexInitTest(agreementInitArgs(f, "loop-unconfirmed-json")...)
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); code != exitOK || err != nil || rep.WorkingAgreement != initAgreementExisting {
		t.Fatalf("a later init (%d) = %q (%v)", code, rep.WorkingAgreement, err)
	}
}
