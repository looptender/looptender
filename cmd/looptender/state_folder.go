package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/report"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const stateFolderNote = "The path of this loop's state folder does not lead to the folder looptender knows as its own, so nothing was run. Resuming alone holds the loop again. To go on, put the loop's own folder back at that path, then resume. If you moved the folder yourself, or state_dir is a link, name the folder itself in state_dir, move the configuration with looptender config move if looptender doctor then prints that command, start the loop again, then resume."

const stateFolderUnfollowed = "a path that cannot be followed"

var errStateFolderMoved = errors.New("the loop's state folder was replaced while this was being saved, so nothing was saved; run this again")

type stateFolder struct {
	named, own, leadsTo string
	known               bool
}

func (f stateFolder) replaced() bool { return f.leadsTo != "" }

func isLinkInPlace(path string) bool {
	info, err := snapshot.Lstat(path)
	return err == nil && info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0
}

func folderInPlace(path string) bool {
	real, err := canonicalFuturePath(path)
	if err != nil || real != path {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}

func samePastRootLink(path, real string) bool {
	path = filepath.Clean(path)
	for top := path; ; top = filepath.Dir(top) {
		parent := filepath.Dir(top)
		if parent == top {
			return path == real
		}
		if filepath.Dir(parent) != parent {
			continue
		}
		at, err := filepath.EvalSymlinks(top)
		return err == nil && filepath.Join(at, strings.TrimPrefix(path, top)) == real
	}
}

func stateFolderOf(path string, r *configRecord, dir string) stateFolder {
	f := stateFolder{named: dir, own: dir}
	if dir == "" {
		return f
	}
	if r != nil && r.unreadable {
		r = nil
	}
	at, err := canonicalFuturePath(dir)
	leadsTo := at
	if err != nil {
		leadsTo = stateFolderUnfollowed
	}
	if r != nil && r.StateFolder != "" {
		if err == nil && at == r.StateFolder {
			f.own, f.known = at, true
			return f
		}
		if filepath.Clean(dir) == filepath.Clean(r.StateDir) {
			f.own, f.leadsTo = "", leadsTo
			if folderInPlace(r.StateFolder) {
				f.own = r.StateFolder
			}
			return f
		}
	}
	linked := isLinkInPlace(dir)
	entry, registered := registeredEntry(path)
	if !registered {
		if linked {
			f.own, f.leadsTo = "", leadsTo
		} else if err == nil {
			f.own, f.known = at, true
		}
		return f
	}
	if err == nil && at == entry.StateDir && !(r != nil && linked) {
		f.own, f.known = at, true
		return f
	}
	moved, movedErr := canonicalFuturePath(entry.StateDir)
	if err == nil && movedErr == nil && at == moved && !linked && !isLinkInPlace(entry.StateDir) && (r == nil || samePastRootLink(dir, at)) {
		f.own, f.known = at, true
		return f
	}
	if !linked && movedErr == nil && moved == entry.StateDir {
		if err == nil {
			f.own = at
		}
		return f
	}
	f.own, f.leadsTo = "", leadsTo
	if folderInPlace(entry.StateDir) {
		f.own = entry.StateDir
	}
	return f
}

func replacedStateFolder(cfg *config.Config, r *configRecord) (stateFolder, bool) {
	if f := stateFolderOf(cfg.Path(), r, cfg.Loop.StateDir); f.replaced() {
		return f, true
	}
	if _, named, _, err := config.MainFile(cfg.Path()); err == nil && filepath.Clean(named) != filepath.Clean(cfg.Loop.StateDir) {
		if f := stateFolderOf(cfg.Path(), r, named); f.replaced() && f.own == cfg.Loop.StateDir {
			return f, true
		}
	}
	return stateFolder{}, false
}

func registeredEntry(path string) (registry.Entry, bool) {
	reg, err := registryDirectory("")
	if err != nil {
		return registry.Entry{}, false
	}
	path, err = canonicalFuturePath(path)
	if err != nil {
		return registry.Entry{}, false
	}
	entries, err := registry.Load(reg)
	if err != nil {
		return registry.Entry{}, false
	}
	i := slices.IndexFunc(entries.Entries, func(entry registry.Entry) bool {
		at, err := canonicalFuturePath(entry.ConfigPath)
		return err == nil && at == path
	})
	if i < 0 {
		return registry.Entry{}, false
	}
	return entries.Entries[i], true
}

func openStateFolder(dir string) (*os.Root, error) {
	if _, err := snapshot.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	for range 40 {
		root, err := os.OpenRoot(dir)
		if err == nil {
			info, statErr := root.Stat(".")
			at, lstatErr := snapshot.Lstat(dir)
			real, realErr := canonicalFuturePath(dir)
			if statErr == nil && lstatErr == nil && realErr == nil && real == dir && at.IsDir() && os.SameFile(info, at) {
				return root, nil
			}
			root.Close()
		}
		time.Sleep(time.Millisecond)
	}
	return nil, errStateFolderMoved
}

func stateFolderNotice(path string) string {
	if real, err := canonicalFuturePath(path); err == nil {
		path = real
	}
	sum := sha256.Sum256([]byte(path))
	file, err := userdir.State("state-folder-notices", hex.EncodeToString(sum[:]))
	if err != nil {
		return ""
	}
	return file
}

func forgetStateFolderNotice(path string) {
	if file := stateFolderNotice(path); file != "" {
		_ = os.Remove(file)
	}
}

func noticeLostStateFolder(ctx context.Context, path, loop string) {
	file := stateFolderNotice(path)
	if file == "" || os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Close()
	self := &config.Config{Loop: config.Loop{Name: loop, StateDir: file}}
	awayForward(ctx, self, report.Event{Type: "await_user", Loop: loop, Text: stateFolderNote, At: time.Now().UTC(), Data: map[string]any{"hold": configChangedReason}})
}

func refuseReplacedStateFolder(e env, cfg *config.Config, command string) bool {
	f, replaced := replacedStateFolder(cfg, loadConfigRecord(cfg.Path()))
	if replaced {
		e.errf("%s refused, nothing changed: %s", command, fmt.Sprintf(stateFolderRefused, f.named, f.leadsTo))
	}
	return replaced
}

func saveHoldIn(dir string, maxBytes int64, validate func([]byte) error, fn func(*control.File) error) (control.File, error) {
	root, err := openStateFolder(dir)
	if err != nil {
		return control.File{}, err
	}
	if root == nil {
		return control.UpdateChecked(dir, fn)
	}
	defer root.Close()
	return control.UpdateHoldIn(root, maxBytes, validate, fn)
}

func holdFolder(cfg *config.Config) (string, error) {
	f := loadConfigRecord(cfg.Path()).folder(cfg.Path(), cfg.Loop.StateDir)
	if f.replaced() {
		return "", errStateFolderMoved
	}
	return f.own, nil
}
