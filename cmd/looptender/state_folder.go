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

const maxLinks = 4096

const (
	stateFolderCheck = "loop.state_folder"
	savedHoldCheck   = "loop.saved_hold"
)

const stateFolderMovedText = "the loop's state folder was replaced while this was being saved"

var errStateFolderMoved = errors.New(stateFolderMovedText + ", so nothing was saved; run this again")

func holdRefusal(err error) string {
	if errors.Is(err, errStateFolderMoved) {
		return stateFolderMovedText
	}
	return err.Error()
}

type stateFolder struct {
	named, own, leadsTo string
	known               bool
	path                string
	registered          string
	recorded            bool
	link                string
	unknown             bool
}

func (f stateFolder) where() string {
	switch {
	case f.leadsTo == stateFolderUnfollowed:
		return fmt.Sprintf("the path of the loop's state folder, %s, cannot be followed", f.named)
	case f.unknown && f.link != "" && !isLinkInPlace(f.named):
		why := "the loop is not registered"
		if f.registered != "" {
			why = "the loop's registration names the same path or a folder that is not in its place"
		}
		return fmt.Sprintf("the path of the loop's state folder, %s, goes through a link, %s, to %s, and %s, so looptender cannot tell whether that folder is the loop's own", f.named, f.link, f.leadsTo, why)
	case isLinkInPlace(f.named), f.link != "":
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

func ownLinks(path string) []string {
	path, err := filepath.Abs(path)
	if err != nil {
		return nil
	}
	root := filepath.VolumeName(path) + string(filepath.Separator)
	split := func(p string) []string { return strings.Split(filepath.Clean(p), string(filepath.Separator)) }
	left := split(strings.TrimPrefix(path, root))
	at := root
	var links []string
	for range maxLinks {
		if len(left) == 0 {
			break
		}
		name := left[0]
		left = left[1:]
		switch name {
		case "", ".":
			continue
		case "..":
			at = filepath.Dir(at)
			continue
		}
		next := filepath.Join(at, name)
		if !isLinkInPlace(next) {
			at = next
			continue
		}
		target, err := os.Readlink(next)
		if err != nil || !systemLink(at, root) {
			links = append(links, next)
		}
		if err != nil {
			at = next
			continue
		}
		if filepath.IsAbs(target) {
			at = root
			target = strings.TrimPrefix(target, filepath.VolumeName(target)+string(filepath.Separator))
		}
		left = append(split(target), left...)
	}
	return links
}

func systemLink(parent, root string) bool { return parent == root || onlySystemWrites(parent) }

func looseLink(config, dir string) (loose string, shared bool) {
	of := ownLinks(config)
	links := ownLinks(dir)
	for _, link := range links {
		if !slices.ContainsFunc(of, func(shared string) bool { return isSameFolder(shared, link) }) {
			return link, false
		}
	}
	return "", len(links) > 0
}

func isSameFolder(a, b string) bool {
	return a == b || sameEntry(a, b) && spelledOnDisk(a) == spelledOnDisk(b)
}

func sameEntry(a, b string) bool {
	at, err := snapshot.Lstat(a)
	other, otherErr := snapshot.Lstat(b)
	return err == nil && otherErr == nil && os.SameFile(at, other)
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
	if registered && err == nil && isSameFolder(at, entry.StateDir) && folderInPlace(entry.StateDir) {
		f.own, f.known = entry.StateDir, true
		return f
	}
	loose, shared := looseLink(path, dir)
	f.link = loose
	if r != nil && r.StateFolder != "" {
		if err == nil && isSameFolder(at, r.StateFolder) {
			f.own, f.known = r.StateFolder, true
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
	if loose == "" && err == nil {
		moved, movedErr := canonicalFuturePath(entry.StateDir)
		switch {
		case !inItsOwnParent(dir, at):
			f.own, f.leadsTo = "", at
			return f
		case !registered, movedErr == nil && moved == at:
			f.own, f.known = at, !shared
			return f
		case movedErr == nil && moved == entry.StateDir:
			f.own = at
			return f
		}
	}
	if loose == "" && err != nil && !registered {
		return f
	}
	f.own, f.leadsTo = "", leadsTo
	if registered && folderInPlace(entry.StateDir) {
		f.own = entry.StateDir
	}
	f.unknown = f.own == ""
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
	entries := registeredEntries()
	named, target := namedPaths(path), ""
	path, err := canonicalFuturePath(path)
	if err == nil {
		target = path
	}
	for _, name := range named {
		if entry, ok := entryAt(entries, name, target); ok {
			return entry, true
		}
	}
	if err != nil {
		return registry.Entry{}, false
	}
	i := slices.IndexFunc(entries, func(entry registry.Entry) bool {
		at, err := canonicalFuturePath(entry.ConfigPath)
		return err == nil && isSameFolder(at, path)
	})
	if i < 0 {
		return registry.Entry{}, false
	}
	return entries[i], true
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

func noticeLostStateFolder(ctx context.Context, path, loop string, cfg *config.Config) {
	file := stateFolderNotice(path)
	if file == "" || os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	f, err := os.OpenFile(file, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Close()
	if cfg != nil {
		reportLostStateFolder(ctx, cfg)
	}
	self := &config.Config{Loop: config.Loop{Name: loop, StateDir: file}}
	awayForward(ctx, self, report.Event{Type: "await_user", Loop: loop, Text: stateFolderNote, At: time.Now().UTC(), Data: map[string]any{"hold": configChangedReason}})
}

func refuseReplacedStateFolder(e env, cfg *config.Config, command string) bool {
	f, replaced := replacedStateFolder(cfg, loadConfigRecord(cfg.Path()))
	if replaced {
		e.errf("%s refused, nothing changed: %s", command, f.where()+". "+f.fix())
	}
	return replaced || refuseUnsettledHold(e, cfg, command)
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
