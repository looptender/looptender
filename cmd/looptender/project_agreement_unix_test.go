//go:build unix

package main

import (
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
