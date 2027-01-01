package main

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const freezeFormat = "looptender-control-freeze-v1"
const freezeRawLimit = 1 << 20
const freezeWireLimit = 2 << 20

var errFreezeUnavailable = errors.New("control.json freeze unavailable; evidence unchanged or publication unconfirmed; no repair or release performed")

type controlFreeze struct {
	Format      string `json:"format"`
	Action      string `json:"action"`
	Authority   string `json:"authority"`
	Incident    string `json:"incident"`
	Caller      string `json:"caller"`
	Source      string `json:"source"`
	Directory   string `json:"directory"`
	DirectoryID string `json:"directoryID"`
	OriginalID  string `json:"originalID"`
	Length      int    `json:"length"`
	SHA256      string `json:"sha256"`
	Raw         []byte `json:"raw"`
}

type freezeSnapshot struct {
	raw             []byte
	file, dir       os.FileInfo
	path, directory string
}

func readFreezeSnapshot(dir string) (freezeSnapshot, error) {
	var s freezeSnapshot
	abs, err := filepath.Abs(dir)
	if err != nil {
		return s, errFreezeUnavailable
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return s, errFreezeUnavailable
	}
	s.directory = resolved
	s.path = filepath.Join(abs, control.FileName)
	s.dir, err = os.Stat(abs)
	if err != nil || !s.dir.IsDir() {
		return s, errFreezeUnavailable
	}
	before, err := snapshot.Lstat(s.path)
	if err != nil || !before.Mode().IsRegular() {
		return s, errFreezeUnavailable
	}
	f, err := openFreezeRecord(s.path)
	if err != nil {
		return s, errFreezeUnavailable
	}
	defer f.Close()
	s.file, err = f.Stat()
	if err != nil || !s.file.Mode().IsRegular() || !os.SameFile(before, s.file) || s.file.Size() > freezeWireLimit {
		return s, errFreezeUnavailable
	}
	s.raw, err = io.ReadAll(io.LimitReader(f, freezeWireLimit+1))
	if err != nil || len(s.raw) > freezeWireLimit {
		return s, errFreezeUnavailable
	}
	return s, nil
}

func (s freezeSnapshot) unchanged() error {
	next, err := readFreezeSnapshot(filepath.Dir(s.path))
	if err != nil || next.directory != s.directory || !os.SameFile(s.dir, next.dir) || !os.SameFile(s.file, next.file) || !bytes.Equal(s.raw, next.raw) {
		return errFreezeUnavailable
	}
	return nil
}

func freezeDigest(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

func parseControlFreeze(raw []byte, directory, directoryID, source string) error {
	made, err := controlFreezeSource(raw, directory, directoryID)
	if err == nil && made != source {
		return errFreezeUnavailable
	}
	return err
}

func controlFreezeSource(raw []byte, directory, directoryID string) (string, error) {
	var records []controlFreeze
	if json.Unmarshal(raw, &records) != nil || len(records) != 1 {
		return "", errFreezeUnavailable
	}
	r := records[0]
	canonical, err := json.Marshal(records)
	if err != nil || !bytes.Equal(canonical, raw) || r.Format != freezeFormat || r.Action != "pause" || r.Authority != "unknown" || len(r.Incident) != 32 || len(r.Caller) > 4096 || r.Directory != directory || r.DirectoryID != directoryID || r.OriginalID == "" || len(r.Source) != 64 || r.Raw == nil || len(r.Raw) > freezeRawLimit || r.Length != len(r.Raw) || r.SHA256 != freezeDigest(r.Raw) || json.Valid(r.Raw) {
		return "", errFreezeUnavailable
	}
	if _, err := hex.DecodeString(r.Incident); err != nil {
		return "", errFreezeUnavailable
	}
	if bytes.HasPrefix(bytes.TrimSpace(r.Raw), []byte("[")) {
		return "", errFreezeUnavailable
	}
	return r.Source, nil
}

func freezeSourcesHold(cfg *config.Config) bool {
	return !cfg.IsLoaded() || cfg.CheckSources() == nil
}

const (
	controlUnusable     = "the loop's controls in %s cannot be used: %v. No check runs anything while that file cannot be read."
	controlLockUnusable = "the loop's controls in %s cannot be used: %v. Remove what is there: looptender makes a new one. No check starts anything while it is there."
)

func pauseDamagedControl(e env, cfg *config.Config) (bool, int) {
	info, err := os.Lstat(filepath.Join(cfg.Loop.StateDir, control.FileName))
	if errors.Is(err, os.ErrNotExist) {
		return false, 0
	}
	if err != nil || !info.Mode().IsRegular() {
		if err == nil && info.Mode()&os.ModeSymlink == 0 {
			e.errf(controlUnusable, cfg.Loop.StateDir, fmt.Errorf("%s: %w", control.FileName, snapshot.ErrNotRegular))
			e.errf("%s", controlUnusableGoesOn)
			return true, exitFailed
		}
		e.errf("control.json is unreadable or not a regular file")
		return true, exitFailed
	}
	s, err := readFreezeSnapshot(cfg.Loop.StateDir)
	if err != nil {
		e.errf("control.json cannot be read safely")
		return true, exitFailed
	}
	array := bytes.HasPrefix(bytes.TrimSpace(s.raw), []byte("["))
	if !array && json.Valid(s.raw) {
		if !ordinaryPauseRecord(s.raw) {
			e.errf("control.json schema unavailable; evidence unchanged; no freeze performed")
			return true, exitFailed
		}
		return false, 0
	}
	return pauseDamagedSnapshot(e, cfg, s, array)
}

func pauseDamagedSnapshot(e env, cfg *config.Config, s freezeSnapshot, array bool) (bool, int) {
	fail := func(err error) (bool, int) { e.errf("%v", err); return true, exitFailed }
	if !freezeSupported() {
		return fail(errors.New("control.json cannot be used and is left unchanged: a restrictive freeze is unsupported on this platform"))
	}
	if len(s.raw) > freezeWireLimit || (!array && len(s.raw) > freezeRawLimit) {
		return fail(errFreezeUnavailable)
	}
	tick, err := acquireWithin(e.ctx, cfg.Loop.StateDir, 2*time.Second)
	if err != nil {
		e.errf("control.json cannot be used and is left unchanged: a check is still running, and what it did may be unknown")
		return true, exitSkipped
	}
	defer tick.Release()
	ctl, err := lock.AcquireNamed(cfg.Loop.StateDir, lock.Control)
	if err != nil {
		return fail(errFreezeUnavailable)
	}
	defer ctl.Release()
	verify := func() error {
		if !freezeSourcesHold(cfg) {
			return errFreezeUnavailable
		}
		return s.unchanged()
	}
	if err := verify(); err != nil {
		return fail(err)
	}
	source := cfg.SourcesDigest()
	if array {
		made, err := controlFreezeSource(s.raw, s.directory, freezeNativeID(s.dir))
		if err != nil {
			return fail(err)
		}
		if err := syncFreezeDirectory(s.directory); err != nil {
			return fail(errFreezeUnavailable)
		}
		if made != source {
			fmt.Fprintln(e.stdout, "pause: a restrictive freeze is already in place, made when the configuration was different; nothing was written. Nothing is sent while it stands. No repair or release is available; prior actions are not retracted.")
			return true, exitOK
		}
	} else {
		if json.Valid(s.raw) || len(source) != 64 || len(os.Getenv("BB_THREAD_ID")) > 4096 {
			return fail(errFreezeUnavailable)
		}
		id := make([]byte, 16)
		if _, err := rand.Read(id); err != nil {
			return fail(errFreezeUnavailable)
		}
		raw := append([]byte{}, s.raw...)
		record := controlFreeze{freezeFormat, "pause", "unknown", hex.EncodeToString(id), os.Getenv("BB_THREAD_ID"), source, s.directory, freezeNativeID(s.dir), freezeNativeID(s.file), len(raw), freezeDigest(raw), raw}
		wire, err := json.Marshal([]controlFreeze{record})
		if err != nil {
			return fail(errFreezeUnavailable)
		}
		if err := publishControlFreeze(s.path, wire, verify); err != nil {
			return fail(err)
		}
	}
	if !freezeSourcesHold(cfg) {
		return fail(errFreezeUnavailable)
	}
	fmt.Fprintln(e.stdout, "pause: restrictive freeze persisted; original control evidence retained, owner and holds unknown. No repair or release is available; prior actions are not retracted.")
	return true, exitOK
}

type freezePublication struct {
	write   func(*os.File, []byte) (int, error)
	sync    func(*os.File) error
	close   func(*os.File) error
	replace func(string, string) error
	syncDir func(string) error
}

func publishControlFreeze(path string, wire []byte, verify func() error) error {
	return publishControlFreezeWith(path, wire, verify, freezePublication{(*os.File).Write, (*os.File).Sync, (*os.File).Close, os.Rename, syncFreezeDirectory})
}
func publishControlFreezeWith(path string, wire []byte, verify func() error, ops freezePublication) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".control-freeze-*")
	if err != nil {
		return errFreezeUnavailable
	}
	name := f.Name()
	defer os.Remove(name)
	defer f.Close()
	n, err := ops.write(f, wire)
	if err != nil || n != len(wire) {
		return errFreezeUnavailable
	}
	if ops.sync(f) != nil || ops.close(f) != nil {
		return errFreezeUnavailable
	}
	if verify() != nil {
		return errFreezeUnavailable
	}
	if ops.replace(name, path) != nil {
		return errFreezeUnavailable
	}
	if ops.syncDir(filepath.Dir(path)) != nil {
		return errFreezeUnavailable
	}
	return nil
}

func validateOrdinaryPauseRecord(raw []byte) error {
	if !ordinaryPauseRecord(raw) {
		return errors.New("control.json schema unavailable; evidence unchanged; no freeze performed")
	}
	return nil
}

func ordinaryPauseRecord(raw []byte) bool {
	if !bytes.HasPrefix(bytes.TrimSpace(raw), []byte("{")) {
		return false
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var ctl control.File
	if d.Decode(&ctl) != nil {
		return false
	}
	d = json.NewDecoder(bytes.NewReader(raw))
	return control.ExactJSONShape(d, reflect.TypeOf(control.File{}))
}

func controlFreezeDiagnostic(cfg *config.Config) (string, string) {
	s, err := readFreezeSnapshot(cfg.Loop.StateDir)
	if err != nil || !bytes.HasPrefix(bytes.TrimSpace(s.raw), []byte("[")) {
		return "", ""
	}
	if local, err := control.DecodeLocalControl(s.raw); err == nil && local.Owner.Coordinator.Runtime == s.directory {
		return "local_control", "Supervision is unavailable for this local claim. Preserve the record. On macOS or Linux, control stop with the canonical runtime and expected incarnation can save a restrictive hold."
	}
	problem := "unsupported_control"
	if freezeSourcesHold(cfg) && parseControlFreeze(s.raw, s.directory, freezeNativeID(s.dir), cfg.SourcesDigest()) == nil {
		problem = "frozen_control"
	}
	return problem, "Control and ownership remain unavailable. Preserve this record and its evidence. No supported repair, release or resume exists; do not restore a copy, remove or replace control.json. Previously accepted actions are not retracted."
}
