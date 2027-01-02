package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
	"github.com/looptender/looptender/internal/userdir"
)

const (
	progressFileName       = "progress.md"
	progressRecordName     = "progress-file.json"
	progressRecordMaxBytes = 256 << 10
	progressChecksKept     = 40
	progressGoalLineRunes  = 300
	progressLineTime       = "2006-01-02 15:04"
	progressBesideMaxBytes = 256 << 10
)

func progressFilePath(cfgPath string) string {
	return filepath.Join(filepath.Dir(cfgPath), progressFileName)
}

type progressCheck struct {
	At     time.Time `json:"at"`
	State  string    `json:"state"`
	Action string    `json:"action"`
	Failed bool      `json:"failed,omitempty"`
}

func (c progressCheck) same(o progressCheck) bool {
	return c.State == o.State && c.Action == o.Action && c.Failed == o.Failed
}

func (c progressCheck) text() string {
	st, ok := progressStateWords[c.State]
	if !ok {
		st = "The agent's state is not known."
	}
	did, ok := progressDidWords[c.Action]
	if c.Failed || !ok {
		did = progressNeedsALook
	}
	return st + " " + did
}

type progressRecord struct {
	Version         int             `json:"version"`
	Loop            string          `json:"loop"`
	Path            string          `json:"path"`
	GoalFile        string          `json:"goalFile"`
	CreatedAt       time.Time       `json:"createdAt"`
	MessageDiffered bool            `json:"messageDiffered,omitempty"`
	Beside          string          `json:"beside,omitempty"`
	Checks          []progressCheck `json:"checks,omitempty"`
}

func progressRecordPath(stateDir string) string {
	return filepath.Join(stateDir, progressRecordName)
}

func loadProgressRecord(stateDir string) *progressRecord {
	b, err := snapshot.ReadRegular(progressRecordPath(stateDir), progressRecordMaxBytes)
	if err != nil {
		return nil
	}
	var r progressRecord
	if json.Unmarshal(b, &r) != nil || r.Version != 1 || r.Loop == "" || r.Path == "" {
		return nil
	}
	return &r
}

func saveProgressRecord(stateDir string, r progressRecord) error {
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(progressRecordPath(stateDir), append(b, '\n'), 0o600, false)
}

type progressFacts struct {
	Loop        string
	Project     string
	GoalFile    string
	ConfigPath  string
	Control     string
	GitChangeAt time.Time
	LimitResets time.Time
	Interval    time.Duration
	Now         time.Time
	Checks      []progressCheck
}

var progressStateWords = map[string]string{
	string(decide.Active):   "The agent is working.",
	string(decide.Idle):     "The agent's turn has ended.",
	string(decide.Error):    "The agent's last turn ended with an error.",
	string(decide.Stopping): "The agent is stopping.",
	string(decide.Pending):  "The agent's turn is starting.",
}

var progressDidWords = map[string]string{
	string(decide.None):       "Nothing was sent.",
	string(decide.Wake):       "Looptender woke the agent.",
	string(decide.Nudge):      "Looptender nudged the agent, because Git showed no change for a while.",
	string(decide.Reprompt):   "Looptender prompted the agent again after an error.",
	string(decide.AwaitUser):  "Looptender held the loop for you.",
	string(decide.Stop):       "Looptender asked the agent to stop.",
	string(decide.Handoff):    "Looptender moved the loop to another route.",
	string(decide.SwitchBack): "Looptender moved the loop back to a more preferred route.",
}

const progressNeedsALook = "This check needs a look: run looptender status."

func progressChecksWith(earlier []progressCheck, check progressCheck) []progressCheck {
	if len(earlier) > 0 && earlier[0].same(check) {
		return earlier
	}
	checks := append([]progressCheck{check}, earlier...)
	if len(checks) > progressChecksKept {
		checks = checks[:progressChecksKept]
	}
	return checks
}

func progressStaleAfter(interval time.Duration) time.Duration {
	after := 3 * interval
	if after < 10*time.Minute {
		after = 10 * time.Minute
	}
	return after.Round(time.Minute)
}

func progressGoalLine(path string) string {
	line := []rune(oneLine(filepath.Clean(path)))
	if len(line) > progressGoalLineRunes {
		line = append(line[:progressGoalLineRunes], '…')
	}
	return string(line)
}

func progressStatus(f progressFacts) (status string, checksExpected bool) {
	status1 := "looptender status -c " + shellQuote(f.ConfigPath)
	resume := "looptender resume -c " + shellQuote(f.ConfigPath)
	switch f.Control {
	case "completed":
		return "DONE. The agent marked the goal complete, so it is not woken again. Looptender has not checked the work: look at the project. To give the agent more work, change the goal file, then run: " + resume, false
	case "awaiting user":
		return "WAITING FOR YOU. The loop is held for a person, so the agent is not woken. To see why, run: " + status1 + " Then, to go on, run: " + resume, true
	case "paused":
		return "PAUSED. The agent is not woken until you run: " + resume, true
	case "stop requested":
		return "STOPPING. The agent was asked to stop. To start again, run: " + resume, true
	case "disabled":
		return "NOT STARTED. The agent is not woken until the loop is started.", true
	case "superseded":
		return "TAKEN OVER. Another loop has taken over this work.", false
	case "":
		return "NOT KNOWN. Looptender could not read this loop's controls. To see how it is doing, run: " + status1, true
	}
	status = "RUNNING."
	if f.LimitResets.After(f.Now) {
		status += " A usage limit was reported; it resets at " + clock(f.LimitResets, f.Now) + ", and the loop waits until then."
	}
	return status, true
}

func progressText(f progressFacts) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Progress of %s\n\n", f.Loop)
	status, expected := progressStatus(f)
	fmt.Fprintf(&b, "Status: %s\n", status)
	if len(f.Checks) > 0 {
		fmt.Fprintf(&b, "At the last check: %s\n", f.Checks[0].text())
	}
	fmt.Fprintf(&b, "Last checked: %s\n", f.Now.Local().Format(progressLineTime))
	if expected {
		fmt.Fprintf(&b, "A check comes every %s. If the time above is more than %d minutes ago, Looptender is not running; start it again with: looptender start -c %s\n", f.Interval, int(progressStaleAfter(f.Interval)/time.Minute), shellQuote(f.ConfigPath))
	} else {
		b.WriteString("No more checks are needed, so this file may stop changing.\n")
	}
	if f.GitChangeAt.IsZero() {
		b.WriteString("Last change seen in Git: none yet\n")
	} else {
		fmt.Fprintf(&b, "Last change seen in Git: %s\n", f.GitChangeAt.Local().Format(progressLineTime))
	}
	b.WriteString("\n")
	if f.GoalFile != "" {
		fmt.Fprintf(&b, "Goal file: %s\n", progressGoalLine(f.GoalFile))
	}
	if f.Project != "" {
		fmt.Fprintf(&b, "Project: %s\n", progressGoalLine(f.Project))
	}
	b.WriteString("\nLooptender rewrites this file at each check, from its own records only: the agent's state, what the check did, changes Git shows, holds and usage limits. Nothing the agent wrote is copied here, and the goal file is never written.\n")
	fmt.Fprintf(&b, "\nChecks, newest first (a line is added when a check saw or did something different from the check before; at most %d are kept)\n", progressChecksKept)
	for _, c := range f.Checks {
		fmt.Fprintf(&b, "%s  %s\n", c.At.Local().Format(progressLineTime), c.text())
	}
	return b.String()
}

func progressFactsOf(cfg *config.Config, rec *progressRecord, res supervise.Result, now time.Time) progressFacts {
	f := progressFacts{Loop: cfg.Loop.Name, ConfigPath: cfg.Path(), Control: res.Control, GoalFile: rec.GoalFile, Interval: cfg.Loop.Daemon.Interval.Duration, Now: now, Checks: rec.Checks}
	if ctl, err := control.Load(cfg.Loop.StateDir); err == nil {
		f.Control = ctl.Summary()
	}
	if st, err := state.Load(cfg.Loop.StateDir); err == nil {
		f.LimitResets = st.LimitResetsAt
		if !st.ProgressBaseline {
			f.GitChangeAt = st.ProgressChangedAt
		}
	}
	if repos := cfg.Loop.Progress.Repositories; len(repos) > 0 {
		f.Project = repos[0]
	}
	return f
}

func holdsRepository(dir string) bool {
	for {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
}

var (
	errInsideRepository = errors.New("looptender's own folder is inside a Git repository, where it writes no progress file")
	errFolderUnresolved = errors.New("the real place of looptender's own folder cannot be found, so it cannot be shown to be outside a Git repository, and no progress file is written")
)

func repositoryProblem(dir string) error {
	if holdsRepository(dir) {
		return errInsideRepository
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return errFolderUnresolved
	}
	if holdsRepository(real) {
		return errInsideRepository
	}
	return nil
}

var errProgressNotOurs = errors.New("the progress file is not one looptender made for this loop in its own folder")

func progressRecordOurs(cfg *config.Config, rec *progressRecord) bool {
	if cfg.Path() == "" || rec == nil || rec.Loop != cfg.Loop.Name || filepath.Base(rec.Path) != progressFileName || !sameFolder(filepath.Dir(rec.Path), filepath.Dir(cfg.Path())) {
		return false
	}
	own, err := userdir.Config("loops", cfg.Loop.Name)
	return err == nil && sameFolder(filepath.Dir(rec.Path), own)
}

func progressFileProblem(cfg *config.Config, rec *progressRecord) error {
	if !progressRecordOurs(cfg, rec) {
		return errProgressNotOurs
	}
	if err := repositoryProblem(filepath.Dir(rec.Path)); err != nil {
		return err
	}
	info, err := os.Lstat(rec.Path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	case !info.Mode().IsRegular() || !singleLink(info):
		return errors.New("the progress file is a link or has another name, so it is left alone")
	}
	return nil
}

func writeProgressFile(cfg *config.Config, rec *progressRecord, res supervise.Result, now time.Time) error {
	text := []byte(progressText(progressFactsOf(cfg, rec, res, now)))
	if err := snapshot.WriteFileAtomic(rec.Path, text, 0o600, false); err != nil {
		return err
	}
	if progressBesideOurs(rec) {
		_ = rewriteProgressBeside(rec.Beside, progressBesideStarted(rec.Loop), text)
	}
	return nil
}

func progressBesidePath(goal string) string {
	return strings.TrimSuffix(goal, filepath.Ext(goal)) + ".progress.md"
}

func progressBesideOurs(rec *progressRecord) bool {
	if rec == nil || rec.Beside == "" || rec.GoalFile == "" || rec.Beside != progressBesidePath(rec.GoalFile) {
		return false
	}
	folder := filepath.Dir(rec.Beside)
	real, err := filepath.EvalSymlinks(folder)
	return err == nil && real == folder
}

func progressBesideStarted(loop string) func([]byte) bool {
	return func(old []byte) bool { return strings.HasPrefix(string(old), "Progress of "+loop+"\n") }
}

var errProgressBesideTaken = errors.New("a file with that name is already there, and looptender did not make it")

func startProgressBeside(cfg *config.Config, now time.Time) (string, error) {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) || rec.GoalFile == "" {
		return "", errProgressNotOurs
	}
	path := progressBesidePath(rec.GoalFile)
	text := []byte(progressText(progressFactsOf(cfg, rec, supervise.Result{Control: "disabled"}, now)))
	if err := createProgressBeside(path, text); err != nil {
		if errors.Is(err, os.ErrExist) {
			err = errProgressBesideTaken
		}
		return path, err
	}
	rec.Beside = path
	if err := saveProgressRecord(cfg.Loop.StateDir, *rec); err != nil {
		_ = os.Remove(path)
		return path, err
	}
	return path, nil
}

func refreshProgressFile(cfg *config.Config, res supervise.Result, tickErr error, now time.Time) {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if progressFileProblem(cfg, rec) != nil {
		return
	}
	checks := progressChecksWith(rec.Checks, progressCheck{At: now, State: res.State, Action: res.Action, Failed: tickErr != nil})
	if len(checks) != len(rec.Checks) || (len(checks) > 0 && checks[0] != rec.Checks[0]) {
		rec.Checks = checks
		if saveProgressRecord(cfg.Loop.StateDir, *rec) != nil {
			return
		}
	}
	_ = writeProgressFile(cfg, rec, res, now)
}

func createProgressFile(cfg *config.Config, goal string, now time.Time) (string, error) {
	path := progressFilePath(cfg.Path())
	rec := progressRecord{Version: 1, Loop: cfg.Loop.Name, Path: path, GoalFile: goal, CreatedAt: now}
	if !progressRecordOurs(cfg, &rec) {
		return "", errProgressNotOurs
	}
	if _, err := os.Lstat(path); err == nil {
		return "", errors.New("a file named " + progressFileName + " is already there, and looptender did not make it")
	}
	if err := saveProgressRecord(cfg.Loop.StateDir, rec); err != nil {
		return "", err
	}
	if err := progressFileProblem(cfg, &rec); err != nil {
		return "", err
	}
	if err := writeProgressFile(cfg, &rec, supervise.Result{Control: "disabled"}, now); err != nil {
		return "", err
	}
	return path, nil
}

func progressFileOf(cfg *config.Config) (string, *progressRecord) {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) {
		return "", nil
	}
	if progressFileProblem(cfg, rec) != nil {
		return "", rec
	}
	return rec.Path, rec
}

func remakeProgressFile(cfg *config.Config, now time.Time) {
	path, rec := progressFileOf(cfg)
	if path == "" {
		return
	}
	if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
		_ = writeProgressFile(cfg, rec, supervise.Result{}, now)
	}
}

func markFirstMessageDiffered(cfg *config.Config, differed bool) {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) || rec.MessageDiffered == differed {
		return
	}
	rec.MessageDiffered = differed
	_ = saveProgressRecord(cfg.Loop.StateDir, *rec)
}
