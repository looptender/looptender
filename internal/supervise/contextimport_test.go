package supervise

import (
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/prompt"
)

func TestAContextImportRequestRidesOneFullWake(t *testing.T) {
	w := newWorld(t, true, false)
	p := w.primary(decide.Observation{State: decide.Idle})
	if err := control.SaveContextImport(w.dir, control.ContextImportRecord{RunID: "20300104T090000Z", State: control.ContextImportRequested, RequestedAt: t0, RequestedBy: "person", Requests: []time.Time{t0}}); err != nil {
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
	if err := control.SaveContextImport(w.dir, control.ContextImportRecord{RunID: "20300104T090000Z", State: control.ContextImportRequested, RequestedAt: t0, RequestedBy: "person"}); err != nil {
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
	if err := control.SaveContextImport(w.dir, control.ContextImportRecord{RunID: "20300104T090000Z", State: control.ContextImportRequested, RequestedAt: t0, RequestedBy: "person"}); err != nil {
		t.Fatal(err)
	}
	tk := &tick{loop: w.cfg.Loop}
	for _, m := range []prompt.Message{{Text: "x", GoalForm: prompt.GoalShort}, {Text: "x", NoticeOnly: true}} {
		if got, run := tk.withContextImportLine(m); run != "" || got.Text != "x" {
			t.Fatalf("%+v carried %q", m, got.Text)
		}
	}
	tk.opts.DryRun = true
	if _, run := tk.withContextImportLine(prompt.Message{Text: "x"}); run != "" {
		t.Fatal("dry run carried the line")
	}
}

func TestTheSupervisorPathCannotReadTranscriptsOrProposals(t *testing.T) {
	forbiddenImports := map[string]bool{
		"github.com/looptender/looptender/internal/contextimport": true,
		"github.com/looptender/looptender/internal/cortexrecall":  true,
		"github.com/looptender/looptender/internal/turnaudit":     true,
	}
	forbiddenText := []string{".proposals", "manifest.json", ".jsonl", "transcript"}
	for _, dir := range []string{".", "../prompt", "../decide"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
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
				if path, _ := strconv.Unquote(imp.Path.Value); forbiddenImports[path] {
					t.Errorf("%s imports %s", name, path)
				}
			}
			src, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			for _, s := range forbiddenText {
				for _, line := range strings.Split(string(src), "\n") {
					if strings.Contains(line, `"`) && strings.Contains(line, s) && !strings.Contains(line, "Do not open transcript files") && !strings.Contains(line, "transcripts, session logs") {
						t.Errorf("%s names %q: %s", name, s, strings.TrimSpace(line))
					}
				}
			}
		}
	}
}
