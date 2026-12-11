package runner

import (
	"errors"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	grokACPSessionHomeName  = "acp-grok-home"
	grokACPSessionHomeLimit = 4096
)

var errGrokHomeMoved = errors.New("grok: the saved session was created under another GROK_HOME; refusing to resume it there or to start a new conversation in its place")

func (d Dir) saveGrokSessionHome(home string) error {
	if home == "" || strings.ContainsAny(home, "\n\x00") {
		return errors.New("grok: GROK_HOME cannot be recorded")
	}
	return snapshot.WriteFileAtomic(d.path(grokACPSessionHomeName), []byte(home+"\n"), 0o600, true)
}

func (d Dir) grokSessionHome() (string, bool) {
	b, _, err := textfile.ReadRegularNoFollow(d.path(grokACPSessionHomeName), grokACPSessionHomeLimit)
	if err != nil {
		return "", false
	}
	home, ok := strings.CutSuffix(string(b), "\n")
	return home, ok && home != "" && !strings.ContainsAny(home, "\n\x00")
}

func (a *Antigravity) grokHomeMoved(session string) bool {
	if a.cfg.Profile != ACPProfileGrok || session == "" {
		return false
	}
	recorded, ok := a.dir.grokSessionHome()
	return !ok || recorded != grokHome(a.cfg.Env)
}
