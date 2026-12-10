package control

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const ArchiveFileName = "archive.json"

const ArchiveNoteLimit = 300

const archiveFileLimit = 4 << 10

type Archive struct {
	Version     int       `json:"version"`
	At          time.Time `json:"at"`
	Note        string    `json:"note,omitempty"`
	Hold        string    `json:"hold"`
	ContinuedIn *LoopRef  `json:"continuedIn,omitempty"`
}

var ErrArchived = errors.New("the loop is archived: unarchive it first (looptender unarchive -c CONFIG), then resume it; unarchiving resumes nothing")

var ErrContinuedElsewhere = errors.New("the loop is already continued in another loop")

var ErrArchiveSupervising = errors.New("the loop is supervising: pause or stop it first, then archive it; archiving changes no hold")

var ErrArchiveUnreadable = errors.New("archive.json could not be read")

func (f File) Supervising() bool {
	g := f.Gate()
	return g.Enabled && !g.Paused && !g.Stop && !g.AwaitingUser && !g.Completed
}

func LoadArchive(stateDir string) (*Archive, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, ArchiveFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return &Archive{}, fmt.Errorf("%w: %v", ErrArchiveUnreadable, err)
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, archiveFileLimit+1))
	var a Archive
	if err != nil || len(b) > archiveFileLimit || json.Unmarshal(b, &a) != nil || a.Version != 1 || a.At.IsZero() {
		return &Archive{}, ErrArchiveUnreadable
	}
	return &a, nil
}

func Archived(a *Archive, f File) bool { return a != nil && !f.Supervising() }

func CleanArchiveNote(note string) (string, error) {
	note = strings.Join(strings.Fields(note), " ")
	if !utf8.ValidString(note) || strings.ContainsFunc(note, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return "", errors.New("the note must be plain text")
	}
	if len(note) > ArchiveNoteLimit {
		return "", fmt.Errorf("the note is longer than %d bytes", ArchiveNoteLimit)
	}
	return note, nil
}

func ArchiveLoop(stateDir, note string, now time.Time, check func(File) error) (Archive, File, error) {
	return ArchiveLoopFor(stateDir, note, now, check, nil)
}

func ArchiveLoopFor(stateDir, note string, now time.Time, check func(File) error, continuedIn *LoopRef) (Archive, File, error) {
	note, err := CleanArchiveNote(note)
	if err != nil {
		return Archive{}, File{}, err
	}
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return Archive{}, File{}, err
	}
	defer l.Release()
	if _, err := checkControlPath(stateDir); err != nil {
		return Archive{}, File{}, err
	}
	f, err := Load(stateDir)
	if err != nil {
		return Archive{}, f, err
	}
	if check != nil {
		if err := check(f); err != nil {
			return Archive{}, f, err
		}
	}
	if f.Supervising() {
		return Archive{}, f, ErrArchiveSupervising
	}
	a := Archive{Version: 1, At: now.UTC(), Note: note, Hold: f.Summary(), ContinuedIn: continuedIn}
	if old, err := LoadArchive(stateDir); err == nil && old != nil {
		a.At = old.At
		if old.ContinuedIn != nil {
			if continuedIn != nil && filepath.Clean(old.ContinuedIn.StateDir) != filepath.Clean(continuedIn.StateDir) {
				return Archive{}, f, ErrContinuedElsewhere
			}
			if continuedIn == nil {
				a.ContinuedIn = old.ContinuedIn
			}
		}
	}
	b, err := json.MarshalIndent(a, "", "  ")
	if err != nil {
		return Archive{}, f, err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return Archive{}, f, err
	}
	return a, f, writeAtomic(filepath.Join(stateDir, ArchiveFileName), append(b, '\n'), 0o600)
}

func UnarchiveLoop(stateDir string, check func(File) error) (*Archive, error) {
	l, err := lock.AcquireNamed(stateDir, lock.Control)
	if err != nil {
		return nil, err
	}
	defer l.Release()
	if check != nil {
		f, err := Load(stateDir)
		if err != nil {
			return nil, err
		}
		if err := check(f); err != nil {
			return nil, err
		}
	}
	a, err := LoadArchive(stateDir)
	if a == nil && err == nil {
		return nil, nil
	}
	if rerr := snapshot.Remove(filepath.Join(stateDir, ArchiveFileName)); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
		return a, rerr
	}
	return a, nil
}

func archiveGuard(stateDir string, before, after File) error {
	if before.Supervising() || !after.Supervising() {
		return nil
	}
	a, err := LoadArchive(stateDir)
	if a == nil && err == nil {
		return nil
	}
	return ErrArchived
}
