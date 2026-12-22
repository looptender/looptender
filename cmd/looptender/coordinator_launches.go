package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/userdir"
)

const (
	coordinatorLaunchesPerDay  = 6
	coordinatorLaunchesFile    = "launches.json"
	coordinatorLaunchesLock    = "launch.lock"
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
	Account     string                  `json:"account,omitempty"`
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

type coordinatorLaunchHold struct {
	folder  agreementFolder
	release func()
}

func pinnedBase(path string) string {
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		if rel, err := filepath.Rel(home, path); err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return home
		}
	}
	return filepath.VolumeName(path) + string(filepath.Separator)
}

func openCoordinatorLaunches(dir string, create bool) (agreementFolder, error) {
	return openPinnedFolder(pinnedBase(dir), dir, create, coordinatorLaunchesMax)
}

func acquireCoordinatorLaunch(dir string) (*coordinatorLaunchHold, error) {
	f, err := openCoordinatorLaunches(dir, true)
	if err != nil {
		return nil, err
	}
	release, err := f.lock(coordinatorLaunchesLock)
	if err != nil {
		f.close()
		if errors.Is(err, errAgreementBusy) {
			return nil, errCoordinatorLaunchBusy
		}
		return nil, err
	}
	return &coordinatorLaunchHold{folder: f, release: release}, nil
}

func (h *coordinatorLaunchHold) Release() {
	h.release()
	h.folder.close()
}

func coordinatorLaunchProbe(dir string) error {
	h, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return err
	}
	h.Release()
	return nil
}

func decodeCoordinatorLaunches(b []byte) (coordinatorLaunchesRecord, error) {
	var rec coordinatorLaunchesRecord
	if err := json.Unmarshal(b, &rec); err != nil {
		return rec, fmt.Errorf("the record of coordinator launches cannot be read: %w", err)
	}
	if rec.Version != coordinatorLaunchesVersion {
		return rec, fmt.Errorf("the record of coordinator launches has version %d; this build reads version %d", rec.Version, coordinatorLaunchesVersion)
	}
	for _, e := range rec.Entries {
		if e.ID == "" || e.At.IsZero() || e.Outcome == "" {
			return rec, errors.New("the record of coordinator launches has an entry without an id, time or outcome")
		}
	}
	return rec, nil
}

func (h *coordinatorLaunchHold) read() (coordinatorLaunchesRecord, error) {
	b, err := h.folder.read(coordinatorLaunchesFile)
	if errors.Is(err, fs.ErrNotExist) {
		return coordinatorLaunchesRecord{Version: coordinatorLaunchesVersion}, nil
	}
	if err != nil {
		return coordinatorLaunchesRecord{}, err
	}
	return decodeCoordinatorLaunches(b)
}

func readCoordinatorLaunches(dir string) (coordinatorLaunchesRecord, error) {
	empty := coordinatorLaunchesRecord{Version: coordinatorLaunchesVersion}
	f, err := openCoordinatorLaunches(dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	defer f.close()
	return (&coordinatorLaunchHold{folder: f}).read()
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

func (h *coordinatorLaunchHold) today(now time.Time) (int, error) {
	rec, err := h.read()
	if err != nil {
		return 0, err
	}
	return coordinatorLaunchesSince(rec, now.Add(-24*time.Hour)), nil
}

func (h *coordinatorLaunchHold) save(entry coordinatorLaunchEntry) error {
	rec, err := h.read()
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
	return h.folder.replace(coordinatorLaunchesFile, append(out, '\n'))
}

func saveCoordinatorLaunch(dir string, entry coordinatorLaunchEntry) error {
	h, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return err
	}
	defer h.Release()
	return h.save(entry)
}
