package runner

import (
	"errors"
	"io"
	"os"
	"strings"

	"github.com/looptender/looptender/internal/snapshot"
)

const sessionRecordLimit = 1024

var ErrSessionRecord = errors.New("the session record cannot be read safely")

func (d Dir) SessionRecorded(acp bool) (bool, error) {
	if acp {
		session, err := d.antigravitySession()
		if err != nil {
			return false, ErrSessionRecord
		}
		return session != "", nil
	}
	p := d.path("session")
	info, err := snapshot.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > sessionRecordLimit {
		return false, ErrSessionRecord
	}
	f, err := snapshot.Open(p)
	if err != nil {
		return false, ErrSessionRecord
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, sessionRecordLimit+1))
	if err != nil || len(b) > sessionRecordLimit {
		return false, ErrSessionRecord
	}
	id := strings.TrimSpace(string(b))
	if id == "" {
		return false, nil
	}
	if !acpIdentifier(id) {
		return false, ErrSessionRecord
	}
	return true, nil
}
