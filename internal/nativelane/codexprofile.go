package nativelane

import (
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	CodexLaneProfileName = "looptender-lane"
	LaneGitDirName       = "git"
)

var laneGitReadOnly = []string{"config", "hooks", "info", filepath.Join("objects", "info"), "commondir", "config.worktree", "worktrees", "modules"}

type ProfileEntry struct {
	Path   string
	Access string
}

func CodexLaneProfileEntries(laneDir string) ([]ProfileEntry, error) {
	if err := checkProfilePath(laneDir); err != nil {
		return nil, err
	}
	gitDir := filepath.Join(laneDir, LaneGitDirName)
	entries := []ProfileEntry{
		{filepath.Join(laneDir, OutDirName), "write"},
		{gitDir, "write"},
	}
	for _, name := range laneGitReadOnly {
		entries = append(entries, ProfileEntry{filepath.Join(gitDir, name), "read"})
	}
	return entries, nil
}

func CodexLaneProfileArgs(laneDir string, network bool) ([]string, error) {
	entries, err := CodexLaneProfileEntries(laneDir)
	if err != nil {
		return nil, err
	}
	fs := make([]string, 0, len(entries))
	for _, e := range entries {
		fs = append(fs, strconv.Quote(e.Path)+"="+strconv.Quote(e.Access))
	}
	prefix := "permissions." + CodexLaneProfileName
	return []string{
		"-c", "default_permissions=" + strconv.Quote(CodexLaneProfileName),
		"-c", prefix + `.extends=":workspace"`,
		"-c", prefix + ".network.enabled=" + strconv.FormatBool(network),
		"-c", prefix + ".filesystem={" + strings.Join(fs, ",") + "}",
	}, nil
}

func checkProfilePath(p string) error {
	switch {
	case !filepath.IsAbs(p):
		return errors.New("native lanes: a lane profile needs an absolute lane folder")
	case filepath.Clean(p) != p:
		return errors.New("native lanes: a lane profile needs a clean lane folder path")
	case filepath.Dir(p) == p:
		return errors.New("native lanes: a lane profile cannot be rooted at the file system root")
	case !utf8.ValidString(p):
		return errors.New("native lanes: a lane profile path must be valid UTF-8")
	}
	for _, r := range p {
		if r == '"' || r == '\\' || unicode.IsControl(r) || !unicode.IsPrint(r) && r != ' ' {
			return errors.New("native lanes: a lane profile path cannot carry quotes, backslashes or control characters")
		}
	}
	return nil
}
