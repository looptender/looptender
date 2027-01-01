package runner

import (
	"encoding/json"
	"errors"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/snapshot"
)

const antigravityResetName = "acp-session-reset.json"

var (
	ErrAntigravityResetUnconfirmed = errors.New("antigravity: the last turn's start is unconfirmed; clear it first")
	errAntigravityResetIncomplete  = errors.New("antigravity: a session reset on this target did not finish, so its saved conversation is still there; run looptender session reset again")
	ErrAntigravityResetHeld        = errors.New("antigravity: a cancelled interaction is waiting for a person and no check has recorded it yet")
)

var removeAntigravitySession = os.Remove

func (d Dir) antigravityResetTurn() (string, error) {
	return acpObjects(d.readAntigravityObject).antigravityResetTurn()
}

func (read acpObjects) antigravityResetTurn() (string, error) {
	fields, err := read(antigravityResetName, 2)
	if err != nil || fields == nil {
		return "", err
	}
	var turn string
	if !acpString(fields, "turn", &turn) || !validStopID(turn) {
		return "", errAntigravityRecords
	}
	return turn, nil
}

func (d Dir) saveAntigravityReset(turn string) error {
	b, _ := json.Marshal(struct {
		Version int    `json:"version"`
		Turn    string `json:"turn"`
	}{1, turn})
	f, err := os.CreateTemp(string(d), ".acp-session-reset-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), d.path(antigravityResetName))
}

func (a *Antigravity) ResetSession() (had bool, err error) {
	had, err = a.resetSession()
	prefix := map[string]string{ACPProfileGeneric: "acp: ", ACPProfileGrok: "grok: "}[a.cfg.Profile]
	if err == nil || prefix == "" || errors.Is(err, ErrTurnRunning) || errors.Is(err, ErrAntigravityResetUnconfirmed) || errors.Is(err, ErrAntigravityResetHeld) {
		return had, err
	}
	if text, named := strings.CutPrefix(err.Error(), "antigravity: "); named {
		return had, errors.New(prefix + text)
	}
	return had, err
}

func (a *Antigravity) resetSession() (had bool, err error) {
	if a.cfg.Profile != "" && a.cfg.Profile != ACPProfileGeneric && a.cfg.Profile != ACPProfileGrok {
		return false, adapter.ErrUnsupported{Op: "session reset for this ACP profile"}
	}
	sending, err := a.holdSend()
	if errors.Is(err, errAntigravitySending) {
		return false, ErrTurnRunning
	}
	if err != nil {
		return false, err
	}
	defer sending.Release()
	if turn, ok, err := a.dir.antigravityTurn(); err != nil {
		return false, err
	} else if ok {
		if reset, err := a.dir.antigravityResetTurn(); err != nil {
			return false, err
		} else if reset == turn {
			return a.forgetAntigravitySession(true)
		}
	}
	v, err := a.settledView(true)
	if errors.Is(err, errAntigravityUnconfirmed) {
		return false, ErrAntigravityResetUnconfirmed
	}
	if err != nil {
		return false, err
	}
	if !v.noWorker && !v.cleared && v.st.Phase == Running {
		return false, ErrTurnRunning
	}
	if v.hasHold && v.hold.Deferred() {
		return false, ErrAntigravityResetHeld
	}
	if _, err := a.dir.antigravitySession(); err != nil {
		return false, err
	}
	if v.hasTurn {
		if err := a.dir.saveAntigravityReset(v.turn); err != nil {
			return false, errors.New("antigravity: the reset could not be recorded; nothing was changed")
		}
	}
	return a.forgetAntigravitySession(v.hasTurn)
}

func (a *Antigravity) forgetAntigravitySession(recorded bool) (removed bool, err error) {
	err = removeAntigravitySession(a.dir.path(antigravitySessionName))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		if !recorded {
			return false, errors.New("antigravity: the saved conversation could not be removed; nothing was changed; run session reset again")
		}
		return false, errors.New("antigravity: the reset is recorded but the saved conversation could not be removed; run session reset again")
	}
	removed = err == nil
	if a.cfg.Profile == "" {
		if err := a.dir.clearAntigravityMode(); err != nil {
			return removed, errors.New("antigravity: the saved conversation was forgotten but its mode could not be removed. Run session reset again")
		}
	}
	if a.cfg.Profile == ACPProfileGrok {
		if err := removeAntigravitySession(a.dir.path(grokACPSessionHomeName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return removed, errors.New("antigravity: the saved conversation was forgotten but the GROK_HOME recorded with it could not be removed; run session reset again")
		}
	}
	return removed, nil
}
