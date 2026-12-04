package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prready"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/rungraph"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
)

func runsDeliveryCapture(t *testing.T, cfg *config.Config, revision uint64) {
	t.Helper()
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, revision, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil || calls != 6 {
		t.Fatalf("capture: %v calls=%d", e, calls)
	}
}
func runsDeliveryRegistry(t *testing.T, cfg *config.Config) (string, registry.Entry) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "registry")
	if code, out, errs := registryRun(t, dir, "add", "-c", cfg.Path()); code != 0 {
		t.Fatal(code, out, errs)
	}
	r, e := registry.Load(dir)
	if e != nil || len(r.Entries) != 1 {
		t.Fatal(e, r)
	}
	return dir, r.Entries[0]
}
func TestRunsDeliveryConnectedHistoryAndSelectors(t *testing.T) {
	cfg := deliveryFixture(t)
	runsClock(t, deliveryAt)
	ctl, e := control.Load(cfg.Loop.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	ctl.Ownership = &control.Ownership{ThreadID: "thr_example_private_owner", Generation: 1}
	if e = control.Save(cfg.Loop.StateDir, ctl); e != nil {
		t.Fatal(e)
	}
	deliveryTrack(t, cfg)
	runsSync(t, cfg.Loop.StateDir, false, "start", 1)
	runsDeliveryCapture(t, cfg, 1)
	// Moving run boundaries does not turn the independently captured PR into run evidence.
	runsSync(t, cfg.Loop.StateDir, true, "complete", 0)
	runsSync(t, cfg.Loop.StateDir, false, "resume", 2)
	if _, e := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/rebound", 43, 1, nil, deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	runsDeliveryCapture(t, cfg, 2)
	reg, entry := runsDeliveryRegistry(t, cfg)
	t.Chdir(filepath.Dir(cfg.Path()))
	selectors := [][]string{{"-c", cfg.Path()}, {}, {"--registry-id", entry.ID, "--directory", reg}}
	before := snapshotTree(t, filepath.Dir(cfg.Path()))
	want := readDeliveryStatus(cfg, deliveryAt)
	for _, selector := range selectors {
		code, r, raw := runsExec(t, append(selector, "--delivery")...)
		if code != 0 || r.SchemaVersion != 2 || len(r.Loops) != 1 || !reflect.DeepEqual(r.Loops[0].CurrentDelivery, want) {
			t.Fatalf("%v code=%d %s", selector, code, raw)
		}
		l := r.Loops[0]
		viewBytes, _ := json.Marshal(l.CurrentDelivery)
		if bytes.Contains(viewBytes, []byte("thr_example_private_owner")) || bytes.Contains(viewBytes, []byte("ownerGeneration")) {
			t.Fatal("private provenance exposed in delivery projection")
		}
		if l.Current == nil || len(l.Recent) != 1 || l.CurrentDelivery.PR != 43 || l.CurrentDelivery.Latest.HeadChecks.Results["failure"] != 1 {
			t.Fatal(l)
		}
		for _, v := range []any{l.Current, l.Recent, r.Node} {
			b, _ := json.Marshal(v)
			if bytes.Contains(b, []byte("currentDelivery")) || bytes.Contains(b, []byte("example-org/rebound")) {
				t.Fatal("run attribution", string(b))
			}
		}
		if !strings.Contains(strings.Join(r.Limitations, " "), "Historical captures are not run history") {
			t.Fatal(r.Limitations)
		}
		var out, errs bytes.Buffer
		code = run(context.Background(), append([]string{"runs"}, append(selector, "--delivery")...), &out, &errs)
		text := out.String()
		footer := strings.Index(text, "Current cached PR observation for selected loop;")
		if code != 0 || strings.Count(text, "PR delivery:") != 1 || footer < strings.LastIndex(text, "earlier run") || !strings.Contains(text, "not attributed to any recorded run") || !strings.Contains(text, "single_read") {
			t.Fatalf("text %d %s %s", code, text, errs.String())
		}
		record := deliveryLoad(t, cfg)
		for _, secret := range []string{cfg.SourcesDigest(), record.Settled.Stamp.ControlDigest, record.Settled.Stamp.AddressDigest, cfg.Path(), "sourcesDigest", "ownerThread", "PRIVATE-NOTE"} {
			if strings.Contains(raw+text, secret) {
				t.Fatal("private stamp leaked")
			}
		}
	}
	if snapshotTree(t, filepath.Dir(cfg.Path())) != before {
		t.Fatal("runs wrote graph/cache/control/state")
	}
}

func TestRunsDeliveryNoReaderIOAndRefusals(t *testing.T) {
	cfg := deliveryFixture(t)
	runsClock(t, deliveryAt)
	deliveryTrack(t, cfg)
	runsDeliveryCapture(t, cfg, 1)
	reg, entry := runsDeliveryRegistry(t, cfg)
	cases := []struct {
		args []string
		code int
	}{
		{[]string{"-c", cfg.Path()}, 0},
		{[]string{"--registry-id", entry.ID, "--directory", reg}, 0},
		{[]string{"--all", "--directory", reg}, 0},
		{[]string{"--state-dir", cfg.Loop.StateDir}, 0},
		{[]string{"-c", cfg.Path(), "--id", "unknown"}, 0},
		{[]string{"--delivery", "--state-dir", cfg.Loop.StateDir}, exitUsage},
		{[]string{"--delivery", "--all", "--directory", reg}, exitUsage},
		{[]string{"--delivery", "-c", cfg.Path(), "--id", "unknown"}, exitUsage},
	}
	for _, tc := range cases {
		calls := 0
		var out, errs bytes.Buffer
		reader := func(c *config.Config, now time.Time) *deliveryView { calls++; return readDeliveryStatus(c, now) }
		code := runsCommandWithDelivery(env{ctx: context.Background(), stdout: &out, stderr: &errs}, append(tc.args, "--json"), reader)
		if code != tc.code || calls != 0 || strings.Contains(out.String(), "currentDelivery") {
			t.Fatalf("%v: code=%d calls=%d %s", tc.args, code, calls, out.String())
		}
	}
	// The same per-invocation IO observer must see the positive actual reader.
	calls := 0
	code := runsCommandWithDelivery(env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard}, []string{"-c", cfg.Path(), "--delivery"}, func(c *config.Config, now time.Time) *deliveryView { calls++; return readDeliveryStatus(c, now) })
	if code != 0 || calls != 1 {
		t.Fatal("observer not connected", code, calls)
	}
	// Failed registry binding must not consult the private delivery reader.
	if e := os.Remove(cfg.Path()); e != nil {
		t.Fatal(e)
	}
	calls = 0
	var out bytes.Buffer
	code = runsCommandWithDelivery(env{ctx: context.Background(), stdout: &out, stderr: io.Discard}, []string{"--registry-id", entry.ID, "--directory", reg, "--delivery", "--json"}, func(*config.Config, time.Time) *deliveryView { calls++; t.Error("unbound private read"); return nil })
	var r runsReport
	if json.Unmarshal(out.Bytes(), &r) != nil || code != exitFailed || calls != 0 || r.Loops[0].CurrentDelivery.State != "unavailable" || strings.Contains(out.String(), "example-org") {
		t.Fatal(code, calls, out.String())
	}
}

// Atime is a separate, native observable content-IO oracle for the unchanged
// shared dock reader. Qualify it with an actual read first; filesystems that do
// not expose/update atime explicitly leave this subcase unqualified.
func runsDeliveryAtime(t *testing.T, path string) string {
	t.Helper()
	info, e := os.Stat(path)
	if e != nil {
		t.Fatal(e)
	}
	v := reflect.Indirect(reflect.ValueOf(info.Sys()))
	for _, name := range []string{"Atimespec", "Atim", "LastAccessTime"} {
		f := v.FieldByName(name)
		if f.IsValid() && f.CanInterface() {
			b, e := json.Marshal(f.Interface())
			if e != nil {
				t.Fatal(e)
			}
			return string(b)
		}
	}
	t.Skip("native access-time oracle unavailable on this platform")
	return ""
}
func TestRunsDeliverySharedReaderContentIO(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	runsDeliveryCapture(t, cfg, 1)
	_, entry := runsDeliveryRegistry(t, cfg)
	path := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
	reset := func() string {
		t.Helper()
		info, e := os.Stat(path)
		if e != nil {
			t.Fatal(e)
		}
		if e = os.Chtimes(path, time.Date(2001, 1, 1, 0, 0, 0, 0, time.UTC), info.ModTime()); e != nil {
			t.Fatal(e)
		}
		return runsDeliveryAtime(t, path)
	}
	old := reset()
	if _, e := os.ReadFile(path); e != nil {
		t.Fatal(e)
	}
	if runsDeliveryAtime(t, path) == old {
		t.Skip("native filesystem does not update access time; content-IO oracle unqualified")
	}
	for _, kind := range []string{"unflagged command", "shared dock reader"} {
		t.Run(kind, func(t *testing.T) {
			before := reset()
			if kind == "unflagged command" {
				code, _, raw := runsExec(t, "-c", cfg.Path())
				if code != 0 {
					t.Fatal(raw)
				}
			} else {
				l, _, bad := readRegisteredRunsWith(entry, []registry.Entry{entry}, true, 10, 0, time.Minute, map[string]*config.Config{entry.ID: cfg})
				if bad || l.CurrentDelivery != nil {
					t.Fatal("shared reader changed", l)
				}
			}
			if runsDeliveryAtime(t, path) != before {
				t.Fatal("unrequested delivery content IO")
			}
		})
	}
	t.Log("native content-IO oracle qualified with positive read; unflagged/shared readers left cache unread")
}

func TestRunsDeliveryStatesAndExistingExitPolicy(t *testing.T) {
	for _, kind := range []string{"absent", "tracked", "cleared", "pending", "fresh-boundary", "stale", "future", "failed", "corrupt", "oversize", "unknown-version", "source-changed", "control-missing", "graph-missing", "graph-corrupt", "state-corrupt"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			runsClock(t, deliveryAt)
			path := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
			put := func(path string, b []byte) {
				t.Helper()
				if e := os.WriteFile(path, b, 0600); e != nil {
					t.Fatal(e)
				}
			}
			read := func(path string) []byte {
				t.Helper()
				b, e := os.ReadFile(path)
				if e != nil {
					t.Fatal(e)
				}
				return b
			}
			remove := func(path string) {
				t.Helper()
				if e := os.Remove(path); e != nil && !os.IsNotExist(e) {
					t.Fatal(e)
				}
			}
			if kind != "absent" {
				deliveryTrack(t, cfg)
			}
			if kind != "absent" && kind != "tracked" {
				runsDeliveryCapture(t, cfg, 1)
			}
			switch kind {
			case "cleared":
				if _, e := deliveryMutate(deliveryEnv(), cfg, "clear", "", 0, 1, nil, deliveryNow, realDeliveryOps()); e != nil {
					t.Fatal(e)
				}
			case "pending":
				ops := realDeliveryOps()
				original := ops.write
				n := 0
				ops.write = func(p string, b []byte, check func() error) error {
					n++
					if n == 2 {
						return errDelivery
					}
					return original(p, b, check)
				}
				calls := 0
				if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
					t.Fatal("missing settlement failure")
				}
			case "fresh-boundary":
				runsClock(t, deliveryAt.Add(5*time.Minute))
			case "stale":
				runsClock(t, deliveryAt.Add(5*time.Minute+time.Nanosecond))
			case "future":
				runsClock(t, deliveryAt.Add(-time.Second))
			case "failed":
				if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, func(context.Context, ...string) ([]byte, error) { return nil, errors.New("PRIVATE API prose") }, deliveryNow, realDeliveryOps()); e != nil {
					t.Fatal(e)
				}
			case "corrupt":
				put(path, []byte("{"))
			case "oversize":
				put(path, bytes.Repeat([]byte("x"), prready.DeliveryMaxBytes+1))
			case "unknown-version":
				b := read(path)
				b = bytes.Replace(b, []byte(`"version":1`), []byte(`"version":99`), 1)
				put(path, b)
			case "source-changed":
				p := filepath.Join(filepath.Dir(cfg.Path()), "fallbacks.yaml")
				b := read(p)
				put(p, append(b, []byte("\n# fictional change\n")...))
			case "control-missing":
				remove(filepath.Join(cfg.Loop.StateDir, control.FileName))
			case "graph-missing":
				graphPath := filepath.Join(cfg.Loop.StateDir, rungraph.FileName)
				if e := snapshot.Remove(graphPath); e != nil {
					t.Fatal(e)
				}
				if _, e := snapshot.LstatRecord(graphPath); !os.IsNotExist(e) {
					t.Fatalf("graph absence not established: %v", e)
				}
			case "graph-corrupt":
				put(filepath.Join(cfg.Loop.StateDir, rungraph.FileName), []byte("{"))
			case "state-corrupt":
				put(filepath.Join(cfg.Loop.StateDir, state.FileName), []byte("{"))
			}
			before := snapshotTree(t, filepath.Dir(cfg.Path()))
			code, r, raw := runsExec(t, "-c", cfg.Path(), "--delivery", "--limit", "1", "--stale-after", "1ns")
			expected := readDeliveryStatus(mustRunsDeliveryConfig(t, cfg.Path()), runsNow())
			if expected == nil {
				expected = &deliveryView{State: "not_recorded", Attribution: "not_captured"}
			}
			if len(r.Loops) != 1 || !reflect.DeepEqual(r.Loops[0].CurrentDelivery, expected) {
				t.Fatal("lost reader semantics", raw)
			}
			wantState := map[string]string{"absent": "not_recorded", "tracked": "tracked", "cleared": "cleared", "pending": "pending", "fresh-boundary": "cached", "stale": "historical", "future": "historical", "failed": "cached", "corrupt": "unavailable", "oversize": "unavailable", "unknown-version": "unavailable", "source-changed": "historical", "control-missing": "unavailable", "graph-missing": "cached", "graph-corrupt": "cached", "state-corrupt": "cached"}[kind]
			if expected.State != wantState {
				t.Fatalf("fixture %s expected %s got %+v", kind, wantState, expected)
			}
			wantCode := exitOK
			if kind == "graph-corrupt" || kind == "state-corrupt" {
				wantCode = exitFailed
			}
			if code != wantCode {
				t.Fatal("changed existing exit policy", kind, code, raw)
			}
			if kind == "unknown-version" && expected.State != "unavailable" {
				t.Fatal("mutation did not set future version")
			}
			if kind == "pending" && (expected.State != "pending" || expected.Latest != nil || len(expected.Historical) != 1) {
				t.Fatal(expected)
			}
			if kind == "failed" && (expected.Latest == nil || expected.Latest.PR.Endpoint.Outcome != "error" || strings.Contains(raw, "PRIVATE API prose")) {
				t.Fatal(expected)
			}
			if snapshotTree(t, filepath.Dir(cfg.Path())) != before {
				t.Fatal("read mutated records")
			}
		})
	}
}

// Raw payload loss is distinct from supported record removal on Windows.
// Exercise both platforms without skipping true absence or weakening refusal.
func TestRunsDeliveryRawGraphRemovalPreservesPlatformMeaning(t *testing.T) {
	cfg := deliveryFixture(t)
	runsClock(t, deliveryAt)
	deliveryTrack(t, cfg)
	runsDeliveryCapture(t, cfg, 1)
	if _, availability := rungraph.Load(cfg.Loop.StateDir); availability != rungraph.Available {
		t.Fatal("fixture graph not published", availability)
	}
	graphPath := filepath.Join(cfg.Loop.StateDir, rungraph.FileName)
	if e := os.Remove(graphPath); e != nil {
		t.Fatal(e)
	}
	if _, e := os.Stat(graphPath); !os.IsNotExist(e) {
		t.Fatalf("payload not absent: %v", e)
	}
	wantCode, wantGraph := exitOK, rungraph.Missing
	if runtime.GOOS == "windows" {
		marker, e := os.Stat(graphPath + ".present")
		if e != nil || !marker.Mode().IsRegular() || marker.Size() != 0 {
			t.Fatal("published graph marker was not retained", e)
		}
		wantCode, wantGraph = exitFailed, rungraph.Corrupt
	}
	before := snapshotTree(t, filepath.Dir(cfg.Path()))
	code, r, raw := runsExec(t, "-c", cfg.Path(), "--delivery")
	if code != wantCode || len(r.Loops) != 1 || r.Loops[0].Graph.Availability != wantGraph || r.Loops[0].CurrentDelivery.Latest == nil {
		t.Fatal("raw loss changed platform refusal or independent delivery", code, raw)
	}
	if snapshotTree(t, filepath.Dir(cfg.Path())) != before {
		t.Fatal("raw-loss read repaired marker or records")
	}
}

func mustRunsDeliveryConfig(t *testing.T, path string) *config.Config {
	t.Helper()
	cfg, e := config.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	return cfg
}

type runsDeliveryWriter struct {
	needle string
	failed bool
}

func (w *runsDeliveryWriter) Write(b []byte) (int, error) {
	if strings.Contains(string(b), w.needle) {
		w.failed = true
		return 0, io.ErrShortWrite
	}
	return len(b), nil
}
func TestRunsDeliveryHeldAndMissingLocks(t *testing.T) {
	for _, kind := range []string{"paused", "stopped", "disabled", "completed", "awaiting", "missing-locks"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			runsClock(t, deliveryAt)
			c, e := control.Load(cfg.Loop.StateDir)
			if e != nil {
				t.Fatal(e)
			}
			switch kind {
			case "paused":
				c.Paused = true
			case "stopped":
				c.Stop = true
			case "disabled":
				c.Enabled = false
			case "completed":
				c.Completed = true
			case "awaiting":
				c.AwaitingUser = true
			}
			if e = control.Save(cfg.Loop.StateDir, c); e != nil {
				t.Fatal(e)
			}
			deliveryTrack(t, cfg)
			runsDeliveryCapture(t, cfg, 1)
			if kind == "missing-locks" {
				for _, name := range []string{"tick.lock", "control.lock"} {
					if e = os.Remove(filepath.Join(cfg.Loop.StateDir, name)); e != nil {
						t.Fatal(e)
					}
				}
			} else {
				for _, name := range []string{lock.Tick, lock.Control, "graph"} {
					g, e := lock.AcquireNamed(cfg.Loop.StateDir, name)
					if e != nil {
						t.Fatal(e)
					}
					t.Cleanup(func() {
						if e := g.Release(); e != nil {
							t.Error(e)
						}
					})
				}
			}
			before := snapshotTree(t, filepath.Dir(cfg.Path()))
			code, r, raw := runsExec(t, "-c", cfg.Path(), "--delivery")
			if code != 0 || r.Loops[0].CurrentDelivery.Latest == nil {
				t.Fatal(code, raw)
			}
			if snapshotTree(t, filepath.Dir(cfg.Path())) != before {
				t.Fatal("runs changed held records or recreated locks")
			}
		})
	}
}

func TestRunsDeliveryOutputFailures(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	runsDeliveryCapture(t, cfg, 1)
	runsClock(t, deliveryAt)
	for _, tc := range []struct {
		needle string
		json   bool
	}{{"Current cached PR observation", false}, {"PR delivery:", false}, {"currentDelivery", true}} {
		w := &runsDeliveryWriter{needle: tc.needle}
		args := []string{"-c", cfg.Path(), "--delivery"}
		if tc.json {
			args = append(args, "--json")
		}
		if code := runsCommand(env{ctx: context.Background(), stdout: w, stderr: io.Discard}, args); code != exitFailed || !w.failed {
			t.Fatal(code, w)
		}
	}
}
