package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	coordinatorLaunchesPerDay  = 6
	coordinatorLaunchesFile    = "launches.json"
	coordinatorLaunchesLock    = "launch"
	coordinatorLaunchesVersion = 1
	coordinatorLaunchesKeep    = 200
	coordinatorLaunchesMax     = 1 << 20

	coordinatorLaunchStarted   = "started"
	coordinatorLaunchDone      = "done"
	coordinatorLaunchFailed    = "failed"
	coordinatorLaunchUncertain = "uncertain"
)

var errCoordinatorLaunchBusy = errors.New("another coordinator launch is running on this device")

var coordinatorLaunchesDir = func() (string, error) { return userdir.State("coordinator-launches") }

type coordinatorLaunchStep struct {
	Step    string `json:"step"`
	Outcome string `json:"outcome"`
	Detail  string `json:"detail,omitempty"`
}

type coordinatorLaunchEntry struct {
	ID          string                  `json:"id"`
	At          time.Time               `json:"at"`
	Loop        string                  `json:"loop"`
	Project     string                  `json:"project"`
	Route       string                  `json:"route"`
	ConfirmedBy string                  `json:"confirmedBy"`
	Via         string                  `json:"via"`
	Session     string                  `json:"session"`
	Digest      string                  `json:"reviewDigest"`
	Steps       []coordinatorLaunchStep `json:"steps"`
	Outcome     string                  `json:"outcome"`
	Detail      string                  `json:"detail,omitempty"`
}

type coordinatorLaunchesRecord struct {
	Version int                      `json:"version"`
	Entries []coordinatorLaunchEntry `json:"entries"`
}

func acquireCoordinatorLaunch(dir string) (*lock.Lock, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	if err := coordinatorLaunchesDirProblem(dir); err != nil {
		return nil, err
	}
	l, err := lock.AcquireNamed(dir, coordinatorLaunchesLock)
	if errors.Is(err, lock.ErrHeld) {
		return nil, errCoordinatorLaunchBusy
	}
	return l, err
}

func coordinatorLaunchBusy(dir string) bool {
	l, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return errors.Is(err, errCoordinatorLaunchBusy)
	}
	l.Release()
	return false
}

func coordinatorLaunchesDirProblem(dir string) error {
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return fmt.Errorf("%s is a link or not a folder", dir)
	}
	return nil
}

func readCoordinatorLaunches(dir string) (coordinatorLaunchesRecord, error) {
	empty := coordinatorLaunchesRecord{Version: coordinatorLaunchesVersion}
	if err := coordinatorLaunchesDirProblem(dir); errors.Is(err, os.ErrNotExist) {
		return empty, nil
	} else if err != nil {
		return empty, err
	}
	var rec coordinatorLaunchesRecord
	p := filepath.Join(dir, coordinatorLaunchesFile)
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return rec, err
	}
	if !info.Mode().IsRegular() {
		return rec, fmt.Errorf("%s is not a regular file", p)
	}
	if info.Size() > coordinatorLaunchesMax {
		return rec, fmt.Errorf("%s is larger than 1 MiB", p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return rec, err
	}
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, fmt.Errorf("%s cannot be read: %w", p, err)
	}
	if rec.Version != coordinatorLaunchesVersion {
		return rec, fmt.Errorf("%s has version %d; this build reads version %d", p, rec.Version, coordinatorLaunchesVersion)
	}
	for _, e := range rec.Entries {
		if e.ID == "" || e.At.IsZero() || e.Outcome == "" {
			return rec, fmt.Errorf("%s has an entry without an id, time or outcome", p)
		}
	}
	return rec, nil
}

func coordinatorLaunchesSince(rec coordinatorLaunchesRecord, since time.Time) int {
	n := 0
	for _, e := range rec.Entries {
		if e.At.After(since) {
			n++
		}
	}
	return n
}

func coordinatorLaunchesToday(dir string, now time.Time) (int, error) {
	rec, err := readCoordinatorLaunches(dir)
	if err != nil {
		return 0, err
	}
	return coordinatorLaunchesSince(rec, now.Add(-24*time.Hour)), nil
}

func saveCoordinatorLaunch(dir string, entry coordinatorLaunchEntry) error {
	rec, err := readCoordinatorLaunches(dir)
	if err != nil {
		return err
	}
	replaced := false
	for i := range rec.Entries {
		if rec.Entries[i].ID == entry.ID {
			rec.Entries[i], replaced = entry, true
		}
	}
	if !replaced {
		rec.Entries = append(rec.Entries, entry)
	}
	if len(rec.Entries) > coordinatorLaunchesKeep {
		rec.Entries = append([]coordinatorLaunchEntry(nil), rec.Entries[len(rec.Entries)-coordinatorLaunchesKeep:]...)
	}
	rec.Version = coordinatorLaunchesVersion
	out, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	if err := coordinatorLaunchesDirProblem(dir); err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(filepath.Join(dir, coordinatorLaunchesFile), append(out, '\n'), 0o600, true)
}
