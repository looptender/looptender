package runner

import (
	"encoding/json"
	"errors"
	"io/fs"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/config"
)

const sessionRecordLimit = 1024

var ErrSessionRecord = errors.New("the session record cannot be read safely")

func SessionValidator(a config.Agent) func(string) bool {
	if a.Adapter == config.CustomAdapter {
		if spec, _, ok := Resolve(a); ok && spec.ValidSession != nil {
			return spec.ValidSession
		}
		return func(string) bool { return false }
	}
	return sessionIDPattern.MatchString
}

func SessionRecorded(stateDir string, below []string, acp bool, valid func(string) bool) (bool, error) {
	parent, err := filepath.EvalSymlinks(filepath.Dir(filepath.Clean(stateDir)))
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || !filepath.IsAbs(parent) {
		return false, ErrSessionRecord
	}
	root := parent
	below = append([]string{filepath.Base(filepath.Clean(stateDir))}, below...)
	if acp {
		read := acpObjects(func(name string, n int) (map[string]json.RawMessage, error) {
			b, found, err := readRecordPinned(filepath.Clean(root), below, name, antigravityACPHoldLimit)
			if err != nil {
				return nil, ErrSessionRecord
			}
			if !found {
				return nil, nil
			}
			return parseAntigravityObject(b, n)
		})
		session, err := read.antigravitySession()
		if err != nil {
			return false, ErrSessionRecord
		}
		return session != "", nil
	}
	b, found, err := readRecordPinned(filepath.Clean(root), below, "session", sessionRecordLimit)
	if err != nil {
		return false, ErrSessionRecord
	}
	id := strings.TrimSpace(string(b))
	if !found || id == "" {
		return false, nil
	}
	if valid == nil || !valid(id) {
		return false, ErrSessionRecord
	}
	return true, nil
}
