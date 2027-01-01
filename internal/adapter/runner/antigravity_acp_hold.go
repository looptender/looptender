package runner

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const (
	antigravityACPReservedName  = "acp-prompt-reserved.json"
	antigravityACPNeedsUserName = "acp-needs-user.json"
	antigravityACPAdoptedName   = "acp-hold-adopted.json"
	antigravityACPHoldLimit     = 4096
)

var errAntigravityACPHold = errors.New("acp: interaction hold record unavailable")

type AntigravityACPHold struct {
	Turn            string
	SessionID       string
	PromptAttempted bool
	NeedsUser       bool
	Adopted         bool
}

func (h AntigravityACPHold) Deferred() bool { return h.NeedsUser && !h.Adopted }

func acpHoldConsistent(reserved acpHoldID, hasReserved bool, needs acpHoldID, hasNeeds bool, adopted acpHoldID, hasAdopted bool) bool {
	if hasNeeds && (!hasReserved || needs != reserved) {
		return false
	}
	return !hasAdopted || (hasNeeds && adopted == needs)
}

type acpHoldID struct{ turn, session string }

func (d Dir) AntigravityACPHold() (AntigravityACPHold, bool, error) {
	return readAntigravityHold(d.readAntigravityACPRecord)
}

func readAntigravityHold(read func(string) (acpHoldID, bool, error)) (AntigravityACPHold, bool, error) {
	adopted, hasAdopted, err := read(antigravityACPAdoptedName)
	if err != nil {
		return AntigravityACPHold{}, false, err
	}
	needs, hasNeeds, err := read(antigravityACPNeedsUserName)
	if err != nil {
		return AntigravityACPHold{}, false, err
	}
	reserved, hasReserved, err := read(antigravityACPReservedName)
	if err != nil {
		return AntigravityACPHold{}, false, err
	}
	if !acpHoldConsistent(reserved, hasReserved, needs, hasNeeds, adopted, hasAdopted) {
		return AntigravityACPHold{}, false, errAntigravityACPHold
	}
	if !hasReserved {
		return AntigravityACPHold{}, false, nil
	}
	return AntigravityACPHold{Turn: reserved.turn, SessionID: reserved.session, PromptAttempted: true, NeedsUser: hasNeeds, Adopted: hasAdopted}, true, nil
}

func (d Dir) AntigravityACPHoldCheckpoint(turn string) func(context.Context, AntigravityACPCheckpoint) error {
	return func(ctx context.Context, c AntigravityACPCheckpoint) error {
		if ctx == nil || ctx.Err() != nil || !acpIdentifier(turn) || !acpIdentifier(c.SessionID) || (!c.BeforePrompt && !c.NeedsUser) {
			return errAntigravityACPHold
		}
		id := acpHoldID{turn, c.SessionID}
		reserved, hasReserved, err := d.readAntigravityACPRecord(antigravityACPReservedName)
		if err != nil {
			return err
		}
		needs, hasNeeds, err := d.readAntigravityACPRecord(antigravityACPNeedsUserName)
		if err != nil {
			return err
		}
		adopted, hasAdopted, err := d.readAntigravityACPRecord(antigravityACPAdoptedName)
		if err != nil {
			return err
		}
		if !acpHoldConsistent(reserved, hasReserved, needs, hasNeeds, adopted, hasAdopted) || (hasReserved && reserved != id) {
			return errAntigravityACPHold
		}
		if c.BeforePrompt {
			if hasReserved {
				return errAntigravityACPHold
			}
			if created, err := d.publishAntigravityACPRecord(antigravityACPReservedName, id); err != nil || !created {
				return errAntigravityACPHold
			}
		}
		if c.NeedsUser && !hasNeeds {
			if !hasReserved && !c.BeforePrompt {
				return errAntigravityACPHold
			}
			created, err := d.publishAntigravityACPRecord(antigravityACPNeedsUserName, id)
			if err != nil {
				return errAntigravityACPHold
			}
			if !created {
				if needs, ok, err := d.readAntigravityACPRecord(antigravityACPNeedsUserName); err != nil || !ok || needs != id {
					return errAntigravityACPHold
				}
			}
		}
		return nil
	}
}

func (d Dir) AdoptAntigravityACPHold(turn string) error {
	h, ok, err := d.AntigravityACPHold()
	if err != nil {
		return err
	}
	if !ok || !h.NeedsUser || h.Turn != turn {
		return errAntigravityACPHold
	}
	if h.Adopted {
		return nil
	}
	if _, err := d.publishAntigravityACPRecord(antigravityACPAdoptedName, acpHoldID{h.Turn, h.SessionID}); err != nil {
		return errAntigravityACPHold
	}
	if h, ok, err := d.AntigravityACPHold(); err != nil || !ok || !h.Adopted {
		return errAntigravityACPHold
	}
	return nil
}

func (d Dir) readAntigravityACPRecord(name string) (acpHoldID, bool, error) {
	p := d.path(name)
	info, err := os.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return acpHoldID{}, false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > antigravityACPHoldLimit {
		return acpHoldID{}, false, errAntigravityACPHold
	}
	f, err := snapshot.Open(p)
	if err != nil {
		return acpHoldID{}, false, errAntigravityACPHold
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, antigravityACPHoldLimit+1))
	if err != nil || len(b) > antigravityACPHoldLimit {
		return acpHoldID{}, false, errAntigravityACPHold
	}
	return parseAntigravityHoldID(b)
}

func parseAntigravityHoldID(b []byte) (acpHoldID, bool, error) {
	fields, err := cursorObject(b)
	var id acpHoldID
	if err != nil || len(fields) != 3 || string(fields["version"]) != "1" ||
		!acpString(fields, "turn", &id.turn) || !acpIdentifier(id.turn) ||
		!acpString(fields, "sessionId", &id.session) || !acpIdentifier(id.session) {
		return acpHoldID{}, false, errAntigravityACPHold
	}
	return id, true, nil
}

func (d Dir) publishAntigravityACPRecord(name string, id acpHoldID) (bool, error) {
	b, err := json.Marshal(struct {
		Version   int    `json:"version"`
		Turn      string `json:"turn"`
		SessionID string `json:"sessionId"`
	}{1, id.turn, id.session})
	if err != nil {
		return false, errAntigravityACPHold
	}
	return d.publishAntigravityOnce(name, b)
}

func (d Dir) publishAntigravityOnce(name string, b []byte) (bool, error) {
	if len(b)+1 > antigravityACPHoldLimit {
		return false, errAntigravityACPHold
	}
	if err := os.MkdirAll(string(d), 0o700); err != nil {
		return false, err
	}
	f, err := os.CreateTemp(string(d), ".acp-hold-*")
	if err != nil {
		return false, err
	}
	defer func() {
		for i := 0; i < 5 && os.Remove(f.Name()) != nil; i++ {
			time.Sleep(10 * time.Millisecond)
		}
	}()
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil {
		return false, err
	}
	if closeErr != nil {
		return false, closeErr
	}
	if err := os.Link(f.Name(), d.path(name)); err != nil {
		if errors.Is(err, os.ErrExist) {
			return false, nil
		}
		return false, err
	}
	return true, nil
}
