package nativelane

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
)

const (
	CodexLaneProfilePrefix = "looptender-lane-"
	LaneGitDirName         = "git"
)

var profileNonce = regexp.MustCompile(`^[0-9a-f]{32}$`)

func CodexLaneProfileName(nonce string) (string, error) {
	if !profileNonce.MatchString(nonce) {
		return "", errors.New("native lanes: a lane profile needs a 32-character lowercase hex nonce")
	}
	return CodexLaneProfilePrefix + nonce, nil
}

var laneGitReadOnly = []string{"config", "hooks", "info", filepath.Join("objects", "info"), "commondir", "config.worktree", "worktrees", "modules"}

type ProfileEntry struct {
	Path   string
	Access string
}

func CodexLaneProfileEntries(stateDir, id string) ([]ProfileEntry, error) {
	if !ValidID(id) || ReservedID(id) {
		return nil, errors.New("native lanes: a lane profile needs a valid lane ID")
	}
	if err := checkProfilePath(stateDir); err != nil {
		return nil, err
	}
	laneDir := LaneDir(stateDir, id)
	gitDir := filepath.Join(laneDir, LaneGitDirName)
	entries := []ProfileEntry{
		{filepath.Join(laneDir, OutDirName), "write"},
		{gitDir, "write"},
		{filepath.Join(laneDir, worktreeName, ".git"), "read"},
	}
	for _, name := range laneGitReadOnly {
		entries = append(entries, ProfileEntry{filepath.Join(gitDir, name), "read"})
	}
	return entries, nil
}

func CodexLaneProfileArgs(stateDir, id, nonce string, network bool) ([]string, error) {
	name, err := CodexLaneProfileName(nonce)
	if err != nil {
		return nil, err
	}
	entries, err := CodexLaneProfileEntries(stateDir, id)
	if err != nil {
		return nil, err
	}
	fs := make([]string, 0, len(entries))
	for _, e := range entries {
		fs = append(fs, strconv.Quote(e.Path)+"="+strconv.Quote(e.Access))
	}
	prefix := "permissions." + name
	return []string{
		"-c", "default_permissions=" + strconv.Quote(name),
		"-c", prefix + `.extends=":workspace"`,
		"-c", prefix + ".network.enabled=" + strconv.FormatBool(network),
		"-c", prefix + ".filesystem={" + strings.Join(fs, ",") + "}",
	}, nil
}

func checkProfilePath(p string) error {
	switch {
	case !filepath.IsAbs(p):
		return errors.New("native lanes: a lane profile needs an absolute state folder")
	case filepath.Clean(p) != p:
		return errors.New("native lanes: a lane profile needs a clean state folder path")
	case filepath.Dir(p) == p:
		return errors.New("native lanes: a lane profile cannot be rooted at the file system root")
	case !utf8.ValidString(p):
		return errors.New("native lanes: a lane profile path must be valid UTF-8")
	}
	for _, r := range p {
		if strings.ContainsRune(`"\\*?[]{}`, r) || unicode.IsControl(r) || !unicode.IsPrint(r) && r != ' ' {
			return errors.New("native lanes: a lane profile path cannot carry quotes, backslashes, glob characters or control characters")
		}
	}
	return nil
}

func NewProfileNonce() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func profileStateDir(stateDir string) (string, error) {
	canon, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		return "", fmt.Errorf("native lanes: the state folder: %w", err)
	}
	return canon, checkProfilePath(canon)
}

func LaneProfileArgs(stateDir string, l Lane) ([]string, error) {
	canon, err := profileStateDir(stateDir)
	if err != nil {
		return nil, err
	}
	return CodexLaneProfileArgs(canon, l.ID, l.ProfileNonce, l.ProfileNetwork)
}

func WithLaneProfile(a config.Agent, profile []string) (config.Agent, error) {
	if a.Adapter != "codex" || a.Codex == nil {
		return config.Agent{}, errors.New("native lanes: lane Git is for Codex lanes only")
	}
	c := *a.Codex
	c.Sandbox, c.AddDirs = "", nil
	c.ExtraArgs = append(append([]string(nil), c.ExtraArgs...), profile...)
	a.Codex = &c
	return a, nil
}
