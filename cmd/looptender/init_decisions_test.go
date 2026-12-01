//go:build unix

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

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

func loadDecisions(t *testing.T, cfgPath string) *control.DecisionsRecord {
	t.Helper()
	cfg, err := config.Load(cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	r, err := control.LoadDecisionsRecord(cfg.Loop.StateDir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func runMain(args ...string) (int, string, string) {
	var out, errb bytes.Buffer
	code := run(context.Background(), args, &out, &errb)
	return code, out.String(), errb.String()
}

// Setup refuses a bad record before writing anything; creates one only when
// asked, empty and 0600, never over an existing file or inside a worktree.
func TestInitDecisionsRecordRefusesAndCreates(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	records := filepath.Join(f.root, "records")
	os.Mkdir(records, 0o700)
	path := filepath.Join(records, "decisions.md")
	existing := filepath.Join(records, "existing.md")
	os.Symlink(records, filepath.Join(f.root, "linked-records"))
	os.WriteFile(existing, []byte("fictional\n"), 0o600)
	for _, c := range []struct {
		name  string
		extra []string
		want  string
	}{
		{"create without a path", []string{"--create-decisions-record"}, "needs --decisions-record"},
		{"create over a file", []string{"--decisions-record", existing, "--create-decisions-record"}, "already there"},
		{"create inside the project", []string{"--decisions-record", filepath.Join(f.project, "decisions.md"), "--create-decisions-record"}, "inside a Git worktree"},
		{"create in a missing folder", []string{"--decisions-record", filepath.Join(records, "none", "d.md"), "--create-decisions-record"}, "folder does not exist"},
		{"name a missing file", []string{"--decisions-record", path}, "create it first"},
		{"relative", []string{"--decisions-record", "decisions.md", "--create-decisions-record"}, "absolute"},
		{"decline without succeeds", []string{"--no-decisions-record"}, "only with --succeeds"},
		{"create with a newline", []string{"--decisions-record", filepath.Join(records, "a\nb.md"), "--create-decisions-record"}, "graphic characters"},
		{"create through a linked folder", []string{"--decisions-record", filepath.Join(f.root, "linked-records", "d.md"), "--create-decisions-record"}, "symbolic link"},
	} {
		code, _, errOut := f.run(t, append(f.args(), c.extra...), "")
		if code != exitUsage || !strings.Contains(errOut, c.want) {
			t.Fatalf("%s: %d %s", c.name, code, errOut)
		}
		if _, err := os.Stat(f.destination); err == nil {
			t.Fatalf("%s: setup written", c.name)
		}
	}
	// The preview says what would happen and creates nothing.
	code, out, errOut := f.run(t, append(f.args(), "--decisions-record", path, "--create-decisions-record", "--dry-run"), "")
	if code != exitOK || !strings.Contains(out, "Decisions record: "+path+", to be created empty (mode 0600)") {
		t.Fatalf("preview: %d %s %s", code, out, errOut)
	}
	if _, err := os.Lstat(path); err == nil {
		t.Fatal("the preview created the record")
	}
	code, out, errOut = f.run(t, append(f.args(), "--decisions-record", path, "--create-decisions-record", "--json"), "")
	if code != exitOK {
		t.Fatalf("create: %d %s", code, errOut)
	}
	var report struct {
		DecisionsRecord *initDecisionsReport `json:"decisionsRecord"`
	}
	if err := json.Unmarshal([]byte(out), &report); err != nil || report.DecisionsRecord == nil || report.DecisionsRecord.Source != decisionsCreated || report.DecisionsRecord.Path != path {
		t.Fatalf("json: %v %s", err, out)
	}
	info, err := os.Lstat(path)
	if err != nil || info.Size() != 0 || info.Mode().Perm() != 0o600 || !info.Mode().IsRegular() {
		t.Fatalf("created record: %v %v", info, err)
	}
	r := loadDecisions(t, filepath.Join(f.destination, config.FileName))
	if r == nil || r.Path != path || r.By != "setup" || !r.Unchanged(control.ObserveDecisionsRecord(path)) {
		t.Fatalf("reference: %+v", r)
	}
}

// The record travels through succession: the preview shows the carried-over
// reference, a person can replace or decline it, and a two-step lineage
// keeps it. Commands that move or end the work print one note, on stderr,
// only while the record is unchanged since it was named or missing.
func TestDecisionsRecordTravelsThroughSuccessionWithNotices(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	records := filepath.Join(f.root, "records")
	os.Mkdir(records, 0o700)
	path := filepath.Join(records, "decisions.md")
	os.WriteFile(path, nil, 0o600)
	if code, out, errOut := f.run(t, append(f.args(), "--decisions-record", path), ""); code != exitOK || !strings.Contains(out, "This loop names its decisions record.") || !strings.Contains(out, filepath.Join(f.destination, "state", control.DecisionsRecordFileName)) {
		t.Fatalf("name: %d %s %s", code, out, errOut)
	}
	a := filepath.Join(f.destination, config.FileName)

	// Unchanged since named: one note on the declaration, path never shown.
	code, _, errOut := runMain("successor", "--thread", "thr_example_next", "-c", a)
	if code != exitOK || !strings.Contains(errOut, "note: a successor thread was declared, and this loop's decisions record is unchanged since it was named") || strings.Contains(errOut, path) {
		t.Fatalf("successor: %d %s", code, errOut)
	}
	// A JSON declaration keeps stdout one object.
	code, out, errOut := runMain("successor", "--thread", "thr_example_other", "--json", "-c", a)
	var v map[string]any
	if code != exitOK || json.Unmarshal([]byte(out), &v) != nil || !strings.Contains(errOut, "note: ") {
		t.Fatalf("successor json: %d %s %s", code, out, errOut)
	}
	// Changed: no note.
	os.WriteFile(path, []byte("2030-01-02 · scope · \"fictional words\"\n"), 0o600)
	if code, _, errOut := runMain("successor", "--thread", "thr_example_third", "-c", a); code != exitOK || strings.Contains(errOut, "note:") {
		t.Fatalf("changed record: %d %s", code, errOut)
	}

	// B continues A: the preview shows the carried-over record.
	b := filepath.Join(f.root, "private", "example-next")
	argsB := []string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", b, "--task", "Continue the fictional example task.", "--succeeds", a}
	code, out, errOut = f.run(t, append(argsB, "--dry-run"), "")
	if code != exitOK || !strings.Contains(out, "Decisions record: "+path+", carried over from loop example-loop.") {
		t.Fatalf("preview: %d %s %s", code, out, errOut)
	}
	if code, _, errOut := f.run(t, argsB, ""); code != exitOK {
		t.Fatal(errOut)
	}
	rb := loadDecisions(t, filepath.Join(b, config.FileName))
	if rb == nil || rb.Path != path || !rb.Unchanged(control.ObserveDecisionsRecord(path)) {
		t.Fatalf("B: %+v", rb)
	}
	// C continues B and keeps it: a two-step lineage.
	c := filepath.Join(f.root, "private", "example-third")
	argsC := []string{"--non-interactive", "--name", "example-third", "--agent", "codex", "--project", f.project, "--directory", c, "--task", "Continue the fictional example task.", "--succeeds", filepath.Join(b, config.FileName)}
	code, out, errOut = f.run(t, argsC, "")
	if code != exitOK || !strings.Contains(out, "This loop names loop example-next's decisions record.") {
		t.Fatalf("C: %d %s %s", code, out, errOut)
	}
	// B's record was unchanged since B named it: init --succeeds notes it.
	if !strings.Contains(out+errOut, "a successor loop was declared, and this loop's decisions record is unchanged") {
		t.Fatalf("C's succession note: %s %s", out, errOut)
	}
	if rc := loadDecisions(t, filepath.Join(c, config.FileName)); rc == nil || rc.Path != path {
		t.Fatalf("C: %+v", rc)
	}

	// A person replaces it, or declines it.
	other := filepath.Join(records, "other.md")
	os.WriteFile(other, nil, 0o600)
	d := filepath.Join(f.root, "private", "example-fourth")
	argsD := []string{"--non-interactive", "--name", "example-fourth", "--agent", "codex", "--project", f.project, "--directory", d, "--task", "Continue the fictional example task.", "--succeeds", filepath.Join(c, config.FileName)}
	if code, _, errOut := f.run(t, append(argsD, "--decisions-record", other), ""); code != exitOK {
		t.Fatal(errOut)
	}
	if rd := loadDecisions(t, filepath.Join(d, config.FileName)); rd == nil || rd.Path != other {
		t.Fatalf("D replaced: %+v", rd)
	}
	e := filepath.Join(f.root, "private", "example-fifth")
	argsE := []string{"--non-interactive", "--name", "example-fifth", "--agent", "codex", "--project", f.project, "--directory", e, "--task", "Continue the fictional example task.", "--succeeds", filepath.Join(d, config.FileName), "--no-decisions-record"}
	if code, _, errOut := f.run(t, argsE, ""); code != exitOK {
		t.Fatal(errOut)
	}
	if re := loadDecisions(t, filepath.Join(e, config.FileName)); re != nil {
		t.Fatalf("E declined: %+v", re)
	}

	// Missing: complete notes it, and changes nothing else.
	os.Remove(other)
	dCfg := filepath.Join(d, config.FileName)
	cfgD, _ := config.Load(dCfg)
	before, _ := os.ReadFile(filepath.Join(cfgD.Loop.StateDir, control.DecisionsRecordFileName))
	code, _, errOut = runMain("complete", "--note", "fictional", "-c", dCfg)
	if code != exitOK || !strings.Contains(errOut, "the loop was marked complete, and this loop's decisions record is missing") || strings.Contains(errOut, other) {
		t.Fatalf("complete: %d %s", code, errOut)
	}
	if after, _ := os.ReadFile(filepath.Join(cfgD.Loop.StateDir, control.DecisionsRecordFileName)); !bytes.Equal(before, after) {
		t.Fatal("complete changed the reference")
	}
	if _, err := os.Lstat(other); err == nil {
		t.Fatal("a missing record was recreated")
	}
}

func TestDecisionsNoticeTable(t *testing.T) {
	dir, _ := filepath.EvalSymlinks(t.TempDir())
	state := filepath.Join(dir, "state")
	if decisionsNoticeFor(state, nil, "x") != "" {
		t.Fatal("no record named: no notice")
	}
	path := filepath.Join(dir, "decisions.md")
	os.WriteFile(path, nil, 0o600)
	o := control.ObserveDecisionsRecord(path)
	control.SaveDecisionsRecord(state, control.DecisionsRecord{Path: path, By: "person", NamedAt: time.Now().UTC(), Baseline: o.Stamp})
	if n := decisionsNoticeFor(state, nil, "moment"); !strings.Contains(n, "unchanged since it was named") || strings.Contains(n, path) {
		t.Fatalf("unchanged: %q", n)
	}
	os.WriteFile(path, []byte("entry\n"), 0o600)
	if n := decisionsNoticeFor(state, nil, "moment"); n != "" {
		t.Fatalf("changed: %q", n)
	}
	os.Remove(path)
	if n := decisionsNoticeFor(state, nil, "moment"); !strings.Contains(n, "missing") {
		t.Fatalf("missing: %q", n)
	}
	// Unsupported: a loop registered later around it (a root), or a
	// worktree; each gets a note with the reason, never the path.
	os.WriteFile(path, nil, 0o600)
	if n := decisionsNoticeFor(state, []string{dir}, "moment"); !strings.Contains(n, "decisions record is unsupported: it is inside a loop's state or configuration directory") || strings.Contains(n, path) {
		t.Fatalf("later root: %q", n)
	}
	os.Mkdir(filepath.Join(dir, ".git"), 0o700)
	if n := decisionsNoticeFor(state, nil, "moment"); !strings.Contains(n, "is unsupported: it is inside a Git worktree") || strings.Contains(n, path) {
		t.Fatalf("worktree: %q", n)
	}
	os.WriteFile(filepath.Join(state, control.DecisionsRecordFileName), []byte("{"), 0o600)
	if n := decisionsNoticeFor(state, nil, "moment"); !strings.Contains(n, "cannot be used") {
		t.Fatalf("unreadable reference: %q", n)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"--thread", "thr_x", "-c", "/private/a.yaml"}, "/private/a.yaml"},
		{[]string{"-c=/private/b.yaml"}, "/private/b.yaml"},
		{[]string{"--c", "/private/c.yaml", "--json"}, "/private/c.yaml"},
	} {
		if got := transferConfigArg(c.args); got != c.want {
			t.Errorf("%v: %q", c.args, got)
		}
	}
}

// An inherited record is checked again when the new loop is planned: one
// that has since become unsupported is not carried over, and the preview
// and the JSON say so.
func TestInitSucceedsRechecksTheInheritedRecord(t *testing.T) {
	f := newSetupFixture(t)
	t.Setenv(registryDirEnv, filepath.Join(f.root, "registry"))
	records := filepath.Join(f.root, "records")
	os.Mkdir(records, 0o700)
	path := filepath.Join(records, "decisions.md")
	os.WriteFile(path, nil, 0o600)
	if code, _, errOut := f.run(t, append(f.args(), "--decisions-record", path), ""); code != exitOK {
		t.Fatal(errOut)
	}
	os.Mkdir(filepath.Join(records, ".git"), 0o700)
	b := filepath.Join(f.root, "private", "example-next")
	args := []string{"--non-interactive", "--name", "example-next", "--agent", "codex", "--project", f.project, "--directory", b, "--task", "Continue the fictional example task.", "--succeeds", filepath.Join(f.destination, config.FileName), "--dry-run"}
	code, out, errOut := f.run(t, args, "")
	if code != exitOK || strings.Contains(out, "carried over") || !strings.Contains(errOut, "decisions record is not carried over: the file is unsupported: it is inside a Git worktree") {
		t.Fatalf("text: %d %s %s", code, out, errOut)
	}
	code, out, errOut = f.run(t, append(args, "--json"), "")
	if code != exitOK || strings.Contains(out, "decisionsRecord") {
		t.Fatalf("json: %d %s %s", code, out, errOut)
	}
}
