//go:build unix

package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

// feedback-records set/clear/show: the decisions record's callers, one
// reference file of its own, a status line and status --json field that
// never carry the path, and nothing else changed. Covers acceptance 3 (status
// side) and the plain refusals of acceptance 4.
func TestFeedbackRecordsCommandSetsShowsAndClears(t *testing.T) {
	f := newFixture(t)
	dir := archiveFixtureDir(t, f)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	private, _ := filepath.EvalSymlinks(t.TempDir())
	file := filepath.Join(private, "fictional-feedback.md")
	os.WriteFile(file, []byte("SECRET_FEEDBACK_NEVER_READ\n"), 0o600)
	named := time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)
	os.Chtimes(file, named, named)

	// Absent by default: no status line, no JSON field.
	if _, text, _ := f.run("status"); strings.Contains(text, "feedback records") {
		t.Fatalf("status shows a file no one named: %s", text)
	}
	if _, out, _ := f.run("status", "--json"); strings.Contains(out, "feedbackRecords") {
		t.Fatalf("status --json shows a file no one named: %s", out)
	}

	// Refusals write nothing.
	repo := filepath.Join(private, "repo")
	os.MkdirAll(filepath.Join(repo, ".git"), 0o700)
	inRepo := filepath.Join(repo, "feedback.md")
	os.WriteFile(inRepo, nil, 0o600)
	link := filepath.Join(private, "link.md")
	os.Symlink(file, link)
	os.MkdirAll(dir, 0o700)
	resolvedState, _ := filepath.EvalSymlinks(dir)
	inState := filepath.Join(resolvedState, "feedback.md")
	os.WriteFile(inState, nil, 0o600)
	for _, c := range []struct{ path, want string }{
		{"relative.md", "absolute, with no"},
		{private + "/x/../fictional-feedback.md", "absolute, with no"},
		{inState, "inside a loop's state or configuration directory"},
		{link, "it is a symbolic link"},
		{inRepo, "inside a Git worktree"},
		{filepath.Join(private, "absent.md"), "create it first"},
	} {
		if code, _, errs := f.run("feedback-records", "set", "--path", c.path); code != exitFailed && code != exitUsage || !strings.Contains(errs, c.want) {
			t.Fatalf("set %q: %d %s", c.path, code, errs)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, control.FeedbackRecordsFileName)); err == nil {
		t.Fatal("a refused set wrote the reference")
	}
	// Another BB thread cannot name it.
	t.Setenv("BB_THREAD_ID", "thr_unrelated")
	if code, _, errs := f.run("feedback-records", "set", "--path", file); code != exitFailed || !strings.Contains(errs, "its feedback records file") {
		t.Fatalf("other thread: %d %s", code, errs)
	}
	t.Setenv("BB_THREAD_ID", "")

	records := []string{control.FileName, state.FileName, control.DecisionsRecordFileName, control.SharedRulesRecordFileName}
	before := map[string][]byte{}
	for _, name := range records {
		before[name], _ = os.ReadFile(filepath.Join(dir, name))
	}
	if code, out, errs := f.run("feedback-records", "set", "--path", file, "--json"); code != exitOK || !strings.Contains(out, `"outcome":"named"`) {
		t.Fatalf("set: %d %s %s", code, out, errs)
	}
	for _, name := range records {
		if after, _ := os.ReadFile(filepath.Join(dir, name)); !bytes.Equal(before[name], after) {
			t.Fatalf("%s changed", name)
		}
	}
	if r, err := control.LoadFeedbackRecords(dir); err != nil || r == nil || r.Path != file || r.By != "person" {
		t.Fatalf("reference: %+v %v", r, err)
	}
	if _, text, _ := f.run("status"); !strings.Contains(text, "feedback records: present, unchanged since it was named") || strings.Contains(text, file) {
		t.Fatalf("status text: %s", text)
	}
	_, out, _ := f.run("status", "--json")
	var st struct {
		FeedbackRecords *decisionsRecordView `json:"feedbackRecords"`
	}
	if err := json.Unmarshal([]byte(out), &st); err != nil || st.FeedbackRecords == nil || st.FeedbackRecords.State != "present" || strings.Contains(out, file) {
		t.Fatalf("status json: %v %s", err, out)
	}
	if _, out, _ := f.run("feedback-records", "show"); strings.Contains(out, file) || !strings.Contains(out, "feedback records: present") {
		t.Fatalf("show without --private: %s", out)
	}
	if _, out, _ := f.run("feedback-records", "show", "--private"); !strings.Contains(out, "path: "+file) {
		t.Fatalf("show --private: %s", out)
	}

	// Acceptance 3, status side: a missing file shows as missing, and is
	// never recreated.
	os.Remove(file)
	if _, text, _ := f.run("status"); !strings.Contains(text, "feedback records: missing") || strings.Contains(text, file) {
		t.Fatalf("missing: %s", text)
	}
	if _, err := os.Stat(file); err == nil {
		t.Fatal("status recreated the file")
	}
	if code, out, _ := f.run("feedback-records", "clear", "--json"); code != exitOK || !strings.Contains(out, `"outcome":"cleared"`) {
		t.Fatalf("clear: %d %s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, control.FeedbackRecordsFileName)); err == nil {
		t.Fatal("clear left the reference")
	}
	if code, out, _ := f.run("feedback-records", "clear"); code != exitOK || !strings.Contains(out, "names no feedback records file") {
		t.Fatalf("clear none: %d %s", code, out)
	}
	if code, _, _ := f.run("feedback-records", "set"); code != exitUsage {
		t.Fatal("set without --path")
	}
	if code, _, _ := f.run("feedback-records", "bogus"); code != exitUsage {
		t.Fatal("unknown subcommand")
	}
	for _, e := range f.hooks.events {
		if b, _ := json.Marshal(e); strings.Contains(string(b), "fictional-feedback") || strings.Contains(string(b), "SECRET_FEEDBACK") {
			t.Fatal("a report carried the file's path or content")
		}
	}
}

// Acceptance 4, own directories: a file in looptender's own config folder is
// refused, and so is another spelling of it, by case or by Unicode
// normalization, on a volume where that spelling names the same folder. The
// Cortex project memory folder stays allowed. Control: the canonical
// spelling is refused too, so a variant refusal is not an accident of the
// fixture.
func TestFeedbackRecordsRefusesOwnDirectoryVariants(t *testing.T) {
	f := newFixture(t)
	archiveFixtureDir(t, f)
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	root, _ := filepath.EvalSymlinks(t.TempDir())
	// A composed character in the path, so a decomposed spelling exists.
	root = filepath.Join(root, "café")
	os.MkdirAll(root, 0o700)
	cfgHome := isolateTestUserDir(t, root)
	os.MkdirAll(cfgHome, 0o700)
	if r, err := filepath.EvalSymlinks(cfgHome); err == nil {
		cfgHome = r
	}
	os.WriteFile(filepath.Join(cfgHome, "feedback.md"), nil, 0o600)
	memory := filepath.Join(cfgHome, "projects", "example-project", "memory", "cortex-feedback")
	os.MkdirAll(memory, 0o700)
	allowed := filepath.Join(memory, "coordinator-feedback.md")
	os.WriteFile(allowed, nil, 0o600)

	if code, _, errs := f.run("feedback-records", "set", "--path", filepath.Join(cfgHome, "feedback.md")); code != exitFailed || !strings.Contains(errs, "looptender's own") {
		t.Fatalf("canonical own dir: %d %s", code, errs)
	}
	variants := map[string]string{
		"case":    filepath.Join(filepath.Dir(cfgHome), strings.ToUpper(filepath.Base(cfgHome)), "feedback.md"),
		"unicode": strings.Replace(filepath.Join(cfgHome, "feedback.md"), "café", "café", 1),
	}
	tried := 0
	for kind, v := range variants {
		a, errA := os.Stat(filepath.Join(cfgHome, "feedback.md"))
		b, errB := os.Stat(v)
		if v == filepath.Join(cfgHome, "feedback.md") || errA != nil || errB != nil || !os.SameFile(a, b) {
			continue // this volume tells the spellings apart; nothing to refuse
		}
		tried++
		if code, _, errs := f.run("feedback-records", "set", "--path", v); code != exitFailed || !strings.Contains(errs, "looptender's own") {
			t.Fatalf("%s variant %q: %d %s", kind, v, code, errs)
		}
	}
	t.Logf("variants tried on this volume: %d", tried)
	if tried == 0 {
		t.Log("the temporary volume is case- and normalization-sensitive; internal/control covers the comparison")
	}
	if _, err := os.Stat(filepath.Join(archiveFixtureDir(t, f), control.FeedbackRecordsFileName)); err == nil {
		t.Fatal("a refused set wrote the reference")
	}
	if code, out, errs := f.run("feedback-records", "set", "--path", allowed); code != exitOK {
		t.Fatalf("Cortex project memory: %d %s %s", code, out, errs)
	}
}

// Acceptance 5: a clear then set round trip leaves a reference that init
// --succeeds carries to the next loop, which then shows it and points wakes
// at it. Control: after a clear, init --succeeds carries nothing.
func TestFeedbackRecordsTravelThroughSuccession(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	t.Setenv("BB_THREAD_ID", "")
	t.Setenv(control.SupervisedLoopVar, "")
	records := filepath.Join(f.root, "records")
	os.Mkdir(records, 0o700)
	file := filepath.Join(records, "feedback.md")
	os.WriteFile(file, nil, 0o600)
	if code, out, errOut := f.run(t, f.args(), ""); code != exitOK {
		t.Fatalf("init: %d %s %s", code, out, errOut)
	}
	a := filepath.Join(f.destination, config.FileName)
	for _, args := range [][]string{
		{"feedback-records", "set", "--path", file, "-c", a},
		{"feedback-records", "clear", "-c", a},
		{"feedback-records", "set", "--path", file, "-c", a},
	} {
		if code, out, errOut := runMain(args...); code != exitOK {
			t.Fatalf("%v: %d %s %s", args, code, out, errOut)
		}
	}

	successor := func(name, from string) (string, string) {
		t.Helper()
		dir := filepath.Join(f.root, "private", name)
		args := []string{"--non-interactive", "--name", name, "--agent", "codex", "--project", f.project, "--directory", dir, "--task", "Continue the fictional example task.", "--succeeds", from}
		code, out, errOut := f.run(t, args, "")
		if code != exitOK {
			t.Fatalf("init --succeeds: %d %s %s", code, out, errOut)
		}
		return filepath.Join(dir, config.FileName), out
	}
	b, out := successor("example-next", a)
	if !strings.Contains(out, "This loop names loop example-loop's feedback records file.") {
		t.Fatalf("init output: %s", out)
	}
	cfgB, err := config.Load(b)
	if err != nil {
		t.Fatal(err)
	}
	r, err := control.LoadFeedbackRecords(cfgB.Loop.StateDir)
	if err != nil || r == nil || r.Path != file || r.By != "setup" {
		t.Fatalf("carried reference: %+v %v", r, err)
	}
	if code, text, _ := runMain("feedback-records", "show", "-c", b); code != exitOK || !strings.Contains(text, "feedback records: present") {
		t.Fatalf("show B: %d %s", code, text)
	}

	// Control: B clears it, so C, continuing B, carries nothing.
	if code, _, errOut := runMain("feedback-records", "clear", "-c", b); code != exitOK {
		t.Fatal(errOut)
	}
	c, out := successor("example-third", b)
	if strings.Contains(out, "feedback records") {
		t.Fatalf("cleared reference carried: %s", out)
	}
	cfgC, _ := config.Load(c)
	if r, err := control.LoadFeedbackRecords(cfgC.Loop.StateDir); err != nil || r != nil {
		t.Fatalf("C: %+v %v", r, err)
	}
}
