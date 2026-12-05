package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/textfile"
)

type duplicateFixture struct {
	dir     string
	entries []registry.Entry
	goals   []control.Goal
}

func newDuplicateFixture(t *testing.T, n int) duplicateFixture {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("private capture requires Darwin/Linux")
	}
	root := t.TempDir()
	f := duplicateFixture{dir: filepath.Join(root, "registry")}
	if e := os.Mkdir(f.dir, 0700); e != nil {
		t.Fatal(e)
	}
	for i := 0; i < n; i++ {
		dir := filepath.Join(root, fmt.Sprint(i))
		if e := os.Mkdir(dir, 0700); e != nil {
			t.Fatal(e)
		}
		state := filepath.Join(dir, "state")
		if e := os.Mkdir(state, 0700); e != nil {
			t.Fatal(e)
		}
		entry := registry.Entry{ID: fmt.Sprintf("loop_%032x", i+1), Loop: "example-loop", ConfigPath: filepath.Join(dir, "loop.yaml"), StateDir: state}
		body := fmt.Sprintf("version: 1\nloop:\n  name: example-loop\n  state_dir: %s\n  adapter: bb\n  bb:\n    thread: thr_fictional\n  prompt: FICTIONAL-PROMPT\n", state)
		if e := os.WriteFile(entry.ConfigPath, []byte(body), 0600); e != nil {
			t.Fatal(e)
		}
		if _, e := config.LoadCaptured(entry.ConfigPath, config.CaptureOptions{PrivateNoFollow: true}); e != nil {
			t.Fatal(e)
		}
		g := control.Goal{Version: 1, ID: "goal_" + strings.Repeat("a", 32), OwningLoop: entry.Loop, State: "recorded", Revisions: []control.GoalRevision{{Revision: 1, RecordedAt: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC), Spec: control.GoalSpec{Title: "FICTIONAL-PRIVATE-TITLE", ObjectiveRefs: []string{"FICTIONAL-OBJECTIVE-REF"}, AcceptanceRefs: []string{"FICTIONAL-ACCEPTANCE-REF"}}}}}
		f.entries = append(f.entries, entry)
		f.goals = append(f.goals, g)
		f.saveGoal(t, i)
	}
	f.saveRegistry(t)
	return f
}
func (f duplicateFixture) ids() []string {
	ids := []string{}
	for _, e := range f.entries {
		ids = append(ids, e.ID)
	}
	return ids
}
func (f duplicateFixture) saveRegistry(t *testing.T) {
	t.Helper()
	b, _ := json.Marshal(registry.File{SchemaVersion: 1, Entries: f.entries})
	if e := os.WriteFile(filepath.Join(f.dir, registry.FileName), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func (f duplicateFixture) saveGoal(t *testing.T, i int) {
	t.Helper()
	b, _ := json.Marshal(f.goals[i])
	if e := os.WriteFile(filepath.Join(f.entries[i].StateDir, control.GoalName), b, 0600); e != nil {
		t.Fatal(e)
	}
}
func (f duplicateFixture) inspect(ctx context.Context, ops duplicateGoalIO) duplicateGoalReport {
	return inspectDuplicateGoals(ctx, f.dir, f.ids(), config.CaptureOptions{PrivateNoFollow: true}, false, ops)
}
func assertDuplicateEvidence(t *testing.T, r duplicateGoalReport, evidence string) {
	t.Helper()
	if len(r.Pairs) != 1 || r.Pairs[0].Evidence != evidence {
		t.Fatalf("expected %s: %+v", evidence, r)
	}
}

func TestGoalDuplicatesIdentityAndTypedRevision(t *testing.T) {
	for _, kind := range []string{"same", "utc", "different-id", "different-revision", "title", "recorded-at", "ref-order", "next-action", "empty-vs-nil", "history"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 2)
			g := &f.goals[1]
			spec := &g.Revisions[0].Spec
			want := "identity_conflict"
			switch kind {
			case "same":
				want = "same_revision"
			case "utc":
				g.Revisions[0].RecordedAt = g.Revisions[0].RecordedAt.In(time.FixedZone("fictional", 3600))
				want = "same_revision"
			case "different-id":
				g.ID = "goal_" + strings.Repeat("b", 32)
				want = "different_identity_or_revision"
			case "different-revision":
				g.Revisions = append(g.Revisions, g.Revisions[0])
				g.Revisions[1].Revision = 2
				want = "different_identity_or_revision"
			case "title":
				spec.Title = "FICTIONAL-OTHER-TITLE"
			case "recorded-at":
				g.Revisions[0].RecordedAt = g.Revisions[0].RecordedAt.Add(time.Second)
			case "ref-order":
				f.goals[0].Revisions[0].Spec.ObjectiveRefs = []string{"a", "b"}
				spec.ObjectiveRefs = []string{"b", "a"}
				f.saveGoal(t, 0)
			case "next-action":
				spec.NextAction = &control.GoalNextAction{Summary: "FICTIONAL-NEXT"}
			case "empty-vs-nil": // Insert explicit [] later: omitempty otherwise erases this representation.
			case "history":
				f.goals[0].Revisions = append(f.goals[0].Revisions, f.goals[0].Revisions[0])
				f.goals[0].Revisions[1].Revision = 2
				f.saveGoal(t, 0)
				g.Revisions = append(g.Revisions, g.Revisions[0])
				g.Revisions[1].Revision = 2
				g.Revisions[0].Spec.Title = "FICTIONAL-OLD"
				want = "same_revision"
			}
			f.saveGoal(t, 1)
			if kind == "empty-vs-nil" {
				p := filepath.Join(f.entries[1].StateDir, control.GoalName)
				b, _ := os.ReadFile(p)
				b = bytes.Replace(b, []byte(`"spec":{`), []byte(`"spec":{"scopeRefs":[],`), 1)
				if e := os.WriteFile(p, b, 0600); e != nil {
					t.Fatal(e)
				}
			}
			r := f.inspect(context.Background(), ordinaryDuplicateGoalIO())
			assertDuplicateEvidence(t, r, want)
			if (len(r.Warnings) == 1) != (want == "same_revision") {
				t.Fatal("warning does not reflect exact match")
			}
		})
	}
}

func TestGoalDuplicatesPartialPrivacyAndNoWrites(t *testing.T) {
	f := newDuplicateFixture(t, 3)
	if e := os.Remove(filepath.Join(f.entries[2].StateDir, control.GoalName)); e != nil {
		t.Fatal(e)
	}
	// Controls are not an input even when corrupt; all files must remain byte-identical.
	for _, entry := range f.entries {
		if e := os.WriteFile(filepath.Join(entry.StateDir, "control.json"), []byte("FICTIONAL-CORRUPT-CONTROL"), 0600); e != nil {
			t.Fatal(e)
		}
	}
	inventory := func() map[string]string {
		m := map[string]string{}
		root := filepath.Dir(f.dir)
		filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				t.Fatal(e)
			}
			info, statErr := d.Info()
			if statErr != nil {
				t.Fatal(statErr)
			}
			m[p] = info.Mode().String()
			if !d.IsDir() {
				b, e := os.ReadFile(p)
				if e != nil {
					t.Fatal(e)
				}
				m[p] += string(b)
			}
			return nil
		})
		return m
	}
	before := inventory()
	ops := ordinaryDuplicateGoalIO()
	read := ops.read
	ops.read = func(p string, n int64) ([]byte, os.FileInfo, error) {
		if strings.HasSuffix(p, "control.json") || strings.Contains(p, "FICTIONAL-OBJECTIVE") {
			t.Fatal("unselected input opened")
		}
		return read(p, n)
	}
	r := f.inspect(context.Background(), ops)
	if r.Coverage != "partial" || len(r.Warnings) != 1 || r.Rows[2].State != "not_recorded" {
		t.Fatalf("lost partial evidence: %+v", r)
	}
	b, _ := json.Marshal(r)
	for _, secret := range []string{f.entries[0].ID, f.dir, "FICTIONAL", f.goals[0].ID, "objectiveRefs", "sha256"} {
		if bytes.Contains(b, []byte(secret)) {
			t.Fatal("private output leaked", secret)
		}
	}
	if !reflect.DeepEqual(before, inventory()) {
		t.Fatal("inspection wrote files")
	}
	var stdout, stderr bytes.Buffer
	e := env{ctx: context.Background(), stdout: &stdout, stderr: &stderr}
	args := []string{"duplicates", "--registry-directory", f.dir, "--json"}
	for _, id := range f.ids() {
		args = append(args, "--loop", id)
	}
	if code := goalCommand(e, args); code != 0 {
		t.Fatal("CLI", code, stderr.String())
	}
	if strings.Contains(stdout.String(), f.entries[0].ID) {
		t.Fatal("raw ID in normal output")
	}
	stdout.Reset()
	args = append(args, "--private")
	if code := goalCommand(e, args); code != 0 {
		t.Fatal("private CLI", code)
	}
	if !strings.Contains(stdout.String(), f.entries[0].ID) || strings.Contains(stdout.String(), f.dir) || strings.Contains(stdout.String(), "FICTIONAL") {
		t.Fatal("private output scope")
	}
	if !reflect.DeepEqual(before, inventory()) {
		t.Fatal("CLI wrote files or changed modes")
	}
}

func TestGoalDuplicatesChangedSources(t *testing.T) {
	for _, kind := range []string{"goal-revision", "goal-delete", "goal-create", "goal-replace", "config", "registry", "runtime-replace", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 2)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			ops := ordinaryDuplicateGoalIO()
			p := filepath.Join(f.entries[1].StateDir, control.GoalName)
			if kind == "goal-create" {
				if e := os.Remove(p); e != nil {
					t.Fatal(e)
				}
			}
			ops.betweenPasses = func() {
				switch kind {
				case "goal-revision":
					f.goals[1].Revisions[0].Spec.Title = "FICTIONAL-CHANGED"
					f.saveGoal(t, 1)
				case "goal-delete":
					if e := os.Remove(p); e != nil {
						t.Fatal(e)
					}
				case "goal-create":
					f.saveGoal(t, 1)
				case "goal-replace":
					b, _ := os.ReadFile(p)
					if e := os.Rename(p, p+".old"); e != nil {
						t.Fatal(e)
					}
					if e := os.WriteFile(p, b, 0600); e != nil {
						t.Fatal(e)
					}
				case "config":
					c := f.entries[1].ConfigPath
					b, _ := os.ReadFile(c)
					if e := os.WriteFile(c, append(b, []byte("# changed\n")...), 0600); e != nil {
						t.Fatal(e)
					}
				case "registry":
					f.entries[1].Loop = "other-loop"
					f.saveRegistry(t)
				case "runtime-replace":
					old := f.entries[1].StateDir
					if e := os.Rename(old, old+".old"); e != nil {
						t.Fatal(e)
					}
					if e := os.Mkdir(old, 0700); e != nil {
						t.Fatal(e)
					}
					f.saveGoal(t, 1)
				case "cancel":
					cancel()
				}
			}
			r := f.inspect(ctx, ops)
			assertDuplicateEvidence(t, r, "unavailable")
			if len(r.Warnings) != 0 {
				t.Fatal("changed source retained match")
			}
		})
	}
}

func TestGoalDuplicatesAliasesAndBindings(t *testing.T) {
	for _, kind := range []string{"alias", "shared-state", "config-binding", "goal-owner"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 2)
			switch kind {
			case "alias":
				parent := filepath.Dir(f.entries[0].StateDir)
				alias := parent + "-alias"
				if e := os.Symlink(parent, alias); e != nil {
					t.Fatal(e)
				}
				f.entries[1].ConfigPath = filepath.Join(alias, "loop.yaml")
				f.entries[1].StateDir = filepath.Join(alias, "state")
				// The config's absolute state spelling still names the original: use a relative spelling for both aliases.
				p := f.entries[0].ConfigPath
				b, _ := os.ReadFile(p)
				b = bytes.ReplaceAll(b, []byte(f.entries[0].StateDir), []byte("state"))
				if e := os.WriteFile(p, b, 0600); e != nil {
					t.Fatal(e)
				}
			case "shared-state":
				alias := filepath.Dir(f.entries[0].StateDir) + "-other-alias"
				if e := os.Symlink(filepath.Dir(f.entries[0].StateDir), alias); e != nil {
					t.Fatal(e)
				}
				old := f.entries[1].StateDir
				f.entries[1].StateDir = filepath.Join(alias, "state")
				p := f.entries[1].ConfigPath
				b, _ := os.ReadFile(p)
				b = bytes.ReplaceAll(b, []byte(old), []byte(f.entries[1].StateDir))
				if e := os.WriteFile(p, b, 0600); e != nil {
					t.Fatal(e)
				}
			case "config-binding":
				f.entries[1].Loop = "wrong-loop"
			case "goal-owner":
				f.goals[1].OwningLoop = "wrong-loop"
				f.saveGoal(t, 1)
			}
			f.saveRegistry(t)
			r := f.inspect(context.Background(), ordinaryDuplicateGoalIO())
			assertDuplicateEvidence(t, r, "unavailable")
			if kind == "alias" && r.Rows[0].Reason != "same_loop_alias" {
				t.Fatal("alias not identified", r)
			}
			if kind == "shared-state" && r.Rows[0].Reason != "binding_conflict" {
				t.Fatal("shared runtime not identified", r)
			}
			if len(r.Warnings) != 0 {
				t.Fatal("alias/binding manufactured duplicate")
			}
		})
	}
}

func TestGoalDuplicatesCaptureRefusals(t *testing.T) {
	for _, kind := range []string{"missing", "symlink", "public", "oversize", "invalid", "duplicate", "escaped-duplicate", "case-alias", "null", "surrogate", "future", "read-failure", "close-failure"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 2)
			p := filepath.Join(f.entries[1].StateDir, control.GoalName)
			b, _ := os.ReadFile(p)
			ops := ordinaryDuplicateGoalIO()
			switch kind {
			case "missing":
				os.Remove(p)
			case "symlink":
				os.Rename(p, p+".old")
				os.Symlink(p+".old", p)
			case "public":
				os.Chmod(p, 0644)
			case "oversize":
				os.WriteFile(p, bytes.Repeat([]byte(" "), control.GoalRecordLimit+1), 0600)
			case "invalid":
				os.WriteFile(p, []byte(`{`), 0600)
			case "duplicate":
				os.WriteFile(p, append([]byte(`{"version":1,`), b[1:]...), 0600)
			case "escaped-duplicate":
				os.WriteFile(p, append([]byte(`{"\u0076ersion":1,`), b[1:]...), 0600)
			case "case-alias":
				os.WriteFile(p, append([]byte(`{"Version":1,`), b[1:]...), 0600)
			case "null":
				os.WriteFile(p, []byte(`null`), 0600)
			case "surrogate":
				os.WriteFile(p, bytes.Replace(b, []byte("FICTIONAL-PRIVATE-TITLE"), []byte(`\ud800`), 1), 0600)
			case "future":
				os.WriteFile(p, bytes.Replace(b, []byte(`"version":1`), []byte(`"version":2`), 1), 0600)
			case "read-failure", "close-failure":
				read := ops.read
				ops.read = func(path string, n int64) ([]byte, os.FileInfo, error) {
					if path == p {
						return b, nil, errors.Join(textfile.ErrRead, textfile.ErrClose)
					}
					return read(path, n)
				}
			}
			r := f.inspect(context.Background(), ops)
			assertDuplicateEvidence(t, r, "unavailable")
			if len(r.Warnings) != 0 {
				t.Fatal("unavailable prefix used")
			}
		})
	}
}

func TestGoalDuplicatesUsageAndUnsupported(t *testing.T) {
	for _, args := range [][]string{nil, {"--registry-directory", "/fiction"}, {"--registry-directory", "/fiction", "--loop", "bad", "--loop", "bad"}, {"--task-snapshot", "x"}} {
		var out, errs bytes.Buffer
		if goalDuplicatesCommand(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args) != exitUsage {
			t.Fatal("bad selection accepted")
		}
	}
	ids := []string{}
	for i := 0; i < 17; i++ {
		ids = append(ids, fmt.Sprintf("loop_%032x", i))
	}
	if validDuplicateGoalSelection(ids) {
		t.Fatal("unbounded selection")
	}
	var out, errs bytes.Buffer
	args := []string{"--registry-directory", "/no-selected-io", "--loop", "loop_" + strings.Repeat("a", 32), "--loop", "loop_" + strings.Repeat("b", 32)}
	if goalDuplicatesPlatform(env{ctx: context.Background(), stdout: &out, stderr: &errs}, args, "windows") != exitFailed || !strings.Contains(errs.String(), "unsupported") {
		t.Fatal("platform did selected IO", errs.String())
	}
}

func TestGoalDuplicatesNoEvidenceNeverMatches(t *testing.T) {
	for _, kind := range []string{"missing-goals", "missing-registry", "invalid-registry", "registry-duplicate", "unknown-selection", "unselected"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 3)
			ids := f.ids()[:2]
			switch kind {
			case "missing-goals":
				for _, entry := range f.entries {
					os.Remove(filepath.Join(entry.StateDir, control.GoalName))
				}
			case "missing-registry":
				os.Remove(filepath.Join(f.dir, registry.FileName))
			case "invalid-registry":
				os.WriteFile(filepath.Join(f.dir, registry.FileName), []byte(`{`), 0600)
			case "registry-duplicate":
				p := filepath.Join(f.dir, registry.FileName)
				b, _ := os.ReadFile(p)
				os.WriteFile(p, append([]byte(`{"schemaVersion":1,`), b[1:]...), 0600)
			case "unknown-selection":
				ids[1] = "loop_" + strings.Repeat("f", 32)
			case "unselected":
				os.WriteFile(f.entries[2].ConfigPath, []byte("invalid unselected config"), 0600)
			}
			ops := ordinaryDuplicateGoalIO()
			capture := ops.capture
			ops.capture = func(path string, o config.CaptureOptions) (config.CapturedConfig, error) {
				if path == f.entries[2].ConfigPath {
					t.Fatal("unselected config opened")
				}
				return capture(path, o)
			}
			r := inspectDuplicateGoals(context.Background(), f.dir, ids, config.CaptureOptions{PrivateNoFollow: true}, false, ops)
			want := "unavailable"
			if kind == "unselected" {
				want = "same_revision"
			}
			assertDuplicateEvidence(t, r, want)
			if kind != "unselected" && (len(r.Warnings) != 0 || r.Coverage == "complete_for_selection") {
				t.Fatal("missing evidence became clean/matching", r)
			}
		})
	}
}

func TestGoalDuplicatesIncompleteDependencies(t *testing.T) {
	f := newDuplicateFixture(t, 2)
	ops := ordinaryDuplicateGoalIO()
	capture := ops.capture
	ops.capture = func(path string, o config.CaptureOptions) (config.CapturedConfig, error) {
		c, e := capture(path, o)
		if path == f.entries[1].ConfigPath {
			c.Complete = false
		}
		return c, e
	}
	r := f.inspect(context.Background(), ops)
	assertDuplicateEvidence(t, r, "unavailable")
	if r.Coverage != "partial" {
		t.Fatal("warning-only dependency accepted", r)
	}
}

func TestGoalDuplicatesPairBound(t *testing.T) {
	ids := make([]string, 16)
	rows := make([]duplicateGoalCapture, 16)
	for i := range rows {
		ids[i] = fmt.Sprintf("loop_%032x", i)
		rows[i].state = "observed"
	}
	if !validDuplicateGoalSelection(ids) {
		t.Fatal("valid bound refused")
	}
	r := projectDuplicateGoals(rows, ids, false)
	if len(r.Rows) != 16 || len(r.Pairs) != 120 {
		t.Fatal("pair bound", len(r.Pairs))
	}
}

func TestGoalDuplicatesStrictUnicode(t *testing.T) {
	for _, tc := range []struct {
		raw   string
		valid bool
	}{
		{`"\ud800"`, false}, {`"\udc00"`, false}, {`"\ud800\udc00"`, true}, {`"\ufffd"`, true}, {`"\\ud800"`, true},
	} {
		if duplicateGoalStrictJSON([]byte(tc.raw), reflect.TypeOf("")) != tc.valid {
			t.Fatal("lossy Unicode admission", tc.raw)
		}
	}
}

func TestGoalDuplicatesSelectedDependencyCapture(t *testing.T) {
	for _, kind := range []string{"fallback", "standard"} {
		t.Run(kind, func(t *testing.T) {
			f := newDuplicateFixture(t, 2)
			p := f.entries[1].ConfigPath
			b, _ := os.ReadFile(p)
			var dependency, content string
			options := config.CaptureOptions{PrivateNoFollow: true}
			if kind == "fallback" {
				dependency = filepath.Join(filepath.Dir(p), "fallbacks.yaml")
				content = "version: 1\nredundancy: {min_healthy: 1, span: provider}\ncandidates:\n  - id: alternate\n    adapter: bb\n    provider: codex\n    bb: {thread: thr_fictional_alternate}\n"
				b = append(b, []byte("  fallbacks: fallbacks.yaml\n")...)
			} else {
				dependency = filepath.Join(filepath.Dir(p), "routes.yaml")
				content = "version: 1\nredundancy: {min_healthy: 1, span: group}\nroutes:\n  - id: same\n    provider: claude-code\n    model: example-large\n    group: fictional-group\n    enter: same_conversation\n"
				b = append(b, []byte("  routes: standard\n")...)
				options.StandardRoutesPath = dependency
			}
			if e := os.WriteFile(p, b, 0600); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(dependency, []byte(content), 0600); e != nil {
				t.Fatal(e)
			}
			if kind == "standard" {
				incomplete := f.inspect(context.Background(), ordinaryDuplicateGoalIO())
				assertDuplicateEvidence(t, incomplete, "unavailable")
			}
			r := inspectDuplicateGoals(context.Background(), f.dir, f.ids(), options, false, ordinaryDuplicateGoalIO())
			assertDuplicateEvidence(t, r, "same_revision")
			ops := ordinaryDuplicateGoalIO()
			ops.betweenPasses = func() {
				if e := os.WriteFile(dependency, []byte(content+"# changed\n"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			r = inspectDuplicateGoals(context.Background(), f.dir, f.ids(), options, false, ops)
			assertDuplicateEvidence(t, r, "unavailable")
		})
	}
}

func TestGoalDuplicatesHelpRoutes(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want []string
		code int
	}{
		{[]string{"--help"}, []string{"goal duplicates", "2..16 explicitly selected"}, exitUsage},
		{[]string{"goal", "duplicates", "--help"}, []string{"registry-directory", "repeat 2..16", "never paths or goal text"}, exitOK},
	} {
		var out, errs bytes.Buffer
		if code := run(context.Background(), tc.args, &out, &errs); code != tc.code {
			t.Fatalf("%v: exit %d: %s", tc.args, code, errs.String())
		}
		text := out.String() + errs.String()
		for _, want := range tc.want {
			if !strings.Contains(text, want) {
				t.Fatalf("%v: missing %q in help: %s", tc.args, want, text)
			}
		}
	}
}
