//go:build unix

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/goalfiles"
	"github.com/looptender/looptender/internal/goalinbox"
)

const fictionalFileGoal = "Add a fictional-files greeting page.\nIt greets the visitor by name.\nbuild it\n"

type goalFilesFixture struct {
	goalFixture
	folder string
	now    *time.Time
}

func newGoalFilesFixture(t *testing.T) *goalFilesFixture {
	t.Helper()
	f := &goalFilesFixture{goalFixture: newGoalFixture(t, "example-files"), now: new(time.Time)}
	*f.now = goalOfferT0
	f.folder = filepath.Join(f.root, "goals")
	if err := os.Mkdir(f.folder, 0o700); err != nil {
		t.Fatal(err)
	}
	oldDir, oldNow, oldReviewNow, oldDevice, oldPerson, oldID, oldSupported, oldWrite := goalFilesDir, goalFilesNow, goalsReviewNow, deviceName, goalFolderByPerson, goalFileNewID, goalFilesSupported, goalFileWrite
	t.Cleanup(func() {
		goalFilesDir, goalFilesNow, goalsReviewNow, deviceName, goalFolderByPerson, goalFileNewID, goalFilesSupported, goalFileWrite = oldDir, oldNow, oldReviewNow, oldDevice, oldPerson, oldID, oldSupported, oldWrite
	})
	own := filepath.Join(f.root, "own-state", "goal-files")
	goalFilesDir = func() (string, error) { return own, nil }
	goalFilesNow = func() time.Time { return *f.now }
	goalsReviewNow = func() time.Time { return *f.now }
	deviceName = func() string { return "example-device" }
	goalFolderByPerson = func() bool { return true }
	made := 0
	goalFileNewID = func() (string, error) { made++; return fmt.Sprintf("fictionalfile%d", made), nil }
	return f
}

func (f *goalFilesFixture) add(typed string, args ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := goalsFolderCommand(env{context.Background(), &out, &errOut}, append([]string{"add"}, args...), &typedLines{[]string{typed}})
	return code, out.String(), errOut.String()
}

func (f *goalFilesFixture) on(t *testing.T) {
	t.Helper()
	if code, out, errOut := f.add("yes", f.folder, "--project", "example-app="+f.project, "--default-project", "example-app"); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func (f *goalFilesFixture) onAppending(t *testing.T) {
	t.Helper()
	code, out, errOut := f.add("yes", f.folder, "--project", "example-app="+f.project, "--default-project", "example-app", "--append-to-goal-file")
	if code != exitOK || !strings.Contains(out, "KNOW THIS FIRST: an editor that has the file open") {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
}

func (f *goalFilesFixture) scan(t *testing.T) string {
	t.Helper()
	var out, errOut bytes.Buffer
	if code := goalsScan(env{context.Background(), &out, &errOut}); code != exitOK {
		t.Fatalf("scan: %d\n%s\n%s", code, out.String(), errOut.String())
	}
	return out.String()
}

func (f *goalFilesFixture) review(typed ...string) (int, string, string) {
	var out, errOut bytes.Buffer
	code := goalsReview(env{context.Background(), &out, &errOut}, goalsReviewOptions{agent: "claude", name: f.name}, &typedLines{typed}, f.lookPath)
	return code, out.String(), errOut.String()
}

func (f *goalFilesFixture) write(t *testing.T, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(f.folder, name), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (f *goalFilesFixture) saveOver(t *testing.T, name, text string) {
	t.Helper()
	tmp := filepath.Join(f.folder, ".saving-"+name)
	if err := os.WriteFile(tmp, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, filepath.Join(f.folder, name)); err != nil {
		t.Fatal(err)
	}
}

func (f *goalFilesFixture) text(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(f.folder, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func (f *goalFilesFixture) offers(t *testing.T) []goalOfferEntry {
	t.Helper()
	dir, err := goalOffersDir()
	if err != nil {
		t.Fatal(err)
	}
	h, err := acquireGoalOffers(dir, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	return append([]goalOfferEntry(nil), h.rec.Entries...)
}

func (f *goalFilesFixture) record(t *testing.T) goalFilesRecord {
	t.Helper()
	rec, err := readGoalFiles()
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (f *goalFilesFixture) decline(t *testing.T) {
	t.Helper()
	dir, _ := goalOffersDir()
	h, err := acquireGoalOffers(dir, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	e, opening, err := h.openReview(false, fixedReviewDigest)
	if err != nil || opening != goalinbox.OpenNow {
		t.Fatalf("%s %v", opening, err)
	}
	if _, err := h.step(e.ReviewID, goalinbox.Decline, "", "", ""); err != nil {
		t.Fatal(err)
	}
}

func (f *goalFilesFixture) started(t *testing.T, name, text string) string {
	t.Helper()
	f.onAppending(t)
	f.write(t, name, text)
	f.scan(t)
	if code, out, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
		t.Fatalf("%d, %d starts\n%s\n%s", code, *f.starts, errOut, out)
	}
	got := f.text(t, name)
	if !strings.HasPrefix(got, text) {
		t.Fatalf("the person's text changed:\n%q", got)
	}
	return got
}

func (f *goalFilesFixture) mark(t *testing.T) (goalFolderMark, bool, error) {
	t.Helper()
	g, err := openGoalFolder(f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	return readGoalFolderMark(g)
}

func (f *goalFilesFixture) waiting(t *testing.T, identity string) {
	t.Helper()
	dir, _ := goalOffersDir()
	h, err := acquireGoalOffers(dir, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	_, a, err := h.offer(goalinbox.Offer{Goal: goalinbox.GoalKey{Source: goalfiles.Source, Identity: identity}, Device: "example-device", Project: "example-app",
		Content: []byte("Tidy the fictional page " + identity + ".\nbuild it\n"), Phrase: goalinbox.DefaultPhrase, UnchangedSince: *f.now}, "", goalOfferSettings{SourceOn: true, ProjectEnabled: true})
	if err != nil || a.Refusal != goalinbox.Accepted {
		t.Fatalf("%s: %+v %v", identity, a, err)
	}
}

func (f *goalFilesFixture) clear(t *testing.T, identity string) {
	t.Helper()
	dir, _ := goalOffersDir()
	h, err := acquireGoalOffers(dir, *f.now)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Release()
	if _, err := h.void(goalinbox.GoalKey{Source: goalfiles.Source, Identity: identity}, goalinbox.VoidRemoved); err != nil {
		t.Fatal(err)
	}
}

func jsonText(t *testing.T, s string) string {
	t.Helper()
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestAGoalFolderIsOffUntilAPersonTurnsItOn(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.write(t, "plan.txt", fictionalFileGoal)
	if out := f.scan(t); !strings.Contains(out, "No goal folder is on on this device. Nothing was read.") {
		t.Fatalf("scan: %s", out)
	}
	if len(f.offers(t)) != 0 || f.record(t).Folder != nil {
		t.Fatal("a folder nobody turned on was read")
	}
	if _, err := os.Lstat(filepath.Join(f.folder, goalFolderMarker)); !os.IsNotExist(err) {
		t.Fatalf("a marker file was written: %v", err)
	}
	goalFolderByPerson = func() bool { return false }
	if code, _, errOut := f.add("yes", f.folder); code != exitFailed || !strings.Contains(errOut, goalFolderNotPerson) {
		t.Fatalf("an agent's session turned the folder on: %d %s", code, errOut)
	}
	goalFolderByPerson = func() bool { return true }
	code, out, _ := f.add("no", f.folder)
	if code != exitFailed || !strings.Contains(out, "Review: turn on the goal folder on example-device") || !strings.Contains(out, "What Looptender writes there") || !strings.Contains(out, "Nothing changed.") {
		t.Fatalf("declined: %d\n%s", code, out)
	}
	if f.record(t).Folder != nil {
		t.Fatal("an answer other than yes turned the folder on")
	}
	if _, err := os.Lstat(filepath.Join(f.folder, goalFolderMarker)); !os.IsNotExist(err) {
		t.Fatalf("a marker file was written: %v", err)
	}
	initInputIsTerminal = func(io.Reader) bool { return false }
	if code, _, errOut := f.add("yes", f.folder); code != exitFailed || !strings.Contains(errOut, goalFolderNoTerminal) {
		t.Fatalf("a piped answer turned the folder on: %d %s", code, errOut)
	}
}

func TestAGoalFolderTurnedOnAndOff(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	set := f.record(t).Folder
	if set == nil || !set.On || set.Path != f.folder || set.Phrase != goalinbox.DefaultPhrase || set.Device != "example-device" || set.DefaultProject != "example-app" || set.InboxID == "" {
		t.Fatalf("%+v", set)
	}
	mark, there, err := f.mark(t)
	if err != nil || !there || mark.Inbox != set.InboxID || mark.Device != "example-device" {
		t.Fatalf("%+v %v %v", mark, there, err)
	}
	f.write(t, "plan.txt", fictionalFileGoal)
	f.scan(t)
	var out, errOut bytes.Buffer
	if code := goalsFolderCommand(env{context.Background(), &out, &errOut}, []string{"off"}, nil); code != exitOK {
		t.Fatalf("%d %s", code, errOut.String())
	}
	for _, want := range []string{"No scan lists or reads it now", "A loop that already started from a goal there is not stopped by this", "keeps rewriting that loop's progress file beside the goal", "stop the loop with looptender stop -c"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("turning the folder off does not say %q\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "Nothing there is") {
		t.Errorf("turning the folder off says nothing is written there:\n%s", out.String())
	}
	if scan := f.scan(t); !strings.Contains(scan, "Nothing was read") {
		t.Fatalf("scan after off: %s", scan)
	}
	if code, shown, _ := f.review("yes"); code != exitOK || !strings.Contains(shown, "turned off on this device") || *f.starts != 0 {
		t.Fatalf("a goal from a folder that is off was shown: %d\n%s", code, shown)
	}
	if got := f.text(t, "plan.txt"); got != fictionalFileGoal {
		t.Fatalf("the goal file changed: %q", got)
	}
	if _, err := os.Lstat(filepath.Join(f.folder, goalFolderMarker)); err != nil {
		t.Fatalf("the marker file was removed: %v", err)
	}
}

func TestAGoalFolderInsideARepositoryOrBehindALinkIsRefused(t *testing.T) {
	f := newGoalFilesFixture(t)
	inside := filepath.Join(f.project, "goals")
	link := filepath.Join(f.root, "goals-link")
	behind := filepath.Join(f.root, "linked-parent")
	file := filepath.Join(f.root, "a-file")
	if err := os.Mkdir(inside, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.folder, link); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.folder, "deeper"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(f.folder, behind); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	own, err := goalFilesDir()
	if err != nil {
		t.Fatal(err)
	}
	bare := filepath.Join(f.root, "example-bare.git")
	for _, dir := range []string{filepath.Join(bare, "objects"), filepath.Join(bare, "refs"), filepath.Join(bare, "goals")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(bare, "HEAD"), []byte("ref: refs/heads/main\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct{ name, folder, want string }{
		{"a bare repository", bare, "inside a bare Git repository"},
		{"a folder in a bare repository", filepath.Join(bare, "goals"), "inside a bare Git repository"},
		{"a project", f.project, "inside a Git working tree"},
		{"a folder in a project", inside, "inside a Git working tree"},
		{"a link", link, "it is a link"},
		{"reached through a link", filepath.Join(behind, "deeper"), "reached through a link"},
		{"not a folder", file, "not a folder"},
		{"missing", filepath.Join(f.root, "nowhere"), "cannot be found"},
	} {
		code, out, errOut := f.add("yes", c.folder)
		if code == exitOK || !strings.Contains(errOut, c.want) || !strings.Contains(errOut, "Nothing changed") || strings.Contains(out, "Review:") {
			t.Errorf("%s: %d\n%s\n%s", c.name, code, out, errOut)
		}
	}
	if _, err := os.Lstat(own); !os.IsNotExist(err) {
		t.Errorf("a record was written for a refused folder: %v", err)
	}
	if code, _, errOut := f.add("yes", f.folder, "--project", "example-app="+f.project, "--default-project", "other"); code != exitUsage || !strings.Contains(errOut, "not one of the --project names") {
		t.Errorf("default project: %d %s", code, errOut)
	}
	f.on(t)
	if err := os.Mkdir(filepath.Join(f.folder, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := goalsScan(env{context.Background(), &out, &errOut}); code != exitFailed || !strings.Contains(errOut.String(), "inside a Git working tree") {
		t.Errorf("a folder that is now inside a working tree was read: %d %s", code, errOut.String())
	}
}

func TestLinksAndOtherEntriesInAGoalFolderAreNotRead(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	outside := filepath.Join(f.root, "outside.txt")
	if err := os.WriteFile(outside, []byte(fictionalFileGoal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(f.folder, "link.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(outside, filepath.Join(f.folder, "second-name.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.folder, "deeper"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(f.folder, "folder.txt"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"deeper/plan.txt", ".hidden.txt", "~draft.txt", "notes.rtf", "plan.txt.part", "done.txt", "done.progress.md"} {
		f.write(t, name, fictionalFileGoal)
	}
	out := f.scan(t)
	if len(f.offers(t)) != 0 || len(f.record(t).Files) != 0 || !strings.Contains(out, "done.txt: a file named done.progress.md is beside it and is not the progress file Looptender made for it, so it is not read.") ||
		strings.Count(out, "\n") != 2 || !strings.Contains(out, "notes.rtf: it is not plain text, so it is not read and not changed.") {
		t.Fatalf("an entry that does not count was read, or the scan does not say why done.txt is left alone:\n%s\n%+v", out, f.offers(t))
	}
	if err := syscall.Mkfifo(filepath.Join(f.folder, "pipe.txt"), 0o600); err != nil {
		t.Fatal(err)
	}
	f.write(t, "large.txt", strings.Repeat("a fictional line\n", goalfiles.MaxFileBytes/17+1))
	out = f.scan(t)
	if len(f.offers(t)) != 0 || strings.Contains(out, "pipe.txt") || !strings.Contains(out, "large.txt: it is larger than a goal file may be, so it is not read") {
		t.Fatalf("a named pipe or a file over the size limit was read:\n%s", out)
	}
	g, err := openGoalFolder(f.folder)
	if err != nil {
		t.Fatal(err)
	}
	defer g.close()
	for name, want := range map[string]string{"pipe.txt": goalFileNotPlain, "link.txt": goalFileLink, "second-name.txt": goalFileNotPlain, "large.txt": goalFileTooLarge, "folder.txt": goalFileNotPlain, "nowhere.txt": goalFileGone} {
		if content, _, problem := g.read(name); problem != want || content != nil {
			t.Errorf("%s: read with %q, want %q", name, problem, want)
		}
	}
	elsewhere := filepath.Join(f.root, "elsewhere")
	if err := os.Mkdir(elsewhere, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(elsewhere, "plan.txt"), []byte(fictionalFileGoal), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.folder, f.folder+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, f.folder); err != nil {
		t.Fatal(err)
	}
	if _, _, problem := g.read("plan.txt"); problem != goalFileGone {
		t.Errorf("a folder swapped for a link after it was opened was followed: %q", problem)
	}
	if _, err := openGoalFolder(f.folder); err == nil {
		t.Error("a link in the goal folder's place was opened as the goal folder")
	}
	if err := os.Remove(f.folder); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(f.folder+"-moved", f.folder); err != nil {
		t.Fatal(err)
	}
	f.write(t, "foreign.txt", "Add a page.\n\n"+goalfiles.BlockBegin+"\nStarted somewhere.\n"+goalfiles.BlockEnd+"\n\nbuild it\n")
	if out := f.scan(t); len(f.offers(t)) != 0 || !strings.Contains(out, "foreign.txt: it holds a block that looks like Looptender's") {
		t.Fatalf("a file with a block Looptender has no record of was offered:\n%s", out)
	}
}

func TestAGoalFileWaitsForTheReadyPhraseAndThenGetsOneOffer(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	f.write(t, "plan.txt", "Add a fictional-files greeting page.\n")
	if out := f.scan(t); len(f.offers(t)) != 0 || !strings.Contains(out, "plan.txt: it does not end with the ready phrase") {
		t.Fatalf("a goal without the ready phrase was offered at once:\n%s", out)
	}
	*f.now = f.now.Add(time.Minute)
	f.saveOver(t, "plan.txt", strings.Replace(fictionalFileGoal, "build it", "  Build It. ", 1))
	if out := f.scan(t); !strings.Contains(out, "plan.txt: offered for a review") || !strings.Contains(out, "Goals waiting for a review on this device: 1. Nothing was started.") {
		t.Fatalf("scan: %s", out)
	}
	offers := f.offers(t)
	if len(offers) != 1 {
		t.Fatalf("%+v", offers)
	}
	e := offers[0]
	if e.Source != goalfiles.Source || e.Identity != "fictionalfile1" || e.State != goalinbox.Offered || e.Readiness != goalinbox.ReadyPhrase || e.Project != "example-app" || e.Device != "example-device" ||
		e.Goal != "Add a fictional-files greeting page.\nIt greets the visitor by name." || e.Reference != "" {
		t.Fatalf("%+v", e)
	}
	for i := 0; i < 2; i++ {
		*f.now = f.now.Add(time.Minute)
		if out := f.scan(t); len(f.offers(t)) != 1 || !strings.Contains(out, "plan.txt: unchanged since the last look") {
			t.Fatalf("a second scan offered it again:\n%s", out)
		}
	}
	if *f.starts != 0 || !strings.HasSuffix(f.text(t, "plan.txt"), "  Build It. \n") {
		t.Fatal("a scan started something or wrote to the goal file")
	}
	f.write(t, "quiet.md", "Tidy the fictional-files page.\n")
	f.scan(t)
	*f.now = f.now.Add(goalinbox.QuietWait + time.Minute)
	if out := f.scan(t); !strings.Contains(out, "quiet.md: offered for a review") {
		t.Fatalf("a goal left alone for ten minutes was not offered once:\n%s", out)
	}
	if offers := f.offers(t); len(offers) != 2 || offers[1].Readiness != goalinbox.ReadyQuiet || offers[1].Identity != "fictionalfile2" {
		t.Fatalf("%+v", offers)
	}
}

func TestAnEditedGoalFileKeepsItsReviewCounts(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	f.write(t, "plan.txt", fictionalFileGoal)
	for i := 0; i < goalinbox.ReviewsPerGoalWithPhrase; i++ {
		f.scan(t)
		f.decline(t)
		*f.now = f.now.Add(time.Minute)
		f.saveOver(t, "plan.txt", fmt.Sprintf("Add fictional-files page number %d.\nbuild it\n", i))
	}
	out := f.scan(t)
	offers := f.offers(t)
	if len(offers) != goalinbox.ReviewsPerGoalWithPhrase || !strings.Contains(out, "plan.txt: it was reviewed as often as one goal may be") {
		t.Fatalf("an edit, saved as a new file under the same name, reset the goal's counts:\n%s\n%+v", out, offers)
	}
	for _, e := range offers {
		if e.Identity != "fictionalfile1" || e.State != goalinbox.Declined {
			t.Fatalf("%+v", e)
		}
	}
	if err := os.Rename(filepath.Join(f.folder, "plan.txt"), filepath.Join(f.folder, "renamed.txt")); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Minute)
	f.scan(t)
	if rec := f.record(t); len(rec.Files) != 1 || rec.Files[0].ID != "fictionalfile1" || rec.Files[0].Name != "renamed.txt" {
		t.Fatalf("a renamed file became another goal: %+v", rec.Files)
	}
}

func TestAStartedGoalGetsAProgressFileBesideItAndIsNeverWritten(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	if set := f.record(t).Folder; set.Append {
		t.Fatal("adding to the goal file is on without a person choosing it")
	}
	f.write(t, "plan.txt", fictionalFileGoal)
	f.write(t, "notes.rtf", "{\\rtf1 fictional-files}\n")
	f.write(t, "rich.txt", "{\\rtf1\\ansi Add a fictional-files page.}\nbuild it\n")
	out := f.scan(t)
	for _, want := range []string{"notes.rtf: it is not plain text, so it is not read and not changed.", "rich.txt: it holds rich text, not plain text", "plan.txt: offered for a review"} {
		if !strings.Contains(out, want) {
			t.Errorf("scan lacks %q\n%s", want, out)
		}
	}
	if code, shown, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
		t.Fatalf("%d\n%s\n%s", code, shown, errOut)
	}
	if got := f.text(t, "plan.txt"); got != fictionalFileGoal {
		t.Fatalf("the goal file was written:\n%q", got)
	}
	if got := f.text(t, "notes.rtf"); got != "{\\rtf1 fictional-files}\n" {
		t.Fatalf("a rich text file was changed: %q", got)
	}
	if beside := f.text(t, "plan.progress.md"); !strings.HasPrefix(beside, "Progress of "+f.name+"\n"+progressBesideMarker) {
		t.Fatalf("the progress file beside the goal:\n%s", beside)
	}
	rec := f.record(t)
	var r *goalFileRecord
	for i := range rec.Files {
		if rec.Files[i].Name == "plan.txt" {
			r = &rec.Files[i]
		}
	}
	if r == nil || !r.Started || !r.Beside || r.Block != "" || r.Round != 1 || r.BeforeBytes != len(fictionalFileGoal) || r.BeforeDigest != goalfiles.Digest([]byte(fictionalFileGoal)) || r.Problem != "" || r.State != goalFileStartedBeside {
		t.Fatalf("%+v", rec.Files)
	}
	beside := f.text(t, "plan.progress.md")
	*f.now = f.now.Add(time.Minute)
	f.write(t, "plan.txt", fictionalFileGoal+"\nMake the fictional-files page blue.\n")
	if out := f.scan(t); len(f.offers(t)) != 1 || !strings.Contains(out, "plan.txt: the text added after the goal that started does not end with the ready phrase") {
		t.Fatalf("a change without the ready phrase was offered:\n%s", out)
	}
	*f.now = f.now.Add(time.Minute)
	whole := fictionalFileGoal + "\nMake the fictional-files page blue.\nBuild it\n"
	f.write(t, "plan.txt", whole)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text added after the goal that started is offered as a change") {
		t.Fatalf("scan: %s", out)
	}
	offers := f.offers(t)
	if len(offers) != 2 || offers[1].Identity != "fictionalfile1+1" || offers[1].State != goalinbox.Offered || offers[1].Goal != "Make the fictional-files page blue." || offers[1].Project != "example-app" {
		t.Fatalf("%+v", offers)
	}
	if code, shown, _ := f.review("yes"); code != exitOK || !strings.Contains(shown, "No goal is waiting for a review.") || *f.starts != 1 {
		t.Fatalf("a change was shown for a start: %d\n%s", code, shown)
	}
	if f.text(t, "plan.txt") != whole || f.text(t, "plan.progress.md") != beside {
		t.Fatal("a scan wrote to the goal file or the progress file")
	}
	*f.now = f.now.Add(time.Minute)
	f.write(t, "plan.txt", "An edited first line.\n"+whole)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text that was there when its loop started is not what was recorded") {
		t.Fatalf("scan: %s", out)
	}
	if offers := f.offers(t); len(offers) != 2 || offers[1].State != goalinbox.Void {
		t.Fatalf("a change stayed offered after the earlier text was edited: %+v", offers)
	}
	if err := os.Remove(filepath.Join(f.folder, "plan.progress.md")); err != nil {
		t.Fatal(err)
	}
	*f.now = f.now.Add(time.Minute)
	f.scan(t)
	if _, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md")); !os.IsNotExist(err) || len(f.offers(t)) != 2 {
		t.Fatalf("the progress file was made again, or the goal was offered again: %v", err)
	}
}

func TestAStartedGoalGetsLooptendersBlockAtItsEndAndNothingAboveChanges(t *testing.T) {
	f := newGoalFilesFixture(t)
	got := f.started(t, "plan.txt", fictionalFileGoal)
	block := strings.TrimPrefix(got, fictionalFileGoal+"\n")
	lines := strings.Split(block, "\n")
	if len(lines) != 6 || lines[0] != goalfiles.BlockBegin || lines[1] != "Started "+goalOfferT0.Local().Format("2006-01-02 15:04")+" on example-device." || lines[2] != "Working in "+f.project ||
		!strings.HasPrefix(lines[3], "To see progress, run: looptender status -c ") || !strings.Contains(lines[3], f.name) || lines[4] != goalfiles.BlockEnd || lines[5] != "" {
		t.Fatalf("the block:\n%q", block)
	}
	rec := f.record(t)
	if len(rec.Files) != 1 {
		t.Fatalf("%+v", rec.Files)
	}
	r := rec.Files[0]
	if r.Round != 1 || r.Block != block || r.BeforeBytes != len(fictionalFileGoal) || r.BeforeDigest != goalfiles.Digest([]byte(fictionalFileGoal)) || r.Project != "example-app" || r.Problem != "" || r.State != goalFileStarted {
		t.Fatalf("%+v", r)
	}
	for i := 0; i < 2; i++ {
		*f.now = f.now.Add(time.Minute)
		f.scan(t)
		if now := f.text(t, "plan.txt"); now != got {
			t.Fatalf("a scan changed a file whose block is in place:\n%q", now)
		}
	}
	if offers := f.offers(t); len(offers) != 1 || offers[0].State != goalinbox.Started {
		t.Fatalf("%+v", offers)
	}
	if code, out, _ := f.review("yes"); code != exitOK || !strings.Contains(out, "No goal is waiting for a review.") || *f.starts != 1 {
		t.Fatalf("a started goal was shown again: %d\n%s", code, out)
	}
}

func TestABlockSavedOverIsPutBackOnceAndNeverDoubled(t *testing.T) {
	f := newGoalFilesFixture(t)
	got := f.started(t, "plan.txt", fictionalFileGoal)
	*f.now = f.now.Add(time.Minute)
	f.saveOver(t, "plan.txt", fictionalFileGoal)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: Looptender's block was gone") {
		t.Fatalf("scan: %s", out)
	}
	if now := f.text(t, "plan.txt"); now != got || strings.Count(now, goalfiles.BlockBegin) != 1 {
		t.Fatalf("the block was not put back as it was:\n%q", now)
	}
	for i := 0; i < 2; i++ {
		*f.now = f.now.Add(time.Minute)
		f.scan(t)
		if now := f.text(t, "plan.txt"); now != got {
			t.Fatalf("a later scan added to the file:\n%q", now)
		}
	}
	*f.now = f.now.Add(time.Minute)
	f.saveOver(t, "plan.txt", fictionalFileGoal)
	for i := 0; i < 2; i++ {
		if out := f.scan(t); i == 0 && !strings.Contains(out, "plan.txt: Looptender's block is gone a second time") {
			t.Fatalf("scan: %s", out)
		}
		if now := f.text(t, "plan.txt"); now != fictionalFileGoal {
			t.Fatalf("the block was put back a second time:\n%q", now)
		}
		*f.now = f.now.Add(time.Minute)
	}
	if offers := f.offers(t); len(offers) != 1 || *f.starts != 1 {
		t.Fatalf("putting a block back offered or started something: %+v", offers)
	}
}

func TestABlockSavedOverWithNewTextIsPutBackAfterThatText(t *testing.T) {
	f := newGoalFilesFixture(t)
	got := f.started(t, "plan.txt", fictionalFileGoal)
	block := strings.TrimPrefix(got, fictionalFileGoal+"\n")
	*f.now = f.now.Add(time.Minute)
	typed := fictionalFileGoal + "\nMake the fictional-files page blue.\nbuild it\n"
	f.saveOver(t, "plan.txt", typed)
	f.scan(t)
	if now := f.text(t, "plan.txt"); now != typed+"\n"+block {
		t.Fatalf("the file after the block was put back:\n%q", now)
	}
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text added after the goal that started is offered as a change and takes one of the places for waiting goals") {
		t.Fatalf("scan: %s", out)
	}
	offers := f.offers(t)
	if len(offers) != 2 || offers[1].Identity != "fictionalfile1+1" || offers[1].Goal != "Make the fictional-files page blue." {
		t.Fatalf("%+v", offers)
	}
}

func TestABlockIsNotAddedToAFileThatChangedSinceTheReview(t *testing.T) {
	for _, c := range []struct {
		name, problem string
		change        func(f *goalFilesFixture, t *testing.T) string
	}{
		{"new text in the same file", goalFileChangedSince, func(f *goalFilesFixture, t *testing.T) string {
			text := fictionalFileGoal + "One more fictional-files line.\n"
			f.write(t, "plan.txt", text)
			return text
		}},
		{"another file under the same name", goalFileAnother, func(f *goalFilesFixture, t *testing.T) string {
			f.saveOver(t, "plan.txt", fictionalFileGoal)
			return fictionalFileGoal
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGoalFilesFixture(t)
			f.onAppending(t)
			f.write(t, "plan.txt", fictionalFileGoal)
			f.scan(t)
			want := ""
			starts := f.starts
			startDetached = func(env, string, string, bool) int {
				*starts++
				want = c.change(f, t)
				return exitOK
			}
			if code, out, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			if got := f.text(t, "plan.txt"); got != want {
				t.Fatalf("Looptender wrote to a file that changed after the review:\n%q", got)
			}
			if rec := f.record(t); len(rec.Files) != 1 || rec.Files[0].Problem != c.problem || rec.Files[0].Block != "" || rec.Files[0].Round != 0 {
				t.Fatalf("%+v", rec.Files)
			}
			for i := 0; i < 2; i++ {
				*f.now = f.now.Add(time.Minute)
				out := f.scan(t)
				if got := f.text(t, "plan.txt"); got != want || !strings.Contains(out, "plan.txt: "+goalFileSentence(c.problem)) {
					t.Fatalf("a later scan wrote the block after all, or did not say why not:\n%s\n%q", out, got)
				}
			}
			if offers := f.offers(t); len(offers) != 1 || offers[0].State != goalinbox.Started {
				t.Fatalf("%+v", offers)
			}
		})
	}
}

func TestABlockThatCouldNotBeWrittenAtTheStartIsAddedByTheNextScan(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.onAppending(t)
	f.write(t, "plan.txt", fictionalFileGoal)
	f.scan(t)
	starts := f.starts
	var held *goalFilesHold
	startDetached = func(env, string, string, bool) int {
		*starts++
		h, err := acquireGoalFiles()
		if err != nil {
			t.Error(err)
		}
		held = h
		return exitOK
	}
	if code, out, errOut := f.review("yes"); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	if got := f.text(t, "plan.txt"); got != fictionalFileGoal {
		t.Fatalf("the block was written while the record was in use:\n%q", got)
	}
	held.Release()
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: its loop started and Looptender's block is at its end") {
		t.Fatalf("scan: %s", out)
	}
	if got := f.text(t, "plan.txt"); !strings.HasPrefix(got, fictionalFileGoal+"\n"+goalfiles.BlockBegin+"\n") || strings.Count(got, goalfiles.BlockBegin) != 1 {
		t.Fatalf("the block owed to a started goal:\n%q", got)
	}
}

func TestTextAfterTheNewestBlockIsOfferedAsAChange(t *testing.T) {
	f := newGoalFilesFixture(t)
	got := f.started(t, "plan.txt", fictionalFileGoal)
	*f.now = f.now.Add(time.Minute)
	f.write(t, "plan.txt", got+"\nMake the fictional-files page blue.\n")
	if out := f.scan(t); len(f.offers(t)) != 1 || !strings.Contains(out, "plan.txt: the text added after the goal that started does not end with the ready phrase") {
		t.Fatalf("a change without the ready phrase was offered:\n%s", out)
	}
	*f.now = f.now.Add(goalinbox.QuietWait + time.Minute)
	if f.scan(t); len(f.offers(t)) != 1 {
		t.Fatal("a change without the ready phrase was offered after a quiet wait")
	}
	whole := got + "\nMake the fictional-files page blue.\nbuild it\n"
	f.write(t, "plan.txt", whole)
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text added after the goal that started is offered as a change and takes one of the places for waiting goals") {
		t.Fatalf("scan: %s", out)
	}
	offers := f.offers(t)
	if len(offers) != 2 {
		t.Fatalf("%+v", offers)
	}
	e := offers[1]
	if e.Identity != "fictionalfile1+1" || e.State != goalinbox.Offered || e.Readiness != goalinbox.ReadyPhrase || e.Project != "example-app" || e.Goal != "Make the fictional-files page blue." {
		t.Fatalf("%+v", e)
	}
	if strings.Contains(e.Goal, goalfiles.BlockBegin) || strings.Contains(e.Goal, "Started") || strings.Contains(e.Goal, "greeting") {
		t.Fatalf("Looptender's block or the first goal is in the change: %q", e.Goal)
	}
	code, out, _ := f.review("yes")
	if code != exitOK || !strings.Contains(out, "No goal is waiting for a review.") || *f.starts != 1 {
		t.Fatalf("a change was shown for a start: %d\n%s", code, out)
	}
	if offers := f.offers(t); offers[1].State != goalinbox.Offered || f.text(t, "plan.txt") != whole {
		t.Fatalf("%+v", offers)
	}
	f.write(t, "plan.txt", "An edited first line.\n"+whole)
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text that was there when its loop started is not what was recorded") {
		t.Fatalf("scan: %s", out)
	}
	if offers := f.offers(t); len(offers) != 2 || offers[1].State != goalinbox.Void {
		t.Fatalf("a change stayed offered after the text above the block changed: %+v", offers)
	}
}

func TestAFirstLineChoosesOnlyAmongTheProjectsAPersonEnabled(t *testing.T) {
	f := newGoalFilesFixture(t)
	if code, out, errOut := f.add("yes", f.folder, "--project", "example-app="+f.project); code != exitOK {
		t.Fatalf("%d\n%s\n%s", code, out, errOut)
	}
	f.write(t, "a-named.txt", "Project: Example-App\nAdd a fictional-files page.\nbuild it\n")
	f.write(t, "b-elsewhere.txt", "Project: ../elsewhere\nAdd a fictional-files page.\nbuild it\n")
	f.write(t, "c-new.txt", "Add a fictional-files greeting page!\nbuild it\n")
	out := f.scan(t)
	for _, want := range []string{"a-named.txt: offered for a review", "b-elsewhere.txt: its first line names a project that is not enabled for this folder",
		"c-new.txt: it names no project and this folder has no default project", "  Its new project folder would be named add-a-fictional-files-greeting-page."} {
		if !strings.Contains(out, want) {
			t.Errorf("scan lacks %q\n%s", want, out)
		}
	}
	offers := f.offers(t)
	if len(offers) != 1 || offers[0].Project != "example-app" || offers[0].Goal != "Add a fictional-files page." {
		t.Fatalf("%+v", offers)
	}
	if _, err := os.Lstat(filepath.Join(f.root, "elsewhere")); !os.IsNotExist(err) {
		t.Fatalf("a folder was made from a goal's first line: %v", err)
	}
	facts := goalFilesSource{}.facts(offers[0], *f.now)
	if !facts.SourceOn || !facts.ProjectEnabled || facts.ProjectDir != f.project || facts.Standing != goalinbox.Stands || !strings.HasPrefix(facts.Label, "a-named.txt, saved ") {
		t.Fatalf("%+v", facts)
	}
	f.write(t, "a-named.txt", "Project: example-app\nAdd another fictional-files page.\nbuild it\n")
	if facts := (goalFilesSource{}).facts(offers[0], *f.now); facts.Standing != goalinbox.StandsChanged {
		t.Fatalf("a changed file still stands: %+v", facts)
	}
	if err := os.Remove(filepath.Join(f.folder, "a-named.txt")); err != nil {
		t.Fatal(err)
	}
	if facts := (goalFilesSource{}).facts(offers[0], *f.now); facts.Standing != goalinbox.StandsRemoved {
		t.Fatalf("a removed file still stands: %+v", facts)
	}
	*f.now = f.now.Add(time.Minute)
	f.scan(t)
	if offers := f.offers(t); len(offers) != 1 || offers[0].State != goalinbox.Void || offers[0].VoidReason != goalinbox.VoidRemoved {
		t.Fatalf("the offer of a removed file: %+v", offers)
	}
}

func TestOnlyTheDeviceTheMarkerNamesReadsAGoalFolder(t *testing.T) {
	f := newGoalFilesFixture(t)
	f.on(t)
	f.write(t, "plan.txt", fictionalFileGoal)
	deviceName = func() string { return "example-other-device" }
	if code, _, errOut := f.add("yes", f.folder); code != exitFailed || !strings.Contains(errOut, "says that example-device reads it") {
		t.Fatalf("a second device took the folder: %d %s", code, errOut)
	}
	deviceName = func() string { return "example-device" }
	own, _ := goalFilesDir()
	goalFilesDir = func() (string, error) { return own + "-of-a-second-device", nil }
	if code, _, errOut := f.add("yes", f.folder); code != exitFailed || !strings.Contains(errOut, "this device's own record does not hold that marker's inbox id") {
		t.Fatalf("a second device with the same name took the folder: %d %s", code, errOut)
	}
	goalFilesDir = func() (string, error) { return own, nil }
	marker := filepath.Join(f.folder, goalFolderMarker)
	if err := os.WriteFile(marker, []byte("{\"version\":1,\"inbox\":\"fictional-other-inbox\",\"device\":\"example-other-device\",\"at\":\"2027-01-02T09:00:00Z\"}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := goalsScan(env{context.Background(), &out, &errOut}); code != exitFailed || !strings.Contains(errOut.String(), "names another device or inbox") || len(f.offers(t)) != 0 {
		t.Fatalf("a device the marker does not name read the folder: %d %s", code, errOut.String())
	}
}

func TestNothingIsWrittenForAStartAfterTheFolderWasTurnedOffOrChanged(t *testing.T) {
	for _, c := range []struct {
		name, word string
		appending  bool
		change     func(f *goalFilesFixture, t *testing.T)
	}{
		{"turned off, appending", goalFolderOffAtStart, true, func(f *goalFilesFixture, t *testing.T) {
			var out, errOut bytes.Buffer
			if code := goalsFolderCommand(env{context.Background(), &out, &errOut}, []string{"off"}, nil); code != exitOK {
				t.Errorf("%d %s", code, errOut.String())
			}
		}},
		{"turned off, progress beside", goalFolderOffAtStart, false, func(f *goalFilesFixture, t *testing.T) {
			var out, errOut bytes.Buffer
			if code := goalsFolderCommand(env{context.Background(), &out, &errOut}, []string{"off"}, nil); code != exitOK {
				t.Errorf("%d %s", code, errOut.String())
			}
		}},
		{"inside a repository now", goalFolderBadAtStart, true, func(f *goalFilesFixture, t *testing.T) {
			if err := os.Mkdir(filepath.Join(f.folder, ".git"), 0o700); err != nil {
				t.Error(err)
			}
		}},
		{"the marker names another device", goalFolderMarkAtStart, false, func(f *goalFilesFixture, t *testing.T) {
			if err := os.WriteFile(filepath.Join(f.folder, goalFolderMarker), []byte("{\"version\":1,\"inbox\":\"fictional-other-inbox\",\"device\":\"example-other-device\",\"at\":\"2027-01-02T09:00:00Z\"}\n"), 0o600); err != nil {
				t.Error(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGoalFilesFixture(t)
			if c.appending {
				f.onAppending(t)
			} else {
				f.on(t)
			}
			f.write(t, "plan.txt", fictionalFileGoal)
			f.scan(t)
			starts := f.starts
			startDetached = func(env, string, string, bool) int {
				*starts++
				c.change(f, t)
				return exitOK
			}
			if code, out, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			if got := f.text(t, "plan.txt"); got != fictionalFileGoal {
				t.Fatalf("the goal file was written after the folder changed:\n%q", got)
			}
			if _, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md")); !os.IsNotExist(err) {
				t.Fatalf("a progress file was made after the folder changed: %v", err)
			}
			rec := f.record(t)
			if len(rec.Files) != 1 || !rec.Files[0].Started || rec.Files[0].Problem != c.word || rec.Files[0].State != c.word || rec.Files[0].Block != "" || rec.Files[0].Beside {
				t.Fatalf("%+v", rec.Files)
			}
			if c.word != goalFolderOffAtStart {
				return
			}
			if c.appending {
				f.onAppending(t)
			} else {
				f.on(t)
			}
			for i := 0; i < 2; i++ {
				*f.now = f.now.Add(time.Minute)
				out := f.scan(t)
				if !strings.Contains(out, "plan.txt: "+goalFileSentence(c.word)) || f.text(t, "plan.txt") != fictionalFileGoal {
					t.Fatalf("a later scan wrote after all, or did not say why not:\n%s", out)
				}
				if _, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md")); !os.IsNotExist(err) {
					t.Fatalf("a later scan made the progress file: %v", err)
				}
			}
		})
	}
}

func TestNoProgressFileIsMadeBesideAFileChangedOrReplacedSinceTheReview(t *testing.T) {
	for _, c := range []struct {
		name   string
		held   bool
		change func(f *goalFilesFixture, t *testing.T)
		made   bool
	}{
		{"another file under the same name", false, func(f *goalFilesFixture, t *testing.T) { f.saveOver(t, "plan.txt", fictionalFileGoal) }, false},
		{"new text in the same file", false, func(f *goalFilesFixture, t *testing.T) {
			f.write(t, "plan.txt", fictionalFileGoal+"One more fictional-files line.\n")
		}, false},
		{"removed", false, func(f *goalFilesFixture, t *testing.T) {
			if err := os.Remove(filepath.Join(f.folder, "plan.txt")); err != nil {
				t.Error(err)
			}
			f.write(t, "other.txt", "A fictional-files note.\n")
		}, false},
		{"replaced before the scan makes the file up", true, func(f *goalFilesFixture, t *testing.T) { f.saveOver(t, "plan.txt", fictionalFileGoal) }, false},
		{"unchanged when the scan makes the file up", true, func(f *goalFilesFixture, t *testing.T) {}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGoalFilesFixture(t)
			f.on(t)
			f.write(t, "plan.txt", fictionalFileGoal)
			f.scan(t)
			starts := f.starts
			var held *goalFilesHold
			startDetached = func(env, string, string, bool) int {
				*starts++
				if c.held {
					h, err := acquireGoalFiles()
					if err != nil {
						t.Error(err)
					}
					held = h
				} else {
					c.change(f, t)
				}
				return exitOK
			}
			if code, out, errOut := f.review("yes"); code != exitOK || *f.starts != 1 {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			if c.held {
				if _, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md")); !os.IsNotExist(err) {
					t.Fatalf("a progress file was made while the record was in use: %v", err)
				}
				held.Release()
				c.change(f, t)
			}
			for i := 0; i < 2; i++ {
				*f.now = f.now.Add(time.Minute)
				out := f.scan(t)
				_, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md"))
				if c.made != (err == nil) {
					t.Fatalf("the progress file beside the goal: %v\n%s", err, out)
				}
				if !c.made && c.name != "removed" && !strings.Contains(out, "plan.txt: "+goalFileSentence(goalFileReplacedBeside)) {
					t.Fatalf("the scan does not say why no progress file is made:\n%s", out)
				}
				if c.made && i == 0 && !strings.Contains(out, "plan.txt: its loop started; progress is in the progress file beside it") {
					t.Fatalf("scan: %s", out)
				}
			}
			var r *goalFileRecord
			rec := f.record(t)
			for i := range rec.Files {
				if rec.Files[i].ID == "fictionalfile1" {
					r = &rec.Files[i]
				}
			}
			if r == nil || !r.Started || r.Beside != c.made || c.made != (r.Problem == "") || !c.made && r.Problem != goalFileReplacedBeside {
				t.Fatalf("%+v", rec.Files)
			}
			if len(f.offers(t)) != 1 || *f.starts != 1 {
				t.Fatalf("a started goal was offered or started again: %+v", f.offers(t))
			}
		})
	}
}

func TestAStartWithAnUnknownOutcomeWritesNothingInTheGoalFolder(t *testing.T) {
	for _, appending := range []bool{false, true} {
		t.Run(fmt.Sprintf("appending %v", appending), func(t *testing.T) {
			f := newGoalFilesFixture(t)
			if appending {
				f.onAppending(t)
			} else {
				f.on(t)
			}
			f.write(t, "plan.txt", fictionalFileGoal)
			f.scan(t)
			starts := f.starts
			startDetached = func(env, string, string, bool) int { *starts++; return exitFailed }
			if code, out, errOut := f.review("yes"); code == exitOK || *f.starts != 1 || !strings.Contains(errOut, "never retried") {
				t.Fatalf("%d\n%s\n%s", code, out, errOut)
			}
			if offers := f.offers(t); len(offers) != 1 || offers[0].State != goalinbox.Unknown {
				t.Fatalf("%+v", offers)
			}
			for i := 0; i < 2; i++ {
				*f.now = f.now.Add(time.Minute)
				f.saveOver(t, "plan.txt", fictionalFileGoal)
				out := f.scan(t)
				if !strings.Contains(out, "plan.txt: its last start ended with an unknown outcome and it is unchanged, so it is held for a person") {
					t.Fatalf("scan: %s", out)
				}
				if got := f.text(t, "plan.txt"); got != fictionalFileGoal {
					t.Fatalf("the goal file was written after a start with an unknown outcome:\n%q", got)
				}
				if _, err := os.Lstat(filepath.Join(f.folder, "plan.progress.md")); !os.IsNotExist(err) {
					t.Fatalf("a progress file was made after a start with an unknown outcome: %v", err)
				}
			}
			if rec := f.record(t); len(rec.Files) != 1 || rec.Files[0].Started || rec.Files[0].Problem != "" || rec.Files[0].Block != "" || rec.Files[0].Beside {
				t.Fatalf("%+v", rec.Files)
			}
			if len(f.offers(t)) != 1 || *f.starts != 1 {
				t.Fatal("a goal whose start has an unknown outcome was offered or started again")
			}
		})
	}
}

func TestChangesThatCannotBeDeliveredDoNotFillTheWaitingList(t *testing.T) {
	f := newGoalFilesFixture(t)
	old := goalFileChangesWaitingMax
	t.Cleanup(func() { goalFileChangesWaitingMax = old })
	goalFileChangesWaitingMax = 2
	got := f.started(t, "plan.txt", fictionalFileGoal)
	f.waiting(t, "fictionalother1+1")
	f.waiting(t, "fictionalother2+1")
	*f.now = f.now.Add(time.Minute)
	f.write(t, "plan.txt", got+"\nMake the fictional-files page blue.\nbuild it\n")
	out := f.scan(t)
	for _, want := range []string{"plan.txt: the text added after the goal that started is not offered: as many changes as may wait for delivery already wait",
		"Changes waiting for delivery, which no review shows: 2, of at most 2.", "to clear one, delete the text added below Looptender's block in its file and scan again"} {
		if !strings.Contains(out, want) {
			t.Errorf("scan lacks %q\n%s", want, out)
		}
	}
	if offers := f.offers(t); len(offers) != 3 {
		t.Fatalf("a change was offered beyond the number that may wait: %+v", offers)
	}
	code, shown, _ := f.review("yes")
	if code != exitOK || *f.starts != 1 || !strings.Contains(shown, "Offered and not shown here, 2: text added below Looptender's block in a goal file is offered as a change") || !strings.Contains(shown, "To clear one, delete that added text from its file and run looptender goals scan.") || !strings.Contains(shown, "No goal is waiting for a review.") {
		t.Fatalf("the review does not show what waits for delivery: %d\n%s", code, shown)
	}
	f.clear(t, "fictionalother1+1")
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "plan.txt: the text added after the goal that started is offered as a change and takes one of the places for waiting goals") {
		t.Fatalf("a change was not offered once there was room:\n%s", out)
	}
	for i := 0; goalOffersWaitingMaxReached(f.offers(t)) == false; i++ {
		f.waiting(t, fmt.Sprintf("fictionalwaiting%d", i))
	}
	before := len(f.offers(t))
	f.write(t, "new.txt", fictionalFileGoal)
	*f.now = f.now.Add(time.Minute)
	out = f.scan(t)
	for _, want := range []string{"new.txt: too many goals already wait on this device, so it is not offered now; answer the waiting ones with looptender goals review",
		fmt.Sprintf("Goals waiting for a review on this device: %d. Nothing was started.", goalOffersWaitingMax-2), "Changes waiting for delivery, which no review shows: 2, of at most 2."} {
		if !strings.Contains(out, want) {
			t.Errorf("scan of a full list lacks %q\n%s", want, out)
		}
	}
	if len(f.offers(t)) != before {
		t.Fatalf("a goal was offered into a full list: %d, was %d", len(f.offers(t)), before)
	}
	f.clear(t, "fictionalwaiting0")
	*f.now = f.now.Add(time.Minute)
	if out := f.scan(t); !strings.Contains(out, "new.txt: offered for a review") {
		t.Fatalf("a goal kept out by a full list was not offered once there was room:\n%s", out)
	}
}

func goalOffersWaitingMaxReached(entries []goalOfferEntry) bool {
	n := 0
	for _, e := range entries {
		if e.State == goalinbox.Offered {
			n++
		}
	}
	return n >= goalOffersWaitingMax
}

func TestGoalFilesRecordFormat(t *testing.T) {
	f := newGoalFilesFixture(t)
	got := f.started(t, "plan.txt", fictionalFileGoal)
	block := strings.TrimPrefix(got, fictionalFileGoal+"\n")
	dir, _ := goalFilesDir()
	path := filepath.Join(dir, goalFilesFile)
	saved, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	rec := f.record(t)
	r := rec.Files[0]
	quoted := func(s string) string { return jsonText(t, s) }
	want := "{\n  \"version\": 1,\n  \"folder\": {\n    \"on\": true,\n    \"path\": " + quoted(f.folder) + ",\n    \"inboxId\": \"" + rec.Folder.InboxID + "\",\n    \"device\": \"example-device\",\n    \"phrase\": \"build it\",\n" +
		"    \"projects\": [\n      {\n        \"name\": \"example-app\",\n        \"dir\": " + quoted(f.project) + "\n      }\n    ],\n    \"defaultProject\": \"example-app\",\n    \"appendToGoalFile\": true,\n    \"addedAt\": \"2027-01-02T09:00:00Z\"\n  },\n" +
		"  \"files\": [\n    {\n      \"id\": \"fictionalfile1\",\n      \"name\": \"plan.txt\",\n      \"device\": " + fmt.Sprint(r.Device) + ",\n      \"inode\": " + fmt.Sprint(r.Inode) + ",\n      \"size\": " + fmt.Sprint(len(got)) + ",\n" +
		"      \"modTime\": \"" + r.ModTime.Format(time.RFC3339Nano) + "\",\n      \"unchangedSince\": \"2027-01-02T09:00:00Z\",\n      \"seenAt\": \"2027-01-02T09:00:00Z\",\n      \"state\": \"started\",\n      \"started\": true,\n      \"round\": 1,\n" +
		"      \"project\": \"example-app\",\n      \"beforeBytes\": " + fmt.Sprint(len(fictionalFileGoal)) + ",\n      \"beforeDigest\": \"" + goalfiles.Digest([]byte(fictionalFileGoal)) + "\",\n      \"block\": " + jsonText(t, block) + "\n    }\n  ]\n}\n"
	if string(saved) != want {
		t.Fatalf("the saved record changed shape; a change needs a new version\n got %s\nwant %s", saved, want)
	}
	if goalFilesVersion != 1 || goalFilesFile != "goal-files.json" || goalFolderMarker != ".looptender-inbox.json" {
		t.Fatalf("a name or version changed: %d %s %s", goalFilesVersion, goalFilesFile, goalFolderMarker)
	}
	marker, err := os.ReadFile(filepath.Join(f.folder, goalFolderMarker))
	if err != nil || string(marker) != "{\n  \"version\": 1,\n  \"inbox\": \""+rec.Folder.InboxID+"\",\n  \"device\": \"example-device\",\n  \"at\": \"2027-01-02T09:00:00Z\"\n}\n" {
		t.Fatalf("the marker file changed shape: %s %v", marker, err)
	}
	later := strings.Replace(want, "\"version\": 1,", "\"version\": 1,\n  \"later\": true,", 1)
	if err := os.WriteFile(path, []byte(later), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	if code := goalsScan(env{context.Background(), &out, &errOut}); code != exitFailed || !strings.Contains(errOut.String(), "Nothing was read") {
		t.Fatalf("a record with a field this build does not know was read: %d %s", code, errOut.String())
	}
	if facts := (goalFilesSource{}).facts(f.offers(t)[0], *f.now); facts.SourceOn {
		t.Fatal("a source whose record cannot be read counts as on")
	}
	if now, err := os.ReadFile(path); err != nil || string(now) != later {
		t.Fatal("a record with a field this build does not know was rewritten")
	}
	for _, other := range []string{strings.Replace(want, "\"version\": 1,", "\"version\": 2,", 1), "{}"} {
		if _, err := decodeGoalFiles([]byte(other)); err == nil {
			t.Fatalf("a record of another version was read: %d bytes", len(other))
		}
	}
}
