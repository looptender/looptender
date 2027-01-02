package main

import (
	"bytes"
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/state"
)

var productionPlainStartLaunch func() (*coordinatorLaunchSlot, string)

func newPlainStartFixture(t *testing.T, name string) goalFixture {
	t.Helper()
	f := newGoalFixture(t, name)
	if code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n"); code != exitOK || *f.starts != 1 {
		t.Fatalf("setup: %d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	if _, entries := terminalLaunchRecord(t); len(entries) != 1 {
		t.Fatalf("setup left %d launch entries", len(entries))
	}
	return f
}

func (f goalFixture) plainStart(t *testing.T, more ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	code := startCommand(env{context.Background(), &out, &errOut}, append([]string{"-c", f.cfgPath, "--background"}, more...), nil)
	return code, out.String(), errOut.String()
}

func TestPlainStartOfAFirstSessionTakesAPlaceInTheLaunchRecord(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-counted")
	if code, out, errOut := f.plainStart(t); code != exitOK || *f.starts != 2 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 2 {
		t.Fatalf("launch record: %+v", entries)
	}
	if e := entries[1]; e.Outcome != coordinatorLaunchDone || e.Via != coordinatorLaunchViaTerminal || e.Loop != f.name || e.ConfirmedBy != "person" || e.Route != state.Primary {
		t.Fatalf("launch entry: %+v", e)
	}
	if err := coordinatorLaunchProbe(dir); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

func TestPlainStartOfAFirstSessionIsRefusedAtTheLaunchCap(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-capped")
	fillTerminalLaunchDay(t)
	code, out, errOut := f.plainStart(t)
	if code != exitFailed || !strings.Contains(errOut, "start refused, nothing changed") || !strings.Contains(errOut, terminalLaunchCap(coordinatorLaunchesPerDay)) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	code, out, errOut = f.plainStart(t, "--json")
	if code != exitFailed || !strings.Contains(out, `"reason":"`+plainStartLaunchReason+`"`) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	if *f.starts != 1 {
		t.Errorf("a supervisor was started: %d starts", *f.starts)
	}
	if _, entries := terminalLaunchRecord(t); len(entries) != coordinatorLaunchesPerDay {
		t.Errorf("the refusal was counted: %d entries", len(entries))
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || ctl.AwaitingUser {
		t.Errorf("the refusal held the loop: %+v %v", ctl, err)
	}
}

func TestPlainStartOfAFirstSessionIsRefusedWhileALaunchRuns(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-busy")
	holdTerminalLaunch(t)
	code, out, errOut := f.plainStart(t)
	if code != exitFailed || !strings.Contains(errOut, "start refused, nothing changed") || !strings.Contains(errOut, terminalLaunchBusy) {
		t.Fatalf("%d\n%s\n%s", code, errOut, out)
	}
	if *f.starts != 1 {
		t.Errorf("a supervisor was started: %d starts", *f.starts)
	}
	if _, entries := terminalLaunchRecord(t); len(entries) != 1 {
		t.Errorf("the refusal was counted: %d entries", len(entries))
	}
}

func TestPlainStartWithoutAClearResultIsCountedAndHeld(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-unclear")
	starts := f.starts
	startDetached = func(env, string, string, bool) int { *starts++; return exitFailed }
	code, out, errOut := f.plainStart(t)
	if code == exitOK || *f.starts != 2 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 2 || entries[1].Outcome != coordinatorLaunchUncertain || entries[1].Detail != terminalLaunchNotConfirmed {
		t.Fatalf("launch record: %+v", entries)
	}
	if !strings.Contains(errOut, "ended without a clear result. The loop is held for you and the start is never retried") || !strings.Contains(errOut, "looptender resume -c") {
		t.Errorf("the person is not told of the hold\n%s", errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || !ctl.AwaitingUser || ctl.Note != terminalStartHold {
		t.Fatalf("the loop is not held: %+v %v", ctl, err)
	}
	if n, err := coordinatorLaunchesToday(dir, time.Now()); err != nil || n != 2 {
		t.Fatalf("launches counted today: %d %v", n, err)
	}
	if err := coordinatorLaunchProbe(dir); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

func TestPlainStartOfALoopWithASessionIsNotCounted(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-restart")
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	primary := filepath.Join(cfg.Loop.StateDir, "targets", state.Primary)
	if err := os.MkdirAll(primary, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(primary, "session"), []byte("00000000-0000-4000-8000-000000000001\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fillTerminalLaunchDay(t)
	holdTerminalLaunch(t)
	if code, out, errOut := f.plainStart(t); code != exitOK || *f.starts != 2 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
}

func TestPlainStartTakesNoPlaceWhereOneIsAlreadyHeld(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-held-elsewhere")
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	holdTerminalLaunch(t)
	ready := func(control.File, bool) error { return nil }
	cases := map[string]struct {
		ctx   context.Context
		ready startReady
	}{
		"the detached supervisor": {context.Background(), ready},
		"a start that counted it": {withLaunchCounted(context.Background()), nil},
		"a launch from Studio":    {withStudioCoordinatorLaunch(context.Background()), nil},
	}
	for name, c := range cases {
		var errOut bytes.Buffer
		slot, ok := plainStartSlot(env{c.ctx, &bytes.Buffer{}, &errOut}, cfg, c.ready, false)
		if slot != nil || !ok {
			t.Errorf("%s: slot %v, allowed %v: %s", name, slot != nil, ok, errOut.String())
		}
	}
	var errOut bytes.Buffer
	if slot, ok := plainStartSlot(env{context.Background(), &bytes.Buffer{}, &errOut}, cfg, nil, false); slot != nil || ok || !strings.Contains(errOut.String(), terminalLaunchBusy) {
		t.Errorf("a plain start while a launch runs: slot %v, allowed %v: %s", slot != nil, ok, errOut.String())
	}
}

func TestPlainStartRefusedBeforeASupervisorRanIsRecordedFailedAndNotHeld(t *testing.T) {
	f := newPlainStartFixture(t, "example-plain-refused")
	starts := f.starts
	startDetached = func(e env, _, _ string, _ bool) int {
		*starts++
		e.errf("start refused, nothing changed: a fictional refusal")
		startNothingRan(e.ctx)
		return exitFailed
	}
	code, out, errOut := f.plainStart(t)
	if code != exitFailed || *f.starts != 2 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	dir, entries := terminalLaunchRecord(t)
	if len(entries) != 2 || entries[1].Outcome != coordinatorLaunchFailed || entries[1].Detail != plainStartRefused {
		t.Fatalf("launch record: %+v", entries)
	}
	if !strings.Contains(errOut, "a fictional refusal") || !strings.Contains(errOut, "no supervisor was started for loop "+f.name+" and the loop is not held") || strings.Contains(errOut, "without a clear result") {
		t.Errorf("the refusal reads wrongly\n%s", errOut)
	}
	cfg, err := config.Load(f.cfgPath)
	if err != nil {
		t.Fatal(err)
	}
	if ctl, err := control.Load(cfg.Loop.StateDir); err != nil || ctl.AwaitingUser || ctl.Note != "" {
		t.Fatalf("the refusal held the loop: %+v %v", ctl, err)
	}
	if err := coordinatorLaunchProbe(dir); err != nil {
		t.Errorf("the launch lock is still held: %v", err)
	}
}

var startResolvedCallers = map[string]string{
	"startCommand":              "takes the place itself, in plainStartSlot",
	"startGoalLoop":             "holds its own place and marks the start with withLaunchCounted",
	"goalsReview":               "holds its own place and marks the start with withLaunchCounted",
	"runStudioCoordinatorStart": "its caller holds the place and marks the start with withStudioCoordinatorLaunch",
}

var checkCallers = map[string]string{
	"run":         "the tick command; the check reads who called it before it marks itself supervised",
	"hintCommand": "hint --check; the same check, so the same gate",
	"daemonLoop":  "daemon, a service, and the supervisor start runs; the caller is read before the supervisor marks itself",
}

func callersOf(t *testing.T, callee string) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	found := map[string]bool{}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if id, ok := call.Fun.(*ast.Ident); ok && id.Name == callee {
						found[fn.Name.Name] = true
					}
				}
				return true
			})
		}
	}
	return found
}

func TestEveryCallerOfTheSharedStartIsListedWithItsPlace(t *testing.T) {
	tables := map[string]map[string]string{"startResolved": startResolvedCallers, "tickOnce": checkCallers}
	for callee, rows := range tables {
		found := callersOf(t, callee)
		for name := range found {
			if rows[name] == "" {
				t.Errorf("%s calls %s but has no row saying how a first session it starts is admitted and counted once; add the row and a test case for the path", name, callee)
			}
		}
		for name := range rows {
			if !found[name] {
				t.Errorf("%s is listed but no longer calls %s", name, callee)
			}
		}
	}
}

func TestOnlyTheCheckAndTheStopsRunTheSupervisorsPass(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{"tickOnce": true, "stopFromLastConfig": true, "stopNow": true}
	fset := token.NewFileSet()
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(fset, name, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Body == nil {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok {
					return true
				}
				sel, ok := call.Fun.(*ast.SelectorExpr)
				if !ok || sel.Sel.Name != "Tick" {
					return true
				}
				if pkg, ok := sel.X.(*ast.Ident); ok && pkg.Name == "supervise" && !want[fn.Name.Name] {
					t.Errorf("%s runs the supervisor's pass; only the check passes the first-session gate, so a new sender needs it too", fn.Name.Name)
				}
				return true
			})
		}
	}
}

func TestEachStartPathIsCountedOnce(t *testing.T) {
	added := func(t *testing.T, before int) int {
		t.Helper()
		_, entries := terminalLaunchRecord(t)
		return len(entries) - before
	}
	paths := map[string]func(t *testing.T) int{
		"startCommand": func(t *testing.T) int {
			f := newPlainStartFixture(t, "example-once-plain")
			if code, out, errOut := f.plainStart(t); code != exitOK {
				t.Fatalf("%d\n%s\n%s", code, errOut, out)
			}
			return added(t, 1)
		},
		"startGoalLoop": func(t *testing.T) int {
			f := newGoalFixture(t, "example-once-goal")
			if code, out, errOut := f.start(t, startGoalOptions{agent: "claude", project: f.project}, "yes\n"); code != exitOK {
				t.Fatalf("%d\n%s\n%s", code, errOut, out)
			}
			return added(t, 0)
		},
		"goalsReview": func(t *testing.T) int {
			f := newGoalsReviewFixture(t, fictionalOfferedGoal)
			if code, out, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
				t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
			}
			return added(t, 0)
		},
		"runStudioCoordinatorStart": func(t *testing.T) int {
			f := newPlainStartFixture(t, "example-once-studio")
			dir, _ := terminalLaunchRecord(t)
			slot, _, err := openCoordinatorLaunchSlot(dir, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := slot.begin(terminalCoordinatorLaunchEntry(f.name, f.project, state.Primary, "", "")); err != nil {
				t.Fatal(err)
			}
			_, errOut := runStudioCoordinatorStart(withStudioCoordinatorLaunch(context.Background()), f.cfgPath)
			if strings.Contains(errOut, terminalLaunchBusy) {
				t.Fatalf("the start asked for a second place: %s", errOut)
			}
			if err := slot.end(coordinatorLaunchDone, ""); err != nil {
				t.Fatal(err)
			}
			return added(t, 1)
		},
	}
	for name := range startResolvedCallers {
		if paths[name] == nil {
			t.Errorf("%s has no case here", name)
		}
	}
	for name, run := range paths {
		t.Run(name, func(t *testing.T) {
			if n := run(t); n != 1 {
				t.Errorf("%d launch entries for one start, want 1", n)
			}
			if reflect.ValueOf(plainStartLaunch).Pointer() != reflect.ValueOf(terminalCoordinatorLaunch).Pointer() {
				t.Error("the start did not run with the production function")
			}
		})
	}
}
