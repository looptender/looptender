package runner

import (
	"errors"
	"io"
	"os"
	"regexp"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

var sessionIDPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func (d Dir) InspectSession() (string, error) {
	p := d.path("session")
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", errors.New("saved session metadata is inaccessible")
	}
	if !info.Mode().IsRegular() || info.Size() > 128 {
		return "", errors.New("saved session metadata has an unsupported format")
	}
	f, err := snapshot.Open(p)
	if err != nil {
		return "", errors.New("saved session metadata is inaccessible")
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, 129))
	if err != nil || len(b) > 128 {
		return "", errors.New("saved session metadata could not be read within its limit")
	}
	id := strings.TrimSpace(string(b))
	if !sessionIDPattern.MatchString(id) {
		return "", errors.New("saved session identifier has an unrecognized format")
	}
	return id, nil
}

func (d Dir) ResetPending() bool {
	_, err := os.Lstat(d.path(sessionResetFile))
	return err == nil
}

func (d Dir) InspectAntigravitySession() (string, error) {
	id, err := d.antigravitySession()
	if err != nil {
		return "", errors.New("saved ACP session metadata is inaccessible or unrecognized")
	}
	if id == "" {
		id = d.sessionOfFinishedTurn()
	}
	if id != "" && !sessionIDPattern.MatchString(id) {
		return "", errors.New("saved ACP session identifier has an unrecognized format")
	}
	return id, nil
}

func (d Dir) sessionOfFinishedTurn() string {
	turn, ok, err := d.antigravityTurn()
	if err != nil || !ok {
		return ""
	}
	if reset, err := d.antigravityResetTurn(); err != nil || reset == turn {
		return ""
	}
	turnDir := d.antigravityTurnDir(turn)
	if _, done, err := turnDir.antigravityOutcome(); err != nil || !done {
		return ""
	}
	hold, ok, err := turnDir.AntigravityACPHold()
	if err != nil || !ok || hold.Turn != turn {
		return ""
	}
	return hold.SessionID
}
