package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/wakehint"
)

var wakeHintNow = time.Now

func emitHeadlessExitWakeHint(dir string) {
	emitTurnExitWakeHint(dir, headlessExitEventID(dir, turnKey))
}

func emitTurnExitWakeHint(dir, eventID string) {
	stateDir, ok := loopStateDirForRunner(dir)
	if !ok {
		return
	}
	now := wakeHintNow().UTC()
	_, _ = wakehint.Record(stateDir, wakehint.Hint{
		Source:     wakehint.SourceHeadlessExit,
		EventID:    eventID,
		ReceivedAt: now,
	}, wakehint.Policy{}, now)
}

func loopStateDirForRunner(dir string) (string, bool) {
	clean := filepath.Clean(dir)
	targetsDir := filepath.Dir(clean)
	if filepath.Base(targetsDir) != "targets" {
		return "", false
	}
	stateDir := filepath.Dir(targetsDir)
	if stateDir == "" || stateDir == targetsDir {
		return "", false
	}
	if !isRegularFile(filepath.Join(stateDir, "state.json")) && !isRegularFile(filepath.Join(stateDir, "control.json")) {
		return "", false
	}
	return stateDir, true
}

func isRegularFile(path string) bool {
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular()
}

func headlessExitEventID(dir, key string) string {
	seed := key
	if rec, err := Dir(dir).record(); err == nil && rec.StopKey != "" {
		seed = waitKey(rec)
	}
	return turnExitEventID(seed)
}

func turnExitEventID(seed string) string {
	if seed == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(seed))
	return "headless-exit:" + hex.EncodeToString(sum[:16])
}
