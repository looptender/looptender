package supervise

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/state"
)

func importRequest() control.ContextImportRecord {
	return control.ContextImportRecord{RunID: "20300104T090000Z", State: control.ContextImportRequested, RequestedAt: t0, RequestedBy: "person", Requests: []time.Time{t0}, Target: state.Primary}
}

func TestAContextImportRequestRidesOneFullWake(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	res := runTick(t, w, t0)
	if res.Action != "wake" || len(p.sent) != 1 || !strings.Contains(p.sent[0], strings.TrimSpace(prompt.ContextImportLine)) {
		t.Fatalf("%+v %q", res, p.sent)
	}
	r, err := control.LoadContextImport(w.dir)
	if err != nil || r == nil || r.State != control.ContextImportDelivered || r.Harness != "bb" || r.ConversationDigest != control.ContextImportDigest("thr_primary") || r.DeliveredAt == nil {
		t.Fatalf("%+v %v", r, err)
	}
	p.obs = decide.Observation{State: decide.Idle}
	res = runTick(t, w, t0.Add(2*time.Hour))
	if res.Action != "wake" || len(p.sent) != 2 || strings.Contains(p.sent[1], "Context import:") {
		t.Fatalf("carried twice: %+v %q", res, p.sent)
	}
}

func TestAContextImportRequestWaitsWhilePaused(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	for _, hold := range []string{"pause", "stop"} {
		if _, err := control.Update(w.dir, func(f *control.File) { f.Paused, f.Stop = hold == "pause", hold == "stop" }); err != nil {
			t.Fatal(err)
		}
		runTick(t, w, t0)
		if len(p.sent) != 0 {
			t.Fatalf("sent while %s: %q", hold, p.sent)
		}
		if r, _ := control.LoadContextImport(w.dir); r == nil || r.State != control.ContextImportRequested {
			t.Fatalf("%s: %+v", hold, r)
		}
	}
}

func TestShortAndNoticeWakesDoNotCarryTheImportLine(t *testing.T) {
	w := newWorld(t, true, false)
	if err := control.SaveContextImport(w.dir, importRequest()); err != nil {
		t.Fatal(err)
	}
	tk := &tick{loop: w.cfg.Loop, res: &Result{Target: state.Primary}}
	for _, m := range []prompt.Message{{Text: "x", GoalForm: prompt.GoalShort}, {Text: "x", NoticeOnly: true}} {
		if got := tk.withContextImportLine(m, nil); got.Text != "x" {
			t.Fatalf("%+v carried %q", m, got.Text)
		}
	}
	tk.opts.DryRun = true
	if got := tk.withContextImportLine(prompt.Message{Text: "x"}, nil); got.Text != "x" {
		t.Fatal("dry run carried the line")
	}
	if r, _ := control.LoadContextImport(w.dir); r == nil || r.State != control.ContextImportRequested {
		t.Fatalf("a wake that did not carry the line changed the request: %+v", r)
	}
}

const modulePath = "github.com/looptender/looptender/"

func supervisorPackages(t *testing.T) []string {
	t.Helper()
	seen := map[string]bool{"internal/supervise": true}
	queue := []string{"internal/supervise"}
	for len(queue) > 0 {
		dir := queue[0]
		queue = queue[1:]
		files, err := filepath.Glob(filepath.Join("..", "..", dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, name := range files {
			if strings.HasSuffix(name, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				if rel, ok := strings.CutPrefix(path, modulePath); ok && !seen[rel] {
					seen[rel] = true
					queue = append(queue, rel)
				}
			}
		}
	}
	out := make([]string, 0, len(seen))
	for p := range seen {
		out = append(out, p)
	}
	sort.Strings(out)
	return out
}

func supervisorCommandFiles(t *testing.T) []string {
	t.Helper()
	files, err := filepath.Glob(filepath.Join("..", "..", "cmd", "looptender", "*.go"))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(src), "supervise.Tick(") || strings.Contains(string(src), "supervise.Run(") || strings.Contains(string(src), "supervise.Options{") {
			out = append(out, name)
		}
	}
	return out
}

func TestTheSupervisorPathCannotReadTranscriptsOrProposals(t *testing.T) {
	forbiddenImports := map[string]bool{
		modulePath + "internal/contextimport": true,
		modulePath + "internal/cortexrecall":  true,
		modulePath + "internal/turnaudit":     true,
	}
	staging := []string{".proposals", "manifest.json", "proposals/import"}
	strict := map[string]bool{"internal/supervise": true, "internal/prompt": true, "internal/decide": true}
	pkgs := supervisorPackages(t)
	if len(pkgs) < 5 || !contains(pkgs, "internal/control") || !contains(pkgs, "internal/prompt") {
		t.Fatalf("control: the import walk found too little: %v", pkgs)
	}
	if contains(pkgs, "internal/contextimport") {
		t.Errorf("the supervisor imports internal/contextimport, directly or through another package")
	}
	var files []string
	for _, pkg := range pkgs {
		names, err := filepath.Glob(filepath.Join("..", "..", pkg, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, names...)
	}
	commands := supervisorCommandFiles(t)
	if len(commands) == 0 {
		t.Fatal("control: no command file runs the supervisor")
	}
	files = append(files, commands...)
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(token.NewFileSet(), name, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}
		for _, imp := range f.Imports {
			if path, _ := strconv.Unquote(imp.Path.Value); forbiddenImports[path] {
				t.Errorf("%s imports %s", name, path)
			}
		}
		src, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		words := staging
		pkg, _ := filepath.Rel(filepath.Join("..", ".."), filepath.Dir(name))
		if strict[filepath.ToSlash(pkg)] {
			words = append(append([]string(nil), staging...), ".jsonl", "transcript")
		}
		for _, s := range words {
			for _, line := range strings.Split(string(src), "\n") {
				if strings.Contains(line, `"`) && strings.Contains(line, s) && !strings.Contains(line, "Do not open transcript files") && !strings.Contains(line, "transcripts, session logs") {
					t.Errorf("%s names %q: %s", name, s, strings.TrimSpace(line))
				}
			}
		}
	}
}
