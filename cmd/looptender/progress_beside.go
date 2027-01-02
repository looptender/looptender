package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
	"github.com/looptender/looptender/internal/supervise"
)

const (
	progressBesideMaxBytes = 256 << 10
	progressBesideMarker   = "Looptender writes this file from its own records, when the loop's state changes. Text added here is overwritten. File id: "

	besideNotCreated   = "not_created"
	besideLinesChanged = "first_lines_changed"
	besideLink         = "reached_through_a_link"
	besideNotFound     = "not_found"
	besideNotWritable  = "not_writable"
	besideAnotherFile  = "another_file"
	besideNotPlain     = "not_a_plain_file"
)

var progressBesideWords = map[string]string{
	besideNotCreated:   "it was not created, so nothing is written there",
	besideLinesChanged: "its first two lines are not the ones looptender wrote, so it is left alone",
	besideLink:         "it is reached through a link, so it is left alone",
	besideNotFound:     "it is not there any more, and it is not made again",
	besideNotWritable:  "it cannot be written",
	besideAnotherFile:  "another file has taken its name, so it is left alone",
	besideNotPlain:     "it is not a plain file with one name, or it has grown too large, so it is left alone",
}

type progressBeside struct {
	Path    string `json:"path"`
	Device  uint64 `json:"device,omitempty"`
	Inode   uint64 `json:"inode,omitempty"`
	Mark    string `json:"mark,omitempty"`
	Problem string `json:"problem,omitempty"`
}

func (b *progressBeside) created() bool { return b != nil && b.Inode != 0 && b.Mark != "" }

func progressBesideStart(loop, mark string) string {
	return "Progress of " + loop + "\n" + progressBesideMarker + mark + "\n"
}

func progressBesidePath(goal string) string {
	return strings.TrimSuffix(goal, filepath.Ext(goal)) + ".progress.md"
}

func progressBesideOurs(rec *progressRecord) bool {
	return rec != nil && rec.Beside != nil && rec.GoalFile != "" && rec.Beside.Path == progressBesidePath(rec.GoalFile)
}

func folderIsItself(folder string) bool {
	real, err := filepath.EvalSymlinks(folder)
	return err == nil && real == folder
}

func progressBesideStarted(loop, mark string) func([]byte) bool {
	start := progressBesideStart(loop, mark)
	return func(old []byte) bool { return len(old) == 0 || strings.HasPrefix(string(old), start) }
}

func progressHomeCommand(configPath string) (string, bool) {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return "", false
	}
	rel, err := filepath.Rel(home, configPath)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) || strings.ContainsAny(rel, "\"$`\\\n") {
		return "", false
	}
	return "\"$HOME/" + filepath.ToSlash(rel) + "\"", true
}

func progressBesideText(f progressFacts, mark string) string {
	status1, resume := "looptender status -c, then this loop's configuration file", "looptender resume -c, then this loop's configuration file"
	if c, ok := progressHomeCommand(f.ConfigPath); ok {
		status1, resume = "looptender status -c "+c, "looptender resume -c "+c
	}
	var b strings.Builder
	b.WriteString(progressBesideStart(f.Loop, mark) + "\n")
	status, _ := progressStatusWith(f, status1, resume)
	fmt.Fprintf(&b, "Status: %s\n", status)
	if len(f.Checks) > 0 {
		fmt.Fprintf(&b, "At the last change: %s\n", f.Checks[0].text())
	}
	if f.GoalFile != "" {
		fmt.Fprintf(&b, "Goal file: %s\n", progressGoalLine(filepath.Base(f.GoalFile)))
	}
	fmt.Fprintf(&b, "\nThis file changes only when the loop's state changes, so it can stay the same for a long time while the agent works. It does not show whether Looptender is still checking; for that, run: %s\n", status1)
	fmt.Fprintf(&b, "\nChanges, newest first (at most %d are kept)\n", progressChecksKept)
	for _, c := range f.Checks {
		fmt.Fprintf(&b, "%s  %s\n", c.At.Local().Format(progressLineTime), c.text())
	}
	return b.String()
}

func refreshProgressBeside(rec *progressRecord, f progressFacts) bool {
	if !progressBesideOurs(rec) || !rec.Beside.created() {
		return false
	}
	problem := besideLink
	if folderIsItself(filepath.Dir(rec.Beside.Path)) {
		problem = rewriteProgressBeside(rec.Beside.Path, rec.Beside.Device, rec.Beside.Inode, progressBesideStarted(rec.Loop, rec.Beside.Mark), []byte(progressBesideText(f, rec.Beside.Mark)))
	}
	if problem == rec.Beside.Problem {
		return false
	}
	rec.Beside.Problem = problem
	return true
}

var (
	errProgressBesideTaken   = errors.New("a file with that name is already there, and looptender did not make it")
	errProgressBesideLink    = errors.New("its folder is reached through a link")
	errProgressBesideUnnamed = errors.New("the file was made, but looptender's record of it could not be saved, so it is not written again; you can delete it")
)

func progressBesideTaken(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

func startProgressBeside(cfg *config.Config, now time.Time) (string, error) {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) || rec.GoalFile == "" {
		return "", errProgressNotOurs
	}
	path := progressBesidePath(rec.GoalFile)
	var mark [8]byte
	if _, err := rand.Read(mark[:]); err != nil {
		return path, err
	}
	rec.Beside = &progressBeside{Path: path, Mark: hex.EncodeToString(mark[:]), Problem: besideNotCreated}
	if err := saveProgressRecord(cfg.Loop.StateDir, *rec); err != nil {
		return path, err
	}
	if !folderIsItself(filepath.Dir(path)) {
		return path, errProgressBesideLink
	}
	text := []byte(progressBesideText(progressFactsOf(cfg, rec, supervise.Result{Control: "disabled"}, now), rec.Beside.Mark))
	device, inode, made, err := createProgressBeside(path, text)
	if !made {
		if errors.Is(err, os.ErrExist) {
			err = errProgressBesideTaken
		}
		return path, err
	}
	rec.Beside.Device, rec.Beside.Inode, rec.Beside.Problem = device, inode, ""
	if err != nil {
		rec.Beside.Problem = besideNotWritable
	}
	if saveProgressRecord(cfg.Loop.StateDir, *rec) != nil {
		return path, errProgressBesideUnnamed
	}
	return path, err
}

func progressBesideExcept(cfg *config.Config) []string {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) || !progressBesideOurs(rec) || !rec.Beside.created() {
		return nil
	}
	return []string{rec.Beside.Path}
}

func readProgressExcept(except []string) func([]string, state.ReadPlan) (state.ProgressRead, error) {
	return func(repositories []string, plan state.ReadPlan) (state.ProgressRead, error) {
		plan.Except = except
		return state.ReadProgress(context.Background(), repositories, plan)
	}
}

type progressBesideView struct {
	Path    string `json:"path"`
	Problem string `json:"problem,omitempty"`
}

func progressBesideStatus(cfg *config.Config) *progressBesideView {
	rec := loadProgressRecord(cfg.Loop.StateDir)
	if !progressRecordOurs(cfg, rec) || !progressBesideOurs(rec) {
		return nil
	}
	return &progressBesideView{Path: rec.Beside.Path, Problem: rec.Beside.Problem}
}

func (v *progressBesideView) line() string {
	if v.Problem == "" {
		return v.Path + " (beside the goal file; changed only when the loop's state changes)"
	}
	words, ok := progressBesideWords[v.Problem]
	if !ok {
		words = "it is not written, for a reason this build does not know"
	}
	return v.Path + " (beside the goal file) is not written: " + words
}
