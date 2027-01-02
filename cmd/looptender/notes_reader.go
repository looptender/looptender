package main

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/notesource"
)

const (
	notesAnswerWait = 30 * time.Second
	notesAnswerMax  = 4 << 20

	notesMakeFolderScript = `on run argv
	tell application "Notes"
		set f to make new folder with properties {name:(item 1 of argv)}
		return id of f
	end tell
end run`

	notesListScript = `on stamp(d)
	return (d as «class isot» as string)
end stamp

on run argv
	set out to ""
	tell application "Notes"
		set f to folder id (item 1 of argv)
		set out to "folder" & tab & ((shared of f) as text) & linefeed
		repeat with n in notes of f
			set changed to modification date of n
			set out to out & "note" & tab & (id of n) & tab & (my stamp(changed)) & tab & ((count of attachments of n) as text) & tab & ((shared of n) as text) & tab & ((password protected of n) as text) & linefeed
		end repeat
	end tell
	return out
end run`

	notesTextScript = `on run argv
	tell application "Notes"
		return plaintext of note id (item 2 of argv) of folder id (item 1 of argv)
	end tell
end run`
)

var (
	errNotesNoAnswer = errors.New("the Notes app did not answer")
	errNotesTooMuch  = errors.New("the Notes app answered with more than looptender reads")
)

type notesApp interface {
	makeFolder(ctx context.Context, name string) (string, error)
	list(ctx context.Context, folderID string) (notesource.Listing, error)
	text(ctx context.Context, folderID, noteID string) (string, error)
}

var notesReader notesApp = scriptedNotes{}

type scriptedNotes struct{}

type cappedBuffer struct {
	bytes.Buffer
	over bool
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	if b.Len()+len(p) > notesAnswerMax {
		b.over = true
		return len(p), nil
	}
	return b.Buffer.Write(p)
}

func askNotes(ctx context.Context, script string, args ...string) (string, error) {
	for _, a := range args {
		if a == "" || strings.HasPrefix(a, "-") {
			return "", errNotesNoAnswer
		}
	}
	ctx, cancel := context.WithTimeout(ctx, notesAnswerWait)
	defer cancel()
	var out cappedBuffer
	cmd := exec.CommandContext(ctx, "/usr/bin/osascript", append([]string{"-e", script, "--"}, args...)...)
	cmd.Stdout = &out
	if err := cmd.Run(); err != nil {
		return "", errNotesNoAnswer
	}
	if out.over {
		return "", errNotesTooMuch
	}
	return strings.TrimSuffix(out.String(), "\n"), nil
}

func (scriptedNotes) makeFolder(ctx context.Context, name string) (string, error) {
	id, err := askNotes(ctx, notesMakeFolderScript, name)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(id) == "" || strings.ContainsAny(id, "\t\n\r") || len(id) > goalOfferNameMax {
		return "", notesource.ErrListing
	}
	return id, nil
}

func (scriptedNotes) list(ctx context.Context, folderID string) (notesource.Listing, error) {
	out, err := askNotes(ctx, notesListScript, folderID)
	if err != nil {
		return notesource.Listing{}, err
	}
	return notesource.ParseListing(out, time.Local)
}

func (scriptedNotes) text(ctx context.Context, folderID, noteID string) (string, error) {
	return askNotes(ctx, notesTextScript, folderID, noteID)
}
