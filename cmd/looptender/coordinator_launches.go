package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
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

var (
	errCoordinatorLaunchCap    = errors.New("the most coordinators a day were already launched on this device")
	errCoordinatorLaunchUnread = errors.New("the record of coordinator launches cannot be read")
)

type coordinatorLaunchSlot struct {
	held     *coordinatorLaunchHold
	entry    coordinatorLaunchEntry
	begun    bool
	released bool
}

func openCoordinatorLaunchSlot(dir string, now time.Time) (*coordinatorLaunchSlot, int, error) {
	held, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return nil, 0, err
	}
	today, err := held.today(now)
	if err != nil {
		held.Release()
		return nil, 0, fmt.Errorf("%w: %v", errCoordinatorLaunchUnread, err)
	}
	if today >= coordinatorLaunchesPerDay {
		held.Release()
		return nil, today, errCoordinatorLaunchCap
	}
	return &coordinatorLaunchSlot{held: held}, today, nil
}

func (s *coordinatorLaunchSlot) begin(entry coordinatorLaunchEntry) error {
	entry.Outcome = coordinatorLaunchStarted
	if entry.Steps == nil {
		entry.Steps = []coordinatorLaunchStep{}
	}
	if err := s.held.save(entry); err != nil {
		return err
	}
	s.entry, s.begun = entry, true
	return nil
}

func (s *coordinatorLaunchSlot) record(entry coordinatorLaunchEntry) error {
	s.entry = entry
	return s.held.save(entry)
}

func (s *coordinatorLaunchSlot) end(outcome, detail string) error {
	if s == nil || s.released {
		return nil
	}
	var err error
	if s.begun {
		s.entry.Outcome, s.entry.Detail = outcome, detail
		err = s.held.save(s.entry)
	}
	s.Release()
	return err
}

func (s *coordinatorLaunchSlot) pending() bool {
	return s != nil && s.begun && !s.released
}

func (s *coordinatorLaunchSlot) Release() {
	if s == nil || s.released {
		return
	}
	s.released = true
	s.held.Release()
}

const (
	coordinatorLaunchViaTerminal = "terminal"
	terminalLaunchNotConfirmed   = "the start from a terminal ended without a clear result"
	terminalLaunchNotHeld        = "the start from a terminal ended without a clear result, and the loop could not be held"
	terminalLaunchBusy           = "another coordinator launch is running on this device"
	terminalLaunchUnread         = "the record of coordinator launches cannot be read, so no launch is counted or started"
	terminalLaunchNoFolder       = "the folder for the record of coordinator launches cannot be used, so no launch is counted or started"
)

var coordinatorLaunchNow = time.Now

func terminalLaunchCap(today int) string {
	return fmt.Sprintf("%d coordinators were launched on this device in the last 24 hours, the most a day", today)
}

func terminalCoordinatorLaunch() (*coordinatorLaunchSlot, string) {
	dir, err := coordinatorLaunchesDir()
	if err != nil {
		return nil, terminalLaunchNoFolder
	}
	slot, today, err := openCoordinatorLaunchSlot(dir, coordinatorLaunchNow())
	switch {
	case err == nil:
		return slot, ""
	case errors.Is(err, errCoordinatorLaunchBusy):
		return nil, terminalLaunchBusy
	case errors.Is(err, errCoordinatorLaunchCap):
		return nil, terminalLaunchCap(today)
	case errors.Is(err, errCoordinatorLaunchUnread):
		return nil, terminalLaunchUnread
	}
	return nil, terminalLaunchNoFolder
}

func terminalCoordinatorLaunchRefusal() string {
	slot, why := terminalCoordinatorLaunch()
	slot.Release()
	return why
}

func terminalCoordinatorLaunchEntry(loop, project, route, account, digest string) coordinatorLaunchEntry {
	now := coordinatorLaunchNow()
	return coordinatorLaunchEntry{
		ID: loop + "-" + strconv.FormatInt(now.UnixNano(), 36), At: now.UTC(), Loop: loop, Project: project, Route: route, Account: account,
		ConfirmedBy: "person", Via: coordinatorLaunchViaTerminal, Digest: digest, Steps: []coordinatorLaunchStep{},
	}
}

func saveCoordinatorLaunch(dir string, entry coordinatorLaunchEntry) error {
	h, err := acquireCoordinatorLaunch(dir)
	if err != nil {
		return err
	}
	defer h.Release()
	return h.save(entry)
}
