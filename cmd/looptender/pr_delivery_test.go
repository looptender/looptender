package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/prready"
	"github.com/looptender/looptender/internal/snapshot"
)

var deliveryAt = time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)

func deliveryFixture(t *testing.T) *config.Config {
	t.Helper()
	path, _ := sessionResetFixture(t, nil)
	cfg, e := config.Load(path)
	if e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"tick.lock", "control.lock"} {
		if e = os.WriteFile(filepath.Join(cfg.Loop.StateDir, name), nil, 0600); e != nil {
			t.Fatal(e)
		}
	}
	return cfg
}
func deliveryEnv() env       { return env{ctx: context.Background(), stdout: io.Discard, stderr: io.Discard} }
func deliveryNow() time.Time { return deliveryAt }
func deliveryQuery(t *testing.T, calls *int) prready.Query {
	t.Helper()
	return func(_ context.Context, args ...string) ([]byte, error) {
		*calls++
		name := "pr"
		joined := strings.Join(args, " ")
		switch {
		case strings.Contains(joined, "rules/branches/"):
			name = "rules"
		case strings.Contains(joined, "/commits/"):
			prefix := "head"
			if strings.Contains(joined, strings.Repeat("c", 40)) {
				prefix = "merge"
			}
			suffix := "statuses"
			if strings.Contains(joined, "check-runs") {
				suffix = "checks"
			}
			name = prefix + "-" + suffix
		}
		b, e := os.ReadFile(filepath.Join("..", "..", "internal", "prready", "testdata", "delivery", name+".json"))
		if e != nil {
			t.Fatal(e)
		}
		return b, nil
	}
}
func deliveryTrack(t *testing.T, cfg *config.Config) {
	t.Helper()
	if _, e := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 0, nil, deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
}
func deliveryLoad(t *testing.T, cfg *config.Config) prready.DeliveryRecord {
	t.Helper()
	b, e := os.ReadFile(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile))
	if e != nil {
		t.Fatal(e)
	}
	r, e := prready.DecodeDeliveryRecord(b)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func TestPRDeliveryConnectedCommandsAndCachedStatus(t *testing.T) {
	cfg := deliveryFixture(t)
	before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
	deliveryTrack(t, cfg)
	calls := 0
	v, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps())
	if e != nil || calls != 6 || v.Latest == nil || v.Latest.HeadChecks.Results["failure"] != 1 {
		t.Fatalf("%+v %v calls=%d", v, e, calls)
	}
	r := deliveryLoad(t, cfg)
	if r.Settled == nil || r.Pending != nil || r.Settled.Stamp.CallerKind != "manual" {
		t.Fatal(r)
	}
	v = readDeliveryStatus(cfg, deliveryAt)
	if v == nil || v.Latest == nil {
		t.Fatal(v)
	}
	b, _ := json.Marshal(v)
	for _, s := range []string{cfg.SourcesDigest(), r.Settled.Stamp.AddressDigest, "sourcesDigest", "ownerThread", "caller\""} {
		if bytes.Contains(b, []byte(s)) {
			t.Fatalf("private stamp exposed %s", s)
		}
	}
	after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, control.FileName))
	if !bytes.Equal(before, after) {
		t.Fatal("control changed")
	}
	if calls != 6 {
		t.Fatal("status queried")
	}
	v = readDeliveryStatus(cfg, deliveryAt.Add(5*time.Minute+1))
	if v.Latest != nil || v.Historical == nil || v.Freshness != "stale" {
		t.Fatal(v)
	}
	if _, e = deliveryMutate(deliveryEnv(), cfg, "clear", "", 0, 1, nil, deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	r = deliveryLoad(t, cfg)
	if !r.Cleared || r.Revision != 2 || r.Settled != nil || r.Historical != nil {
		t.Fatal(r)
	}
	if _, e = deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 2, nil, deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	if deliveryLoad(t, cfg).Revision != 3 {
		t.Fatal("same key not revisioned")
	}
}
func TestPRDeliveryMissingPrerequisitesDoNotCreate(t *testing.T) {
	for _, leaf := range []string{"tick.lock", "control.lock", control.FileName, "DIRECTORY"} {
		t.Run(leaf, func(t *testing.T) {
			cfg := deliveryFixture(t)
			if leaf == "DIRECTORY" {
				if e := os.RemoveAll(cfg.Loop.StateDir); e != nil {
					t.Fatal(e)
				}
			} else {
				if e := os.Remove(filepath.Join(cfg.Loop.StateDir, leaf)); e != nil {
					t.Fatal(e)
				}
			}
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 0, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e == nil {
				t.Fatal("missing prerequisite admitted")
			}
			if calls != 0 {
				t.Fatal("queried")
			}
			p := filepath.Join(cfg.Loop.StateDir, leaf)
			if leaf == "DIRECTORY" {
				p = cfg.Loop.StateDir
			}
			if _, e := os.Lstat(p); !os.IsNotExist(e) {
				t.Fatal("recreated prerequisite")
			}
			if _, e := os.Lstat(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)); !os.IsNotExist(e) {
				t.Fatal("created cache")
			}
		})
	}
	cfg := deliveryFixture(t)
	if v := readDeliveryStatus(cfg, deliveryAt); v != nil {
		t.Fatal(v)
	}
	if _, e := os.Lstat(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)); !os.IsNotExist(e) {
		t.Fatal("status created cache")
	}
}
func TestPRDeliveryStrictOwnerAndFences(t *testing.T) {
	for _, tc := range []struct {
		name, caller string
		edit         func(*control.File)
		allowed      bool
	}{
		{"unowned", "", func(c *control.File) {}, true},
		{"manual claimed", "", func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: 1} }, true},
		{"foreign", "thr_example_other", func(c *control.File) { c.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: 1} }, false},
		{"followed former", "thr_example_old", func(c *control.File) {
			c.Ownership = &control.Ownership{ThreadID: "thr_example_owner", Generation: 2, Followed: &control.Followed{Base: 1, From: []string{"thr_example_old"}}}
		}, false},
		{"held disabled", "", func(c *control.File) { c.Enabled = false; c.Stop = true; c.AwaitingUser = true }, true},
		{"superseded", "", func(c *control.File) { c.SupersededBy = "thr_example_successor" }, false},
		{"target", "", func(c *control.File) { c.BBTarget = "thr_example_other" }, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := deliveryFixture(t)
			c, e := control.Load(cfg.Loop.StateDir)
			if e != nil {
				t.Fatal(e)
			}
			tc.edit(&c)
			if e = control.Save(cfg.Loop.StateDir, c); e != nil {
				t.Fatal(e)
			}
			t.Setenv("BB_THREAD_ID", tc.caller)
			_, e = deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 0, nil, deliveryNow, realDeliveryOps())
			if (e == nil) != tc.allowed {
				t.Fatalf("allowed=%v %v", tc.allowed, e)
			}
		})
	}
}
func TestPRDeliverySourceAndOwnerMovementDuringQuery(t *testing.T) {
	for _, kind := range []string{"fallback", "primary", "owner", "control_missing", "clear", "rebind"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			calls := 0
			ops := realDeliveryOps()
			ops.before = func(stage string) {
				if stage != "queried" {
					return
				}
				switch kind {
				case "fallback":
					p := filepath.Join(filepath.Dir(cfg.Path()), "fallbacks.yaml")
					b, _ := os.ReadFile(p)
					os.WriteFile(p, append(b, []byte("\n# changed fictional source\n")...), 0600)
				case "primary":
					b, _ := os.ReadFile(cfg.Path())
					os.WriteFile(cfg.Path(), append(b, []byte("\n# changed fictional primary\n")...), 0600)
				case "owner":
					c, _ := control.Load(cfg.Loop.StateDir)
					c.Ownership = &control.Ownership{ThreadID: "thr_example_new", Generation: 1}
					if e := control.Save(cfg.Loop.StateDir, c); e != nil {
						t.Fatal(e)
					}
				case "control_missing":
					os.Remove(filepath.Join(cfg.Loop.StateDir, control.FileName))
				case "clear":
					if _, e := deliveryMutate(deliveryEnv(), cfg, "clear", "", 0, 1, nil, deliveryNow, realDeliveryOps()); e != nil {
						t.Fatal(e)
					}
				case "rebind":
					if _, e := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/other-app", 43, 1, nil, deliveryNow, realDeliveryOps()); e != nil {
						t.Fatal(e)
					}
				}
			}
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
				t.Fatal("stale publication")
			}
			r := deliveryLoad(t, cfg)
			if r.Settled != nil || calls != 6 {
				t.Fatalf("%+v calls=%d", r, calls)
			}
		})
	}
}
func TestPRDeliveryReverseFinishAndStatusBracket(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	ops := realDeliveryOps()
	ops.before = func(stage string) {
		if stage == "queried" {
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
				t.Fatal(e)
			}
		}
	}
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
		t.Fatal("older attempt published")
	}
	r := deliveryLoad(t, cfg)
	if r.Attempt != 2 || r.Settled == nil || r.Settled.Stamp.Attempt != 2 || calls != 12 {
		t.Fatal(r)
	}
	// Same revision, new pending: comparing only binding would incorrectly show green.
	v := readDeliveryStatusWith(cfg, deliveryAt, func() {
		t1, e := openDelivery(cfg, realDeliveryOps())
		if e != nil {
			t.Fatal(e)
		}
		r := *t1.record
		r.Attempt++
		r.Historical = r.Settled
		r.Settled = nil
		s := deliveryStamp(t1, r.Attempt, deliveryAt)
		r.Pending = &s
		if e = t1.save(r); e != nil {
			t.Fatal(e)
		}
		if e = t1.close(); e != nil {
			t.Fatal(e)
		}
	})
	if v.State != "unavailable" || v.Latest != nil {
		t.Fatal(v)
	}
	v = readDeliveryStatus(cfg, deliveryAt)
	if v.State != "pending" || v.Latest != nil || v.Historical == nil {
		t.Fatal(v)
	}
}
func TestPRDeliveryMigrationRefusesOldPublication(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	old := cfg.Loop.StateDir
	destination := old + "-moved"
	ops := realDeliveryOps()
	ops.before = func(stage string) {
		if stage == "queried" {
			if e := os.Rename(old, destination); e != nil {
				t.Fatal(e)
			}
		}
	}
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
		t.Fatal("published moved record")
	}
	if _, e := os.Lstat(old); !os.IsNotExist(e) {
		t.Fatal("recreated old directory")
	}
	b, e := os.ReadFile(filepath.Join(destination, prready.DeliveryFile))
	if e != nil {
		t.Fatal(e)
	}
	r, e := prready.DecodeDeliveryRecord(b)
	if e != nil || r.Pending == nil || r.Settled != nil {
		t.Fatal(r, e)
	}
}

type deliveryReleaseFault struct{ deliveryHandle }

func (h deliveryReleaseFault) Release() error {
	return errors.Join(h.deliveryHandle.Release(), errors.New("fictional close uncertainty"))
}
func TestPRDeliveryReservationFailuresNeverQuery(t *testing.T) {
	for _, fault := range []string{"write", "sync", "release", "size"} {
		t.Run(fault, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			ops := realDeliveryOps()
			switch fault {
			case "write":
				snapshot.InjectWriteFaults(func(string) (int, error) { return 2, snapshot.ENOSPC })
				defer snapshot.InjectWriteFaults(nil)
			case "sync":
				ops.write = func(p string, b []byte, check func() error) error {
					fops := realDeliveryFileOps()
					fops.sync = func(*os.File) error { return errors.New("fictional sync failure") }
					return deliveryWriteWith(p, b, check, fops)
				}
			case "release":
				original := ops.hold
				ops.hold = func(p string) (deliveryHandle, error) {
					h, e := original(p)
					if e != nil {
						return h, e
					}
					return deliveryReleaseFault{h}, nil
				}
			case "size":
				ops.write = func(p string, b []byte, check func() error) error {
					if len(b) > 1 {
						return errDelivery
					}
					return deliveryWrite(p, b, check)
				}
			}
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
				t.Fatal("uncertainty accepted")
			}
			if calls != 0 {
				t.Fatal("queried after failed reservation")
			}
			tx, e := openDelivery(cfg, realDeliveryOps())
			if e != nil {
				t.Fatal("fence leaked", e)
			}
			if e = tx.close(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestPRDeliveryCLIPrivacyAndExit(t *testing.T) {
	cfg := deliveryFixture(t)
	var out, errs bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errs}
	for _, args := range [][]string{{"track", "--repo", "private-secret", "--pr", "42", "--expected-revision", "0"}, {"track", "--expected-revision", "private-secret"}, {"capture", "--private-secret"}} {
		if deliveryCommand(e, args, nil) != exitUsage {
			t.Fatal("invalid accepted")
		}
		if strings.Contains(out.String()+errs.String(), "private-secret") {
			t.Fatal("echoed invalid input")
		}
		out.Reset()
		errs.Reset()
	}
	if deliveryCommand(e, []string{"track", "-c", cfg.Path(), "--repo", "example-org/example-app", "--pr", "42", "--expected-revision", "0", "--json"}, nil) != 0 {
		t.Fatal(errs.String())
	}
	out.Reset()
	errs.Reset()
	calls := 0
	if code := deliveryCommand(e, []string{"capture", "-c", cfg.Path(), "--expected-revision", "1", "--json"}, deliveryQuery(t, &calls)); code != 0 {
		t.Fatalf("admitted failed CI exit=%d %s", code, errs.String())
	}
	if !strings.Contains(out.String(), "single_read") {
		t.Fatal(out.String())
	}
}

type deliveryFailWriter struct{}

func (deliveryFailWriter) Write([]byte) (int, error) {
	return 0, errors.New("fictional output failure")
}
func TestPRDeliveryStatusCLIAndWriterFailure(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	path := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
	before, _ := os.ReadFile(path)
	code, out, errs := runKeepgoing("status", "-c", cfg.Path(), "--json")
	if code != 0 {
		t.Fatal(code, errs)
	}
	var status map[string]json.RawMessage
	if json.Unmarshal([]byte(out), &status) != nil || status["delivery"] == nil {
		t.Fatal("not wired into status", out)
	}
	after, _ := os.ReadFile(path)
	if !bytes.Equal(before, after) {
		t.Fatal("status rewrote cache")
	}
	// Corrupt diagnostic does not change existing whole-status success policy.
	os.WriteFile(path, []byte(`{"schema":999}`), 0600)
	code, out, errs = runKeepgoing("status", "-c", cfg.Path(), "--json")
	var decoded struct {
		Delivery deliveryView `json:"delivery"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &decoded) != nil || decoded.Delivery.State != "unavailable" {
		t.Fatal("diagnostic changed status policy", code, errs)
	}
	os.WriteFile(path, before, 0600)
	e := deliveryEnv()
	e.stdout = deliveryFailWriter{}
	if code = deliveryCommand(e, []string{"clear", "-c", cfg.Path(), "--expected-revision", "1", "--json"}, nil); code != exitFailed {
		t.Fatal("writer failure accepted")
	}
	if printDelivery(deliveryFailWriter{}, &deliveryView{State: "tracked"}) == nil {
		t.Fatal("text writer failure")
	}
}
func TestPRDeliveryStatusDoesNotNeedLocks(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{"tick.lock", "control.lock"} {
		if e := os.Remove(filepath.Join(cfg.Loop.StateDir, name)); e != nil {
			t.Fatal(e)
		}
	}
	v := readDeliveryStatus(cfg, deliveryAt)
	if v.Latest == nil {
		t.Fatal(v)
	}
	for _, name := range []string{"tick.lock", "control.lock"} {
		if _, e := os.Stat(filepath.Join(cfg.Loop.StateDir, name)); !os.IsNotExist(e) {
			t.Fatal("status created lock")
		}
	}
}

func TestPRDeliveryFailedCaptureDoesNotRestoreGreen(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
		t.Fatal(e)
	}
	failed := func(context.Context, ...string) ([]byte, error) {
		calls++
		return nil, errors.New("fictional private API text")
	}
	v, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, failed, deliveryNow, realDeliveryOps())
	if e != nil {
		t.Fatal(e)
	}
	if calls != 7 || v.Latest == nil || v.Latest.PR.Endpoint.Outcome != "error" || len(v.Historical) != 1 || v.Latest.AllAdmitted() {
		t.Fatal(v)
	}
	r := deliveryLoad(t, cfg)
	if r.Settled == nil || r.Historical == nil || r.Pending != nil {
		t.Fatal(r)
	}
	v = readDeliveryStatus(cfg, deliveryAt)
	if v.Latest == nil || v.Latest.PR.Endpoint.Outcome != "error" || len(v.Historical) != 1 {
		t.Fatal(v)
	}
	eenv := deliveryEnv()
	if code := deliveryCommand(eenv, []string{"capture", "-c", cfg.Path(), "--expected-revision", "1"}, failed); code != exitFailed {
		t.Fatal("partial command exit", code)
	}
}
