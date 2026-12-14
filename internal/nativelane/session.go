package nativelane

import (
	"path/filepath"
	"regexp"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const (
	SessionHomeDefault     = "default"
	SessionHomeRoute       = "route"
	SessionHomeEnvironment = "environment"
)

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func validSession(l Lane) bool {
	if l.SessionID != "" && !sessionIDPattern.MatchString(l.SessionID) {
		return false
	}
	switch l.SessionHome {
	case "", SessionHomeDefault, SessionHomeRoute, SessionHomeEnvironment:
		return true
	}
	return false
}

func SessionHomeEnv(adapter string) string {
	switch adapter {
	case "claude":
		return "CLAUDE_CONFIG_DIR"
	case "codex":
		return "CODEX_HOME"
	}
	return ""
}

func SessionHomeOf(a config.Agent, getenv func(string) string) string {
	name := SessionHomeEnv(a.Adapter)
	if name == "" {
		return ""
	}
	var env map[string]string
	switch {
	case a.Claude != nil:
		env = a.Claude.Env
	case a.Codex != nil:
		env = a.Codex.Env
	}
	if v, ok := env[name]; ok {
		if strings.TrimSpace(v) == "" {
			return SessionHomeDefault
		}
		return SessionHomeRoute
	}
	if getenv != nil && strings.TrimSpace(getenv(name)) != "" {
		return SessionHomeEnvironment
	}
	return SessionHomeDefault
}

type Resume struct {
	Command string `json:"command"`
	Note    string `json:"note,omitempty"`
}

func ResumeOf(l Lane) (Resume, bool) {
	if !l.Finished() || !sessionIDPattern.MatchString(l.SessionID) || l.Worktree == "" {
		return Resume{}, false
	}
	var run string
	switch l.Adapter {
	case "claude":
		run = "claude --resume " + l.SessionID
	case "codex":
		run = "codex resume "
		if l.LaneRepository() {
			args, ok := resumeProfileArgs(l)
			if !ok {
				return Resume{}, false
			}
			for _, a := range args {
				run += shellQuote(a) + " "
			}
		}
		run += l.SessionID
	default:
		return Resume{}, false
	}
	r := Resume{Command: "cd " + shellQuote(l.Worktree) + " && " + run}
	name := SessionHomeEnv(l.Adapter)
	switch l.SessionHome {
	case SessionHomeRoute:
		r.Note = "The session is saved in the config folder the lane's route sets with " + name + ". Run this with " + name + " set to that folder."
	case SessionHomeEnvironment:
		r.Note = "The session is saved in the config folder " + name + " named when the lane was spawned. Run this with " + name + " set to that folder."
	case "":
		r.Note = "This lane was spawned before Looptender recorded where its session is saved. If the route sets " + name + ", run this with it set."
	}
	return r, true
}

func resumeProfileArgs(l Lane) ([]string, bool) {
	laneDir := filepath.Dir(l.Worktree)
	lanes := filepath.Dir(laneDir)
	if filepath.Base(l.Worktree) != worktreeName || filepath.Base(laneDir) != l.ID || filepath.Base(lanes) != DirName {
		return nil, false
	}
	args, err := LaneProfileArgs(filepath.Dir(lanes), l)
	return args, err == nil
}

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
