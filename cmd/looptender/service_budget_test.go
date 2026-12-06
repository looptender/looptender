//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/servicebudget"
	"github.com/looptender/looptender/internal/snapshot"
)

type budgetFixture struct {
	f                    *serviceFixture
	p                    servicePlan
	s                    servicebudget.Sample
	ops                  serviceBudgetIO
	loads, starts, stops int
	err                  bytes.Buffer
}

func newBudgetFixture(t *testing.T) *budgetFixture {
	t.Helper()
	f := newServiceFixture(t)
	f.host.platform = runtime.GOOS
	canonical, e := filepath.EvalSymlinks(f.f.cfg)
	if e != nil {
		t.Fatal(e)
	}
	f.f.cfg = canonical
	p, e := newServicePlan(f.host, f.cfg.Loop.StateDir, f.f.cfg)
	if e != nil {
		t.Fatal(e)
	}
	off := false
	f.cfg.Loop.Daemon.AdoptInstalledBuild = &off
	if e = armServiceBudget(&p, 5, 1800, f.cfg); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(p.StateDir, 0700); e != nil {
		t.Fatal(e)
	}
	if e := os.MkdirAll(filepath.Dir(p.Definition), 0700); e != nil {
		t.Fatal(e)
	}
	b := &budgetFixture{f: f, p: p, s: servicebudget.Sample{Known: true, Domain: strings.Repeat("a", 64), NS: 2000000000000}}
	writeBudgetJSON(t, filepath.Join(p.StateDir, f.host.recordName()), p)
	definition, e := serviceDefinition(p)
	if e != nil {
		t.Fatal(e)
	}
	write(t, p.Definition, string(definition), 0600)
	if e = control.Save(p.StateDir, control.File{}); e != nil {
		t.Fatal(e)
	}
	r, e := servicebudget.Seed(serviceBudgetPolicy(p), servicePlanBinding(p), b.s)
	if e != nil {
		t.Fatal(e)
	}
	if e = saveServiceBudget(p.StateDir, r); e != nil {
		t.Fatal(e)
	}
	b.ops = productionServiceBudgetIO()
	b.ops.clock = func() (servicebudget.Sample, error) { return b.s, nil }
	b.ops.load = func(string) (*config.Config, error) { b.loads++; return f.cfg, nil }
	b.ops.start = func(_ env, cfg *config.Config, _ string, l *lock.Lock) int {
		b.starts++
		if l == nil {
			t.Fatal("no owned handle")
		}
		other, e := lock.AcquireNamed(p.StateDir, lock.Daemon)
		if other != nil {
			other.Release()
		}
		if !errors.Is(e, lock.ErrHeld) {
			t.Fatal("daemon lock lost", e)
		}
		if _, e := bindDaemonOwner(p.StateDir, false); e != nil {
			t.Fatal("tick held across owner bind", e)
		}
		r, _, e := readServiceBudget(p.StateDir, p)
		if e != nil || len(r.Entries) == 0 {
			t.Fatal("startup before durable reservation", r, e)
		}
		return exitOK
	}
	b.ops.stop = func(env, *config.Config) int { b.stops++; return exitOK }
	return b
}
func writeBudgetJSON(t *testing.T, path string, v any) {
	t.Helper()
	b, e := json.Marshal(v)
	if e != nil {
		t.Fatal(e)
	}
	write(t, path, string(b), 0600)
}
func (b *budgetFixture) entry() int {
	return armedServiceEntry(env{context.Background(), &bytes.Buffer{}, &b.err}, b.f.host, b.p.Config, b.p.StateDir, servicePlanBinding(b.p), b.ops)
}
func (b *budgetFixture) record(t *testing.T) (servicebudget.Record, []byte) {
	t.Helper()
	r, raw, e := readServiceBudget(b.p.StateDir, b.p)
	if e != nil {
		t.Fatal(e)
	}
	return r, raw
}
func TestServiceBudgetEntryReservationLockAndFailures(t *testing.T) {
	b := newBudgetFixture(t)
	held, e := lock.AcquireNamed(b.p.StateDir, lock.Service)
	if e != nil {
		t.Fatal(e)
	}
	defer held.Release()
	// install still owns service.lock during activation; entry must not require it.
	for i := 0; i < 5; i++ {
		if c := b.entry(); c != exitOK {
			t.Fatal(c, b.err.String())
		}
	}
	if b.starts != 5 || b.loads != 5 {
		t.Fatal(b.starts, b.loads)
	}
	if c := b.entry(); c != exitOK || b.starts != 5 {
		t.Fatal(c, b.err.String())
	}
	r, _ := b.record(t)
	if !r.Held || len(r.Entries) != 5 {
		t.Fatal(r)
	}
	b.s.NS += 1801000000000
	b.entry()
	if b.starts != 5 {
		t.Fatal("aged held budget ran")
	}
	l, e := lock.AcquireNamed(b.p.StateDir, lock.Daemon)
	if e != nil {
		t.Fatal("entry leaked lock", e)
	}
	l.Release()
	t.Run("config_failure_spent", func(t *testing.T) {
		b := newBudgetFixture(t)
		b.ops.load = func(string) (*config.Config, error) { return nil, errors.New("fictional config failure") }
		if b.entry() != exitFailed {
			t.Fatal(b.err.String())
		}
		r, _ := b.record(t)
		if len(r.Entries) != 1 || b.starts != 0 {
			t.Fatal(r)
		}
	})
	t.Run("owner_failure_spent", func(t *testing.T) {
		b := newBudgetFixture(t)
		b.ops.start = func(e env, cfg *config.Config, _ string, _ *lock.Lock) int {
			return daemonOwned(e, cfg, b.p.Config, false, false, "service", b.p.StateDir, nil, true)
		}
		// Actual owner binding refuses before diagnostics/adopter/loop, so nil handle is never consumed.
		t.Setenv("BB_THREAD_ID", "thr_fictional_foreign")
		if e := control.Save(b.p.StateDir, control.File{Ownership: &control.Ownership{ThreadID: "thr_fictional_owner", Generation: 1}}); e != nil {
			t.Fatal(e)
		}
		if b.entry() == exitOK {
			t.Fatal("owner failure accepted")
		}
		r, _ := b.record(t)
		if len(r.Entries) != 1 {
			t.Fatal(r)
		}
	})
}
func TestServiceBudgetRefusalsBeforeConfig(t *testing.T) {
	for _, kind := range []string{"missing_plan", "legacy_plan", "duplicate_plan", "alias_plan", "null_plan", "uid", "backend", "config", "state", "scheme", "epoch", "missing_journal", "duplicate_journal", "alias_journal", "missing_field", "stage", "control", "missing_control", "definition", "duplicate_daemon", "daemon_io", "clock", "domain", "rollback"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			dir := b.p.StateDir
			plan := filepath.Join(dir, b.f.host.recordName())
			journal := filepath.Join(dir, serviceBudgetName)
			_, before := b.record(t)
			switch kind {
			case "missing_plan":
				os.Remove(plan)
			case "legacy_plan":
				p := b.p
				p.SchemaVersion = 1
				p.BudgetMax = 0
				p.BudgetWindow = 0
				p.BudgetEpoch = ""
				p.BudgetClock = ""
				writeBudgetJSON(t, plan, p)
			case "duplicate_plan":
				raw, _ := os.ReadFile(plan)
				write(t, plan, strings.Replace(string(raw), `"schemaVersion":2`, `"schemaVersion":2,"schemaVersion":2`, 1), 0600)
			case "alias_plan":
				raw, _ := os.ReadFile(plan)
				write(t, plan, strings.Replace(string(raw), `"schemaVersion"`, `"SchemaVersion"`, 1), 0600)
			case "null_plan":
				write(t, plan, `null`, 0600)
			case "uid", "backend", "config", "state", "scheme", "epoch":
				p := b.p
				switch kind {
				case "uid":
					p.UID++
				case "backend":
					p.Backend = "fictional"
				case "config":
					p.Config += ".changed"
				case "state":
					p.StateDir += ".changed"
				case "scheme":
					p.BudgetClock = "fictional"
				case "epoch":
					p.BudgetEpoch = strings.Repeat("f", 64)
				}
				writeBudgetJSON(t, plan, p)
			case "missing_journal":
				os.Remove(journal)
			case "duplicate_journal":
				write(t, journal, strings.Replace(string(before), `"held":false`, `"held":false,"held":true`, 1), 0600)
			case "alias_journal":
				write(t, journal, strings.Replace(string(before), `"held"`, `"Held"`, 1), 0600)
			case "missing_field":
				var row map[string]any
				json.Unmarshal(before, &row)
				delete(row, "held")
				writeBudgetJSON(t, journal, row)
			case "stage":
				write(t, filepath.Join(dir, serviceBudgetStage), "fictional-interruption", 0600)
			case "control":
				write(t, filepath.Join(dir, control.FileName), `{"stop":false,"stop":true}`, 0600)
			case "missing_control":
				os.Remove(filepath.Join(dir, control.FileName))
			case "definition":
				os.Remove(b.p.Definition)
			case "duplicate_daemon":
				l, e := lock.AcquireNamed(dir, lock.Daemon)
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
			case "daemon_io":
				if e := os.Mkdir(filepath.Join(dir, "daemon.lock"), 0700); e != nil {
					t.Fatal(e)
				}
			case "clock":
				b.ops.clock = func() (servicebudget.Sample, error) { return b.s, errors.New("fictional error") }
			case "domain":
				b.s.Domain = strings.Repeat("b", 64)
			case "rollback":
				b.s.NS--
			}
			expected, _ := os.ReadFile(journal)
			if b.entry() != exitOK || b.loads != 0 || b.starts != 0 || b.stops != 0 {
				t.Fatalf("refusal fell through %d/%d/%d %s", b.loads, b.starts, b.stops, b.err.String())
			}
			after, _ := os.ReadFile(journal)
			if !bytes.Equal(expected, after) {
				t.Fatal("refusal altered journal")
			}
		})
	}
}
func TestServiceBudgetPublicationOutcomes(t *testing.T) {
	for _, kind := range []string{"reservation_before", "reservation_committed", "latch_before", "latch_committed", "stage"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			if strings.HasPrefix(kind, "latch") {
				for i := 0; i < 5; i++ {
					b.entry()
				}
			}
			old, raw := b.record(t)
			starts := b.starts
			b.ops.save = func(dir string, r servicebudget.Record) error {
				if strings.HasSuffix(kind, "committed") {
					if e := saveServiceBudget(dir, r); e != nil {
						t.Fatal(e)
					}
				}
				if kind == "stage" {
					write(t, filepath.Join(dir, serviceBudgetStage), "unknown", 0600)
				}
				return errors.New("fictional publication failure")
			}
			if b.entry() != exitOK || b.starts != starts {
				t.Fatal("failed publication started")
			}
			b.ops.save = saveServiceBudget
			b.s.NS += 1801000000000
			if kind == "stage" {
				b.entry()
				if b.starts != starts {
					t.Fatal("stage ignored")
				}
				return
			}
			now, after := b.record(t)
			if strings.HasSuffix(kind, "before") && !bytes.Equal(raw, after) {
				t.Fatal("failed before changed bytes")
			}
			if strings.HasSuffix(kind, "committed") && now.Generation != old.Generation+1 {
				t.Fatal("lost committed reservation", now)
			}
			b.entry()
			if kind == "latch_committed" {
				if b.starts != starts {
					t.Fatal("committed latch expired")
				}
			} else if b.starts != starts+1 {
				t.Fatal("invented failed-publication freeze", b.err.String())
			}
		})
	}
	t.Run("real_short_write", func(t *testing.T) {
		b := newBudgetFixture(t)
		_, raw := b.record(t)
		snapshot.InjectWriteFaults(func(path string) (int, error) {
			if strings.HasSuffix(path, serviceBudgetStage) {
				return 3, errors.New("fictional shortwrite")
			}
			return 0, nil
		})
		defer snapshot.InjectWriteFaults(nil)
		if b.entry() != exitOK || b.starts != 0 {
			t.Fatal("shortwrite ran")
		}
		_, after := b.record(t)
		if !bytes.Equal(raw, after) || !budgetStageAbsent(b.p.StateDir) {
			t.Fatal("known prepublication cleanup failed")
		}
	})
}
func TestServiceBudgetStopAndAdoption(t *testing.T) {
	for _, authorized := range []bool{true, false} {
		t.Run(map[bool]string{true: "authorized", false: "unauthorized"}[authorized], func(t *testing.T) {
			b := newBudgetFixture(t)
			r, _ := b.record(t)
			r.Held = true
			saveServiceBudget(b.p.StateDir, r)
			_, before := b.record(t)
			c := control.File{Stop: true}
			if !authorized {
				t.Setenv("BB_THREAD_ID", "thr_fictional_other")
				c.Ownership = &control.Ownership{ThreadID: "thr_fictional_owner", Generation: 1}
			}
			control.Save(b.p.StateDir, c)
			b.entry()
			_, after := b.record(t)
			if b.starts != 0 || !bytes.Equal(before, after) || authorized && b.stops != 1 || !authorized && b.stops != 0 {
				t.Fatal("stop priority/authority changed", b.starts, b.stops, b.err.String())
			}
		})
	}
	b := newBudgetFixture(t)
	a := daemonBuildAdopter(b.f.cfg, b.p.Config, "service", b.p.StateDir, nil, false, true)
	for _, setting := range []*bool{nil, new(bool), func() *bool { v := true; return &v }()} {
		b.f.cfg.Loop.Daemon.AdoptInstalledBuild = setting
		a.atSafePoint(context.Background(), b.f.cfg, nil)
		if a.followMode(b.f.cfg) != "unavailable: service restart budget armed" {
			t.Fatal(a.followMode(b.f.cfg))
		}
	}
	if a.loop != "" {
		t.Fatal("armed adoption inspected candidate")
	}
	for _, setting := range []*bool{nil, func() *bool { v := true; return &v }()} {
		b.f.cfg.Loop.Daemon.AdoptInstalledBuild = setting
		p := b.p
		if armServiceBudget(&p, 5, 1800, b.f.cfg) == nil {
			t.Fatal("arming permitted adoption")
		}
	}
}
func TestServiceBudgetLegacyAndRetainedHistory(t *testing.T) {
	b := newBudgetFixture(t)
	if !legacyBudgetEvidence(b.f.host, b.p.StateDir) {
		t.Fatal("armed legacy fallback")
	}
	definition, e := serviceDefinition(b.p)
	if e != nil {
		t.Fatal(e)
	}
	_, before := b.record(t)
	if e = removeServiceFiles(b.f.host, b.p.StateDir, b.p, definition); e != nil {
		t.Fatal(e)
	}
	after, e := os.ReadFile(filepath.Join(b.p.StateDir, serviceBudgetName))
	if e != nil || !bytes.Equal(before, after) || !legacyBudgetEvidence(b.f.host, b.p.StateDir) {
		t.Fatal("remove discarded history")
	}
	if code, _, _ := b.f.call(t, "install"); code == exitOK {
		t.Fatal("reinstall reseeded")
	}
}
func TestServiceBudgetResetLockAndIdentity(t *testing.T) {
	for _, kind := range []string{"positive", "digest", "live", "tick", "service", "supervised", "owner", "config", "control", "state", "transfer"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			// Reset uses production config reader and native clock only, no service manager.
			r, _ := b.record(t)
			r.Held = true
			saveServiceBudget(b.p.StateDir, r)
			_, before := b.record(t)
			c := control.File{Enabled: true, Paused: true, Stop: true, AwaitingUser: true}
			if kind == "transfer" {
				c.SupersededBy = "thr_example_successor"
			}
			if kind == "owner" {
				c.Ownership = &control.Ownership{ThreadID: "thr_fictional_owner", Generation: 1}
				t.Setenv("BB_THREAD_ID", "thr_fictional_other")
			}
			control.Save(b.p.StateDir, c)
			controlBytes, _ := os.ReadFile(filepath.Join(b.p.StateDir, control.FileName))
			expect := budgetDigest(before)
			switch kind {
			case "digest":
				expect = strings.Repeat("f", 64)
			case "live", "tick", "service":
				name := map[string]string{"live": lock.Daemon, "tick": lock.Tick, "service": lock.Service}[kind]
				l, e := lock.AcquireNamed(b.p.StateDir, name)
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
			case "supervised":
				t.Setenv(control.SupervisedLoopVar, b.p.StateDir)
			case "config":
				write(t, b.p.Config, "invalid:", 0600)
			case "control":
				write(t, filepath.Join(b.p.StateDir, control.FileName), "null", 0600)
				controlBytes = []byte("null")
			case "state":
				write(t, filepath.Join(b.p.StateDir, "state.json"), "null", 0600)
			}
			var out, errs bytes.Buffer
			code := serviceBudgetCommand(env{context.Background(), &out, &errs}, []string{"reset", "-c", b.p.Config, "--expect", expect}, b.f.host)
			after, _ := os.ReadFile(filepath.Join(b.p.StateDir, serviceBudgetName))
			cb, _ := os.ReadFile(filepath.Join(b.p.StateDir, control.FileName))
			if !bytes.Equal(controlBytes, cb) {
				t.Fatal("reset changed controls")
			}
			if kind == "positive" {
				if code != exitOK {
					t.Fatal(code, errs.String())
				}
				next, _, e := readServiceBudget(b.p.StateDir, b.p)
				if e != nil || next.Held || next.Generation != r.Generation+1 || len(next.Entries) != 0 {
					t.Fatal(next, e)
				}
			} else if code == exitOK || !bytes.Equal(before, after) {
				t.Fatal("refused reset changed budget", code, errs.String())
			}
			if b.starts != 0 {
				t.Fatal("reset started")
			}
		})
	}
}

func TestServiceBudgetRealPublicationFailures(t *testing.T) {
	for _, kind := range []string{"sync", "close", "rename", "dirsync", "readback", "foreign_stage"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			r, before := b.record(t)
			next, _, e := servicebudget.Enter(serviceBudgetPolicy(b.p), r, servicePlanBinding(b.p), b.s)
			if e != nil {
				t.Fatal(e)
			}
			raw, _ := json.Marshal(next)
			io := budgetFiles()
			failure := errors.New("fictional bounded IO failure")
			switch kind {
			case "sync":
				io.syncFile = func(*os.File) error { return failure }
			case "close":
				io.closeFile = func(f *os.File) error {
					if e := f.Close(); e != nil {
						t.Fatal(e)
					}
					return failure
				}
			case "rename":
				io.rename = func(string, string) error { return failure }
			case "dirsync":
				io.syncDir = func(string) error { return failure }
			case "readback":
				reads := 0
				io.read = func(path string) ([]byte, bool, error) {
					reads++
					if reads == 2 {
						return nil, false, failure
					}
					return readServiceFile(path)
				}
			case "foreign_stage":
				io.write = func(f *os.File, _ []byte) error {
					if e := os.Remove(f.Name()); e != nil {
						t.Fatal(e)
					}
					write(t, f.Name(), "fictional-foreign-stage", 0600)
					return failure
				}
			}
			if publishBudgetFile(b.p.StateDir, raw, io) == nil {
				t.Fatal("uncertain publication accepted")
			}
			after, e := os.ReadFile(filepath.Join(b.p.StateDir, serviceBudgetName))
			if e != nil {
				t.Fatal(e)
			}
			if kind == "dirsync" || kind == "readback" {
				if !bytes.Equal(raw, after) {
					t.Fatal("lost committed target")
				}
				if !budgetStageAbsent(b.p.StateDir) {
					t.Fatal("invented stage")
				}
			} else if !bytes.Equal(before, after) {
				t.Fatal("prepublication changed target")
			}
			if kind == "foreign_stage" {
				stage, _ := os.ReadFile(filepath.Join(b.p.StateDir, serviceBudgetStage))
				if string(stage) != "fictional-foreign-stage" {
					t.Fatal("foreign stage discarded")
				}
			}
			if kind == "rename" || kind == "foreign_stage" {
				b.entry()
				if b.starts != 0 {
					t.Fatal("unknown stage ignored")
				}
			} else {
				if b.entry() != exitOK || b.starts != 1 {
					t.Fatal("valid stage-free reconciliation blocked", b.err.String())
				}
			}
		})
	}
}
func TestServiceBudgetActualStopOnly(t *testing.T) {
	b := newBudgetFixture(t)
	b.f.cfg.Loop.Report = nil
	r, _ := b.record(t)
	r.Held = true
	saveServiceBudget(b.p.StateDir, r)
	_, before := b.record(t)
	control.Save(b.p.StateDir, control.File{Enabled: true, Stop: true})
	write(t, filepath.Join(b.f.f.bbDir, "thr_primary.show"), `{"thread":{"status":"active"}}`, 0600)
	b.ops.stop = productionServiceBudgetIO().stop
	if c := b.entry(); c != exitOK {
		t.Fatal(c, b.err.String())
	}
	_, after := b.record(t)
	if !bytes.Equal(before, after) || b.starts != 0 {
		t.Fatal("stop changed budget or woke")
	}
	calls, _ := os.ReadFile(filepath.Join(b.f.f.bbDir, "calls"))
	if strings.Contains(string(calls), "thread tell") || strings.Contains(string(calls), "thread retry") {
		t.Fatal("stop sent work", string(calls))
	}
	if !strings.Contains(string(calls), "thread stop") {
		t.Fatal("stop-only did not reach stand-in", string(calls))
	}
}
func TestServiceBudgetMigrationPreservesHistory(t *testing.T) {
	h := newMigrateHome(t)
	payload := []byte(`{"fictional":"retained-budget"}`)
	stage := []byte("fictional unresolved stage")
	for n, b := range map[string][]byte{serviceBudgetName: payload, serviceBudgetStage: stage} {
		if e := os.WriteFile(filepath.Join(h.inside.StateDir, n), b, 0600); e != nil {
			t.Fatal(e)
		}
	}
	held, e := lock.AcquireNamed(h.inside.StateDir, lock.Daemon)
	if e != nil {
		t.Fatal(e)
	}
	for _, args := range [][]string{nil, {"--apply"}} {
		code, out, _ := migrateRun(t, args...)
		if code != exitFailed || out.Outcome != "refused" {
			t.Fatal("busy migration accepted", code, out)
		}
	}
	held.Release()
	code, out, _ := migrateRun(t, "--apply")
	if code != exitOK || out.Outcome != "done" {
		t.Fatal(code, out)
	}
	relative, e := filepath.Rel(filepath.Join(h.state, "keepgoing"), h.inside.StateDir)
	if e != nil {
		t.Fatal(e)
	}
	for n, want := range map[string][]byte{serviceBudgetName: payload, serviceBudgetStage: stage} {
		got, e := os.ReadFile(filepath.Join(h.state, "looptender", relative, n))
		if e != nil || !bytes.Equal(got, want) {
			t.Fatal("migration lost budget", n, e)
		}
	}
}
func TestServiceBudgetInstallAndDefinitions(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{true: "init_failure", false: "prepared_before_activation"}[fail], func(t *testing.T) {
			if runtime.GOOS != "darwin" {
				t.Skip("native launchd fixture and clock binding; Linux renderer tested separately")
			}
			f := newServiceFixture(t)
			raw, e := os.ReadFile(f.f.cfg)
			if e != nil {
				t.Fatal(e)
			}
			raw = bytes.Replace(raw, []byte("daemon: {interval:"), []byte("daemon: {adopt_installed_build: false, interval:"), 1)
			write(t, f.f.cfg, string(raw), 0600)
			if code, _, _ := f.call(t, "install", "--max-starts", "5", "--start-window", "30m"); code == exitOK || len(f.manager.calls) != 0 {
				t.Fatal("missing control activated service", code)
			}
			if _, e := os.Lstat(filepath.Join(f.cfg.Loop.StateDir, f.host.recordName())); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("missing control prepared armed plan", e)
			}
			if e := control.Save(f.cfg.Loop.StateDir, control.File{}); e != nil {
				t.Fatal(e)
			}
			activated := false
			f.manager.before = func(args []string) {
				if args[0] == "enable" || args[0] == "bootstrap" {
					activated = true
					p := f.plan(t)
					if p.SchemaVersion != 2 {
						t.Fatal(p)
					}
					if _, _, e := readServiceBudget(p.StateDir, p); e != nil {
						t.Fatal("activated before known journal", e)
					}
				}
			}
			if fail {
				snapshot.InjectWriteFaults(func(path string) (int, error) {
					if strings.HasSuffix(path, serviceBudgetStage) {
						return 2, errors.New("fictional interrupted initialization")
					}
					return 0, nil
				})
				defer snapshot.InjectWriteFaults(nil)
			}
			code, out, errout := f.call(t, "install", "--max-starts", "5", "--start-window", "30m")
			if fail {
				if code == exitOK || activated {
					t.Fatal(code, out, errout)
				}
				p := f.plan(t)
				if p.SchemaVersion != 2 || !legacyBudgetEvidence(f.host, p.StateDir) {
					t.Fatal("lost arming witness")
				}
				return
			}
			if code != exitOK || !activated {
				t.Fatal(code, out, errout)
			}
			p := f.plan(t)
			if p.BudgetMax != 5 || p.BudgetWindow != 1800 {
				t.Fatal(p)
			}
		})
	}
	b := newBudgetFixture(t)
	for _, platform := range []string{"darwin", "linux"} {
		h := b.f.host
		h.platform = platform
		p, e := newServicePlan(h, b.p.StateDir, filepath.Join(b.f.f.dir, "fictional space é漢%$.yaml"))
		if e != nil {
			t.Fatal(e)
		}
		legacy, e := serviceDefinition(p)
		if e != nil {
			t.Fatal(e)
		}
		if bytes.Contains(legacy, []byte("budget-binding")) {
			t.Fatal("legacy renderer armed")
		}
		p.SchemaVersion = 2
		p.BudgetMax = 5
		p.BudgetWindow = 1800
		p.BudgetEpoch = strings.Repeat("a", 64)
		p.BudgetClock = serviceBudgetClock(platform)
		armed, e := serviceDefinition(p)
		if e != nil {
			t.Fatal(e)
		}
		if !bytes.Contains(armed, []byte(servicePlanBinding(p))) || !bytes.Contains(armed, []byte("--budget-binding")) {
			t.Fatal("missing armed identity")
		}
		var got servicePlan
		raw, _ := json.Marshal(p)
		if servicebudget.DecodeStrict(raw, &got, false) != nil || got != p {
			t.Fatal("semantic value equality lost")
		}
	}
}

func TestServiceBudgetCancellationBeforePublication(t *testing.T) {
	b := newBudgetFixture(t)
	_, before := b.record(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	b.ops.clock = func() (servicebudget.Sample, error) { cancel(); return b.s, nil }
	var out bytes.Buffer
	if code := armedServiceEntry(env{ctx, &out, &b.err}, b.f.host, b.p.Config, b.p.StateDir, servicePlanBinding(b.p), b.ops); code != exitOK {
		t.Fatal(code)
	}
	_, after := b.record(t)
	if !bytes.Equal(before, after) || b.loads != 0 || b.starts != 0 {
		t.Fatal("cancellation reserved or started work")
	}
	l, e := lock.AcquireNamed(b.p.StateDir, lock.Daemon)
	if e != nil {
		t.Fatal("cancellation leaked lock", e)
	}
	l.Release()
}

func TestServiceBudgetActualConfigFailureAndTransfer(t *testing.T) {
	for _, kind := range []string{"config", "transfer"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			if kind == "config" {
				b.ops.load = config.Load
				write(t, b.p.Config, "invalid: [", 0600)
			} else {
				control.Save(b.p.StateDir, control.File{SupersededBy: "thr_example_successor"})
			}
			if b.entry() == exitOK || b.starts != 0 {
				t.Fatal("failed startup was admitted", b.err.String())
			}
			if r := loadStartRefusal(b.p.StateDir); r != nil && r.ServiceStopped {
				t.Fatal("an armed service was recorded as stopped", r)
			}
			r, _ := b.record(t)
			if len(r.Entries) != 1 {
				t.Fatal("failure before charge", r)
			}
		})
	}
}
func TestServiceBudgetDiscriminatorRouting(t *testing.T) {
	b := newBudgetFixture(t)
	write(t, b.p.Config, "invalid: [", 0600)
	for _, extra := range [][]string{nil, {"--budget-binding", ""}, {"--budget-binding", servicePlanBinding(b.p)}} {
		var out, errs bytes.Buffer
		args := append([]string{"-c", b.p.Config, "--state-dir", b.p.StateDir}, extra...)
		if c := serviceDaemon(env{context.Background(), &out, &errs}, args); c != exitOK || !strings.Contains(errs.String(), "service budget:") {
			t.Fatal("armed evidence reached config/legacy path", c, errs.String())
		}
	}
}
func TestServiceBudgetArmedArgvRoundTrip(t *testing.T) {
	b := newBudgetFixture(t)
	for _, platform := range []string{"darwin", "linux"} {
		h := b.f.host
		h.platform = platform
		p, e := newServicePlan(h, b.p.StateDir, filepath.Join(b.f.f.dir, `fictional é漢 %$ \" config.yaml`))
		if e != nil {
			t.Fatal(e)
		}
		p.SchemaVersion = 2
		p.BudgetClock = serviceBudgetClock(platform)
		p.BudgetMax = 5
		p.BudgetWindow = 1800
		p.BudgetEpoch = strings.Repeat("a", 64)
		raw, e := serviceDefinition(p)
		if e != nil {
			t.Fatal(e)
		}
		var args []string
		if platform == "darwin" {
			d := xml.NewDecoder(bytes.NewReader(raw))
			var found []string
			for {
				tok, e := d.Token()
				if e == io.EOF {
					break
				}
				if e != nil {
					t.Fatal(e)
				}
				if el, ok := tok.(xml.StartElement); ok && el.Name.Local == "string" {
					var s string
					if e = d.DecodeElement(&s, &el); e != nil {
						t.Fatal(e)
					}
					found = append(found, s)
				}
			}
			args = found[1:9]
		} else {
			var line string
			for _, l := range strings.Split(string(raw), "\n") {
				if strings.HasPrefix(l, "ExecStart=") {
					line = strings.TrimPrefix(l, "ExecStart=")
				}
			}
			tokens := regexp.MustCompile(`"(?:[^"\\]|\\.)*"`).FindAllString(line, -1)
			for _, v := range tokens {
				s, e := strconv.Unquote(v)
				if e != nil {
					t.Fatal(e)
				}
				args = append(args, strings.ReplaceAll(s, "%%", "%"))
			}
			if len(args) > 0 {
				args[0] = strings.TrimPrefix(args[0], ":")
			}
		}
		want := []string{p.Executable, "__service-daemon", "-c", p.Config, "--state-dir", p.StateDir, "--budget-binding", servicePlanBinding(p)}
		if !reflect.DeepEqual(args, want) {
			t.Fatalf("%s round trip %#v != %#v", platform, args, want)
		}
	}
}

func TestServiceBudgetUnsafeAndOversizeFiles(t *testing.T) {
	for _, kind := range []string{"plan_symlink", "journal_symlink", "plan_oversize", "journal_oversize"} {
		t.Run(kind, func(t *testing.T) {
			b := newBudgetFixture(t)
			path := filepath.Join(b.p.StateDir, b.f.host.recordName())
			if strings.HasPrefix(kind, "journal") {
				path = filepath.Join(b.p.StateDir, serviceBudgetName)
			}
			if strings.HasSuffix(kind, "symlink") {
				if e := os.Rename(path, path+".fictional-owned"); e != nil {
					t.Fatal(e)
				}
				if e := os.Symlink(path+".fictional-owned", path); e != nil {
					t.Fatal(e)
				}
			} else {
				write(t, path, strings.Repeat(" ", 65537), 0600)
			}
			if b.entry() != exitOK || b.loads != 0 || b.starts != 0 {
				t.Fatal("unsafe evidence admitted", b.err.String())
			}
		})
	}
}
func TestServiceBudgetOwnedContinuation(t *testing.T) {
	b := newBudgetFixture(t)
	production := productionServiceBudgetIO().start
	b.ops.start = func(e env, cfg *config.Config, path string, l *lock.Lock) int {
		ctx, cancel := context.WithCancel(e.ctx)
		cancel()
		e.ctx = ctx
		return production(e, cfg, path, l)
	}
	if c := b.entry(); c != exitOK {
		t.Fatal(c, b.err.String())
	}
	r, _ := b.record(t)
	if len(r.Entries) != 1 {
		t.Fatal("lost startup admission", r)
	}
	events, e := os.ReadFile(filepath.Join(b.p.StateDir, "runs.jsonl"))
	if e != nil || !bytes.Contains(events, []byte(`"reason":"started"`)) || !bytes.Contains(events, []byte(`"reason":"stopped"`)) {
		t.Fatal("owned continuation did not start/settle", e, string(events))
	}
	calls, _ := os.ReadFile(filepath.Join(b.f.f.bbDir, "calls"))
	if len(calls) != 0 {
		t.Fatal("cancelled fixture reached provider", string(calls))
	}
	l, e := lock.AcquireNamed(b.p.StateDir, lock.Daemon)
	if e != nil {
		t.Fatal("settled daemon lock leaked", e)
	}
	l.Release()
}

func TestServiceBudgetInheritedContinuationRefuses(t *testing.T) {
	for _, form := range []string{"earlier", "current"} {
		for _, kind := range []string{"journal", "stage", "plan"} {
			t.Run(form+"_"+kind, func(t *testing.T) {
				w := newReturnWorld(t)
				w.p.ConfigArg = form == "current"
				if form == "current" {
					w.p.Loop = "fictional-loop"
				}
				name := serviceBudgetName
				if kind == "stage" {
					name = serviceBudgetStage
				}
				if kind == "plan" {
					name = localServiceHost().recordName()
				}
				path := filepath.Join(w.f.state, name)
				write(t, path, "fictional retained armed evidence", 0600)
				write(t, w.p.Config, "invalid: [", 0600) // omission reaches bounded existing back(), never supervision
				before, _ := os.ReadFile(path)
				code, execs, payloads := handedOver(t, w.p)
				after, _ := os.ReadFile(path)
				if code != exitFailed || len(execs) != 0 || len(payloads) != 0 || !bytes.Equal(before, after) {
					t.Fatal("inherited service bypass or return attempted", code, len(execs), len(payloads))
				}
			})
		}
	}
}
func TestServiceBudgetManualDaemonNotGoverned(t *testing.T) {
	b := newBudgetFixture(t)
	_, before := b.record(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out, errs bytes.Buffer
	if c := daemon(env{ctx, &out, &errs}, b.f.cfg, b.p.Config, false); c != exitOK {
		t.Fatal(c, errs.String())
	}
	_, after := b.record(t)
	if !bytes.Equal(before, after) {
		t.Fatal("manual daemon charged service budget")
	}
	events, e := os.ReadFile(filepath.Join(b.p.StateDir, "runs.jsonl"))
	if e != nil || !bytes.Contains(events, []byte(`"reason":"started"`)) {
		t.Fatal("manual daemon was governed", e, string(events))
	}
	calls, _ := os.ReadFile(filepath.Join(b.f.f.bbDir, "calls"))
	if len(calls) != 0 {
		t.Fatal("cancelled manual fixture reached provider", string(calls))
	}
}

func TestServiceBudgetNullEntryJournalRefuses(t *testing.T) {
	for _, tc := range []struct{ name, entries string }{{"only_null", `[null]`}, {"first_null", `[null,1]`}, {"last_null", `[0,null]`}, {"middle_null", `[0,null,1]`}} {
		t.Run(tc.name, func(t *testing.T) {
			entries := tc.entries
			b := newBudgetFixture(t)
			_, raw := b.record(t)
			raw = bytes.Replace(raw, []byte(`"entries":[]`), []byte(`"entries":`+entries), 1)
			path := filepath.Join(b.p.StateDir, serviceBudgetName)
			write(t, path, string(raw), 0600)
			clocks, saves := 0, 0
			b.ops.clock = func() (servicebudget.Sample, error) { clocks++; return b.s, nil }
			b.ops.save = func(string, servicebudget.Record) error { saves++; return nil }
			if code := b.entry(); code != exitOK || b.loads != 0 || b.starts != 0 || b.stops != 0 || clocks != 0 || saves != 0 {
				t.Fatal("corrupt journal reached ordinary work", code, b.loads, b.starts, clocks, saves, b.err.String())
			}
			after, err := os.ReadFile(path)
			if err != nil || !bytes.Equal(raw, after) || !budgetStageAbsent(b.p.StateDir) {
				t.Fatal("corrupt journal bytes/state changed", err)
			}
		})
	}
}

func TestServiceBudgetPlanOnlyRemovalRetainsArming(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd fake-manager install/remove composition; native Linux remains separate")
	}
	for _, cut := range []string{"clock", "short_write"} {
		t.Run(cut, func(t *testing.T) {
			f := newServiceFixture(t)
			raw, err := os.ReadFile(f.f.cfg)
			if err != nil {
				t.Fatal(err)
			}
			write(t, f.f.cfg, strings.Replace(string(raw), "daemon: {interval:", "daemon: {adopt_installed_build: false, interval:", 1), 0600)
			if err := control.Save(f.cfg.Loop.StateDir, control.File{}); err != nil {
				t.Fatal(err)
			}
			if cut == "clock" {
				// Exact production setup cut: persisted schema2 plan, then the
				// seeding routine's clock fails before any journal/stage write.
				cfg, err := config.Load(f.f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				path, err := filepath.EvalSymlinks(f.f.cfg)
				if err != nil {
					t.Fatal(err)
				}
				p, err := newServicePlan(f.host, f.cfg.Loop.StateDir, path)
				if err != nil {
					t.Fatal(err)
				}
				if err = armServiceBudget(&p, 5, 1800, cfg); err != nil {
					t.Fatal(err)
				}
				var held []*lock.Lock
				for _, name := range []string{lock.Service, lock.Daemon, lock.Tick} {
					l, err := lock.AcquireNamed(p.StateDir, name)
					if err != nil {
						t.Fatal(err)
					}
					held = append(held, l)
				}
				encoded, _ := json.MarshalIndent(p, "", "  ")
				if err = writeServiceFile(filepath.Join(p.StateDir, f.host.recordName()), encoded); err != nil {
					t.Fatal(err)
				}
				clockCalls := 0
				err = seedServiceBudgetWithClock(p.StateDir, p, func() (servicebudget.Sample, error) {
					clockCalls++
					return servicebudget.Sample{}, errors.New("fictional clock failure")
				})
				for i := len(held) - 1; i >= 0; i-- {
					if e := held[i].Release(); e != nil {
						t.Fatal(e)
					}
				}
				if err == nil || clockCalls != 1 {
					t.Fatal("clock cut failed", clockCalls, err)
				}
			} else {
				snapshot.InjectWriteFaults(func(path string) (int, error) {
					if strings.HasSuffix(path, serviceBudgetStage) {
						return 2, errors.New("fictional short write")
					}
					return 0, nil
				})
				code, _, _ := f.call(t, "install", "--max-starts", "5", "--start-window", "30m")
				snapshot.InjectWriteFaults(nil)
				if code == exitOK {
					t.Fatal("short write admitted setup")
				}
			}
			p := f.plan(t)
			planPath := filepath.Join(p.StateDir, f.host.recordName())
			before, err := os.ReadFile(planPath)
			if err != nil {
				t.Fatal(err)
			}
			controls, _ := os.ReadFile(filepath.Join(p.StateDir, control.FileName))
			if p.SchemaVersion != 2 || !budgetArtifactsAbsent(p.StateDir) {
				t.Fatal("not a sole-plan cut", p)
			}
			code, _, errs := f.call(t, "remove")
			if code == exitOK || !strings.Contains(errs, "sole service record retained") {
				t.Fatal("removal erased final arming witness", code, errs)
			}
			for _, flags := range [][]string{nil, {"--max-starts", "5", "--start-window", "30m"}} {
				if code, _, _ := f.call(t, "install", flags...); code == exitOK {
					t.Fatal("reinstall bypassed incomplete arming", flags)
				}
			}
			ctx, cancel := context.WithCancel(context.Background())
			cancel()
			var out, entryErr bytes.Buffer
			if code := serviceDaemon(env{ctx, &out, &entryErr}, []string{"-c", p.Config, "--state-dir", p.StateDir}); code != exitOK || !strings.Contains(entryErr.String(), "armed evidence") {
				t.Fatal("legacy entry lost armed fence", code, entryErr.String())
			}
			after, err := os.ReadFile(planPath)
			afterControls, _ := os.ReadFile(filepath.Join(p.StateDir, control.FileName))
			if err != nil || !bytes.Equal(before, after) || !bytes.Equal(controls, afterControls) || !budgetArtifactsAbsent(p.StateDir) {
				t.Fatal("remove/reinstall changed evidence", err)
			}
			if _, err = os.Lstat(p.Definition); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("definition unexpectedly present", err)
			}
			for _, args := range f.manager.calls {
				if len(args) > 0 && (args[0] == "enable" || args[0] == "bootstrap") {
					t.Fatal("failed setup/reinstall activated", args)
				}
			}
			calls, _ := os.ReadFile(filepath.Join(f.f.bbDir, "calls"))
			if len(calls) != 0 {
				t.Fatal("ordinary provider work", string(calls))
			}
			if _, err = os.Lstat(filepath.Join(p.StateDir, "runs.jsonl")); !errors.Is(err, os.ErrNotExist) {
				t.Fatal("ordinary daemon started", err)
			}
		})
	}
}

func TestServiceBudgetSeededSupportedRemovalRetainsJournal(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("launchd fake-manager supported removal")
	}
	b := newBudgetFixture(t)
	_, before := b.record(t)
	if code, _, errs := b.f.call(t, "remove"); code != exitOK {
		t.Fatal(code, errs)
	}
	if _, err := os.Lstat(filepath.Join(b.p.StateDir, b.f.host.recordName())); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("seeded removal retained unnecessary plan", err)
	}
	after, err := os.ReadFile(filepath.Join(b.p.StateDir, serviceBudgetName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("seeded removal changed journal", err)
	}
	if code, _, _ := b.f.call(t, "install"); code == exitOK {
		t.Fatal("seeded history allowed legacy reinstall")
	}
}
