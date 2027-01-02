package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/notesource"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	notesSourceFile    = "notes-source.json"
	notesSourceLock    = "notes-source.lock"
	notesSourceVersion = 1
	notesSourceMax     = 1 << 20
	notesFolderDefault = "Looptender"
	notesFolderNameMax = 60
	notesOwnPrefix     = "Looptender: "

	notesUsage        = "usage: looptender notes enable --project DIR [--folder NAME] [--phrase TEXT] | read | status | off"
	notesNotPerson    = "notes enable stopped, nothing changed. Turning on Apple Notes as a place for goals is a person's step. Run this command yourself in a terminal window, not from inside BB or from a session looptender supervises."
	notesNoTerminal   = "notes enable stopped, nothing changed. You answer by typing yes after reading what it will do, so it must run in a terminal window with nothing piped or typed in before the question."
	notesNotAMac      = "Apple Notes can be a place for goals only on a Mac. Nothing changed."
	notesOffSentence  = "Apple Notes is not turned on as a place for goals on this device."
	notesOtherDevice  = "Apple Notes was turned on as a place for goals on another device, and only that one reads the folder. Nothing was read."
	notesSharedFolder = "The Notes folder is shared, and looptender does not watch a shared folder. No note was read."
)

var (
	notesSourceDir                 = func() (string, error) { return userdir.State("notes-source") }
	notesNow                       = func() time.Time { return time.Now().UTC() }
	notesOnAMac                    = func() bool { return runtime.GOOS == "darwin" }
	notesEnableByPerson            = func() bool { return !fromAgentSession() }
	notesInput           io.Reader = os.Stdin
	errNotesSourceRecord           = errors.New("the record of the Notes source on this device cannot be read")
)

type notesSourceRecord struct {
	Version    int                        `json:"version"`
	On         bool                       `json:"on"`
	Device     string                     `json:"device,omitempty"`
	FolderID   string                     `json:"folderId,omitempty"`
	FolderName string                     `json:"folderName,omitempty"`
	Project    string                     `json:"project,omitempty"`
	Phrase     string                     `json:"phrase,omitempty"`
	EnabledAt  time.Time                  `json:"enabledAt,omitzero"`
	Marks      map[string]notesource.Mark `json:"marks,omitempty"`
	Own        []string                   `json:"own,omitempty"`
}

func withNotesSource(create bool, do func(rec *notesSourceRecord) (bool, error)) error {
	dir, err := notesSourceDir()
	if err != nil {
		return err
	}
	if !create {
		if _, err := os.Stat(dir); errors.Is(err, fs.ErrNotExist) {
			_, err := do(&notesSourceRecord{Version: notesSourceVersion})
			return err
		}
	}
	folder, err := openPinnedFolder(pinnedBase(dir), dir, create, notesSourceMax)
	if err != nil {
		return err
	}
	defer folder.close()
	release, err := folder.lock(notesSourceLock)
	if err != nil {
		return err
	}
	defer release()
	rec := notesSourceRecord{Version: notesSourceVersion}
	b, err := folder.read(notesSourceFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return err
	default:
		if json.Unmarshal(b, &rec) != nil || rec.Version != notesSourceVersion {
			return errNotesSourceRecord
		}
	}
	save, err := do(&rec)
	if err != nil || !save {
		return err
	}
	out, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		return err
	}
	return folder.replace(notesSourceFile, append(out, '\n'))
}

func readNotesSource() (notesSourceRecord, error) {
	var got notesSourceRecord
	err := withNotesSource(false, func(rec *notesSourceRecord) (bool, error) {
		got = *rec
		return false, nil
	})
	return got, err
}

func notesCommand(e env, args []string) int {
	if len(args) == 0 {
		e.errf(notesUsage)
		return exitUsage
	}
	switch args[0] {
	case "enable":
		return notesEnable(e, args[1:], notesInput)
	case "read":
		if len(args) != 1 {
			e.errf(notesUsage)
			return exitUsage
		}
		return notesRead(e)
	case "status":
		if len(args) != 1 {
			e.errf(notesUsage)
			return exitUsage
		}
		return notesStatus(e)
	case "off":
		if len(args) != 1 {
			e.errf(notesUsage)
			return exitUsage
		}
		return notesOff(e)
	}
	e.errf(notesUsage)
	return exitUsage
}

func notesFolderName(name string) (string, bool) {
	clean, removed := goalinbox.Clean(name)
	clean = strings.TrimSpace(clean)
	if removed != 0 || clean != name || name == "" || strings.ContainsAny(name, "\n\t") || strings.HasPrefix(name, "-") || utf8.RuneCountInString(name) > notesFolderNameMax {
		return "", false
	}
	return name, true
}

func notesProjectDir(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	abs, err = filepath.EvalSymlinks(abs)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() || len(abs) > goalOfferNameMax {
		return "", errors.New("not a folder looptender can use as a project")
	}
	return abs, nil
}

func notesEnable(e env, args []string, in io.Reader) int {
	var project, folderName, phrase string
	fl := flag.NewFlagSet("notes enable", flag.ContinueOnError)
	fl.SetOutput(e.stderr)
	fl.StringVar(&project, "project", "", "the project a goal written in Notes starts in")
	fl.StringVar(&folderName, "folder", notesFolderDefault, "the name of the Notes folder looptender creates")
	fl.StringVar(&phrase, "phrase", goalinbox.DefaultPhrase, "the last line that says a goal is ready")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fl.NArg() != 0 || project == "" {
		e.errf(notesUsage)
		return exitUsage
	}
	if !notesOnAMac() {
		e.errf(notesNotAMac)
		return exitFailed
	}
	if !notesEnableByPerson() {
		e.errf(notesNotPerson)
		return exitFailed
	}
	if !initInputIsTerminal(in) {
		e.errf(notesNoTerminal)
		return exitFailed
	}
	phrase, ok := goalinbox.NormalPhrase(phrase)
	if !ok {
		e.errf("notes enable: the ready phrase must be %d to %d visible characters on one line. Nothing changed.", goalinbox.MinPhraseChars, goalinbox.MaxPhraseChars)
		return exitUsage
	}
	folderName, ok = notesFolderName(folderName)
	if !ok {
		e.errf("notes enable: the folder name must be 1 to %d visible characters, with no space at either end and no leading hyphen. Nothing changed.", notesFolderNameMax)
		return exitUsage
	}
	dir, err := notesProjectDir(project)
	if err != nil {
		e.errf("notes enable: the project folder cannot be used (%v). Nothing changed.", err)
		return exitUsage
	}
	before, err := readNotesSource()
	if err != nil {
		e.errf("notes enable: %v. Nothing changed.", err)
		return exitFailed
	}
	device := deviceName()
	if before.FolderID != "" && before.Device != device {
		e.errf(notesOtherDevice)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Apple Notes as a place to write goals, on this Mac (%s)\n\n", device)
	if before.FolderID != "" {
		fmt.Fprintf(e.stdout, "  Folder   the Notes folder %q that looptender created earlier; no new folder is made\n", before.FolderName)
	} else {
		fmt.Fprintf(e.stdout, "  Folder   looptender creates one Notes folder named %q in your default Notes account\n", folderName)
	}
	fmt.Fprintf(e.stdout, "  Project  %s\n", dir)
	fmt.Fprintf(e.stdout, "  Ready    a note is offered when its last non-empty line is %q, or once after ten minutes without a change\n\n", phrase)
	fmt.Fprintln(e.stdout, "What looptender asks the Notes app about, and nothing else in Notes: the notes directly inside that folder; each note's id, when it last changed, how many attachments it has, and whether the folder or the note is shared or locked.")
	fmt.Fprintln(e.stdout, "It reads a note's text when the note is new or changed and is neither shared nor locked, and once more when you confirm a start. It opens no attachment and does not watch a shared folder.")
	fmt.Fprintln(e.stdout, "For a loop you start from a note, looptender adds its own plain lines at the end of that note when the loop's state changes. It never removes or changes your text. If the note has an attachment, a list, a checklist, a link or a table, or is locked or shared, it leaves the note alone and keeps its lines in one note of its own in the same folder.")
	fmt.Fprintln(e.stdout, "Nothing starts from a note by itself: looptender goals review shows each goal to you first, and you decide.")
	fmt.Fprintln(e.stdout, "macOS may ask whether this program may control Notes. That question is yours to answer.")
	fmt.Fprint(e.stdout, "\nType yes to turn this on: ")
	line, _ := bufio.NewReader(in).ReadString('\n')
	if strings.TrimSpace(line) != "yes" {
		fmt.Fprintln(e.stdout, "\nNot turned on. Nothing changed.")
		return exitFailed
	}
	folderID, made := before.FolderID, false
	if folderID == "" {
		folderID, err = notesReader.makeFolder(e.ctx, folderName)
		if err != nil {
			e.errf("notes enable: the folder was not confirmed (%v). It may or may not exist in Notes now; looptender does not try again by itself and recorded nothing. Look in Notes before you run this again.", err)
			return exitFailed
		}
		made = true
	}
	err = withNotesSource(true, func(rec *notesSourceRecord) (bool, error) {
		if rec.FolderID != before.FolderID {
			return false, errors.New("the Notes source changed while this was being answered")
		}
		rec.On, rec.Device, rec.Project, rec.Phrase, rec.EnabledAt = true, device, dir, phrase, notesNow()
		if made {
			rec.FolderID, rec.FolderName, rec.Marks, rec.Own = folderID, folderName, nil, nil
		}
		return true, nil
	})
	if err != nil {
		e.errf("notes enable: the setting could not be saved (%v).", err)
		if made {
			e.errf("The Notes folder %q was created and is not recorded; looptender will not read it.", folderName)
		}
		return exitFailed
	}
	name := before.FolderName
	if made {
		name = folderName
	}
	fmt.Fprintf(e.stdout, "Turned on. Write a goal as a note in the Notes folder %q and end it with a line that says %q. Then run looptender notes read, and looptender goals review.\n", name, phrase)
	return exitOK
}

func notesOff(e env) int {
	was := false
	err := withNotesSource(false, func(rec *notesSourceRecord) (bool, error) {
		was = rec.On
		rec.On = false
		return was, nil
	})
	if err != nil {
		e.errf("notes off: %v", err)
		return exitFailed
	}
	if !was {
		fmt.Fprintln(e.stdout, notesOffSentence)
		return exitOK
	}
	fmt.Fprintln(e.stdout, "Turned off. Looptender no longer asks Notes about anything. The folder and its notes stay as they are.")
	return exitOK
}

func notesStatus(e env) int {
	rec, err := readNotesSource()
	if err != nil {
		e.errf("notes status: %v", err)
		return exitFailed
	}
	if !rec.On {
		fmt.Fprintln(e.stdout, notesOffSentence)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "Apple Notes is a place for goals on %s.\n  Folder   %s\n  Project  %s\n  Ready    last line %q, or once after ten minutes without a change\n  Notes seen at the last read: %d\n",
		rec.Device, rec.FolderName, rec.Project, rec.Phrase, len(rec.Marks))
	notesLinesStatus(e.stdout, notesNow())
	return exitOK
}

type notesReadCount struct {
	listed, offered, waiting, unchanged, notOffered, closed, unread, own int
}

func notesWithoutOwn(notes []notesource.Listed, own []string) ([]notesource.Listed, int) {
	kept, left := make([]notesource.Listed, 0, len(notes)), 0
	for _, n := range notes {
		if slices.Contains(own, n.ID) {
			left++
			continue
		}
		kept = append(kept, n)
	}
	return kept, left
}

func notesOffer(rec notesSourceRecord, note notesource.Listed, text string, now time.Time) (goalinbox.Admission, error) {
	dir, err := goalOffersDir()
	if err != nil {
		return goalinbox.Admission{}, err
	}
	h, err := acquireGoalOffers(dir, now)
	if err != nil {
		return goalinbox.Admission{}, err
	}
	defer h.Release()
	_, a, err := h.offer(goalinbox.Offer{Goal: goalinbox.GoalKey{Source: notesource.Source, Identity: note.ID}, Device: rec.Device, Project: rec.Project,
		Content: []byte(text), Phrase: rec.Phrase, UnchangedSince: note.Modified}, notesource.Stamp(note.Modified), goalOfferSettings{SourceOn: true, ProjectEnabled: true})
	return a, err
}

func notesRead(e env) int {
	rec, err := readNotesSource()
	if err != nil {
		e.errf("notes read: %v", err)
		return exitFailed
	}
	if !rec.On || rec.FolderID == "" {
		fmt.Fprintln(e.stdout, notesOffSentence)
		return exitOK
	}
	if !notesOnAMac() {
		e.errf(notesNotAMac)
		return exitFailed
	}
	if rec.Device != deviceName() {
		e.errf(notesOtherDevice)
		return exitFailed
	}
	listing, err := notesReader.list(e.ctx, rec.FolderID)
	if err != nil {
		e.errf("notes read: the folder could not be listed (%v). Nothing changed.", err)
		return exitFailed
	}
	if listing.FolderShared {
		fmt.Fprintln(e.stdout, notesSharedFolder)
		return exitOK
	}
	now := notesNow()
	c := notesReadCount{}
	listing.Notes, c.own = notesWithoutOwn(listing.Notes, rec.Own)
	c.listed = len(listing.Notes)
	marks := notesource.Keep(rec.Marks, listing)
	for _, step := range notesource.Plan(rec.Marks, listing, now, goalinbox.QuietWait) {
		switch step.Action {
		case notesource.SkipShared, notesource.SkipLocked:
			c.closed++
			continue
		case notesource.SkipSettled:
			c.unchanged++
			continue
		case notesource.SkipWaiting:
			c.waiting++
			continue
		}
		text, err := notesReader.text(e.ctx, rec.FolderID, step.Note.ID)
		if errors.Is(err, errNotesTooMuch) {
			marks[step.Note.ID] = notesource.After(step.Note, now, goalinbox.QuietWait, false)
			c.notOffered++
			continue
		}
		if err != nil {
			c.unread++
			continue
		}
		if strings.HasPrefix(text, notesOwnPrefix) {
			marks[step.Note.ID] = notesource.After(step.Note, now, goalinbox.QuietWait, false)
			c.own++
			c.listed--
			continue
		}
		a, err := notesOffer(rec, step.Note, text, now)
		if err != nil {
			c.unread++
			continue
		}
		waits := a.Refusal == goalinbox.RefusedNotReady && a.Wait == goalinbox.WaitQuiet
		mark := notesource.After(step.Note, now, goalinbox.QuietWait, waits)
		marks[step.Note.ID] = mark
		switch {
		case a.Refusal == goalinbox.Accepted:
			c.offered++
		case !mark.Settled:
			c.waiting++
		default:
			c.notOffered++
		}
	}
	err = withNotesSource(false, func(current *notesSourceRecord) (bool, error) {
		if !current.On || current.FolderID != rec.FolderID {
			return false, nil
		}
		current.Marks = marks
		return true, nil
	})
	if err != nil {
		e.errf("notes read: what was read could not be recorded (%v); the same notes are read again next time.", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "Notes in the folder: %d. Offered for a review: %d. Still being written: %d. Unchanged since the last read: %d. Read and not offered: %d. Shared or locked, not read: %d.\n",
		c.listed, c.offered, c.waiting, c.unchanged, c.notOffered, c.closed)
	if c.own > 0 {
		fmt.Fprintf(e.stdout, "Looptender's own notes there, never read as goals: %d.\n", c.own)
	}
	if c.unread > 0 {
		fmt.Fprintf(e.stdout, "Not read or not recorded this time: %d. They are tried again at the next read.\n", c.unread)
	}
	if c.offered > 0 {
		fmt.Fprintln(e.stdout, "Run looptender goals review to read what was offered and decide.")
	}
	return exitOK
}

type notesGoalSource struct{}

func init() {
	goalSources[notesource.Source] = notesGoalSource{}
}

func notesAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "less than a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("%d minutes ago", int(d/time.Minute))
	case d < 24*time.Hour:
		return fmt.Sprintf("%d hours ago", int(d/time.Hour))
	}
	return fmt.Sprintf("%d days ago", int(d/(24*time.Hour)))
}

func notesLabel(folder string, note notesource.Listed, now time.Time) string {
	label := fmt.Sprintf("a note in the Notes folder %q, last changed %s", folder, notesAge(now.Sub(note.Modified)))
	if note.Attachments > 0 {
		label += fmt.Sprintf(", with %d attached items that looptender does not open", note.Attachments)
	}
	return label
}

func (notesGoalSource) facts(e goalOfferEntry, now time.Time) goalSourceFacts {
	rec, err := readNotesSource()
	if err != nil {
		return goalSourceFacts{}
	}
	f := goalSourceFacts{SourceOn: rec.On && rec.FolderID != "" && notesOnAMac() && rec.Device == e.Device && rec.Device == deviceName(),
		ProjectEnabled: rec.Project == e.Project, ProjectDir: rec.Project, Standing: goalinbox.StandsUnknown}
	if !f.SourceOn || !f.ProjectEnabled {
		return f
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*notesAnswerWait)
	defer cancel()
	listing, err := notesReader.list(ctx, rec.FolderID)
	if err != nil {
		return f
	}
	note, again := notesource.Recheck(listing, e.Identity, e.Reference, e.State == goalinbox.Reviewing)
	if note.ID != "" {
		f.Label = notesLabel(rec.FolderName, note, now)
	}
	switch again {
	case notesource.AgainStands:
		f.Standing = goalinbox.Stands
	case notesource.AgainRemoved:
		f.Standing = goalinbox.StandsRemoved
	case notesource.AgainRead:
		text, err := notesReader.text(ctx, rec.FolderID, e.Identity)
		if err != nil {
			return f
		}
		f.Standing = goalinbox.StandsChanged
		if goal, _ := goalinbox.SplitGoal(text, rec.Phrase); goalinbox.GoalDigest(goal) == e.GoalDigest {
			f.Standing = goalinbox.Stands
		}
	}
	return f
}
