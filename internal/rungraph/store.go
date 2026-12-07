package rungraph

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

type Availability string

const (
	Available   Availability = "available"
	Missing     Availability = "missing"
	Unsupported Availability = "unsupported"
	Corrupt     Availability = "corrupt"
)

var ErrUnavailable = errors.New("run reference record unavailable; discovery evidence is incomplete")

const lockName = "graph"

func NewID(prefix string) (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", ErrUnavailable
	}
	return prefix + hex.EncodeToString(b[:]), nil
}

func Load(dir string) (Graph, Availability) {
	path := filepath.Join(dir, FileName)
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return Graph{}, Missing
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > MaxBytes {
		return Graph{}, Corrupt
	}
	f, err := control.OpenPrivateSnapshot(path)
	if errors.Is(err, os.ErrNotExist) {
		return Graph{}, Missing
	}
	if err != nil {
		return Graph{}, Corrupt
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil || len(b) > MaxBytes {
		return Graph{}, Corrupt
	}
	var version struct {
		SchemaVersion int `json:"schemaVersion"`
	}
	if json.Unmarshal(b, &version) != nil || version.SchemaVersion < 1 {
		return Graph{}, Corrupt
	}
	if version.SchemaVersion > SchemaVersion {
		return Graph{}, Unsupported
	}
	var g Graph
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&g) != nil || d.Decode(new(any)) != io.EOF || !g.valid() {
		return Graph{}, Corrupt
	}
	return g, Available
}

func Update(dir string, now time.Time, fn func(*Graph) (bool, error)) error {
	return updateGraph(dir, now, true, fn)
}

func UpdateExisting(dir string, now time.Time, fn func(*Graph) (bool, error)) error {
	if info, err := os.Lstat(filepath.Join(dir, lockName+".lock")); err != nil || !info.Mode().IsRegular() {
		return nil
	}
	return updateGraph(dir, now, false, fn)
}

func updateGraph(dir string, now time.Time, create bool, fn func(*Graph) (bool, error)) error {
	var l *lock.Lock
	var err error
	for try := 0; ; try++ {
		if l, err = lock.AcquireNamed(dir, lockName); err == nil {
			break
		}
		if !errors.Is(err, lock.ErrHeld) || try == 20 {
			return ErrUnavailable
		}
		time.Sleep(5 * time.Millisecond)
	}
	defer l.Release()
	g, availability := Load(dir)
	switch availability {
	case Missing:
		if !create {
			return nil
		}
		id, err := NewID("supervision_")
		if err != nil {
			return err
		}
		g = Graph{SchemaVersion: SchemaVersion, LoopID: id}
	case Available:
	default:
		if !create {
			return nil
		}
		return ErrUnavailable
	}
	changed, err := fn(&g)
	if err != nil || !changed {
		return err
	}
	g.UpdatedAt, g.SchemaVersion = now.UTC(), SchemaVersion
	g.trim()
	g.index = nil
	g.Registrations = append([]Registration{}, g.Registrations...)
	g.Runs = append([]Run{}, g.Runs...)
	g.Attempts = append([]Attempt{}, g.Attempts...)
	g.Links = append([]Link{}, g.Links...)
	g.Unrecorded = append([]Unrecorded{}, g.Unrecorded...)
	if g.Waiting != nil {
		g.Waiting.Children = append([]Child{}, g.Waiting.Children...)
	}
	if !g.valid() {
		return ErrUnavailable
	}
	b, err := json.Marshal(g)
	if err != nil || len(b)+1 > MaxBytes {
		return ErrUnavailable
	}
	if control.WritePrivateFile(filepath.Join(dir, FileName), append(b, '\n')) != nil {
		return ErrUnavailable
	}
	return nil
}

func GateOf(f control.File) Gate {
	return Gate{Enabled: f.Gate().Enabled, Paused: f.Paused, Stop: f.Stop, AwaitingUser: f.AwaitingUser, Completed: f.Completed, PendingTransfer: f.PendingTransfer != nil}
}
