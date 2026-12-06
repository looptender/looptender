package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/outcome"
)

const (
	outcomeHead  = "1111111111111111111111111111111111111111"
	outcomeMerge = "3333333333333333333333333333333333333333"
	outcomeBuild = "4444444444444444444444444444444444444444"
)

func outcomeGH(state string) func(context.Context, ...string) ([]byte, error) {
	return func(_ context.Context, args ...string) ([]byte, error) {
		if len(args) < 2 || args[0] != "api" || args[1] != "graphql" {
			return nil, errors.New("unexpected gh call")
		}
		merge := "null"
		if state == "MERGED" {
			merge = `{"oid":"` + outcomeMerge + `"}`
		}
		return []byte(`{"data":{"repository":{"pullRequest":{"number":42,"state":"` + state + `","isDraft":false,"headRefOid":"` + outcomeHead + `","mergeCommit":` + merge + `,
		"latestReviews":{"totalCount":1,"nodes":[{"state":"APPROVED","commit":{"oid":"` + outcomeHead + `"}}]},
		"reviewThreads":{"totalCount":0,"nodes":[]},
		"commits":{"nodes":[{"commit":{"oid":"` + outcomeHead + `","statusCheckRollup":{"contexts":{"totalCount":1,"nodes":[{"__typename":"CheckRun","name":"test","status":"COMPLETED","conclusion":"SUCCESS"}]}}}}]}}}}}`), nil
	}
}

func outcomeInstallDir(t *testing.T) string {
	dir := t.TempDir()
	outcomeWrite(t, filepath.Join(dir, "current.txt"), "builds/444444444444\n")
	outcomeWrite(t, filepath.Join(dir, "switch-log.md"), "- 2026-12-02 08:30 +07:00: `builds/999999999999` -> `builds/444444444444` (commit `"+outcomeBuild+"`).\n")
	return dir
}

func runOutcome(t *testing.T, d outcomeDeps, args ...string) (int, string, string) {
	t.Helper()
	var out, errb bytes.Buffer
	code := outcomeCommand(env{ctx: context.Background(), stdout: &out, stderr: &errb}, args, d)
	return code, out.String(), errb.String()
}

func TestOutcomeCommandStages(t *testing.T) {
	install := outcomeInstallDir(t)
	verify := filepath.Join(t.TempDir(), "verified.json")
	outcomeWrite(t, verify, `{"records":[{"commit":"444444444444","result":"pass","at":"2026-12-06T09:00:00Z","scope":"smoke on example host"}]}`)
	var asked []string
	ancestor := func(_ context.Context, gitDir, merge, installed string) string {
		asked = append(asked, gitDir+" "+merge+" "+installed)
		return outcome.Contains
	}

	// An open, green pull request: never merged, installed or verified,
	// and the install is not consulted for ancestry.
	code, out, _ := runOutcome(t, outcomeDeps{gh: outcomeGH("OPEN"), ancestor: ancestor}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", install, "--git-dir", "/example/clone", "--verification", verify, "--json")
	var r outcome.Report
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("code %d out %s", code, out)
	}
	if got := outcomeStates(r); got != "yes yes yes no no no" {
		t.Fatalf("open PR states %q", got)
	}
	if len(asked) != 0 {
		t.Fatalf("ancestry asked for an unmerged PR: %v", asked)
	}

	code, out, _ = runOutcome(t, outcomeDeps{gh: outcomeGH("MERGED"), ancestor: ancestor}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", install, "--git-dir", "/example/clone", "--verification", verify, "--json")
	r = outcome.Report{}
	if code != exitOK || json.Unmarshal([]byte(out), &r) != nil {
		t.Fatalf("code %d out %s", code, out)
	}
	if got := outcomeStates(r); got != "yes yes yes yes yes yes" {
		t.Fatalf("merged states %q", got)
	}
	if len(asked) != 1 || asked[0] != "/example/clone "+outcomeMerge+" "+outcomeBuild {
		t.Fatalf("ancestry asked %v", asked)
	}

	// Text output: one row per stage with a short scope.
	code, out, _ = runOutcome(t, outcomeDeps{gh: outcomeGH("MERGED"), ancestor: ancestor}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", install, "--git-dir", "/example/clone")
	if code != exitOK || !strings.Contains(out, "example-org/example-app #42") || !strings.Contains(out, "installed    yes      in builds/444444444444  444444444444") || !strings.Contains(out, "verified     unknown  no verification file") {
		t.Fatalf("text output:\n%s", out)
	}

	// Without --git-dir the install is read but containment stays unknown.
	_, out, _ = runOutcome(t, outcomeDeps{gh: outcomeGH("MERGED"), ancestor: ancestor}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", install, "--json")
	r = outcome.Report{}
	_ = json.Unmarshal([]byte(out), &r)
	if got := outcomeStates(r); got != "yes yes yes yes unknown unknown" {
		t.Fatalf("no git dir states %q", got)
	}
}

func TestOutcomeCommandFailures(t *testing.T) {
	if code, _, _ := runOutcome(t, outcomeDeps{}, "--repo", "not a repo", "--pr", "1"); code != exitUsage {
		t.Fatalf("usage code %d", code)
	}
	down := func(context.Context, ...string) ([]byte, error) { return nil, errors.New("offline") }
	code, out, _ := runOutcome(t, outcomeDeps{gh: down}, "--repo", "example-org/example-app", "--pr", "42", "--json")
	var r outcome.Report
	if code != exitFailed || json.Unmarshal([]byte(out), &r) != nil || outcomeStates(r) != "unknown unknown unknown unknown unknown unknown" {
		t.Fatalf("offline code %d out %s", code, out)
	}
	bad := filepath.Join(t.TempDir(), "bad.json")
	outcomeWrite(t, bad, `{"records":[{"commit":"main"}]}`)
	_, out, _ = runOutcome(t, outcomeDeps{gh: outcomeGH("MERGED"), ancestor: func(context.Context, string, string, string) string { return outcome.Contains }}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", outcomeInstallDir(t), "--git-dir", ".", "--verification", bad, "--json")
	r = outcome.Report{}
	_ = json.Unmarshal([]byte(out), &r)
	if v := r.Stages[5]; v.State != outcome.Unknown || v.Label != "verification file invalid" {
		t.Fatalf("bad verification %+v", v)
	}
	_, out, _ = runOutcome(t, outcomeDeps{gh: outcomeGH("MERGED")}, "--repo", "example-org/example-app", "--pr", "42", "--install-dir", t.TempDir(), "--json")
	r = outcome.Report{}
	_ = json.Unmarshal([]byte(out), &r)
	if i := r.Stages[4]; i.State != outcome.Unknown || i.Label != "install pointer unreadable" {
		t.Fatalf("empty install dir %+v", i)
	}
}

func TestOutcomeReadsCurrentLink(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink("builds/444444444444", filepath.Join(dir, "current")); err != nil {
		t.Skip("symbolic links unavailable:", err)
	}
	if in := readInstall(dir); in.Problem != "" || in.Commit != "444444444444" {
		t.Fatalf("install %+v", in)
	}
}

func TestGitAncestor(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := t.TempDir()
	g := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Example", "-c", "user.email=dev@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
		b, err := cmd.Output()
		if err != nil {
			t.Fatalf("git %v: %v", args, err)
		}
		return strings.TrimSpace(string(b))
	}
	g("init", "-q")
	g("commit", "-q", "--allow-empty", "-m", "one")
	first := g("rev-parse", "HEAD")
	g("commit", "-q", "--allow-empty", "-m", "two")
	second := g("rev-parse", "HEAD")
	ctx := context.Background()
	if got := gitAncestor(ctx, dir, first, second[:12]); got != outcome.Contains {
		t.Errorf("first in second: %s", got)
	}
	if got := gitAncestor(ctx, dir, second, first); got != outcome.NotContains {
		t.Errorf("second in first: %s", got)
	}
	if got := gitAncestor(ctx, dir, outcomeMerge, second); got != outcome.NotChecked {
		t.Errorf("missing commit: %s", got)
	}
	if got := gitAncestor(ctx, dir, "--help", second); got != outcome.NotChecked {
		t.Errorf("option-like commit: %s", got)
	}
}

func outcomeStates(r outcome.Report) string {
	var b []string
	for _, s := range r.Stages {
		b = append(b, s.State)
	}
	return strings.Join(b, " ")
}

func outcomeWrite(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}
