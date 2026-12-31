package runner

import (
	"io"
	"os"

	"github.com/looptender/looptender/internal/snapshot"
)

const codexSessionPrefix = 64 << 10

func (d Dir) LatestCodexSession() (string, error) {
	if d.ResetPending() {
		return "", nil
	}
	f, err := snapshot.Open(d.path("stdout"))
	if err != nil && !os.IsNotExist(err) {
		return "", err
	}
	if err == nil {
		defer f.Close()
		b, err := io.ReadAll(io.LimitReader(f, codexSessionPrefix))
		if err != nil {
			return "", err
		}
		if id := ParseCodexEvents(b).ThreadID; sessionIDPattern.MatchString(id) {
			return id, nil
		}
	}
	return d.InspectSession()
}
