package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"
)

type agreementFixture struct {
	root, repo, projectDir string
}

func setupAgreementTest(t *testing.T) agreementFixture {
	t.Helper()
	setupCortexInitTestEnv(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	isolateTestUserDir(t, root)
	digests := filepath.Join(root, "agreement-digests")
	prevDir, prevPerson, prevNow, prevInput := agreementDigestDir, agreementByPerson, agreementNow, agreementInput
	t.Cleanup(func() {
		agreementDigestDir, agreementByPerson, agreementNow, agreementInput = prevDir, prevPerson, prevNow, prevInput
	})
	agreementDigestDir = func() (string, error) { return digests, nil }
	agreementByPerson = func() bool { return true }
	agreementNow = func() time.Time { return time.Date(2030, 1, 5, 9, 30, 0, 0, time.UTC) }
	agreementInput = func() io.Reader { return strings.NewReader("") }
	repo := filepath.Join(root, "work", "example-app")
	makeCortexTestRepo(t, repo)
	code, out, errOut := runCLIForCortexInitTest("cortex", "init", "--project", repo, "--slug", "example-app", "--private", "--json")
	if code != exitOK {
		t.Fatalf("cortex init failed (%d): %s", code, errOut)
	}
	var rep cortexInitReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	return agreementFixture{root: root, repo: repo, projectDir: filepath.Dir(rep.Canonical.Path)}
}

func (f agreementFixture) agreementPath() string {
	return filepath.Join(f.projectDir, agreementFileName)
}

func (f agreementFixture) record(t *testing.T) agreementRecord {
	t.Helper()
	raw, err := os.ReadFile(f.agreementPath())
	if err != nil {
		t.Fatal(err)
	}
	var rec agreementRecord
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	return rec
}

func (f agreementFixture) show(t *testing.T) agreementShowReport {
	t.Helper()
	code, out, errOut := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app", "--json")
	if code != exitOK {
		t.Fatalf("show failed (%d): %s", code, errOut)
	}
	var rep agreementShowReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("show json: %v\n%s", err, out)
	}
	return rep
}

func TestProjectAgreementSetPresets(t *testing.T) {
	preset := func(v string) agreementItem { return agreementItem{Value: v, Source: agreementSourcePreset} }
	standard := agreementItems{
		Pushing: agreementItem{Value: "batched", EveryHours: 4, Source: agreementSourcePreset},
		Merging: preset("person"),
		Outside: agreementOutside{PaidCalls: preset("none"), Production: preset("none"), Credentials: preset("none"), Publishing: preset("none"), Network: preset("default_set")},
		Lanes:   preset("follow_coordinator"),
	}
	local := standard
	local.Pushing = preset("on_request")
	local.Outside.Network = preset("provider_only")
	for _, tc := range []struct {
		name  string
		args  []string
		want  agreementItems
		pre   string
		goal  string
		doneW string
	}{
		{"standard", []string{"--preset", "standard"}, standard, "standard", "", ""},
		{"local with goal", []string{"--preset", "local", "--goal", "Example app sign-in works", "--done-when", "make test passes"}, local, "local", "Example app sign-in works", "make test passes"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			args := append([]string{"project", "agreement", "set", "--project", f.repo}, tc.args...)
			code, _, errOut := runCLIForCortexInitTest(args...)
			if code != exitOK {
				t.Fatalf("set failed (%d): %s", code, errOut)
			}
			rec := f.record(t)
			if rec.Items != tc.want || rec.Preset != tc.pre || rec.Goal != tc.goal || rec.DoneWhen != tc.doneW {
				t.Fatalf("record = %+v", rec)
			}
			if rec.SchemaVersion != 1 || rec.Project != "example-app" || rec.AnsweredAt != "2030-01-05T09:30:00Z" || rec.AnsweredFrom != "terminal" || rec.AnsweredBy != "person" {
				t.Fatalf("record metadata = %+v", rec)
			}
			if runtime.GOOS != "windows" {
				info, err := os.Stat(f.agreementPath())
				if err != nil || info.Mode().Perm() != 0o600 {
					t.Fatalf("agreement.json mode: %v %v", info, err)
				}
			}
			if _, err := os.Stat(filepath.Join(f.projectDir, "memory", agreementFileName)); !os.IsNotExist(err) {
				t.Fatalf("agreement.json must not be inside memory/: %v", err)
			}
			if rep := f.show(t); rep.Status != agreementStatusConfirmed || rep.Agreement == nil || rep.Agreement.Preset != tc.pre {
				t.Fatalf("show after set = %+v", rep)
			}
		})
	}
}

func TestProjectAgreementSetRefusals(t *testing.T) {
	for _, tc := range []struct {
		name    string
		args    []string
		agent   bool
		slug    string
		wantErr string
		code    int
	}{
		{"hands-off", []string{"--preset", "hands-off"}, false, "example-app", "Hands-off preset is not built yet", exitUsage},
		{"long goal", []string{"--preset", "standard", "--goal", strings.Repeat("g", 301)}, false, "example-app", "at most 300", exitUsage},
		{"long done-when", []string{"--preset", "standard", "--done-when", strings.Repeat("d", 201)}, false, "example-app", "at most 200", exitUsage},
		{"goal without preset", []string{"--goal", "Example goal"}, false, "example-app", "--preset standard|local is required", exitUsage},
		{"unregistered project", []string{"--preset", "standard"}, false, "", "not registered with Cortex; run looptender cortex init", exitUsage},
		{"agent session", []string{"--preset", "standard"}, true, "example-app", "a person's action", exitFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			if tc.agent {
				agreementByPerson = func() bool { return false }
			}
			args := []string{"project", "agreement", "set"}
			if tc.slug != "" {
				args = append(args, "--slug", tc.slug)
			} else {
				other := filepath.Join(f.root, "work", "other-app")
				makeCortexTestRepo(t, other)
				args = append(args, "--project", other)
			}
			code, _, errOut := runCLIForCortexInitTest(append(args, tc.args...)...)
			if code != tc.code || !strings.Contains(errOut, tc.wantErr) || !strings.Contains(errOut, "nothing written") {
				t.Fatalf("code %d, stderr %q", code, errOut)
			}
			if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
				t.Fatalf("agreement.json written: %v", err)
			}
			if _, err := os.Stat(filepath.Join(f.root, "work", "other-app", agreementFileName)); !os.IsNotExist(err) {
				t.Fatalf("agreement.json written into a repository: %v", err)
			}
		})
	}
}

func TestProjectAgreementShowStatuses(t *testing.T) {
	f := setupAgreementTest(t)
	if rep := f.show(t); rep.Status != agreementStatusUnset || rep.Agreement != nil {
		t.Fatalf("show before set = %+v", rep)
	}
	agreementByPerson = func() bool { return false }
	if code, out, errOut := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app"); code != exitOK || !strings.Contains(out, "unset") {
		t.Fatalf("show from an agent session (%d): %s %s", code, out, errOut)
	}
	agreementByPerson = func() bool { return true }
	if code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "local"); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errOut)
	}
	if rep := f.show(t); rep.Status != agreementStatusConfirmed {
		t.Fatalf("show after set = %+v", rep)
	}
	raw, err := os.ReadFile(f.agreementPath())
	if err != nil {
		t.Fatal(err)
	}
	edited := strings.Replace(string(raw), `"on_request"`, `"per_change"`, 1)
	if err := os.WriteFile(f.agreementPath(), []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if rep := f.show(t); rep.Status != agreementStatusChanged {
		t.Fatalf("show after an outside edit = %+v", rep)
	}
	code, out, _ := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app")
	if code != exitOK || !strings.Contains(out, "changed outside a person's review") {
		t.Fatalf("text show after an outside edit (%d): %s", code, out)
	}
}

func TestProjectAgreementSetInteractive(t *testing.T) {
	for _, tc := range []struct {
		name, input, preset, goal, wantErr string
	}{
		{"enter enter", "\n\n", "standard", "", ""},
		{"local and goal", "2\nExample app ships its sign-in page\n", "local", "Example app ships its sign-in page", ""},
		{"hands-off number", "3\n\n", "", "", "Hands-off preset is not built yet"},
		{"unusable answer", "9\n\n", "", "", "choose 1 or 2"},
		{"input ends", "", "", "", "input ended"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			agreementInput = func() io.Reader { return strings.NewReader(tc.input) }
			code, out, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app")
			if tc.wantErr != "" {
				if code == exitOK || !strings.Contains(errOut, tc.wantErr) || !strings.Contains(errOut, "nothing written") {
					t.Fatalf("code %d, stderr %q", code, errOut)
				}
				if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
					t.Fatalf("agreement.json written: %v", err)
				}
				return
			}
			if code != exitOK {
				t.Fatalf("set failed (%d): %s", code, errOut)
			}
			for _, want := range []string{"Working agreement for example-app", "1. Standard (recommended)", "2. Local only", "Choose 1-2 [1]:", "Goal [decide later]:"} {
				if !strings.Contains(out, want) {
					t.Fatalf("output missing %q:\n%s", want, out)
				}
			}
			if strings.Contains(out, "3. Hands-off") {
				t.Fatalf("Hands-off offered:\n%s", out)
			}
			if rec := f.record(t); rec.Preset != tc.preset || rec.Goal != tc.goal {
				t.Fatalf("record = %+v", rec)
			}
		})
	}
}

func agreementInitArgs(f agreementFixture, name string, extra ...string) []string {
	return append([]string{
		"init", "--non-interactive", "--json",
		"--name", name, "--agent", "bb", "--thread", "thr_example_" + strings.ReplaceAll(name, "-", "_"), "--provider", "codex",
		"--project", f.repo, "--directory", filepath.Join(f.root, "loops", name), "--task", "Fictional agreement task.",
	}, extra...)
}

func TestInitWorkingAgreement(t *testing.T) {
	for _, tc := range []struct {
		name       string
		extra      []string
		agent      bool
		code       int
		state      string
		preset     string
		written    bool
		loopExists bool
	}{
		{"no flags", nil, false, exitOK, "unset", "", false, true},
		{"local preset", []string{"--agreement-preset", "local", "--goal", "Example goal"}, false, exitOK, "set", "local", true, true},
		{"dry run", []string{"--agreement-preset", "standard", "--dry-run"}, false, exitOK, "planned", "standard", false, false},
		{"hands-off", []string{"--agreement-preset", "hands-off"}, false, exitUsage, "", "", false, false},
		{"agent session", []string{"--agreement-preset", "standard"}, true, exitFailed, "", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setupAgreementTest(t)
			if tc.agent {
				agreementByPerson = func() bool { return false }
			}
			loop := "loop-" + strings.ReplaceAll(tc.name, " ", "-")
			code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, loop, tc.extra...)...)
			if code != tc.code {
				t.Fatalf("init code %d, want %d: %s", code, tc.code, errOut)
			}
			if tc.code == exitOK {
				var rep initReport
				if err := json.Unmarshal([]byte(out), &rep); err != nil {
					t.Fatalf("init json: %v\n%s", err, out)
				}
				if rep.WorkingAgreement != tc.state || rep.WorkingAgreementPreset != tc.preset {
					t.Fatalf("workingAgreement = %q %q", rep.WorkingAgreement, rep.WorkingAgreementPreset)
				}
			} else if !strings.Contains(errOut, "nothing was created") {
				t.Fatalf("refusal must say nothing was created: %s", errOut)
			}
			if tc.agent && !strings.Contains(errOut, "a person's action") {
				t.Fatalf("agent refusal: %s", errOut)
			}
			_, err := os.Stat(f.agreementPath())
			if tc.written != (err == nil) {
				t.Fatalf("agreement.json written = %v, want %v", err == nil, tc.written)
			}
			if tc.written {
				if rec := f.record(t); rec.Preset != tc.preset || rec.Goal != "Example goal" || rec.AnsweredFrom != "terminal" {
					t.Fatalf("record = %+v", rec)
				}
				if rep := f.show(t); rep.Status != agreementStatusConfirmed {
					t.Fatalf("show after init = %+v", rep)
				}
			}
			if _, err := os.Stat(filepath.Join(f.root, "loops", loop)); tc.loopExists != (err == nil) {
				t.Fatalf("loop directory exists = %v, want %v", err == nil, tc.loopExists)
			}
		})
	}
}

func TestInitWorkingAgreementExistingRecord(t *testing.T) {
	f := setupAgreementTest(t)
	if code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard"); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errOut)
	}
	code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, "loop-later")...)
	if code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil || rep.WorkingAgreement != "existing" {
		t.Fatalf("workingAgreement = %q (%v)", rep.WorkingAgreement, err)
	}
	code, _, errOut = runCLIForCortexInitTest(agreementInitArgs(f, "loop-again", "--agreement-preset", "local")...)
	if code != exitUsage || !strings.Contains(errOut, "already has a working agreement") {
		t.Fatalf("second agreement through init (%d): %s", code, errOut)
	}
	if rec := f.record(t); rec.Preset != "standard" {
		t.Fatalf("record changed: %+v", rec)
	}
}

func TestInitWorkingAgreementInteractive(t *testing.T) {
	f := setupAgreementTest(t)
	dir := filepath.Join(f.root, "loops", "loop-asked")
	args := []string{"--name", "loop-asked", "--agent", "bb", "--thread", "thr_example_asked", "--provider", "codex", "--project", f.repo, "--directory", dir, "--task", "Fictional agreement task.", "--with-goal=false", "--context-import", "none"}
	var out, errOut bytes.Buffer
	code := setupLoop(env{context.Background(), &out, &errOut}, args, strings.NewReader(strings.Repeat("\n", 40)), exec.LookPath)
	if code != exitOK {
		t.Fatalf("init failed (%d): %s\n%s", code, &errOut, &out)
	}
	for _, want := range []string{"Working agreement for example-app\n", "Choose 1-2 [1]:", "Goal [decide later]:", "Working agreement for example-app written (Standard)."} {
		if !strings.Contains(out.String(), want) {
			t.Fatalf("output missing %q:\n%s", want, &out)
		}
	}
	if rec := f.record(t); rec.Preset != "standard" || rec.Goal != "" || rec.Items.Pushing.Value != "batched" {
		t.Fatalf("record = %+v", rec)
	}
	if rep := f.show(t); rep.Status != agreementStatusConfirmed {
		t.Fatalf("show after init = %+v", rep)
	}
}

func TestAgreementPersonCheckIsProductionSeam(t *testing.T) {
	if reflect.ValueOf(productionAgreementByPerson).Pointer() != reflect.ValueOf(agreementPersonCheck).Pointer() {
		t.Fatal("agreementByPerson is not agreementPersonCheck in production")
	}
	for _, v := range completionMarkers {
		t.Setenv(v, "")
		os.Unsetenv(v)
	}
	if !agreementPersonCheckOn("windows") {
		t.Fatal("a terminal with no marker failed the Windows person check")
	}
	t.Setenv("BB_THREAD_ID", "thr_example")
	if agreementPersonCheck() {
		t.Fatal("a BB thread marker passed the person check")
	}
	for _, goos := range []string{"windows", "darwin", "linux", "freebsd"} {
		if agreementPersonCheckOn(goos) {
			t.Fatalf("a BB thread marker passed the person check on %s", goos)
		}
	}
}

func TestProjectAgreementInteractiveFromAgentSession(t *testing.T) {
	f := setupAgreementTest(t)
	agreementByPerson = func() bool { return false }
	agreementInput = func() io.Reader { return strings.NewReader("\n\n") }
	code, out, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app")
	if code != exitFailed || !strings.Contains(errOut, "a person's action") || strings.Contains(out, "Choose 1-2") {
		t.Fatalf("interactive set from an agent session (%d): %s %s", code, out, errOut)
	}
	dir := filepath.Join(f.root, "loops", "loop-agent")
	args := []string{"--name", "loop-agent", "--agent", "bb", "--thread", "thr_example_agent", "--provider", "codex", "--project", f.repo, "--directory", dir, "--task", "Fictional agreement task.", "--with-goal=false", "--context-import", "none"}
	var buf, errBuf bytes.Buffer
	if code := setupLoop(env{context.Background(), &buf, &errBuf}, args, strings.NewReader(strings.Repeat("\n", 40)), exec.LookPath); code != exitOK {
		t.Fatalf("init failed (%d): %s", code, &errBuf)
	}
	if strings.Contains(buf.String(), "Choose 1-2") || !strings.Contains(buf.String(), "Working agreement for example-app: unset") {
		t.Fatalf("interactive init from an agent session asked or did not say unset:\n%s", &buf)
	}
	if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
		t.Fatalf("agreement.json written: %v", err)
	}
}

func TestInitAgreementKeepsOneRecordedMeanwhile(t *testing.T) {
	f := setupAgreementTest(t)
	plan := &initAgreementPlan{State: initAgreementPlanned, Slug: "example-app", ProjectDir: f.projectDir, Answers: agreementAnswers{Preset: agreementPresetStandard}}
	if code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "local"); code != exitOK {
		t.Fatalf("set failed (%d): %s", code, errOut)
	}
	var out, errOut bytes.Buffer
	initRecordAgreement(env{context.Background(), &out, &errOut}, initOptions{agreement: plan}, &out)
	if plan.State != initAgreementExisting || !strings.Contains(out.String(), "it was kept and nothing was written") {
		t.Fatalf("plan = %+v, output %s", plan, &out)
	}
	if rec := f.record(t); rec.Preset != agreementPresetLocal {
		t.Fatalf("a later Local only agreement was replaced: %+v", rec)
	}
	if rep := f.show(t); rep.Status != agreementStatusConfirmed {
		t.Fatalf("show = %+v", rep)
	}
}

func TestProjectAgreementSetWaitsForNoOtherWriter(t *testing.T) {
	f := setupAgreementTest(t)
	dig, err := agreementDigestFolder(true)
	if err != nil {
		t.Fatal(err)
	}
	defer dig.close()
	unlock, err := dig.lock("example-app.lock")
	if err != nil {
		t.Fatal(err)
	}
	code, _, errOut := runCLIForCortexInitTest("project", "agreement", "set", "--slug", "example-app", "--preset", "standard")
	unlock()
	if code != exitFailed || !strings.Contains(errOut, "another command is changing this working agreement") {
		t.Fatalf("set while another writer holds the lock (%d): %s", code, errOut)
	}
	if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
		t.Fatalf("agreement.json written: %v", err)
	}
}

func TestInitAgreementReportsAFailedWrite(t *testing.T) {
	f := setupAgreementTest(t)
	agreementDigestDir = func() (string, error) { return "", errors.New("example state folder failure") }
	code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, "loop-failed", "--agreement-preset", "standard")...)
	if code != exitOK {
		t.Fatalf("init failed (%d): %s", code, errOut)
	}
	var rep initReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatal(err)
	}
	if rep.WorkingAgreement != initAgreementFailed || !strings.Contains(rep.WorkingAgreementReason, "example state folder failure") {
		t.Fatalf("workingAgreement = %q %q", rep.WorkingAgreement, rep.WorkingAgreementReason)
	}
	if !strings.Contains(errOut, "the working agreement was not written") || strings.Contains(errOut, "but not confirmed") {
		t.Fatalf("stderr does not say it was not written: %s", errOut)
	}
	if _, err := os.Stat(f.agreementPath()); !os.IsNotExist(err) {
		t.Fatalf("agreement.json written: %v", err)
	}
}

func TestProjectAgreementShowUnavailable(t *testing.T) {
	f := setupAgreementTest(t)
	if err := os.Mkdir(f.agreementPath(), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, _ := runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app", "--json")
	var rep agreementShowReport
	if err := json.Unmarshal([]byte(out), &rep); err != nil {
		t.Fatalf("show json: %v %s", err, out)
	}
	if code != exitFailed || rep.Status != agreementStatusUnavail || rep.Reason == "" {
		t.Fatalf("show with a directory for agreement.json (%d) = %+v", code, rep)
	}
	code, out, _ = runCLIForCortexInitTest("project", "agreement", "show", "--slug", "example-app")
	if code != exitFailed || !strings.Contains(out, "unavailable") || strings.Contains(out, ": unset") {
		t.Fatalf("text show (%d): %s", code, out)
	}
	code, out, errOut := runCLIForCortexInitTest(agreementInitArgs(f, "loop-unavailable")...)
	if err := json.Unmarshal([]byte(out), new(initReport)); code != exitOK || err != nil {
		t.Fatalf("init (%d): %s %s", code, out, errOut)
	}
	var ir initReport
	_ = json.Unmarshal([]byte(out), &ir)
	if ir.WorkingAgreement != initAgreementUnavailable || ir.WorkingAgreementReason == "" {
		t.Fatalf("init workingAgreement = %q %q", ir.WorkingAgreement, ir.WorkingAgreementReason)
	}
}
