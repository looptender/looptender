package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/looptender/looptender/internal/goalfiles"
	"github.com/looptender/looptender/internal/goalinbox"
)

const goalsUsage = "usage: looptender goals review [--agent claude|codex] [--name NAME]\n       looptender goals scan\n       looptender goals folder add FOLDER [--project NAME=FOLDER]... [--default-project NAME] [--phrase TEXT] [--append-to-goal-file]\n       looptender goals folder off\n       looptender goals folder show"

type goalFolderOptions struct {
	folder         string
	projects       []string
	defaultProject string
	phrase         string
	append         bool
}

type repeatedFlag []string

func (r *repeatedFlag) String() string     { return strings.Join(*r, ",") }
func (r *repeatedFlag) Set(v string) error { *r = append(*r, v); return nil }

func goalsFolderCommand(e env, args []string, input io.Reader) int {
	if len(args) == 0 {
		e.errf(goalsUsage)
		return exitUsage
	}
	switch args[0] {
	case "off":
		return goalsFolderOff(e)
	case "show":
		return goalsFolderShow(e)
	case "add":
	default:
		e.errf(goalsUsage)
		return exitUsage
	}
	var o goalFolderOptions
	fs := flag.NewFlagSet("goals folder add", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	fs.Var((*repeatedFlag)(&o.projects), "project", "NAME=FOLDER: an existing Git project a goal here may choose with a first line Project: NAME (repeatable)")
	fs.StringVar(&o.defaultProject, "default-project", "", "the project of a goal that names none")
	fs.StringVar(&o.phrase, "phrase", goalinbox.DefaultPhrase, "the ready phrase, 2 to 40 characters on one line")
	fs.BoolVar(&o.append, "append-to-goal-file", false, "add Looptender's lines to the end of the goal file itself, instead of a progress file beside it; an open editor does not show them and may save over them")
	rest := args[1:]
	if len(rest) > 0 && !strings.HasPrefix(rest[0], "-") {
		o.folder, rest = rest[0], rest[1:]
	}
	if err := fs.Parse(rest); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if o.folder == "" && fs.NArg() == 1 {
		o.folder = fs.Arg(0)
	} else if fs.NArg() != 0 || o.folder == "" {
		e.errf(goalsUsage)
		return exitUsage
	}
	return goalsFolderAdd(e, o, input)
}

func goalProjectNameValid(name string) bool {
	if name == "" || len(name) > goalProjectNameMax {
		return false
	}
	for _, r := range name {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_' || r == '.') {
			return false
		}
	}
	return true
}

func goalFolderPlan(o goalFolderOptions) (goalFolderSettings, error) {
	var set goalFolderSettings
	path, err := filepath.Abs(o.folder)
	if err != nil {
		return set, err
	}
	if problem := goalFolderProblem(path); problem != "" {
		return set, fmt.Errorf("%s cannot be the goal folder: %s", path, problem)
	}
	phrase, ok := goalinbox.NormalPhrase(o.phrase)
	if !ok {
		return set, fmt.Errorf("--phrase must be %d to %d characters on one line, with no character that draws nothing", goalinbox.MinPhraseChars, goalinbox.MaxPhraseChars)
	}
	if len(o.projects) > goalFolderProjects {
		return set, fmt.Errorf("at most %d projects can be enabled for the goal folder", goalFolderProjects)
	}
	set = goalFolderSettings{On: true, Path: path, Phrase: phrase, Device: deviceName(), Append: o.append}
	if set.Device == "" {
		set.Device = "this device"
	}
	for _, spec := range o.projects {
		name, dir, ok := strings.Cut(spec, "=")
		if !ok || !goalProjectNameValid(name) {
			return set, fmt.Errorf("--project %s: write NAME=FOLDER, with a name of letters, digits, hyphens, underscores and dots, at most %d long", spec, goalProjectNameMax)
		}
		if _, taken := set.project(name); taken {
			return set, fmt.Errorf("--project %s: the name is given twice", name)
		}
		dir, err := existingDirectory(dir)
		if err != nil {
			return set, fmt.Errorf("--project %s: %w", name, err)
		}
		if pathWithin(path, dir) || pathWithin(dir, path) {
			return set, fmt.Errorf("--project %s: the goal folder and a project may not hold each other", name)
		}
		set.Projects = append(set.Projects, goalFolderProject{Name: name, Dir: dir})
	}
	if o.defaultProject != "" {
		p, ok := set.project(o.defaultProject)
		if !ok {
			return set, fmt.Errorf("--default-project %s is not one of the --project names", o.defaultProject)
		}
		set.DefaultProject = p.Name
	}
	return set, nil
}

func printGoalFolderReview(w io.Writer, set goalFolderSettings, markerThere bool) {
	fmt.Fprintf(w, "\nReview: turn on the goal folder on %s\n\n", set.Device)
	fmt.Fprintf(w, "Folder\n  %s\n", set.Path)
	fmt.Fprintln(w, "What Looptender reads there")
	fmt.Fprintln(w, "  The names, sizes and modification times of the entries directly in this folder. No subfolder is read and no link is followed.")
	fmt.Fprintf(w, "  The text of a .txt or .md file of yours directly in it, up to %d KiB, when the file is new or changed, and once more when you answer its review.\n", goalfiles.MaxFileBytes>>10)
	fmt.Fprintf(w, "  Its own marker file, %s.\n", goalFolderMarker)
	fmt.Fprintln(w, "What Looptender writes there")
	if markerThere {
		fmt.Fprintf(w, "  Nothing now: its marker file, %s, is already there and names this device.\n", goalFolderMarker)
	} else {
		fmt.Fprintf(w, "  Its marker file, %s, once, naming this device.\n", goalFolderMarker)
	}
	if set.Append {
		fmt.Fprintln(w, "  You chose to have Looptender add its lines to the goal file itself. After you answer yes to a goal's review and its loop has started: one block of Looptender's own lines at the end of that goal's file, saying when it started, where the project is and how to see progress. It only adds at the end and never changes, moves or removes what is there.")
		fmt.Fprintln(w, "  KNOW THIS FIRST: an editor that has the file open, TextEdit for one, does not show those lines until you open the file again. If you then save, it may warn that the file changed, and saving anyway removes Looptender's lines. Looptender adds them once more at the next scan, and not again after that.")
	} else {
		fmt.Fprintln(w, "  After you answer yes to a goal's review and its loop has started: one progress file beside that goal's file, named like it and ending in .progress.md, rewritten when the loop's state changes, for as long as that loop runs and also after this folder is turned off. Your goal file is never written. If the file was changed or replaced after it was last looked at, no progress file is made. Text you add below in it after the start, ended with the ready phrase, is read as a change; delivering a change is not built yet.")
	}
	fmt.Fprintln(w, "  Nothing else, and no other file. A file whose name says it is not plain text, such as one ending in .rtf, is never opened or changed. A .txt or .md file that turns out to hold rich text is opened, found so, and left as it is.")
	fmt.Fprintln(w, "Who can run the scan")
	fmt.Fprintln(w, "  Anyone, and an agent's session too. A scan starts nothing. It can write in this folder only what is named above for a goal whose start you confirmed.")
	fmt.Fprintln(w, "What is read to decide something")
	fmt.Fprintf(w, "  Whether a file's last non-empty line is the ready phrase, %q. That offers the goal for a review and starts nothing.\n", set.Phrase)
	fmt.Fprintln(w, "  Whether its first non-empty line is Project: NAME, for one of the projects below. That line is not part of the goal.")
	fmt.Fprintln(w, "Projects a goal here may choose")
	for _, p := range set.Projects {
		mark := ""
		if p.Name == set.DefaultProject {
			mark = "  (the project of a goal that names none)"
		}
		fmt.Fprintf(w, "  %s  %s%s\n", p.Name, p.Dir, mark)
	}
	if len(set.Projects) == 0 {
		fmt.Fprintln(w, "  None.")
	}
	if set.DefaultProject == "" {
		fmt.Fprintln(w, "  A goal that names no project waits: making a new project folder for it is not built yet.")
	}
	fmt.Fprintln(w, "What starts")
	fmt.Fprintln(w, "  Nothing by itself. The folder is read only when looptender goals scan runs, and a goal starts only after you answer yes in looptender goals review.")
	fmt.Fprintln(w, "Who can offer a goal")
	fmt.Fprintln(w, "  Anyone, and any program, that can write to this folder. Looptender cannot tell whether a folder is shared.")
	fmt.Fprintln(w)
}

func goalsFolderAdd(e env, o goalFolderOptions, input io.Reader) int {
	if !goalFilesSupported {
		e.errf("%s", goalFilesUnsupportedLine)
		return exitFailed
	}
	if !goalFolderByPerson() {
		e.errf("%s", goalFolderNotPerson)
		return exitFailed
	}
	p, ok := startGoalPrompter(e, input)
	if !ok || !startGoalOutputIsTerminal(e.stdout) {
		e.errf("%s", goalFolderNoTerminal)
		return exitFailed
	}
	set, err := goalFolderPlan(o)
	if err != nil {
		e.errf("goals folder add: %v. Nothing changed", err)
		return exitUsage
	}
	h, err := acquireGoalFiles()
	if err != nil {
		e.errf("goals folder add: %v. Nothing changed", err)
		return exitFailed
	}
	defer h.Release()
	if old := h.rec.Folder; old != nil && old.On && old.Path != set.Path {
		e.errf("goals folder add: this device already has a goal folder, %s. Run looptender goals folder off first; one folder is read per device. Nothing changed", old.Path)
		return exitFailed
	}
	g, err := openGoalFolder(set.Path)
	if err != nil {
		e.errf("goals folder add: %s cannot be opened as the goal folder: %v. Nothing changed", set.Path, err)
		return exitFailed
	}
	defer g.close()
	mark, there, err := readGoalFolderMark(g)
	switch {
	case err != nil:
		e.errf("goals folder add: %v. Nothing changed", err)
		return exitFailed
	case there && (mark.Device != set.Device || h.rec.Folder == nil || h.rec.Folder.InboxID != mark.Inbox):
		e.errf("goals folder add: the marker file in this folder says that %s reads it, and this device's own record does not hold that marker's inbox id. Moving a goal folder to another device is not built yet. If this device wrote the marker and lost its record, delete %s in the folder yourself and run this again. Nothing changed", oneTerminalLine(mark.Device), goalFolderMarker)
		return exitFailed
	}
	printGoalFolderReview(e.stdout, set, there)
	if !p.flush() || !p.canSeeTypedAhead() {
		e.errf("%s", goalFolderNoTerminal)
		return exitFailed
	}
	fmt.Fprint(e.stdout, "Type yes to turn this folder on. Anything else changes nothing: ")
	line, _ := readInitLine(e.ctx, p.r)
	if strings.TrimSpace(line) != "yes" {
		fmt.Fprintln(e.stdout, "Not turned on: the answer was not yes. Nothing changed.")
		return exitFailed
	}
	if !goalFolderByPerson() {
		e.errf("%s", goalFolderNotPerson)
		return exitFailed
	}
	now := goalFilesNow()
	set.AddedAt, set.InboxID = now, mark.Inbox
	if !there {
		id, err := goalReviewID()
		if err != nil {
			e.errf("goals folder add: no inbox id could be made. Nothing changed")
			return exitFailed
		}
		set.InboxID = id
		data, err := json.MarshalIndent(goalFolderMark{Version: 1, Inbox: id, Device: set.Device, At: now}, "", "  ")
		if err == nil {
			err = g.createMarker(append(data, '\n'))
		}
		if err != nil {
			e.errf("goals folder add: the marker file could not be written (%v). The folder is not turned on", err)
			return exitFailed
		}
	}
	if old := h.rec.Folder; old == nil || old.Path != set.Path || old.InboxID != set.InboxID {
		h.rec.Files = nil
	}
	h.rec.Folder = &set
	if err := h.save(); err != nil {
		e.errf("goals folder add: the record of the goal folder could not be saved (%v). The folder is not turned on; its marker file stays", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "The goal folder is on: %s\nTo look for goals there, run: looptender goals scan\nTo turn it off, run: looptender goals folder off\n", set.Path)
	return exitOK
}

func goalsFolderOff(e env) int {
	h, err := acquireGoalFiles()
	if err != nil {
		e.errf("goals folder off: %v. Nothing changed", err)
		return exitFailed
	}
	defer h.Release()
	if h.rec.Folder == nil || !h.rec.Folder.On {
		fmt.Fprintln(e.stdout, "No goal folder is on on this device. Nothing changed.")
		return exitOK
	}
	h.rec.Folder.On = false
	if err := h.save(); err != nil {
		e.errf("goals folder off: the record of the goal folder could not be saved (%v). Nothing changed", err)
		return exitFailed
	}
	fmt.Fprintf(e.stdout, "The goal folder is off: %s\nNo scan lists or reads it now, no goal already offered from it is shown for a review, and nothing more is added to a goal file there. A loop that already started from a goal there is not stopped by this: while it runs, its supervisor keeps rewriting that loop's progress file beside the goal. To end that, stop the loop with looptender stop -c and the path that looptender status shows for it; the progress file then stays as last written. The marker file and every goal file stay as they are.\n", h.rec.Folder.Path)
	return exitOK
}

func goalsFolderShow(e env) int {
	rec, err := readGoalFiles()
	if err != nil {
		e.errf("goals folder show: %v", err)
		return exitFailed
	}
	set := rec.Folder
	if set == nil {
		fmt.Fprintln(e.stdout, "No goal folder was turned on on this device.")
		return exitOK
	}
	state := "off"
	if set.On {
		state = "on"
	}
	fmt.Fprintf(e.stdout, "Goal folder (%s): %s\nReady phrase: %q\n", state, set.Path, set.Phrase)
	for _, p := range set.Projects {
		fmt.Fprintf(e.stdout, "Project %s: %s\n", p.Name, p.Dir)
	}
	if set.DefaultProject != "" {
		fmt.Fprintf(e.stdout, "A goal that names no project goes to: %s\n", set.DefaultProject)
	}
	for _, f := range rec.Files {
		fmt.Fprintf(e.stdout, "%s: %s\n", goalFileShownName(f.Name), goalFileSentence(f.State))
	}
	return exitOK
}

type goalsScanRun struct {
	e      env
	set    *goalFolderSettings
	folder *goalFolderHandle
	offers *goalOffersHold
}

func goalOffersNotShown(entries []goalOfferEntry) int {
	n := 0
	for _, entry := range entries {
		if entry.State == goalinbox.Offered && goalOfferWaits(entry) != "" {
			n++
		}
	}
	return n
}

func (s *goalsScanRun) say(r *goalFileRecord, word string) {
	r.State = word
	fmt.Fprintf(s.e.stdout, "%s: %s\n", goalFileShownName(r.Name), goalFileSentence(word))
}

func (s *goalsScanRun) voidOpen(key goalinbox.GoalKey, reason goalinbox.VoidReason) {
	if last := s.offers.latest(key); last != nil && (last.State == goalinbox.Offered || last.State == goalinbox.Reviewing) {
		_, _ = s.offers.void(key, reason)
	}
}

func (s *goalsScanRun) offer(r *goalFileRecord, d goalFileOffer) {
	key := goalinbox.GoalKey{Source: goalfiles.Source, Identity: goalfiles.Key(r.ID, d.round)}
	since := r.Since
	if d.round > 0 {
		since = goalFilesNow()
		if _, phrase := goalinbox.SplitGoal(d.text, s.set.Phrase); !phrase {
			s.voidOpen(key, goalinbox.VoidChanged)
			word := goalFileChangeNoPhrase
			if strings.TrimSpace(d.text) == "" {
				word = goalFileStarted
				if r.Beside {
					word = goalFileStartedBeside
				}
			}
			s.say(r, word)
			return
		}
		if last := s.offers.latest(key); (last == nil || last.State != goalinbox.Offered) && goalOffersNotShown(s.offers.rec.Entries) >= goalFileChangesWaitingMax {
			r.Retry = true
			s.say(r, goalFileChangesFull)
			return
		}
	}
	_, a, err := s.offers.offer(goalinbox.Offer{Goal: key, Device: s.set.Device, Project: d.project, Content: []byte(d.text), Phrase: s.set.Phrase, UnchangedSince: since},
		"", goalOfferSettings{SourceOn: true, ProjectEnabled: d.enabled})
	switch {
	case errors.Is(err, errGoalOffersFull):
		r.Retry = true
		s.say(r, goalFileWaitingFull)
	case err != nil:
		r.Retry = true
		s.say(r, goalFileOfferUnsaved)
	case d.word != "":
		s.say(r, d.word)
		if d.label != "" {
			fmt.Fprintf(s.e.stdout, "  Its new project folder would be named %s.\n", d.label)
		}
	case a.Refusal == goalinbox.Accepted && d.round > 0:
		s.say(r, goalFileChangeOffered)
	case a.Refusal == goalinbox.Accepted:
		s.say(r, goalFileOffered)
	case a.Wait != goalinbox.NoWait:
		r.Retry = a.Wait == goalinbox.WaitQuiet || a.Wait == goalinbox.WaitClockWrong
		s.say(r, string(a.Wait))
	default:
		r.Retry = a.Refusal == goalinbox.RefusedDayCap || a.Refusal == goalinbox.RefusedPaused
		s.say(r, string(a.Refusal))
	}
}

func (s *goalsScanRun) file(r *goalFileRecord, seen goalFileSeen) {
	started := s.offers.latest(goalinbox.GoalKey{Source: goalfiles.Source, Identity: goalfiles.Key(r.ID, r.Round)})
	owed := !r.Started && r.Problem == "" && started != nil && started.State == goalinbox.Started
	if owed && !s.set.Append {
		goalFileStartedWrite(s.set, s.folder, r, *started)
		r.see(seen, goalFilesNow())
		s.say(r, r.State)
		return
	}
	changed := r.see(seen, goalFilesNow())
	if r.Problem != "" {
		r.Retry = false
		s.say(r, r.Problem)
		return
	}
	if !changed && !r.Retry && !owed {
		fmt.Fprintf(s.e.stdout, "%s: %s\n", goalFileShownName(r.Name), goalFileSentence(goalFileUnchanged))
		return
	}
	r.Retry = false
	content, read, problem := s.folder.read(r.Name)
	if problem != "" {
		s.say(r, problem)
		return
	}
	r.see(read, goalFilesNow())
	if owed {
		goalFileStartedWrite(s.set, s.folder, r, *started)
		s.say(r, r.State)
		return
	}
	d := goalFileDerive(s.set, r, content)
	switch goalfiles.State(d.word) {
	case goalfiles.Gone:
		block := r.Block
		after, wrote, problem := s.folder.append(r.Name, r.Device, r.Inode, func(content []byte) ([]byte, string) {
			if goalfiles.Read(content, r.mark()).State != goalfiles.Gone {
				return nil, ""
			}
			return []byte(goalfiles.Separator(content) + block), ""
		})
		if after.Inode != 0 {
			r.see(after, goalFilesNow())
		}
		switch {
		case problem == goalFileChangedInWrite:
			r.Problem = problem
			s.say(r, problem)
		case problem != "":
			s.say(r, problem)
		case wrote:
			r.PutBack++
			r.Retry = true
			s.say(r, goalFilePutBack)
		default:
			r.Retry = true
			s.say(r, goalFileUnchanged)
		}
	case goalfiles.GoneAgain, goalfiles.ChangedAbove, goalfiles.Foreign:
		s.voidOpen(goalinbox.GoalKey{Source: goalfiles.Source, Identity: goalfiles.Key(r.ID, r.Round)}, goalinbox.VoidChanged)
		s.say(r, d.word)
	default:
		s.offer(r, d)
	}
}

func goalsScan(e env) int {
	if !goalFilesSupported {
		e.errf("%s", goalFilesUnsupportedLine)
		return exitFailed
	}
	h, err := acquireGoalFiles()
	if err != nil {
		e.errf("goals scan: %v. Nothing was read", err)
		return exitFailed
	}
	defer h.Release()
	set := h.rec.Folder
	if set == nil || !set.On {
		fmt.Fprintln(e.stdout, "No goal folder is on on this device. Nothing was read. A person turns one on with: looptender goals folder add FOLDER")
		return exitOK
	}
	if problem := goalFolderProblem(set.Path); problem != "" {
		e.errf("goals scan: the goal folder %s is not read: %s. Nothing was read", set.Path, problem)
		return exitFailed
	}
	folder, stop := openGoalFolderChecked(set)
	switch stop {
	case "":
	case goalFolderMarkAtStart:
		e.errf("goals scan: the marker file in %s is missing, unreadable or names another device or inbox, so this device does not read the folder. Nothing was read", set.Path)
		return exitFailed
	default:
		e.errf("goals scan: the goal folder %s is not read: %v. Nothing was read", set.Path, errGoalFolderMoved)
		return exitFailed
	}
	defer folder.close()
	listed, rich, err := folder.list()
	if err != nil {
		e.errf("goals scan: the goal folder cannot be listed (%v). Nothing was read", err)
		return exitFailed
	}
	dir, err := goalOffersDir()
	if err != nil {
		e.errf("goals scan: the folder for looptender's own files cannot be found: %v. Nothing was read", err)
		return exitFailed
	}
	offers, err := acquireGoalOffers(dir, goalFilesNow())
	if err != nil {
		e.errf("goals scan: %v. Nothing was read", err)
		return exitFailed
	}
	defer offers.Release()
	s := &goalsScanRun{e: e, set: set, folder: folder, offers: offers}
	matched := map[string]bool{}
	found := make([]*goalFileRecord, len(listed))
	for pass := 0; pass < 2; pass++ {
		for i, seen := range listed {
			if found[i] != nil {
				continue
			}
			for j := range h.rec.Files {
				r := &h.rec.Files[j]
				same := r.Device == seen.Device && r.Inode == seen.Inode
				if matched[r.ID] || pass == 0 && !same || pass == 1 && r.Name != seen.Name {
					continue
				}
				found[i], matched[r.ID] = r, true
				break
			}
		}
	}
	known := map[goalFileSeen]string{}
	for i, r := range found {
		if r != nil {
			known[listed[i]] = r.ID
		}
	}
	looked := 0
	for _, seen := range listed {
		id := known[seen]
		looked++
		if r := h.rec.file(id); seen.Beside && (r == nil || !r.Beside) {
			fmt.Fprintf(e.stdout, "%s: a file named %s is beside it and is not the progress file Looptender made for it, so it is not read. That is the name its progress file would have; two goal files whose names differ only in their ending share it.\n", goalFileShownName(seen.Name), goalFileShownName(goalfiles.ProgressName(seen.Name)))
			continue
		}
		if id == "" {
			var err error
			if id, err = goalFileNewID(); err != nil {
				e.errf("goals scan: no id could be made for %s, so it is not read now", goalFileShownName(seen.Name))
				continue
			}
			h.rec.Files = append(h.rec.Files, goalFileRecord{ID: id, Name: seen.Name})
			matched[id] = true
		}
		s.file(h.rec.file(id), seen)
	}
	var kept, gone []goalFileRecord
	for _, r := range h.rec.Files {
		switch {
		case matched[r.ID]:
			kept = append(kept, r)
		default:
			for round := 0; round <= r.Round; round++ {
				s.voidOpen(goalinbox.GoalKey{Source: goalfiles.Source, Identity: goalfiles.Key(r.ID, round)}, goalinbox.VoidRemoved)
			}
			if r.Started || r.Round > 0 || r.Problem != "" {
				gone = append(gone, r)
			}
		}
	}
	sort.SliceStable(gone, func(i, j int) bool { return gone[i].SeenAt.After(gone[j].SeenAt) })
	if len(gone) > goalFilesKeepGone {
		gone = gone[:goalFilesKeepGone]
	}
	h.rec.Files = append(kept, gone...)
	if err := h.save(); err != nil {
		e.errf("goals scan: the record of the goal folder could not be saved (%v). What this scan found is looked for again at the next one", err)
		return exitFailed
	}
	for _, name := range rich {
		fmt.Fprintf(e.stdout, "%s: it is not plain text, so it is not read and not changed. Save it as plain text with a name ending in .txt; in TextEdit choose Format, then Make Plain Text.\n", goalFileShownName(name))
	}
	if looked == 0 {
		fmt.Fprintln(e.stdout, "No .txt or .md file of yours is directly in the goal folder.")
	}
	hidden := goalOffersNotShown(offers.rec.Entries)
	if n := offers.count(goalinbox.Offered) - hidden; n > 0 {
		fmt.Fprintf(e.stdout, "Goals waiting for a review on this device: %d. Nothing was started.\n", n)
	}
	if hidden > 0 {
		fmt.Fprintf(e.stdout, "Changes waiting for delivery, which no review shows: %d, of at most %d. Each takes one of the %d places for waiting goals. Delivering a change is not built yet; to clear one, delete the text added below Looptender's block in its file and scan again.\n", hidden, goalFileChangesWaitingMax, goalOffersWaitingMax)
	}
	return exitOK
}
