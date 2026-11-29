package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"

	"github.com/looptender/looptender/internal/state"
)

var errMemoryUpgrade = errors.New("memory upgrade unavailable")

type upgradeIdentity struct {
	File state.FileIdentity
	Mode os.FileMode
	UID  uint32
}

func upgradeID(info os.FileInfo) (upgradeIdentity, error) {
	id, ok := state.IdentityOf(info)
	uid, owned := memoryUID(info)
	if !ok || !owned {
		return upgradeIdentity{}, errMemoryUpgrade
	}
	return upgradeIdentity{id, info.Mode(), uid}, nil
}
func upgradeSameObject(a, b upgradeIdentity) bool {
	return a.File.Dev == b.File.Dev && a.File.Ino == b.File.Ino && a.Mode == b.Mode && a.UID == b.UID
}

type upgradePath struct {
	Path     string
	Original string
	Target   upgradeIdentity
	Anchors  map[string]upgradeIdentity
	Links    map[string]string
}

// The init path walker is metadata-only. Its creation plan/recorder is never used
// for an existing file. Directory size/mtime change when our temp is created;
// identity, owner, mode, links and checkout markers must nevertheless stay fixed.
func inspectUpgradePath(path string, private bool) (upgradePath, error) {
	out := upgradePath{Original: path, Anchors: map[string]upgradeIdentity{}}
	uid, ok := memoryCurrentUID()
	if !ok || !inventoryPath(path) {
		return out, errMemoryUpgrade
	}
	parent, anchors, links, err := initCreationPath(filepath.Dir(path))
	if err != nil {
		return out, errMemoryUpgrade
	}
	for p, info := range anchors {
		id, err := upgradeID(info)
		if err != nil || (id.UID != 0 && id.UID != uid) {
			return out, errMemoryUpgrade
		}
		if info.Mode()&os.ModeSymlink == 0 && info.Mode().Perm()&0022 != 0 && !(id.UID == 0 && info.IsDir() && info.Mode()&os.ModeSticky != 0) {
			return out, errMemoryUpgrade
		}
		// Exclude mutable directory timestamps from stable proposal identity.
		id.File.Size = 0
		id.File.ModNs = 0
		id.File.Nlink = 0
		out.Anchors[p] = id
	}
	pi, err := os.Lstat(parent)
	if err != nil || !pi.IsDir() {
		return out, errMemoryUpgrade
	}
	if private {
		owner, ok := memoryUID(pi)
		if !ok || owner != uid || pi.Mode().Perm() != 0700 || pi.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
			return out, errMemoryUpgrade
		}
	}
	out.Path = filepath.Join(parent, filepath.Base(path))
	out.Links = links
	info, err := os.Lstat(out.Path)
	if err != nil || !info.Mode().IsRegular() {
		return out, errMemoryUpgrade
	}
	out.Target, err = upgradeID(info)
	if err != nil || (out.Target.UID != uid && (private || out.Target.UID != 0)) {
		return out, errMemoryUpgrade
	}
	if private {
		if info.Mode().Perm() != 0600 || out.Target.File.Nlink != 1 {
			return out, errMemoryUpgrade
		}
	} else if info.Mode().Perm()&0022 != 0 {
		return out, errMemoryUpgrade
	}
	if info.Mode()&(os.ModeSetuid|os.ModeSetgid|os.ModeSticky) != 0 {
		return out, errMemoryUpgrade
	}
	return out, nil
}
func (p upgradePath) current(private bool) bool {
	q, err := inspectUpgradePath(p.Original, private)
	return err == nil && reflect.DeepEqual(p, q)
}

type upgradeFileOps struct {
	write  func(*os.File, []byte) (int, error)
	open   func(string, bool) (*os.File, error)
	sync   func(*os.File) error
	close  func(*os.File) error
	rename func(string, string) error
	remove func(string) error
	before func(string)
}

func upgradeFileDependencies() upgradeFileOps {
	return upgradeFileOps{write: (*os.File).Write, open: upgradeOpenFile, sync: (*os.File).Sync, close: (*os.File).Close, rename: os.Rename, remove: os.Remove, before: func(string) {}}
}
func upgradeRead(path string, limit int64, expected upgradeIdentity, ops upgradeFileOps) ([]byte, upgradeIdentity, error) {
	f, err := ops.open(path, false)
	if err != nil {
		return nil, upgradeIdentity{}, errMemoryUpgrade
	}
	fail := func() ([]byte, upgradeIdentity, error) {
		_ = ops.close(f)
		return nil, upgradeIdentity{}, errMemoryUpgrade
	}
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return fail()
	}
	id, err := upgradeID(st)
	if err != nil || id != expected || id.File.Size > limit {
		return fail()
	}
	raw, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return fail()
	}
	after, err := f.Stat()
	if err != nil {
		return fail()
	}
	aid, err := upgradeID(after)
	if err != nil || aid != id {
		return fail()
	}
	named, err := os.Lstat(path)
	if err != nil {
		return fail()
	}
	nid, err := upgradeID(named)
	if err != nil || nid != id {
		return fail()
	}
	if ops.close(f) != nil {
		return nil, upgradeIdentity{}, errMemoryUpgrade
	}
	return raw, id, nil
}
func upgradeHash(raw []byte) string { return fmt.Sprintf("%x", sha256.Sum256(raw)) }

type upgradeOutcome struct {
	Write   string `json:"write"`
	Phase   string `json:"phase"`
	Reason  string `json:"reason"`
	Cleanup string `json:"cleanup"`
}

func upgradeNotAttempted(reason string) upgradeOutcome {
	return upgradeOutcome{"not_attempted", "admission", reason, "none"}
}

// One attempt only. All faults are per-invocation seams, never environment hooks.
func replaceMemoryUpgrade(ctx context.Context, p upgradePath, proposed []byte, revalidate func() error, readback func() error, ops upgradeFileOps) (out upgradeOutcome) {
	out = upgradeNotAttempted("transaction_failed")
	out.Phase = "staging"
	var temp string
	var owned upgradeIdentity
	var attempted bool
	var parent *os.File
	defer func() {
		if temp != "" {
			st, err := os.Lstat(temp)
			if errors.Is(err, os.ErrNotExist) {
				out.Cleanup = "absent"
			} else {
				id, e := upgradeIDIf(st, err)
				if e != nil || !upgradeSameObject(owned, id) || !upgradeParentCurrent(p) {
					out.Cleanup = "unknown"
					out.Write = "outcome_unknown"
				} else if ops.remove(temp) != nil {
					out.Cleanup = "unknown"
					out.Write = "outcome_unknown"
				} else {
					out.Cleanup = "removed"
					if parent == nil || ops.sync(parent) != nil {
						out.Cleanup = "unknown"
						out.Write = "outcome_unknown"
					}
				}
			}
		}
		if parent != nil && ops.close(parent) != nil {
			out.Write = "outcome_unknown"
			out.Reason = "parent_close_failed"
		}
		if attempted && out.Write != "replaced_verified" {
			out.Write = "outcome_unknown"
		}
	}()
	if !p.current(true) {
		out.Reason = "path_changed"
		return
	}
	var err error
	parent, err = ops.open(filepath.Dir(p.Path), false)
	if err != nil {
		out.Reason = "parent_unavailable"
		return
	}
	ps, err := parent.Stat()
	if err != nil {
		return
	}
	pid, err := upgradeID(ps)
	anchor := p.Anchors[filepath.Dir(p.Path)]
	if err != nil || !ps.IsDir() || !upgradeSameObject(anchor, pid) {
		return
	}
	name, err := upgradeTempName()
	if err != nil {
		return
	}
	ops.before("before_staging")
	if ctx.Err() != nil {
		out.Reason = "cancelled"
		return
	}
	temp = filepath.Join(filepath.Dir(p.Path), name)
	f, err := ops.open(temp, true)
	if err != nil {
		temp = ""
		return
	}
	st, err := f.Stat()
	if err == nil {
		owned, err = upgradeID(st)
	}
	if err != nil || !st.Mode().IsRegular() || owned.Mode.Perm() != 0600 || owned.UID != p.Target.UID || owned.File.Nlink != 1 {
		_ = ops.close(f)
		out.Write = "outcome_unknown"
		return
	}
	ops.before("temp_created")
	named, e := os.Lstat(temp)
	nid, e := upgradeIDIf(named, e)
	if e != nil || nid != owned {
		_ = ops.close(f)
		out.Write = "outcome_unknown"
		return
	}
	n, err := ops.write(f, proposed)
	if err != nil || n != len(proposed) {
		_ = ops.close(f)
		return
	}
	raw, err := io.ReadAll(io.NewSectionReader(f, 0, int64(len(proposed))+1))
	if err != nil || upgradeHash(raw) != upgradeHash(proposed) {
		_ = ops.close(f)
		return
	}
	if ops.sync(f) != nil {
		_ = ops.close(f)
		return
	}
	writtenInfo, writtenErr := f.Stat()
	writtenID, writtenErr := upgradeIDIf(writtenInfo, writtenErr)
	if writtenErr != nil || !upgradeSameObject(owned, writtenID) || writtenID.File.Nlink != 1 {
		_ = ops.close(f)
		out.Write = "outcome_unknown"
		return
	}
	owned = writtenID
	if ops.close(f) != nil {
		out.Reason = "temp_close_failed"
		return
	}
	ops.before("before_revalidate")
	out.Phase = "revalidation"
	if revalidate() != nil || !p.current(true) {
		out.Reason = "source_changed"
		return
	}
	raw, id, err := upgradeRead(temp, int64(len(proposed)), owned, ops)
	if err != nil || !upgradeSameObject(owned, id) || id.File.Nlink != 1 || upgradeHash(raw) != upgradeHash(proposed) {
		out.Reason = "temp_changed"
		return
	}
	owned = id
	ops.before("before_rename")
	// Final name/parent checks after the test seam as well as before validation.
	if !p.current(true) {
		out.Reason = "path_changed"
		return
	}
	st, err = os.Lstat(temp)
	id, err = upgradeIDIf(st, err)
	if err != nil || id != owned {
		out.Reason = "temp_changed"
		return
	}
	// Observe cancellation after all prepublication work and before the first
	// rename attempt. Cancellation racing the syscall remains an unknown outcome.
	if ctx.Err() != nil {
		out.Reason = "cancelled"
		return
	}
	out.Phase = "publication"
	attempted = true
	if ops.rename(temp, p.Path) != nil {
		out.Reason = "rename_failed"
		return
	}
	// Never remove a name after the rename attempt: an error can have published,
	// and a successful rename can be followed by somebody else's new temp name.
	temp = ""
	if ops.sync(parent) != nil {
		out.Reason = "directory_sync_failed"
		return
	}
	if ops.close(parent) != nil {
		parent = nil
		out.Reason = "parent_close_failed"
		return
	}
	parent = nil
	ops.before("readback")
	out.Phase = "readback"
	current, err := inspectUpgradePath(p.Original, true)
	if err != nil || current.Target != owned || !reflect.DeepEqual(current.Anchors, p.Anchors) || !reflect.DeepEqual(current.Links, p.Links) {
		out.Reason = "readback_changed"
		return
	}
	raw, id, err = upgradeRead(p.Path, int64(len(proposed)), owned, ops)
	if err != nil || id != owned || upgradeHash(raw) != upgradeHash(proposed) || readback() != nil {
		out.Reason = "readback_unavailable"
		return
	}
	out = upgradeOutcome{"replaced_verified", "complete", "", "absent"}
	return
}
func upgradeIDIf(st os.FileInfo, err error) (upgradeIdentity, error) {
	if err != nil || st == nil {
		return upgradeIdentity{}, errMemoryUpgrade
	}
	return upgradeID(st)
}
func upgradeParentCurrent(p upgradePath) bool {
	parent, anchors, links, err := initCreationPath(filepath.Dir(p.Original))
	if err != nil || parent != filepath.Dir(p.Path) || !reflect.DeepEqual(links, p.Links) || len(anchors) != len(p.Anchors) {
		return false
	}
	for path, st := range anchors {
		id, e := upgradeID(st)
		if e != nil || !upgradeSameObject(id, p.Anchors[path]) {
			return false
		}
	}
	return true
}
