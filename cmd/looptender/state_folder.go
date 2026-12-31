package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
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

const stateFolderNote = "The path of this loop's state folder does not lead to the folder looptender knows as its own, so nothing was run. Resuming alone holds the loop again. Run looptender status: it says where the path leads and prints the commands that end this. Then resume."

const stateFolderUnfollowed = "a path that cannot be followed"

var errStateFolderMoved = errors.New("the loop's state folder was replaced while this was being saved, so nothing was saved; run this again")

type stateFolder struct {
	named, own, leadsTo string
	known               bool
	path                string
	registered          string
	recorded            bool
}

func (f stateFolder) where() string {
	switch {
	case f.leadsTo == stateFolderUnfollowed:
		return fmt.Sprintf("the path of the loop's state folder, %s, cannot be followed", f.named)
	case isLinkInPlace(f.named):
		return fmt.Sprintf("the path of the loop's state folder, %s, leads to another folder, %s", f.named, f.leadsTo)
	}
	return fmt.Sprintf("the path of the loop's state folder, %s, holds another folder than before", f.named)
}

func (f stateFolder) ownFolderUsed() string {
	where := f.where()
	return strings.ToUpper(where[:1]) + where[1:] + ", so its own folder is used: " + f.own + ". No check runs anything until this is settled. " + f.fix()
}

func (f stateFolder) fix() string {
	run, file := initCommandPrefix(), commandQuote(f.path)
	var b strings.Builder
	if f.recorded {
		b.WriteString("The steps below let checks go on, but the next start still refuses this configuration, because the agent may write the folder it is in: before you start the loop, move the configuration with the looptender config move command that looptender doctor prints, and start it from the copy.\n")
	}
	fmt.Fprintf(&b, "If the loop's own folder was moved or replaced, put it back at %s.", f.named)
	if f.leadsTo != stateFolderUnfollowed {
		b.WriteString(" If the folder that is there now is the loop's own, because you moved it or state_dir is a link, register it again:")
		if f.registered != "" {
			fmt.Fprintf(&b, "\n  %s registry remove --id %s", run, f.registered)
		}
		fmt.Fprintf(&b, "\n  %s registry add -c %s", run, file)
	}
	fmt.Fprintf(&b, "\nThen, if the loop is held:\n  %s resume -c %s", run, file)
	return b.String()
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

func inItsOwnParent(path, real string) bool {
	parent, err := canonicalFuturePath(filepath.Dir(path))
	return runtime.GOOS == "windows" || err == nil && filepath.Join(parent, filepath.Base(path)) == real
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
	f := stateFolder{named: dir, own: dir, path: path}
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
	entry, registered := registeredEntry(path)
	f.registered, f.recorded = entry.ID, r != nil && len(r.Files) > 0
	if registered && err == nil && at == entry.StateDir && folderInPlace(at) {
		f.own, f.known = at, true
		return f
	}
	if r != nil && r.StateFolder != "" {
		if err == nil && at == r.StateFolder {
			f.own, f.known = at, true
			return f
		}
		if named := filepath.Clean(dir); named == filepath.Clean(r.StateDir) || named == r.StateFolder {
			f.own, f.leadsTo = "", leadsTo
			if folderInPlace(r.StateFolder) {
				f.own = r.StateFolder
			}
			return f
		}
	}
	linked := isLinkInPlace(dir)
	if !linked && err == nil && !inItsOwnParent(dir, at) {
		f.own, f.leadsTo = "", at
		return f
	}
	if !registered {
		if linked {
			f.own, f.leadsTo = "", leadsTo
		} else if err == nil {
			f.own, f.known = at, true
		}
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

func openStateFolder(dir string) (root *os.Root, missing bool, err error) {
	const tries = 40
	gone := 0
	for range tries {
		if _, err := snapshot.Lstat(dir); errors.Is(err, os.ErrNotExist) {
			gone++
		}
		root, err := os.OpenRoot(dir)
		if err == nil {
			info, statErr := root.Stat(".")
			at, lstatErr := snapshot.Lstat(dir)
			real, realErr := canonicalFuturePath(dir)
			if statErr == nil && lstatErr == nil && realErr == nil && real == dir && at.IsDir() && os.SameFile(info, at) {
				return root, false, nil
			}
			root.Close()
		}
		time.Sleep(time.Millisecond)
	}
	return nil, gone == tries, errStateFolderMoved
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
		e.errf("%s refused, nothing changed: %s", command, f.where()+". "+f.fix())
	}
	return replaced
}

func saveHoldIn(dir string, maxBytes int64, validate func([]byte) error, fn func(*control.File) error) (control.File, error) {
	root, missing, err := openStateFolder(dir)
	if missing {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return control.File{}, err
		}
		root, _, err = openStateFolder(dir)
	}
	if err != nil {
		return control.File{}, err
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
