package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const FileName = "control.json"

type File struct {
	SupersededBy        string             `json:"supersededBy,omitempty"`
	PendingTransfer     *PendingBBTransfer `json:"pendingTransfer,omitempty"`
	BBTarget            string             `json:"bbTarget,omitempty"`
	Ownership           *Ownership         `json:"ownership,omitempty"`
	Enabled             bool               `json:"enabled"`
	Paused              bool               `json:"paused"`
	Stop                bool               `json:"stop"`
	StopLanesAt         *time.Time         `json:"stopLanesAt,omitempty"`
	StopLanesDropQueued bool               `json:"stopLanesDropQueued,omitempty"`
	AwaitingUser        bool               `json:"awaitingUser"`
	AwaitingOrigin      *HoldOrigin        `json:"awaitingOrigin,omitempty"`
	SelfResumed         *SelfResume        `json:"selfResumed,omitempty"`
	Completed           bool               `json:"completed,omitempty"`
	Completion          *Completion        `json:"completion,omitempty"`
	Note                string             `json:"note,omitempty"`
	EpisodeHold         bool               `json:"episodeHold,omitempty"`
	BriefHold           []Brief            `json:"briefHold,omitempty"`
	OpenQuestion        *OpenQuestion      `json:"openQuestion,omitempty"`
	Question            *Question          `json:"question,omitempty"`
	UpdatedAt           time.Time          `json:"updatedAt"`
}

type Brief struct {
	Action string `json:"action"`
	Target string `json:"target"`
}

type OpenQuestion struct {
	Note string    `json:"note,omitempty"`
	At   time.Time `json:"at"`
}

const maxRecordBytes = 64 << 20

func LoadWithSavedHold(stateDir string, savedHold func(*File) error) (File, error) {
	f, err := Load(stateDir)
	if err == nil && savedHold != nil {
		err = savedHold(&f)
	}
	return f, err
}

func Load(stateDir string) (File, error) {
	var f File
	reader, err := OpenSnapshot(stateDir)
	if errors.Is(err, os.ErrNotExist) {
		return f, nil
	}
	if err != nil {
		return f, err
	}
	defer reader.Close()
	b, err := snapshot.ReadWithin(reader, filepath.Join(stateDir, FileName), maxRecordBytes)
	if err != nil {
		return f, err
	}
	if err := decodeLegacyControl(b, &f); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return f, nil
}

func OpenSnapshot(stateDir string) (*os.File, error) {
	return snapshot.OpenRecord(filepath.Join(stateDir, FileName))
}

func Save(stateDir string, f File) error {
	return saveAt(stateDir, f, time.Now().UTC())
}

func saveAt(stateDir string, f File, now time.Time) error {
	_, err := saveRet(stateDir, f, now)
	return err
}

func saveRet(stateDir string, f File, now time.Time, when ...func() error) (File, error) {
	f, raw, err := encodeControl(f, now)
	if err != nil {
		return f, err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return f, err
	}
	return f, writeAtomicWhen(filepath.Join(stateDir, FileName), raw, 0o600, true, when...)
}

func encodeControl(f File, now time.Time) (File, []byte, error) {
	if !now.After(f.UpdatedAt) {
		now = f.UpdatedAt.Add(time.Nanosecond)
	}
	f.UpdatedAt = now.UTC()
	if !f.AwaitingUser {
		f.AwaitingOrigin = nil
	}
	b, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return f, nil, err
	}
	return f, append(b, '\n'), nil
}

func (f File) Gate() decide.Control {
	return decide.Control{Enabled: f.Enabled && f.SupersededBy == "", Paused: f.Paused, Stop: f.Stop, AwaitingUser: f.AwaitingUser, Completed: f.Completed}
}

func (f File) Summary() string {
	switch {
	case f.SupersededBy != "":
		return "superseded"
	case !f.Enabled:
		return "disabled"
	case f.Stop:
		return "stop requested"
	case f.Paused:
		return "paused"
	case f.AwaitingUser:
		return "awaiting user"
	case f.Completed:
		return "completed"
	default:
		return "enabled"
	}
}

const lockReplacedTries = 50

var errLockReplaced = errors.New("control.lock keeps being replaced while control.json is saved")

func Update(stateDir string, fn func(*File)) (File, error) {
	return UpdateChecked(stateDir, func(f *File) error { fn(f); return nil })
}

func UpdateChecked(stateDir string, fn func(*File) error) (File, error) {
	return updateCheckedValidated(stateDir, 0, nil, fn)
}

func UpdateCheckedValidated(stateDir string, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	if maxBytes <= 0 || validate == nil {
		return File{}, errors.New("control validation unavailable")
	}
	return updateCheckedValidated(stateDir, maxBytes, validate, fn)
}

func updateCheckedValidated(stateDir string, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	return whileLockIsReplaced(func() (File, error) { return updateOnce(stateDir, maxBytes, validate, fn) })
}

func whileLockIsReplaced(update func() (File, error)) (File, error) {
	var f File
	var err error
	for range lockReplacedTries {
		if f, err = update(); !errors.Is(err, errLockReplaced) {
			break
		}
		time.Sleep(time.Millisecond)
	}
	return f, err
}

func updateOnce(stateDir string, maxBytes int64, validate func([]byte) error, fn func(*File) error) (File, error) {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return File{}, err
	}
	defer l.Release()
	missing, err := checkControlPath(stateDir)
	if err != nil {
		return File{}, err
	}
	var f File
	if !missing {
		if validate == nil {
			f, err = Load(stateDir)
		} else {
			f, err = loadValidatedControl(stateDir, maxBytes, validate)
		}
	}
	if err != nil {
		return f, err
	}
	before := f
	if err := fn(&f); err != nil {
		return f, err
	}
	if err := archiveGuard(stateDir, before, f); err != nil {
		return before, err
	}
	now := time.Now().UTC()
	before.recordProgressHold(stateDir, now)
	saved, err := saveRet(stateDir, f, now, func() error {
		if !l.InPlace(stateDir) {
			return errLockReplaced
		}
		return nil
	})
	if err != nil {
		return f, err
	}
	return saved, nil
}

func loadValidatedControl(dir string, maxBytes int64, validate func([]byte) error) (File, error) {
	var f File
	path := filepath.Join(dir, FileName)
	before, err := snapshot.LstatRecord(path)
	if err != nil || !before.Mode().IsRegular() {
		return f, errors.New("control.json regular snapshot unavailable")
	}
	reader, err := OpenSnapshot(dir)
	if err != nil {
		return f, err
	}
	defer reader.Close()
	info, err := reader.Stat()
	if err != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() > maxBytes {
		return f, errors.New("control.json bounded snapshot unavailable")
	}
	raw, err := io.ReadAll(io.LimitReader(reader, maxBytes+1))
	if err != nil {
		return f, err
	}
	if int64(len(raw)) > maxBytes {
		return f, errors.New("control.json exceeds validation bound")
	}
	if err := validate(raw); err != nil {
		return f, err
	}
	if err := decodeLegacyControl(raw, &f); err != nil {
		return File{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return f, nil
}

func CheckControlPath(stateDir string) error {
	_, err := checkControlPath(stateDir)
	return err
}

func checkControlPath(stateDir string) (bool, error) {
	info, err := snapshot.LstatRecord(filepath.Join(stateDir, FileName))
	if errors.Is(err, os.ErrNotExist) {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return false, errors.New("control.json must not be a symlink; use the original state directory")
	}
	return false, nil
}

func writeAtomic(path string, data []byte, mode os.FileMode) error {
	return writeAtomicSync(path, data, mode, true)
}

func writeAtomicSync(path string, data []byte, mode os.FileMode, sync bool) error {
	return writeAtomicWhen(path, data, mode, sync)
}

func writeAtomicWhen(path string, data []byte, mode os.FileMode, sync bool, when ...func() error) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if sync {
		if err := snapshot.Sync(tmp); err != nil {
			tmp.Close()
			return err
		}
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	for _, check := range when {
		if err := check(); err != nil {
			return err
		}
	}
	return snapshot.ReplaceStrict(name, path)
}
