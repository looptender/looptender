package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/servicebudget"
	"github.com/looptender/looptender/internal/snapshot"
)

const serviceBudgetName = "restart-budget.json"
const serviceBudgetStage = "restart-budget.stage"

func validServiceBudgetPlan(p servicePlan) bool {
	if p.SchemaVersion == 1 {
		return p.BudgetMax == 0 && p.BudgetWindow == 0 && p.BudgetEpoch == "" && p.BudgetClock == ""
	}
	return p.SchemaVersion == 2 && serviceBudgetPolicy(p).Valid() && servicebudget.ValidDigest(p.BudgetEpoch)
}
func serviceBudgetPolicy(p servicePlan) servicebudget.Policy {
	return servicebudget.Policy{Max: p.BudgetMax, WindowSeconds: p.BudgetWindow}
}
func servicePlanBinding(p servicePlan) string {
	b, _ := json.Marshal(p)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}
func serviceArguments(p servicePlan) []string {
	a := []string{p.Executable, "__service-daemon", "-c", p.Config, "--state-dir", p.StateDir}
	if p.SchemaVersion == 2 {
		a = append(a, "--budget-binding", servicePlanBinding(p))
	}
	return a
}
func armServiceBudget(p *servicePlan, max int, window int64, cfg *config.Config) error {
	if !(servicebudget.Policy{Max: max, WindowSeconds: window}).Valid() || cfg.Loop.Daemon.AdoptInstalledBuild == nil || *cfg.Loop.Daemon.AdoptInstalledBuild {
		return errors.New("service budget requires bounds 1–20 / 60–86400s and explicit adopt_installed_build: false")
	}
	var epoch [32]byte
	if _, e := rand.Read(epoch[:]); e != nil {
		return servicebudget.ErrUnavailable
	}
	p.SchemaVersion = 2
	p.BudgetClock = serviceBudgetClock(runtime.GOOS)
	p.BudgetMax = max
	p.BudgetWindow = window
	p.BudgetEpoch = hex.EncodeToString(epoch[:])
	return nil
}
func budgetArtifactsAbsent(dir string) bool {
	for _, n := range []string{serviceBudgetName, serviceBudgetStage} {
		if _, e := os.Lstat(filepath.Join(dir, n)); !errors.Is(e, os.ErrNotExist) {
			return false
		}
	}
	return true
}
func budgetStageAbsent(dir string) bool {
	_, e := os.Lstat(filepath.Join(dir, serviceBudgetStage))
	return errors.Is(e, os.ErrNotExist)
}
func readServiceBudget(dir string, p servicePlan) (servicebudget.Record, []byte, error) {
	var r servicebudget.Record
	if !budgetStageAbsent(dir) {
		return r, nil, servicebudget.ErrUnavailable
	}
	b, exists, e := readBudgetServiceFile(filepath.Join(dir, serviceBudgetName))
	if e != nil || !exists || servicebudget.DecodeStrict(b, &r, true) != nil || !r.Valid(serviceBudgetPolicy(p), servicePlanBinding(p)) {
		return r, nil, servicebudget.ErrUnavailable
	}
	return r, b, nil
}

// Fixed staging is a refusal witness after interruption. Never sweep old stages.
// Cleanup before publication removes only this invocation's identity-proven file.
// Rename/sync/readback errors authorize no work, even if target was committed.
type budgetFileIO struct {
	write     func(*os.File, []byte) error
	syncFile  func(*os.File) error
	closeFile func(*os.File) error
	rename    func(string, string) error
	syncDir   func(string) error
	read      func(string) ([]byte, bool, error)
}

func budgetFiles() budgetFileIO {
	return budgetFileIO{
		write: snapshot.Write, syncFile: (*os.File).Sync, closeFile: (*os.File).Close, rename: os.Rename, read: readBudgetServiceFile,
		syncDir: func(dir string) error {
			d, e := os.Open(dir)
			if e != nil {
				return e
			}
			e = d.Sync()
			ce := d.Close()
			if e != nil {
				return e
			}
			return ce
		},
	}
}
func publishServiceBudget(dir string, b []byte) error {
	return publishBudgetFile(dir, b, budgetFiles())
}
func publishBudgetFile(dir string, b []byte, io budgetFileIO) error {
	if len(b) > 65536 || !budgetStageAbsent(dir) {
		return servicebudget.ErrUnavailable
	}
	stage := filepath.Join(dir, serviceBudgetStage)
	target := filepath.Join(dir, serviceBudgetName)
	if _, _, e := io.read(target); e != nil {
		return e
	}
	f, e := os.OpenFile(stage, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return e
	}
	owned, e := f.Stat()
	if e != nil {
		_ = f.Close()
		return servicebudget.ErrUnavailable
	}
	cleanup := func() {
		now, e := os.Lstat(stage)
		if e == nil && os.SameFile(owned, now) {
			_ = os.Remove(stage)
		}
	}
	e = io.write(f, b)
	if e == nil {
		e = io.syncFile(f)
	}
	ce := io.closeFile(f)
	if e == nil {
		e = ce
	}
	if e != nil {
		cleanup()
		return e
	}
	now, e := os.Lstat(stage)
	if e != nil || !os.SameFile(owned, now) {
		return servicebudget.ErrUnavailable
	}
	if e = io.rename(stage, target); e != nil {
		return e
	}
	if e = io.syncDir(dir); e != nil {
		return e
	}
	saved, exists, e := io.read(target)
	if e != nil || !exists || !bytes.Equal(saved, b) || !budgetStageAbsent(dir) {
		return servicebudget.ErrUnavailable
	}
	return nil
}
func saveServiceBudget(dir string, r servicebudget.Record) error {
	b, e := json.Marshal(r)
	if e != nil {
		return e
	}
	return publishServiceBudget(dir, b)
}

type serviceBudgetIO struct {
	clock func() (servicebudget.Sample, error)
	save  func(string, servicebudget.Record) error
	load  func(string) (*config.Config, error)
	start func(env, *config.Config, string, *lock.Lock) int
	stop  func(env, *config.Config) int
}

func productionServiceBudgetIO() serviceBudgetIO {
	return serviceBudgetIO{
		clock: servicebudget.ReadClock, save: saveServiceBudget, load: config.Load,
		start: func(e env, cfg *config.Config, path string, l *lock.Lock) int {
			return daemonOwned(e, cfg, path, false, false, "service", cfg.Loop.StateDir, l, true)
		},
		stop: func(e env, cfg *config.Config) int {
			r, err := stopNow(e.ctx, cfg, stopNowWait, "")
			printStopNow(e.stdout, cfg, r)
			if r.failed(err) {
				return exitFailed
			}
			return exitOK
		},
	}
}
func budgetRefusal(e env, reason string) int {
	e.errf("service budget: %s; no ordinary supervision admitted; no manager action taken", reason)
	return exitOK
}
func armedServiceEntry(e env, h serviceHost, path, dir, binding string, ops serviceBudgetIO) int {
	if (runtime.GOOS != "darwin" && runtime.GOOS != "linux") || !servicebudget.ValidDigest(binding) {
		return budgetRefusal(e, "unsupported or invalid invocation")
	}
	canonical, err := canonicalFuturePath(dir)
	if err != nil || canonical != dir {
		return budgetRefusal(e, "state binding unavailable")
	}
	l, err := lock.AcquireNamed(dir, lock.Daemon)
	if err != nil {
		if errors.Is(err, lock.ErrHeld) {
			return budgetRefusal(e, "duplicate daemon; existing work untouched")
		}
		return budgetRefusal(e, "daemon lock unavailable")
	}
	defer func() {
		if err := l.Release(); err != nil {
			e.errf("service budget: daemon lock release uncertain; reservations remain spent")
		}
	}()
	p, exists, err := readBudgetServicePlan(h, dir)
	if err != nil || !exists || p.SchemaVersion != 2 || p.Config != path || servicePlanBinding(p) != binding {
		return budgetRefusal(e, "recorded plan missing or mismatched")
	}
	// A missing or unknown control cannot silently fall through to ordinary work.
	cb, ok, err := readBudgetServiceFile(filepath.Join(dir, control.FileName))
	var c control.File
	if err != nil || !ok || control.CheckControlPath(dir) != nil || servicebudget.DecodeStrict(cb, &c, false) != nil {
		return budgetRefusal(e, "control unavailable")
	}
	if c.Stop {
		cfg, err := ops.load(path)
		if err != nil || !budgetConfigBound(cfg, dir) || checkOwnership(dir, nil) != nil || checkTransferSources(cfg, true) != nil {
			return budgetRefusal(e, "stop pending; authority unavailable")
		}
		return ops.stop(e, cfg)
	}
	want, err := serviceDefinition(p)
	actual, present, readErr := readBudgetServiceFile(p.Definition)
	if err != nil || readErr != nil || !present || !bytes.Equal(want, actual) {
		return budgetRefusal(e, "definition missing or changed")
	}
	r, _, err := readServiceBudget(dir, p)
	if err != nil {
		return budgetRefusal(e, "journal unavailable")
	}
	if e.ctx.Err() != nil {
		return budgetRefusal(e, "cancelled")
	}
	s, err := ops.clock()
	if err != nil {
		return budgetRefusal(e, "clock unavailable")
	}
	if e.ctx.Err() != nil {
		return budgetRefusal(e, "cancelled")
	}
	next, admit, err := servicebudget.Enter(serviceBudgetPolicy(p), r, binding, s)
	if err != nil {
		return budgetRefusal(e, "clock or journal uncertain")
	}
	if next.Generation != r.Generation {
		if err = ops.save(dir, next); err != nil {
			return budgetRefusal(e, "publication unavailable")
		}
	}
	if !admit {
		return budgetRefusal(e, "held; explicit person reset required")
	}
	// Reservation is spent even if configuration/ownership/transfer startup fails.
	if e.ctx.Err() != nil {
		return exitFailed
	}
	cfg, err := ops.load(path)
	if err != nil || !budgetConfigBound(cfg, dir) {
		e.errf("service: configuration unavailable or changed after reserved entry")
		return exitFailed
	}
	if err = checkTransferSources(cfg, false); err != nil {
		return refusedStart(e, dir, cfg.Loop.Name, modeArmedService, err)
	}
	return ops.start(e, cfg, path, l)
}
func budgetConfigBound(cfg *config.Config, dir string) bool {
	if cfg == nil {
		return false
	}
	actual, e := canonicalFuturePath(cfg.Loop.StateDir)
	return e == nil && actual == dir
}
func legacyBudgetEvidence(h serviceHost, dir string) bool {
	if !budgetArtifactsAbsent(dir) {
		return true
	}
	for _, platform := range []string{"darwin", "linux"} {
		other := h
		other.platform = platform
		p, exists, e := readServicePlan(other, dir)
		if e != nil || exists && p.SchemaVersion != 1 {
			return true
		}
	}
	return false
}
func seedServiceBudget(dir string, p servicePlan) error {
	return seedServiceBudgetWithClock(dir, p, servicebudget.ReadClock)
}
func seedServiceBudgetWithClock(dir string, p servicePlan, clock func() (servicebudget.Sample, error)) error {
	if !budgetArtifactsAbsent(dir) {
		return servicebudget.ErrUnavailable
	}
	s, e := clock()
	if e != nil {
		return e
	}
	r, e := servicebudget.Seed(serviceBudgetPolicy(p), servicePlanBinding(p), s)
	if e != nil {
		return e
	}
	return saveServiceBudget(dir, r)
}
func budgetDigest(b []byte) string { s := sha256.Sum256(b); return fmt.Sprintf("%x", s[:]) }

// The off reason is immutable per daemon lifetime; reload cannot enable probing.
func daemonBuildAdopter(cfg *config.Config, path, mode, expected string, l *lock.Lock, dry, armed bool) *buildAdopter {
	if armed {
		return &buildAdopter{off: "service restart budget armed"}
	}
	if dry {
		return nil
	}
	return newBuildAdopter(path, cfg.Loop.StateDir, mode, expected, l)
}

func serviceBudgetClock(platform string) string {
	switch platform {
	case "darwin":
		return "darwin-monotonic-raw-bootsessionuuid-v1"
	case "linux":
		return "linux-boottime-bootid-thread-zero-timens-v2"
	}
	return "unsupported"
}

type serviceBudgetStatus struct {
	State         string `json:"state"`
	Max           int    `json:"max"`
	WindowSeconds int64  `json:"windowSeconds"`
	Reserved      int    `json:"reserved"`
	Digest        string `json:"digest,omitempty"`
}

func inspectServiceBudget(dir string, p servicePlan) *serviceBudgetStatus {
	if p.SchemaVersion != 2 {
		return nil
	}
	out := &serviceBudgetStatus{State: "unavailable", Max: p.BudgetMax, WindowSeconds: p.BudgetWindow}
	r, b, e := readServiceBudget(dir, p)
	if e != nil {
		return out
	}
	out.State = "armed"
	if r.Held {
		out.State = "held"
	}
	out.Reserved = len(r.Entries)
	out.Digest = budgetDigest(b)
	return out
}
