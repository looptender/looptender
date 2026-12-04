package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prready"
	"github.com/looptender/looptender/internal/snapshot"
)

var errDelivery = errors.New("delivery_unavailable")
var deliveryDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

func deliveryHash(b []byte) string { h := sha256.Sum256(b); return hex.EncodeToString(h[:]) }

// Point-in-time correspondence under cooperating tick/control writers, not
// hostile-namespace protection. No creating lock API or directory setup here.
type deliveryLocation struct {
	path, address string
	info          os.FileInfo
}

func deliveryLocate(path string) (deliveryLocation, error) {
	l := deliveryLocation{path: path}
	i, e := os.Lstat(path)
	if e != nil || !i.IsDir() || i.Mode()&os.ModeSymlink != 0 {
		return l, errDelivery
	}
	a, e := filepath.EvalSymlinks(path)
	if e != nil {
		return l, errDelivery
	}
	a, e = filepath.Abs(a)
	if e != nil {
		return l, errDelivery
	}
	l.info = i
	l.address = a
	return l, nil
}
func (l deliveryLocation) check() error {
	now, e := deliveryLocate(l.path)
	if e != nil || l.address != now.address || !os.SameFile(l.info, now.info) {
		return errDelivery
	}
	return nil
}
func deliveryRead(path string, limit int) ([]byte, error) {
	before, e := snapshot.LstatRecord(path)
	if e != nil {
		return nil, e
	}
	if !before.Mode().IsRegular() || before.Size() > int64(limit) {
		return nil, errDelivery
	}
	f, e := snapshot.OpenRecord(path)
	if e != nil {
		return nil, e
	}
	info, e := f.Stat()
	if e != nil || !info.Mode().IsRegular() || !os.SameFile(before, info) || info.Size() > int64(limit) {
		return nil, errors.Join(errDelivery, f.Close())
	}
	b, e := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	ce := f.Close()
	if e != nil || ce != nil || len(b) > limit {
		return nil, errDelivery
	}
	after, e := snapshot.LstatRecord(path)
	if e != nil || !os.SameFile(before, after) {
		return nil, errDelivery
	}
	return b, nil
}
func deliveryControl(cfg *config.Config) (control.File, []byte, error) {
	var c control.File
	b, e := deliveryRead(filepath.Join(cfg.Loop.StateDir, control.FileName), 256<<10)
	if e != nil {
		return c, nil, errDelivery
	}
	if len(bytes.TrimSpace(b)) == 0 || bytes.TrimSpace(b)[0] != '{' || json.Unmarshal(b, &c) != nil || control.CheckOwner(c, "", false) != nil {
		return c, nil, errDelivery
	}
	return c, b, nil
}
func deliveryFence(cfg *config.Config, c control.File) error {
	if cfg.Path() == "" || !deliveryDigest.MatchString(cfg.SourcesDigest()) || cfg.CheckSources() != nil || control.CheckTransferReady(c) != nil {
		return errDelivery
	}
	if c.BBTarget != "" && (!transferThreadID.MatchString(c.BBTarget) || cfg.Loop.Adapter != "bb" || cfg.Loop.BB == nil || cfg.Loop.BB.Thread != c.BBTarget) {
		return errDelivery
	}
	return nil
}

type deliveryHandle interface {
	FileInfo() (os.FileInfo, error)
	Release() error
}
type deliveryOps struct {
	hold   func(string) (deliveryHandle, error)
	before func(string)
	write  func(string, []byte, func() error) error
}

func realDeliveryOps() deliveryOps {
	return deliveryOps{hold: func(p string) (deliveryHandle, error) { return lock.HoldFile(p) }, before: func(string) {}, write: deliveryWrite}
}

// Surfaces primary and secondary close/remove failures. Temp ownership is local;
// no recovery scan, parent creation, directory fsync or rollback guarantee.
type deliveryFileOps struct {
	write   func(*os.File, []byte) error
	chmod   func(*os.File, os.FileMode) error
	sync    func(*os.File) error
	close   func(*os.File) error
	replace func(string, string) error
	remove  func(string) error
}

func realDeliveryFileOps() deliveryFileOps {
	return deliveryFileOps{snapshot.Write, (*os.File).Chmod, (*os.File).Sync, (*os.File).Close, snapshot.ReplaceAtomic, os.Remove}
}
func deliveryWrite(path string, b []byte, check func() error) error {
	return deliveryWriteWith(path, b, check, realDeliveryFileOps())
}
func deliveryWriteWith(path string, b []byte, check func() error, ops deliveryFileOps) (err error) {
	if len(b) > prready.DeliveryMaxBytes || check() != nil {
		return errDelivery
	}
	f, e := os.CreateTemp(filepath.Dir(path), "."+prready.DeliveryFile+"-*")
	if e != nil {
		return errDelivery
	}
	name := f.Name()
	closed := false
	published := false
	defer func() {
		if !closed {
			err = errors.Join(err, ops.close(f))
		}
		if !published {
			if e := ops.remove(name); e != nil && !errors.Is(e, os.ErrNotExist) {
				err = errors.Join(err, e)
			}
		}
	}()
	if e = ops.write(f, b); e != nil {
		return e
	}
	if e = ops.chmod(f, 0600); e != nil {
		return e
	}
	if e = ops.sync(f); e != nil {
		return e
	}
	closed = true
	if e = ops.close(f); e != nil {
		return e
	}
	if check() != nil {
		return errDelivery
	}
	if e = ops.replace(name, path); e != nil {
		return e
	}
	published = true
	return nil
}

type deliveryTransaction struct {
	cfg        *config.Config
	ops        deliveryOps
	loc        deliveryLocation
	dir        *os.File
	handles    []deliveryHandle
	infos      []os.FileInfo
	paths      []string
	ctl        control.File
	controlRaw []byte
	record     *prready.DeliveryRecord
	raw        []byte
}

func openDelivery(cfg *config.Config, ops deliveryOps) (tx *deliveryTransaction, err error) {
	t := &deliveryTransaction{cfg: cfg, ops: ops}
	defer func() {
		if err != nil {
			err = errors.Join(err, t.close())
		}
	}()
	t.loc, err = deliveryLocate(cfg.Loop.StateDir)
	if err != nil {
		return nil, err
	}
	t.dir, err = os.Open(cfg.Loop.StateDir)
	if err != nil {
		return nil, errDelivery
	}
	di, e := t.dir.Stat()
	if e != nil || !os.SameFile(t.loc.info, di) {
		return nil, errDelivery
	}
	for _, name := range []string{lock.Tick, lock.Control} {
		p := filepath.Join(cfg.Loop.StateDir, name+".lock")
		before, e := os.Lstat(p)
		if e != nil || !before.Mode().IsRegular() {
			return nil, errDelivery
		}
		ops.before("before_hold_" + name)
		h, e := ops.hold(p)
		if e != nil {
			return nil, errDelivery
		}
		t.handles = append(t.handles, h)
		t.infos = append(t.infos, before)
		t.paths = append(t.paths, p)
		if t.check() != nil {
			return nil, errDelivery
		}
	}
	t.ctl, t.controlRaw, err = deliveryControl(cfg)
	if err != nil || deliveryFence(cfg, t.ctl) != nil || control.CheckOwner(t.ctl, os.Getenv("BB_THREAD_ID"), false) != nil {
		return nil, errDelivery
	}
	t.raw, err = deliveryRead(filepath.Join(cfg.Loop.StateDir, prready.DeliveryFile), prready.DeliveryMaxBytes)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	} else if err != nil {
		return nil, errDelivery
	} else {
		r, e := prready.DecodeDeliveryRecord(t.raw)
		if e != nil || r.Loop != cfg.Loop.Name {
			return nil, errDelivery
		}
		t.record = &r
	}
	return t, nil
}
func (t *deliveryTransaction) check() error {
	if t.loc.check() != nil {
		return errDelivery
	}
	di, e := t.dir.Stat()
	if e != nil || !os.SameFile(di, t.loc.info) {
		return errDelivery
	}
	for i, h := range t.handles {
		held, e := h.FileInfo()
		current, se := os.Lstat(t.paths[i])
		if e != nil || se != nil || !current.Mode().IsRegular() || !os.SameFile(held, t.infos[i]) || !os.SameFile(held, current) {
			return errDelivery
		}
	}
	if t.cfg.Path() == "" || !deliveryDigest.MatchString(t.cfg.SourcesDigest()) || t.cfg.CheckSources() != nil {
		return errDelivery
	}
	return nil
}
func (t *deliveryTransaction) close() error {
	var e error
	for i := len(t.handles) - 1; i >= 0; i-- {
		e = errors.Join(e, t.handles[i].Release())
	}
	t.handles = nil
	if t.dir != nil {
		e = errors.Join(e, t.dir.Close())
		t.dir = nil
	}
	return e
}
func (t *deliveryTransaction) save(r prready.DeliveryRecord) error {
	b, e := prready.EncodeDeliveryRecord(r)
	if e != nil {
		return errDelivery
	}
	t.ops.before("before_save")
	return t.ops.write(filepath.Join(t.loc.path, prready.DeliveryFile), b, t.check)
}
