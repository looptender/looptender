package runner

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	loopTurnVersion  = 1
	loopTurnEndLimit = 3 * time.Second
)

var loopTurnDir = func() (string, error) { return userdir.State("running-turns") }

func SetLoopTurnDirForTest(defaultHome, dir string) {
	if !testing.Testing() {
		panic("runner: SetLoopTurnDirForTest called outside a test binary")
	}
	find := loopTurnDir
	loopTurnDir = func() (string, error) {
		usual, err := find()
		if err != nil {
			return "", err
		}
		if rel, err := filepath.Rel(defaultHome, usual); err != nil || !filepath.IsLocal(rel) {
			return usual, nil
		}
		return dir, nil
	}
}

type LoopTurn struct {
	Version  int       `json:"version"`
	StateDir string    `json:"stateDir"`
	Route    string    `json:"route"`
	Key      string    `json:"key"`
	PID      int       `json:"pid"`
	At       time.Time `json:"at"`
}

func loopTurnPath(stateDir string) (real, file string, err error) {
	if real, err = filepath.Abs(stateDir); err != nil {
		return "", "", err
	}
	if real, err = filepath.EvalSymlinks(real); err != nil {
		return "", "", err
	}
	dir, err := loopTurnDir()
	if err != nil {
		return "", "", err
	}
	sum := sha256.Sum256([]byte(real))
	return real, filepath.Join(dir, hex.EncodeToString(sum[:])+".json"), nil
}

func IsLoopTurnNote(path string, dir bool) bool {
	notes, err := loopTurnDir()
	if err != nil {
		return false
	}
	if dir {
		rel, err := filepath.Rel(path, notes)
		return err == nil && filepath.IsLocal(rel)
	}
	sum, isNote := strings.CutSuffix(filepath.Base(path), ".json")
	raw, err := hex.DecodeString(sum)
	return isNote && err == nil && len(raw) == sha256.Size && filepath.Dir(path) == notes
}

func (d Dir) noteLoopTurn(key string, pid int, at time.Time) {
	targets, route := filepath.Split(filepath.Clean(string(d)))
	targets = filepath.Clean(targets)
	if filepath.Base(targets) != "targets" {
		return
	}
	real, file, err := loopTurnPath(filepath.Dir(targets))
	if err != nil {
		return
	}
	raw, err := json.Marshal(LoopTurn{Version: loopTurnVersion, StateDir: real, Route: route, Key: key, PID: pid, At: at})
	if err != nil || os.MkdirAll(filepath.Dir(file), 0o700) != nil {
		return
	}
	_ = snapshot.WriteFileAtomic(file, append(raw, '\n'), 0o600, false)
}

func ForgetLoopTurnExcept(stateDir, route string) {
	_, file, err := loopTurnPath(stateDir)
	if err != nil {
		return
	}
	if t, err := readLoopTurn(file); err == nil && t.Route != route {
		_ = os.Remove(file)
	}
}

func readLoopTurn(file string) (LoopTurn, error) {
	var t LoopTurn
	raw, err := snapshot.ReadRecord(file)
	if err != nil {
		return t, err
	}
	return t, json.Unmarshal(raw, &t)
}

func RunningLoopTurn(stateDir, route string) (LoopTurn, bool) {
	real, file, err := loopTurnPath(stateDir)
	if err != nil {
		return LoopTurn{}, false
	}
	t, err := readLoopTurn(file)
	if err != nil {
		return LoopTurn{}, false
	}
	if t.Version != loopTurnVersion || t.StateDir != real || t.Route != route || !filepath.IsLocal(route) || filepath.Base(route) != route || route == "." || !validStopID(t.Key) || !alive(t.PID) {
		return LoopTurn{}, false
	}
	if boot, ok := machineStarted(); ok && t.At.Before(boot.Add(-bootSlack)) {
		return LoopTurn{}, false
	}
	folder, err := t.open()
	if err != nil {
		return LoopTurn{}, false
	}
	defer folder.Close()
	if _, err := folder.Lstat("exit"); !errors.Is(err, os.ErrNotExist) {
		return LoopTurn{}, false
	}
	return t, true
}

var errMovedTurnFolder = errors.New("runner: the turn folder is not the one the loop's turn was started in")

func (t LoopTurn) open() (*os.Root, error) {
	folder, err := os.OpenRoot(t.StateDir)
	if err != nil {
		return nil, err
	}
	at, err := snapshot.Lstat(t.StateDir)
	if real, linkErr := filepath.EvalSymlinks(t.StateDir); err != nil || linkErr != nil || real != t.StateDir || !sameFolder(folder, at) {
		folder.Close()
		return nil, errMovedTurnFolder
	}
	for _, name := range []string{"targets", t.Route} {
		next, err := folder.OpenRoot(name)
		if err != nil {
			folder.Close()
			return nil, err
		}
		at, err := folder.Lstat(name)
		folder.Close()
		if err != nil || !sameFolder(next, at) {
			next.Close()
			return nil, errMovedTurnFolder
		}
		folder = next
	}
	return folder, nil
}

func sameFolder(folder *os.Root, at os.FileInfo) bool {
	info, err := folder.Stat(".")
	return err == nil && at.IsDir() && os.SameFile(info, at)
}

func LoopTurnsEnded(ctx context.Context, turns []LoopTurn) []bool {
	ended, left := make([]bool, len(turns)), len(turns)
	ctx, cancel := context.WithTimeout(ctx, loopTurnEndLimit)
	defer cancel()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		for i, t := range turns {
			if !ended[i] && turnProcessesGone(t.PID) {
				ended[i] = true
				left--
			}
		}
		if left == 0 {
			return ended
		}
		select {
		case <-ctx.Done():
			return ended
		case <-tick.C:
		}
	}
}

func (t LoopTurn) End(ctx context.Context) (asked, ended bool) {
	if ctx.Err() != nil || t.Ask() != nil {
		return false, false
	}
	return true, LoopTurnsEnded(ctx, []LoopTurn{t})[0]
}

func (t LoopTurn) Ask() error {
	folder, err := t.open()
	if err != nil {
		return err
	}
	defer folder.Close()
	request, err := randomStopID()
	if err != nil {
		return err
	}
	raw, err := json.Marshal(stopMessage{Key: t.Key, Request: request})
	if err != nil {
		return err
	}
	name := ".stop-" + request[:16]
	f, err := folder.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(raw)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = folder.Rename(name, "stop-request.json")
	}
	if err != nil {
		_ = folder.Remove(name)
	}
	return err
}
