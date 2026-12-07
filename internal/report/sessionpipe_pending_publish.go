package report

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
)

type pendingIO struct {
	write   func(*os.File, []byte) error
	sync    func(*os.File) error
	close   func(*os.File) error
	replace func(string, string) error
	remove  func(string) error
	point   func(string)
}

func normalPendingIO() pendingIO {
	return pendingIO{snapshot.Write, snapshot.Sync, (*os.File).Close, snapshot.ReplaceAtomic, os.Remove, func(string) {}}
}
func (w *Webhook) pendingOps() pendingIO {
	if w.pendingIO != nil {
		return *w.pendingIO
	}
	return normalPendingIO()
}
func samePendingTarget(dir string, r pendingRecord) bool {
	b, i, e := pendingReadFile(filepath.Join(dir, sessionpipeFile), pendingMaxState)
	return e == nil && os.SameFile(r.info, i) && bytes.Equal(b, r.raw)
}
func ownedPendingStage(path string, i os.FileInfo) bool {
	now, e := os.Lstat(path)
	return e == nil && now.Mode().IsRegular() && os.SameFile(i, now)
}

func publishPending(dir string, r pendingRecord, j pipeJournal, ops pendingIO) (pendingRecord, error) {
	bad := func() (pendingRecord, error) { return pendingRecord{}, ErrSessionpipePending }
	if !pendingSupported() || !noPendingStage(dir) || !samePendingTarget(dir, r) || r.journal.Generation >= pendingMaxCounter {
		return bad()
	}
	j.Version = 2
	j.Generation = r.journal.Generation + 1
	b, e := json.Marshal(j)
	if e != nil || len(b) > pendingMaxState {
		return bad()
	}
	path := filepath.Join(dir, pendingStage)
	f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return bad()
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || info.Mode().Perm() != 0600 {
		_ = ops.close(f)
		return bad()
	}
	clean := func() {
		if samePendingTarget(dir, r) && ownedPendingStage(path, info) {
			_ = ops.remove(path)
		}
	}
	ops.point("stage_created")
	if ops.write(f, b) != nil {
		_ = ops.close(f)
		clean()
		return bad()
	}
	if ops.sync(f) != nil {
		_ = ops.close(f)
		clean()
		return bad()
	}
	if ops.close(f) != nil {
		clean()
		return bad()
	}
	ops.point("stage_closed")
	stage, si, e := pendingReadFile(path, pendingMaxState)
	if e != nil || !os.SameFile(info, si) || !bytes.Equal(stage, b) || !samePendingTarget(dir, r) {
		return bad()
	}
	if e = ops.replace(path, filepath.Join(dir, sessionpipeFile)); e != nil {
		return bad()
	}
	ops.point("replaced")
	next, e := loadPipeJournal(dir)
	if e != nil || !bytes.Equal(next.raw, b) {
		return bad()
	}
	return next, nil
}

func resumePending(dir string, r pendingRecord, ops pendingIO) error {
	if !pendingSupported() {
		return ErrSessionpipePlatform
	}
	g, e := presentPipeGate(dir)
	if e != nil || g.Status == "pending" {
		return ErrSessionpipePending
	}
	if r.journal.Version != 2 {
		return ErrSessionpipePending
	}
	if p := r.journal.Pending; p != nil && p.Auth {
		p.Auth = false
		if _, e = publishPending(dir, r, r.journal, ops); e != nil {
			return e
		}
	}
	if g.Status == "unauthorized" {
		return savePipeGate(dir, "ready")
	}
	return nil
}

func pendingVersion(dir string) int {
	b, _, e := pendingReadFile(filepath.Join(dir, sessionpipeFile), pendingMaxState)
	if e != nil {
		return 0
	}
	var h struct {
		Version int `json:"version"`
	}
	_ = json.Unmarshal(b, &h)
	return h.Version
}
func pendingResult(err error) error { return errors.Join(err, ErrNoRetry) }
