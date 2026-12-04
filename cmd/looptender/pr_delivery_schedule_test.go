package main

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prready"
)

func TestPRDeliveryHeldFileCorrespondence(t *testing.T) {
	cfg := deliveryFixture(t)
	ops := realDeliveryOps()
	original := ops.hold
	// The opened original has moved before its lock is returned; the configured
	// path now names another file. Statting only that path would miss this.
	ops.hold = func(p string) (deliveryHandle, error) {
		if strings.HasSuffix(p, "tick.lock") {
			moved := p + "-original"
			if e := os.Rename(p, moved); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(p, nil, 0600); e != nil {
				t.Fatal(e)
			}
			return original(moved)
		}
		return original(p)
	}
	if _, e := deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 0, nil, deliveryNow, ops); e == nil {
		t.Fatal("held file mismatch accepted")
	}
	if _, e := os.Stat(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)); !os.IsNotExist(e) {
		t.Fatal("cache created")
	}
}
func TestPRDeliveryContendedExistingLocks(t *testing.T) {
	for _, name := range []string{"tick.lock", "control.lock"} {
		t.Run(name, func(t *testing.T) {
			cfg := deliveryFixture(t)
			h, e := lock.HoldFile(filepath.Join(cfg.Loop.StateDir, name))
			if e != nil {
				t.Fatal(e)
			}
			if _, e = deliveryMutate(deliveryEnv(), cfg, "track", "example-org/example-app", 42, 0, nil, deliveryNow, realDeliveryOps()); e == nil {
				t.Fatal("contention accepted")
			}
			if e = h.Release(); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestPRDeliverySourceReloadIsHistorical(t *testing.T) {
	for _, kind := range []string{"fallback", "path", "routes"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			if kind == "routes" {
				p := filepath.Join(filepath.Dir(cfg.Path()), "routes.yaml")
				t.Setenv(config.RoutesFileEnv, p)
				raw := `version: 1
loop:
  name: example-loop
  state_dir: state
  prompt: Continue the fictional loop.
  adapter: bb
  bb: {thread: thr_example_owner, cli: absent-example-bb}
  routes: standard
`
				if e := os.WriteFile(cfg.Path(), []byte(raw), 0600); e != nil {
					t.Fatal(e)
				}
				var e error
				cfg, e = config.Load(cfg.Path())
				if e != nil {
					t.Fatal(e)
				}
			}
			deliveryTrack(t, cfg)
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
				t.Fatal(e)
			}
			newPath := cfg.Path()
			switch kind {
			case "fallback":
				p := filepath.Join(filepath.Dir(cfg.Path()), "fallbacks.yaml")
				b, _ := os.ReadFile(p)
				os.WriteFile(p, append(b, []byte("\n# changed\n")...), 0600)
			case "path":
				b, _ := os.ReadFile(cfg.Path())
				newPath = filepath.Join(filepath.Dir(cfg.Path()), "same-content.yaml")
				os.WriteFile(newPath, b, 0600)
			case "routes":
				if e := os.WriteFile(filepath.Join(filepath.Dir(cfg.Path()), "routes.yaml"), []byte("version: 1\nroutes: []\n"), 0600); e != nil {
					t.Fatal(e)
				}
			}
			fresh, e := config.Load(newPath)
			if e != nil {
				t.Fatal(e)
			}
			if fresh.SourceDigest() != cfg.SourceDigest() {
				t.Fatal("fixture changed primary bytes")
			}
			if fresh.SourcesDigest() == cfg.SourcesDigest() {
				t.Fatal("fixture did not change full sources")
			}
			v := readDeliveryStatus(fresh, deliveryAt)
			if v == nil || v.Latest != nil || v.Historical == nil {
				t.Fatalf("old source relabeled: %+v", v)
			}
		})
	}
}
func TestPRDeliveryStatusUnknownControlAndSourceBracket(t *testing.T) {
	for _, kind := range []string{"control_missing", "control_changed", "source_changed", "directory_changed"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e != nil {
				t.Fatal(e)
			}
			v := readDeliveryStatusWith(cfg, deliveryAt, func() {
				switch kind {
				case "control_missing":
					os.Remove(filepath.Join(cfg.Loop.StateDir, control.FileName))
				case "control_changed":
					c, _ := control.Load(cfg.Loop.StateDir)
					c.Stop = true
					control.Save(cfg.Loop.StateDir, c)
				case "source_changed":
					p := filepath.Join(filepath.Dir(cfg.Path()), "fallbacks.yaml")
					b, _ := os.ReadFile(p)
					os.WriteFile(p, append(b, '\n'), 0600)
				case "directory_changed":
					os.Rename(cfg.Loop.StateDir, cfg.Loop.StateDir+"-moved")
				}
			})
			if v.State != "unavailable" || v.Latest != nil {
				t.Fatal(v)
			}
		})
	}
}
func TestPRDeliveryUnknownRecordRevisionAndOverflow(t *testing.T) {
	for _, kind := range []string{"corrupt", "deleted", "revision", "attempt"} {
		t.Run(kind, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			path := filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile)
			r := deliveryLoad(t, cfg)
			expected := uint64(1)
			action := "capture"
			switch kind {
			case "corrupt":
				os.WriteFile(path, []byte(`{"schema":99}`), 0600)
			case "deleted":
				os.Remove(path)
				action = "track"
			case "revision":
				r.Revision = ^uint64(0)
				expected = r.Revision
				action = "clear"
				b, _ := prready.EncodeDeliveryRecord(r)
				os.WriteFile(path, b, 0600)
			case "attempt":
				r.Attempt = ^uint64(0)
				b, _ := prready.EncodeDeliveryRecord(r)
				os.WriteFile(path, b, 0600)
			}
			before, _ := os.ReadFile(path)
			calls := 0
			if _, e := deliveryMutate(deliveryEnv(), cfg, action, "", 0, expected, deliveryQuery(t, &calls), deliveryNow, realDeliveryOps()); e == nil {
				t.Fatal("invalid transition")
			}
			after, _ := os.ReadFile(path)
			if !bytes.Equal(before, after) || calls != 0 {
				t.Fatal("changed invalid state")
			}
		})
	}
}
func TestPRDeliverySettlementFailureRetainsReservation(t *testing.T) {
	for _, stage := range []string{"write", "chmod", "sync", "close", "replace", "limit", "release"} {
		t.Run(stage, func(t *testing.T) {
			cfg := deliveryFixture(t)
			deliveryTrack(t, cfg)
			calls := 0
			ops := realDeliveryOps()
			writes := 0
			holdCalls := 0
			origHold := ops.hold
			ops.hold = func(p string) (deliveryHandle, error) {
				h, e := origHold(p)
				holdCalls++
				if e == nil && stage == "release" && holdCalls > 2 {
					return deliveryReleaseFault{h}, nil
				}
				return h, e
			}
			ops.write = func(p string, b []byte, check func() error) error {
				writes++
				if writes == 1 {
					return deliveryWrite(p, b, check)
				}
				f := realDeliveryFileOps()
				fail := errors.New("fictional I/O error")
				switch stage {
				case "write":
					f.write = func(*os.File, []byte) error { return fail }
				case "chmod":
					f.chmod = func(*os.File, os.FileMode) error { return fail }
				case "sync":
					f.sync = func(*os.File) error { return fail }
				case "close":
					f.close = func(file *os.File) error { return errors.Join(file.Close(), fail) }
				case "replace":
					f.replace = func(string, string) error { return fail }
				case "limit":
					return errDelivery
				}
				return deliveryWriteWith(p, b, check, f)
			}
			if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
				t.Fatal("uncertainty reported success")
			}
			if calls != 6 {
				t.Fatal("query replay", calls)
			}
			r := deliveryLoad(t, cfg)
			if stage == "release" {
				if r.Settled == nil {
					t.Fatal("committed result lost")
				}
			} else if r.Pending == nil || r.Settled != nil {
				t.Fatal("pending lost")
			}
			temps, e := filepath.Glob(filepath.Join(cfg.Loop.StateDir, "."+prready.DeliveryFile+"-*"))
			if e != nil || len(temps) != 0 {
				t.Fatal("owned staging leaked", temps, e)
			}
		})
	}
}
func TestPRDeliveryPublicationRechecksBeforeReplace(t *testing.T) {
	cfg := deliveryFixture(t)
	deliveryTrack(t, cfg)
	ops := realDeliveryOps()
	ops.write = func(path string, b []byte, check func() error) error {
		f := realDeliveryFileOps()
		f.sync = func(file *os.File) error {
			if e := file.Sync(); e != nil {
				return e
			}
			p := filepath.Join(cfg.Loop.StateDir, "tick.lock")
			if e := os.Rename(p, p+"-moved"); e != nil {
				return e
			}
			return os.WriteFile(p, nil, 0600)
		}
		return deliveryWriteWith(path, b, check, f)
	}
	before, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile))
	calls := 0
	if _, e := deliveryMutate(deliveryEnv(), cfg, "capture", "", 0, 1, deliveryQuery(t, &calls), deliveryNow, ops); e == nil {
		t.Fatal("substituted lock published")
	}
	after, _ := os.ReadFile(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile))
	if !bytes.Equal(before, after) || calls != 0 {
		t.Fatal("changed after lost correspondence")
	}
}
