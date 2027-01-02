package main

import (
	"context"
	"encoding/json"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/notesource"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	notesLinesFile     = "notes-lines.json"
	notesLinesMaxBytes = 64 << 10

	notesStoppedWriteUnknown = "write_outcome_unknown"
	notesStoppedNoteUnknown  = "own_note_outcome_unknown"
	notesStoppedGoalGone     = "goal_note_gone"
	notesStoppedOwnNote      = "own_note_not_writable"
)

type notesLinesRecord struct {
	Version   int                `json:"version"`
	Loop      string             `json:"loop"`
	Device    string             `json:"device"`
	FolderID  string             `json:"folderId"`
	NoteID    string             `json:"noteId"`
	OwnNoteID string             `json:"ownNoteId,omitempty"`
	OwnReason notesource.Refusal `json:"ownReason,omitempty"`
	Last      string             `json:"last,omitempty"`
	Writes    int                `json:"writes,omitempty"`
	Stopped   string             `json:"stopped,omitempty"`
}

func notesLinesPath(stateDir string) string {
	return filepath.Join(stateDir, notesLinesFile)
}

func loadNotesLines(stateDir string) *notesLinesRecord {
	b, err := snapshot.ReadRegular(notesLinesPath(stateDir), notesLinesMaxBytes)
	if err != nil {
		return nil
	}
	var r notesLinesRecord
	if json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Loop == "" || r.FolderID == "" || r.NoteID == "" {
		return nil
	}
	return &r
}

func saveNotesLines(stateDir string, r notesLinesRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(notesLinesPath(stateDir), append(b, '\n'), 0o600, false)
}

func (notesGoalSource) ended(e goalOfferEntry) {
	if e.State != goalinbox.Started || e.StateDir == "" || e.Loop == "" {
		return
	}
	src, err := readNotesSource()
	if err != nil || !src.On || src.FolderID == "" || src.Device != e.Device {
		return
	}
	_ = saveNotesLines(e.StateDir, notesLinesRecord{Version: 1, Loop: e.Loop, Device: e.Device, FolderID: src.FolderID, NoteID: e.Identity})
}

func notesOwnNoteRecorded(folderID, noteID string) {
	_ = withNotesSource(false, func(rec *notesSourceRecord) (bool, error) {
		if rec.FolderID != folderID {
			return false, nil
		}
		rec.Own = append(rec.Own, noteID)
		return true, nil
	})
}

func refreshNotesLines(ctx context.Context, stateDir string, now time.Time) {
	rec := loadNotesLines(stateDir)
	if rec == nil || rec.Stopped != "" || rec.Writes >= notesource.MaxWrites {
		return
	}
	ctl, err := control.Load(stateDir)
	if err != nil {
		return
	}
	state := ctl.Summary()
	line, ok := notesource.StateLine(state, now.Local())
	if !ok || state == rec.Last {
		return
	}
	src, err := readNotesSource()
	if err != nil || !src.On || src.FolderID != rec.FolderID || src.Device != rec.Device || rec.Device != deviceName() || !notesOnAMac() {
		return
	}
	listing, err := notesReader.list(ctx, rec.FolderID)
	if err != nil || listing.FolderShared {
		return
	}
	target, own := rec.NoteID, rec.OwnNoteID != ""
	if own {
		target = rec.OwnNoteID
	}
	note, refusal := notesource.FactsRefusal(listing, target)
	body := ""
	if refusal == notesource.Writable {
		if body, err = notesReader.body(ctx, rec.FolderID, target); err != nil {
			return
		}
		refusal = notesource.BodyRefusal(body)
	}
	switch {
	case refusal == notesource.Writable:
	case own:
		rec.Stopped = notesStoppedOwnNote
		_ = saveNotesLines(stateDir, *rec)
		return
	case refusal == notesource.RefusedGone:
		rec.Stopped = notesStoppedGoalGone
		_ = saveNotesLines(stateDir, *rec)
		return
	default:
		first, ok := notesource.OwnFirstLine(refusal)
		if !ok {
			return
		}
		rec.Stopped = notesStoppedNoteUnknown
		if saveNotesLines(stateDir, *rec) != nil {
			return
		}
		id, err := notesReader.makeNote(ctx, rec.FolderID, notesource.OwnNoteBody(first, line))
		if err != nil {
			return
		}
		rec.Stopped, rec.OwnNoteID, rec.OwnReason, rec.Last = "", id, refusal, state
		rec.Writes++
		_ = saveNotesLines(stateDir, *rec)
		notesOwnNoteRecorded(rec.FolderID, id)
		return
	}
	rec.Stopped = notesStoppedWriteUnknown
	if saveNotesLines(stateDir, *rec) != nil {
		return
	}
	written, err := notesReader.setBody(ctx, rec.FolderID, target, notesource.LocalStamp(note.Modified, time.Local), notesource.WithLine(body, line, !own && rec.Writes == 0))
	if err != nil {
		return
	}
	rec.Stopped = ""
	if written {
		rec.Last = state
		rec.Writes++
	}
	_ = saveNotesLines(stateDir, *rec)
}
