package main

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/goalfiles"
	"github.com/looptender/looptender/internal/goalinbox"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	goalFilesFile       = "goal-files.json"
	goalFilesLock       = "goal-files.lock"
	goalFilesVersion    = 1
	goalFilesMax        = 2 << 20
	goalFilesKeepGone   = 200
	goalFolderMarker    = ".looptender-inbox.json"
	goalFolderMarkerMax = 4 << 10
	goalFolderProjects  = 50
	goalProjectNameMax  = 64
	goalFilesRichShown  = 20

	goalFileGone           = "not_found"
	goalFileLink           = "reached_through_a_link"
	goalFileNotPlain       = "not_a_plain_file"
	goalFileOthers         = "owned_by_another_user"
	goalFileTooLarge       = "file_too_large"
	goalFileUnread         = "not_readable"
	goalFileAnother        = "another_file"
	goalFileNotWritten     = "not_writable"
	goalFileChangedInWrite = "changed_while_writing"
	goalFileChangedSince   = "changed_since_the_review"
	goalFileStarted        = "started"
	goalFileStartedBeside  = "started_progress_beside"
	goalFileChangedBeside  = "changed_since_the_review_progress_beside"
	goalFileBesideProblem  = "progress_file_not_written"
	goalFileReplacedBeside = "changed_since_the_review_no_progress_file"
	goalFileRichText       = "rich_text"
	goalFileOffered        = "offered"
	goalFileChangeOffered  = "change_offered"
	goalFileChangeNoPhrase = "change_waits_for_the_ready_phrase"
	goalFilePutBack        = "block_put_back"
	goalFileNewProject     = "new_project_not_built"
	goalFileNoSuchProject  = "project_not_enabled"
	goalFileWaitingFull    = "waiting_list_full"
	goalFileUnchanged      = "unchanged"
	goalFileOfferUnsaved   = "offer_not_recorded"
	goalFileChangesFull    = "changes_waiting_full"
	goalFolderOffAtStart   = "folder_off_at_the_start"
	goalFolderBadAtStart   = "folder_not_allowed_at_the_start"
	goalFolderMarkAtStart  = "marker_changed_at_the_start"

	goalFilesUnsupportedLine = "A goal folder is not built for this system: it needs a file's device and inode numbers and an open that follows no link. Nothing was read and nothing changed."
	goalFolderNotPerson      = "goals folder add stopped, nothing changed. Turning a goal folder on is a person's step, taken after reading a review. Run this command yourself in a terminal window, not from inside BB or from a session looptender supervises."
	goalFolderNoTerminal     = "goals folder add stopped, nothing changed. You answer its review by typing yes after reading it, so it must run in a terminal window with nothing piped or typed in before the question, and its output must appear on your screen."
	goalChangeWaits          = "text added below Looptender's block in a goal file is offered as a change, and delivering a change to a loop that has started is not built yet. To clear one, delete that added text from its file and run looptender goals scan"
)

var (
	errGoalFilesUnsupported = errors.New("a goal folder is not built for this system")
	errGoalFilesBusy        = errors.New("another command is using the record of the goal folder on this device; try again")
	errGoalFolderMarker     = errors.New("the marker file is not a small plain file")
	errGoalFolderMoved      = errors.New("the folder is a link, is not a folder, or is not the folder its path named a moment ago")
)

var goalFileWords = map[string]string{
	goalFileGone:                       "it is not there any more",
	goalFileLink:                       "it is reached through a link, so it is left alone",
	goalFileNotPlain:                   "it is not a plain file with one name, so it is left alone",
	goalFileOthers:                     "it belongs to another user of this computer, so it is left alone",
	goalFileTooLarge:                   "it is larger than a goal file may be, so it is not read",
	goalFileUnread:                     "it cannot be read",
	goalFileAnother:                    "another file has taken its name since it was last looked at, so nothing is written to it",
	goalFileNotWritten:                 "it cannot be written",
	goalFileChangedInWrite:             "it changed while Looptender was adding its block, so Looptender no longer writes to it",
	goalFileChangedSince:               "its loop started, but the file changed after the review, so Looptender does not know where the confirmed text ends; nothing more is read from it, and nothing is added to it",
	goalFileStarted:                    "its loop started and Looptender's block is at its end",
	goalFileStartedBeside:              "its loop started; progress is in the progress file beside it, and the goal file is never written",
	goalFileChangedBeside:              "its loop started and progress is in the progress file beside it, but the goal file changed after the review, so Looptender does not know where the confirmed text ends and reads nothing more from it",
	goalFileReplacedBeside:             "its loop started, but the goal file was changed, replaced or removed after it was last looked at, so it is not known to be the file that was reviewed and no progress file is made beside it, now or later; looptender status shows how the loop is doing",
	goalFileBesideProblem:              "its loop started, but the progress file beside it could not be made and is not made later; looptender status shows how the loop is doing",
	goalFileRichText:                   "it holds rich text, not plain text, so it is not offered and not changed; save it as plain text",
	goalFileOffered:                    "offered for a review; run looptender goals review",
	goalFileChangeOffered:              "the text added after the goal that started is offered as a change and takes one of the places for waiting goals; delivering a change is not built yet, so no review shows it. To clear it, delete that added text and scan again",
	goalFileChangesFull:                "the text added after the goal that started is not offered: as many changes as may wait for delivery already wait, and delivering a change is not built yet. To make room, delete the added text from another started goal file and scan again",
	goalFolderOffAtStart:               "its loop started, but the goal folder had been turned off by then, so Looptender wrote nothing for it in the folder and does not later; looptender status shows how the loop is doing",
	goalFolderBadAtStart:               "its loop started, but by then the goal folder was a link, inside a repository or not the folder that was turned on, so Looptender wrote nothing for it in the folder and does not later; looptender status shows how the loop is doing",
	goalFolderMarkAtStart:              "its loop started, but by then the marker file in the goal folder was missing or named another device or inbox, so Looptender wrote nothing for it in the folder and does not later; looptender status shows how the loop is doing",
	goalFileChangeNoPhrase:             "the text added after the goal that started does not end with the ready phrase, so it waits",
	goalFilePutBack:                    "Looptender's block was gone and everything before it was as recorded, so the block was added once more",
	goalFileNewProject:                 "it names no project and this folder has no default project; making a new project folder is not built yet, so it waits",
	goalFileNoSuchProject:              "its first line names a project that is not enabled for this folder, so it is not offered",
	goalFileWaitingFull:                "too many goals already wait on this device, so it is not offered now; answer the waiting ones with looptender goals review",
	goalFileUnchanged:                  "unchanged since the last look",
	goalFileOfferUnsaved:               "the record of offered goals could not be updated, so it is looked at again at the next scan",
	string(goalfiles.Foreign):          "it holds a block that looks like Looptender's and is not in Looptender's record, so it is not offered",
	string(goalfiles.GoneAgain):        "Looptender's block is gone a second time, so nothing more is written to it until a person looks",
	string(goalfiles.ChangedAbove):     "the text that was there when its loop started is not what was recorded, so nothing from it is offered; offering it whole for a review is not built yet",
	string(goalinbox.WaitEmpty):        "it holds no goal yet",
	string(goalinbox.WaitQuiet):        "it does not end with the ready phrase; it is offered once after ten minutes without a change",
	string(goalinbox.WaitAskedOnce):    "it was offered once without the ready phrase and waits for the phrase now",
	string(goalinbox.WaitGoalCap):      "it was reviewed as often as one goal may be, so it is left alone",
	string(goalinbox.WaitClockWrong):   "this computer's clock is earlier than when the file was last seen to change",
	string(goalinbox.WaitStarted):      "its loop already started",
	string(goalinbox.WaitUnknown):      "its last start ended with an unknown outcome and it is unchanged, so it is held for a person",
	string(goalinbox.WaitFailed):       "its last start did not happen and it is unchanged",
	string(goalinbox.WaitUnfinished):   "it is already offered or under review",
	string(goalinbox.RefusedNotText):   "it is not valid UTF-8 text",
	string(goalinbox.RefusedTooLarge):  "its goal is longer than 64 KiB",
	string(goalinbox.RefusedDayCap):    "this device has shown as many goal reviews as it shows in 24 hours",
	string(goalinbox.RefusedBadPhrase): "the ready phrase saved for this folder is not allowed",
}

func goalFileSentence(word string) string {
	if s, ok := goalFileWords[word]; ok {
		return s
	}
	return "it is not offered, for a reason this build does not name (" + oneTerminalLine(word) + ")"
}

func oneTerminalLine(s string) string {
	clean, _ := goalinbox.Clean(s)
	return strings.Join(strings.Fields(clean), " ")
}

var goalFileChangesWaitingMax = 5

var (
	goalFilesDir       = func() (string, error) { return userdir.State("goal-files") }
	goalFilesNow       = func() time.Time { return time.Now().UTC() }
	goalFilesSupported = goalFilesOnThisSystem
	goalFolderByPerson = func() bool { return startFirstSessionByPerson() }
	goalFileWrite      = func(f *os.File, b []byte) (int, error) { return f.Write(b) }
	goalFileNewID      = func() (string, error) {
		b := make([]byte, 12)
		if _, err := rand.Read(b); err != nil {
			return "", err
		}
		return hex.EncodeToString(b), nil
	}
)

type goalFileSeen struct {
	Beside  bool
	Name    string
	Device  uint64
	Inode   uint64
	Size    int64
	ModTime time.Time
}

type goalFolderProject struct {
	Name string `json:"name"`
	Dir  string `json:"dir"`
}

type goalFolderSettings struct {
	On             bool                `json:"on"`
	Path           string              `json:"path"`
	InboxID        string              `json:"inboxId"`
	Device         string              `json:"device"`
	Phrase         string              `json:"phrase"`
	Projects       []goalFolderProject `json:"projects,omitempty"`
	DefaultProject string              `json:"defaultProject,omitempty"`
	Append         bool                `json:"appendToGoalFile,omitempty"`
	AddedAt        time.Time           `json:"addedAt"`
}

func (s *goalFolderSettings) project(name string) (goalFolderProject, bool) {
	for _, p := range s.Projects {
		if strings.EqualFold(p.Name, name) {
			return p, true
		}
	}
	return goalFolderProject{}, false
}

type goalFileRecord struct {
	ID           string    `json:"id"`
	Name         string    `json:"name"`
	Device       uint64    `json:"device"`
	Inode        uint64    `json:"inode"`
	Size         int64     `json:"size"`
	ModTime      time.Time `json:"modTime"`
	Since        time.Time `json:"unchangedSince"`
	SeenAt       time.Time `json:"seenAt"`
	Retry        bool      `json:"retry,omitempty"`
	State        string    `json:"state,omitempty"`
	Started      bool      `json:"started,omitempty"`
	Round        int       `json:"round,omitempty"`
	Project      string    `json:"project,omitempty"`
	BeforeBytes  int       `json:"beforeBytes,omitempty"`
	BeforeDigest string    `json:"beforeDigest,omitempty"`
	Block        string    `json:"block,omitempty"`
	PutBack      int       `json:"putBack,omitempty"`
	Beside       bool      `json:"progressBeside,omitempty"`
	Problem      string    `json:"problem,omitempty"`
}

func (r *goalFileRecord) mark() goalfiles.Mark {
	return goalfiles.Mark{BeforeBytes: r.BeforeBytes, BeforeDigest: r.BeforeDigest, Block: r.Block, PutBack: r.PutBack, Beside: r.Beside}
}

func (r *goalFileRecord) see(seen goalFileSeen, now time.Time) bool {
	changed := r.Device != seen.Device || r.Inode != seen.Inode || r.Size != seen.Size || !r.ModTime.Equal(seen.ModTime)
	if changed || r.Since.IsZero() {
		r.Since = now
	}
	r.Name, r.Device, r.Inode, r.Size, r.ModTime, r.SeenAt = seen.Name, seen.Device, seen.Inode, seen.Size, seen.ModTime, now
	return changed
}

type goalFilesRecord struct {
	Version int                 `json:"version"`
	Folder  *goalFolderSettings `json:"folder,omitempty"`
	Files   []goalFileRecord    `json:"files,omitempty"`
}

func (rec *goalFilesRecord) file(id string) *goalFileRecord {
	for i := range rec.Files {
		if rec.Files[i].ID == id {
			return &rec.Files[i]
		}
	}
	return nil
}

func decodeGoalFiles(b []byte) (goalFilesRecord, error) {
	var rec goalFilesRecord
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return rec, fmt.Errorf("the record of the goal folder cannot be read: %w", err)
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return rec, errors.New("the record of the goal folder cannot be read: something follows the record")
	}
	if rec.Version != goalFilesVersion {
		return rec, fmt.Errorf("the record of the goal folder has version %d; this build reads version %d", rec.Version, goalFilesVersion)
	}
	if s := rec.Folder; s != nil {
		if !filepath.IsAbs(s.Path) || filepath.Clean(s.Path) != s.Path || s.InboxID == "" || strings.TrimSpace(s.Device) == "" {
			return rec, errors.New("the record of the goal folder names no folder, inbox or device")
		}
		if _, ok := goalinbox.NormalPhrase(s.Phrase); !ok {
			return rec, errors.New("the record of the goal folder holds a ready phrase that is not allowed")
		}
	}
	seen := map[string]bool{}
	for _, f := range rec.Files {
		if _, round, ok := goalfiles.SplitKey(f.ID); !ok || round != 0 || seen[f.ID] || f.Name == "" || f.Name != filepath.Base(f.Name) || f.Round < 0 || f.BeforeBytes < 0 || f.PutBack < 0 {
			return rec, errors.New("the record of the goal folder has a file entry that is not in the expected form")
		}
		seen[f.ID] = true
	}
	return rec, nil
}

func openGoalFilesFolder(dir string, create bool) (agreementFolder, error) {
	return openPinnedFolder(pinnedBase(dir), dir, create, goalFilesMax)
}

func readGoalFiles() (goalFilesRecord, error) {
	dir, err := goalFilesDir()
	if err != nil {
		return goalFilesRecord{}, err
	}
	f, err := openGoalFilesFolder(dir, false)
	if errors.Is(err, fs.ErrNotExist) {
		return goalFilesRecord{Version: goalFilesVersion}, nil
	}
	if err != nil {
		return goalFilesRecord{}, err
	}
	defer f.close()
	b, err := f.read(goalFilesFile)
	if errors.Is(err, fs.ErrNotExist) {
		return goalFilesRecord{Version: goalFilesVersion}, nil
	}
	if err != nil {
		return goalFilesRecord{}, err
	}
	return decodeGoalFiles(b)
}

type goalFilesHold struct {
	folder  agreementFolder
	release func()
	rec     goalFilesRecord
}

func acquireGoalFiles() (*goalFilesHold, error) {
	dir, err := goalFilesDir()
	if err != nil {
		return nil, err
	}
	f, err := openGoalFilesFolder(dir, true)
	if err != nil {
		return nil, err
	}
	release, err := f.lock(goalFilesLock)
	if err != nil {
		f.close()
		if errors.Is(err, errAgreementBusy) {
			return nil, errGoalFilesBusy
		}
		return nil, err
	}
	h := &goalFilesHold{folder: f, release: release, rec: goalFilesRecord{Version: goalFilesVersion}}
	b, err := f.read(goalFilesFile)
	if err == nil {
		h.rec, err = decodeGoalFiles(b)
	} else if errors.Is(err, fs.ErrNotExist) {
		err = nil
	}
	if err != nil {
		h.Release()
		return nil, err
	}
	return h, nil
}

func (h *goalFilesHold) Release() {
	h.release()
	h.folder.close()
}

func (h *goalFilesHold) save() error {
	h.rec.Version = goalFilesVersion
	out, err := json.MarshalIndent(h.rec, "", "  ")
	if err != nil {
		return err
	}
	if len(out)+1 > goalFilesMax {
		return errors.New("the record of the goal folder would be too large")
	}
	return h.folder.replace(goalFilesFile, append(out, '\n'))
}

type goalFolderMark struct {
	Version int       `json:"version"`
	Inbox   string    `json:"inbox"`
	Device  string    `json:"device"`
	At      time.Time `json:"at"`
}

func readGoalFolderMark(g *goalFolderHandle) (goalFolderMark, bool, error) {
	b, err := g.readMarker()
	if errors.Is(err, fs.ErrNotExist) {
		return goalFolderMark{}, false, nil
	}
	if err != nil {
		return goalFolderMark{}, true, err
	}
	var m goalFolderMark
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil || m.Version != 1 || m.Inbox == "" || m.Device == "" {
		return goalFolderMark{}, true, errors.New("the marker file in the folder is not one this build wrote")
	}
	return m, true, nil
}

func goalFolderProblem(path string) string {
	info, err := os.Lstat(path)
	switch {
	case err != nil:
		return "it cannot be found"
	case info.Mode()&os.ModeSymlink != 0:
		return "it is a link"
	case !info.IsDir():
		return "it is not a folder"
	case !folderIsItself(path):
		return "it is reached through a link, or cannot be resolved to itself"
	}
	for dir := path; ; dir = filepath.Dir(dir) {
		if goalDirIsBareRepository(dir) {
			return "it is inside a bare Git repository (" + dir + "), and a goal folder must be outside every project"
		}
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return "it is inside a Git working tree (" + dir + "), and a goal folder must be outside every project"
		} else if !errors.Is(err, fs.ErrNotExist) {
			return "it cannot be told whether it is inside a Git working tree"
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	for _, own := range []func(...string) (string, error){userdir.Config, userdir.State} {
		if base, err := own(); err == nil && (pathWithin(base, path) || pathWithin(path, base)) {
			return "it holds, or is inside, a folder Looptender keeps its own files in"
		}
	}
	return ""
}

func goalDirIsBareRepository(dir string) bool {
	head, err := os.Lstat(filepath.Join(dir, "HEAD"))
	if err != nil || !head.Mode().IsRegular() {
		return false
	}
	for _, name := range []string{"objects", "refs"} {
		if info, err := os.Lstat(filepath.Join(dir, name)); err != nil || !info.IsDir() {
			return false
		}
	}
	return true
}

func openGoalFolderChecked(set *goalFolderSettings) (*goalFolderHandle, string) {
	if !set.On {
		return nil, goalFolderOffAtStart
	}
	if goalFolderProblem(set.Path) != "" {
		return nil, goalFolderBadAtStart
	}
	g, err := openGoalFolder(set.Path)
	if err != nil {
		return nil, goalFolderBadAtStart
	}
	mark, there, err := readGoalFolderMark(g)
	if err != nil || !there || mark.Inbox != set.InboxID || mark.Device != set.Device {
		g.close()
		return nil, goalFolderMarkAtStart
	}
	return g, ""
}

type goalFileOffer struct {
	word    string
	round   int
	project string
	enabled bool
	dir     string
	text    string
	label   string
}

func goalFileDerive(set *goalFolderSettings, r *goalFileRecord, content []byte) goalFileOffer {
	reading := goalfiles.Read(content, r.mark())
	switch reading.State {
	case goalfiles.Fresh:
		if strings.HasPrefix(strings.TrimSpace(reading.Text), "{\\rtf") {
			return goalFileOffer{word: goalFileRichText, project: "rich-text"}
		}
		name, rest, named := goalfiles.ProjectLine(reading.Text)
		o := goalFileOffer{text: rest}
		switch {
		case named:
			p, ok := set.project(name)
			o.project, o.enabled, o.dir = p.Name, ok, p.Dir
			if !ok {
				o.word, o.project = goalFileNoSuchProject, "not-enabled"
			}
		case set.DefaultProject != "":
			p, ok := set.project(set.DefaultProject)
			o.project, o.enabled, o.dir = set.DefaultProject, ok, p.Dir
		default:
			o.word, o.project, o.label = goalFileNewProject, "new-project", goalfiles.Label(rest)
		}
		return o
	case goalfiles.Intact:
		p, ok := set.project(r.Project)
		return goalFileOffer{round: r.Round, project: r.Project, enabled: ok, dir: p.Dir, text: reading.Text}
	}
	return goalFileOffer{word: string(reading.State), round: r.Round}
}

func goalFileShownName(name string) string {
	if shown := oneTerminalLine(name); shown != "" {
		return shown
	}
	return "a file whose name cannot be shown"
}

func goalFileAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "saved less than a minute ago"
	case d < time.Hour:
		return fmt.Sprintf("saved %d minutes ago", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("saved %d hours ago", int(d/time.Hour))
	}
	return fmt.Sprintf("saved %d days ago", int(d/(24*time.Hour)))
}

type goalFilesSource struct{}

func (goalFilesSource) waits(e goalOfferEntry) string {
	if _, round, ok := goalfiles.SplitKey(e.Identity); ok && round > 0 {
		return goalChangeWaits
	}
	return ""
}

func (goalFilesSource) facts(e goalOfferEntry, now time.Time) goalSourceFacts {
	if !goalFilesSupported {
		return goalSourceFacts{}
	}
	rec, err := readGoalFiles()
	if err != nil || rec.Folder == nil {
		return goalSourceFacts{}
	}
	set := rec.Folder
	f := goalSourceFacts{Standing: goalinbox.StandsUnknown}
	g, stop := openGoalFolderChecked(set)
	if stop != "" {
		return f
	}
	defer g.close()
	f.SourceOn = true
	id, round, ok := goalfiles.SplitKey(e.Identity)
	r := rec.file(id)
	if !ok || r == nil {
		f.Standing = goalinbox.StandsRemoved
		return f
	}
	f.Label = goalFileShownName(r.Name)
	content, seen, problem := g.read(r.Name)
	switch problem {
	case "":
	case goalFileGone:
		f.Standing = goalinbox.StandsRemoved
		return f
	case goalFileTooLarge, goalFileLink, goalFileNotPlain, goalFileOthers:
		f.Standing = goalinbox.StandsChanged
		return f
	default:
		return f
	}
	f.Label += ", " + goalFileAge(now.Sub(seen.ModTime))
	d := goalFileDerive(set, r, content)
	f.ProjectEnabled, f.ProjectDir = d.enabled, d.dir
	goal, phrase := goalinbox.SplitGoal(d.text, set.Phrase)
	switch {
	case seen.Device != r.Device || seen.Inode != r.Inode || seen.Size != r.Size || !seen.ModTime.Equal(r.ModTime), d.word != "", d.round != round, d.project != e.Project,
		goalinbox.GoalDigest(goal) != e.GoalDigest, e.Readiness == goalinbox.ReadyPhrase && !phrase:
		f.Standing = goalinbox.StandsChanged
	default:
		f.Standing = goalinbox.Stands
	}
	return f
}

func (goalFilesSource) ended(e goalOfferEntry) {
	if e.State != goalinbox.Started || !goalFilesSupported {
		return
	}
	h, err := acquireGoalFiles()
	if err != nil {
		return
	}
	defer h.Release()
	id, _, ok := goalfiles.SplitKey(e.Identity)
	r := h.rec.file(id)
	if !ok || r == nil || h.rec.Folder == nil || r.Started || r.Problem != "" {
		return
	}
	g, stop := openGoalFolderChecked(h.rec.Folder)
	if stop != "" {
		r.Started, r.Project, r.Retry, r.Problem, r.State = true, e.Project, false, stop, stop
		_ = h.save()
		return
	}
	defer g.close()
	goalFileStartedWrite(h.rec.Folder, g, r, e)
	_ = h.save()
}

func goalFileStartedWrite(set *goalFolderSettings, g *goalFolderHandle, r *goalFileRecord, e goalOfferEntry) {
	if set.Append {
		goalFileAppendStarted(set, g, r, e)
		return
	}
	now := goalFilesNow()
	if seen, problem := g.stat(r.Name); problem != "" || seen.Device != r.Device || seen.Inode != r.Inode || seen.Size != r.Size || !seen.ModTime.Equal(r.ModTime) {
		r.Started, r.Project, r.Retry, r.Problem, r.State = true, e.Project, false, goalFileReplacedBeside, goalFileReplacedBeside
		return
	}
	_, round, _ := goalfiles.SplitKey(e.Identity)
	var before []byte
	content, seen, problem := g.read(r.Name)
	if problem == "" && (seen.Device != r.Device || seen.Inode != r.Inode) {
		problem = goalFileAnother
	}
	if problem == "" {
		d := goalFileDerive(set, r, content)
		goal, _ := goalinbox.SplitGoal(d.text, set.Phrase)
		if d.word != "" || d.round != round || goalinbox.GoalDigest(goal) != e.GoalDigest {
			problem = goalFileChangedSince
		} else {
			before = content
		}
	}
	dir, err := userdir.Config("loops", e.Loop)
	var cfg *config.Config
	if err == nil {
		cfg, err = config.Load(filepath.Join(dir, config.FileName))
	}
	if err == nil {
		_, err = createProgressFile(cfg, filepath.Join(set.Path, r.Name), now)
	}
	if err == nil {
		_, err = startProgressBeside(cfg, now)
	}
	r.Started, r.Project, r.Retry = true, e.Project, false
	switch {
	case err != nil:
		r.Problem, r.State = goalFileBesideProblem, goalFileBesideProblem
	case problem != "":
		r.Beside, r.Problem, r.State = true, goalFileChangedBeside, goalFileChangedBeside
	default:
		r.see(seen, now)
		r.Round, r.Beside, r.BeforeBytes, r.BeforeDigest, r.State = round+1, true, len(before), goalfiles.Digest(before), goalFileStartedBeside
	}
}

func goalFileStatusCommand(loop string) string {
	dir, err := userdir.Config("loops", loop)
	if err != nil || loop == "" {
		return ""
	}
	path := filepath.Join(dir, config.FileName)
	if c, ok := progressHomeCommand(path); ok {
		return "looptender status -c " + c
	}
	return "looptender status -c " + shellQuote(path)
}

func goalFileAppendStarted(set *goalFolderSettings, g *goalFolderHandle, r *goalFileRecord, e goalOfferEntry) {
	_, round, _ := goalfiles.SplitKey(e.Identity)
	project, _ := set.project(e.Project)
	at := e.ClosedAt
	if at.IsZero() {
		at = goalFilesNow()
	}
	block := goalfiles.Block(goalfiles.Started{At: at.Local(), Device: e.Device, ProjectDir: project.Dir, StatusCommand: goalFileStatusCommand(e.Loop)})
	var before []byte
	seen, wrote, problem := g.append(r.Name, r.Device, r.Inode, func(content []byte) ([]byte, string) {
		d := goalFileDerive(set, r, content)
		goal, _ := goalinbox.SplitGoal(d.text, set.Phrase)
		if d.word != "" || d.round != round || goalinbox.GoalDigest(goal) != e.GoalDigest {
			return nil, goalFileChangedSince
		}
		before = content
		return []byte(goalfiles.Separator(content) + block), ""
	})
	if seen.Inode != 0 {
		r.see(seen, goalFilesNow())
	}
	if problem != "" || !wrote {
		if problem == "" {
			problem = goalFileNotWritten
		}
		r.Problem, r.State, r.Retry = problem, problem, false
		return
	}
	m := goalfiles.MarkOf(before, block, 0)
	r.Started, r.Round, r.Project, r.BeforeBytes, r.BeforeDigest, r.Block, r.PutBack = true, round+1, e.Project, m.BeforeBytes, m.BeforeDigest, m.Block, 0
	r.State, r.Retry = goalFileStarted, false
}
