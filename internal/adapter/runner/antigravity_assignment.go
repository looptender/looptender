package runner

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"path/filepath"

	"github.com/looptender/looptender/internal/textfile"
)

// AntigravityAssignment identifies a local runner reservation. Neither field
// identifies a live process or authenticates a worker's assignment declaration.
type AntigravityAssignment struct {
	Session  string
	Revision string
}

// InspectAntigravityAssignment reads only structured files from the selected
// primary. Unlike Observe it never records a session, queries a PID, checks
// liveness or opens stdout. Missing or inconsistent records are unavailable.
func (d Dir) InspectAntigravityAssignment() (AntigravityAssignment, error) {
	var empty AntigravityAssignment
	turn, found, err := d.antigravityTurn()
	if err != nil || !found {
		return empty, errAntigravityRecords
	}
	dir := d.antigravityTurnDir(turn)
	// The caller supplies the canonical target directory. Reject redirected
	// turn directories before reading any of their records.
	if resolved, err := filepath.EvalSymlinks(string(dir)); err != nil || resolved != string(dir) {
		return empty, errAntigravityRecords
	}
	key, pending, started, _, _, err := dir.antigravityStart(turn)
	if err != nil || !started || key != pending {
		return empty, errAntigravityRecords
	}
	raw, _, err := textfile.ReadRegularNoFollow(d.path("run.json"), antigravityACPHoldLimit)
	fields, objectErr := cursorObject(raw)
	if err != nil || objectErr != nil || fields["stopKey"] == nil || fields["startedAt"] == nil || fields["liveness"] == nil || len(fields) != 5 || fields["pid"] == nil || fields["argv0"] == nil {
		return empty, errAntigravityRecords
	}
	var rec Record
	if json.Unmarshal(raw, &rec) != nil || rec.StopKey != key || rec.Abandoned || rec.StartedAt.IsZero() || rec.Liveness != livenessLock {
		return empty, errAntigravityRecords
	}
	hold, found, err := dir.AntigravityACPHold()
	if err != nil || !found || hold.Turn != turn {
		return empty, errAntigravityRecords
	}
	saved, err := d.antigravitySession()
	if err != nil || (saved != "" && saved != hold.SessionID) {
		return empty, errAntigravityRecords
	}
	outcome, found, err := dir.antigravityOutcome()
	if err != nil || (found && (outcome.turn != turn || (outcome.session != "" && outcome.session != hold.SessionID) || (outcome.returned && (outcome.session == "" || outcome.failed || outcome.needsUser || hold.NeedsUser)) || (outcome.needsUser && !hold.NeedsUser))) {
		return empty, errAntigravityRecords
	}
	current, found, err := d.antigravityTurn()
	if err != nil || !found || current != turn {
		return empty, errAntigravityRecords
	}
	// Both inputs are fixed-length lowercase hexadecimal values. Never expose
	// the worker's private stop key to a declaration or inventory consumer.
	sum := sha256.Sum256([]byte(turn + key))
	return AntigravityAssignment{Session: hold.SessionID, Revision: hex.EncodeToString(sum[:])}, nil
}
