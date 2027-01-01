package runner

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"

	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/textfile"
)

type AntigravityAssignment struct {
	Session  string
	Revision string
}

func (d Dir) InspectAntigravityAssignment() (AntigravityAssignment, error) {
	s, err := d.inspectAntigravityTurn()
	if err != nil || s.assignment.Session == "" || s.reset {
		return AntigravityAssignment{}, errAntigravityRecords
	}
	return s.assignment, nil
}

func (d Dir) InspectAntigravityPermission(displayedSession string) (bool, error) {
	s, err := d.inspectAntigravityTurn()
	if s.permission && displayedSession != "" && s.assignment.Session != displayedSession {
		return false, errAntigravityRecords
	}
	return s.permission, err
}

type inspectedTurn struct {
	assignment AntigravityAssignment
	permission bool
	reset      bool
}

type runnerRecord struct {
	path string
	data []byte
	info os.FileInfo
}

func acquireRunnerRecord(path string) (runnerRecord, error) {
	b, info, err := textfile.ReadRegularNoFollow(path, antigravityACPHoldLimit)
	if errors.Is(err, textfile.ErrNotExist) {
		return runnerRecord{path: path}, nil
	}
	return runnerRecord{path: path, data: b, info: info}, err
}

type inspectionRecords []runnerRecord

func (r *inspectionRecords) read(path string) ([]byte, error) {
	item, err := acquireRunnerRecord(path)
	if err != nil {
		return nil, errAntigravityRecords
	}
	*r = append(*r, item)
	return item.data, nil
}

func (r inspectionRecords) unchanged() bool {
	for _, old := range r {
		current, err := acquireRunnerRecord(old.path)
		if err != nil || (old.info == nil) != (current.info == nil) || (old.info != nil && !os.SameFile(old.info, current.info)) || !bytes.Equal(old.data, current.data) {
			return false
		}
	}
	return true
}

func (r *inspectionRecords) objects(d Dir) acpObjects {
	return func(name string, n int) (map[string]json.RawMessage, error) {
		b, err := r.read(d.path(name))
		if err != nil || b == nil {
			return nil, err
		}
		return parseAntigravityObject(b, n)
	}
}

func inspectionDir(path string) (os.FileInfo, error) {
	resolved, err := filepath.EvalSymlinks(path)
	if err != nil || resolved != path {
		return nil, errAntigravityRecords
	}
	info, err := snapshot.Lstat(path)
	if err != nil || !info.IsDir() {
		return nil, errAntigravityRecords
	}
	return info, nil
}

var inspectionBeforeRecheck = func() {}

func (d Dir) inspectAntigravityTurn() (inspectedTurn, error) {
	var empty inspectedTurn
	var records inspectionRecords
	root, err := inspectionDir(string(d))
	if err != nil {
		return empty, err
	}
	top := records.objects(d)
	turn, found, err := top.antigravityTurn()
	if err != nil {
		return empty, err
	}
	if !found {
		if _, err := top.antigravitySession(); err != nil {
			return empty, err
		}
		inspectionBeforeRecheck()
		after, err := inspectionDir(string(d))
		if err != nil || !os.SameFile(root, after) || !records.unchanged() {
			return empty, errAntigravityRecords
		}
		return empty, nil
	}
	dir := d.antigravityTurnDir(turn)
	sub, err := inspectionDir(string(dir))
	if err != nil {
		return empty, err
	}
	row := records.objects(dir)
	holds := func(name string) (acpHoldID, bool, error) {
		b, err := records.read(dir.path(name))
		if err != nil || b == nil {
			return acpHoldID{}, false, err
		}
		return parseAntigravityHoldID(b)
	}
	key, pending, started, _, cleared, err := row.antigravityStart(turn)
	if err != nil {
		return empty, errAntigravityRecords
	}
	if !started && !cleared && pending != "" {
		_, held, err := readAntigravityHold(holds)
		if err != nil || held {
			return empty, errAntigravityRecords
		}
		if _, ended, err := row.antigravityOutcome(); err != nil || ended {
			return empty, errAntigravityRecords
		}
		inspectionBeforeRecheck()
		after, err := inspectionDir(string(d))
		child, childErr := inspectionDir(string(dir))
		if err != nil || childErr != nil || !os.SameFile(root, after) || !os.SameFile(sub, child) || !records.unchanged() {
			return empty, errAntigravityRecords
		}
		return empty, nil
	}
	if !started || key != pending {
		return empty, errAntigravityRecords
	}
	raw, err := records.read(d.path("run.json"))
	fields, objectErr := cursorObject(raw)
	if err != nil || objectErr != nil || fields["stopKey"] == nil || fields["startedAt"] == nil || fields["liveness"] == nil || len(fields) != 5 || fields["pid"] == nil || fields["argv0"] == nil {
		return empty, errAntigravityRecords
	}
	var rec Record
	if json.Unmarshal(raw, &rec) != nil || rec.StopKey != key || rec.Abandoned || rec.StartedAt.IsZero() || rec.Liveness != livenessLock {
		return empty, errAntigravityRecords
	}
	hold, found, err := readAntigravityHold(holds)
	if err != nil || (found && hold.Turn != turn) {
		return empty, errAntigravityRecords
	}
	hasHold := found
	saved, err := top.antigravitySession()
	if err != nil || (hasHold && saved != "" && saved != hold.SessionID) {
		return empty, errAntigravityRecords
	}
	resetTurn, err := top.antigravityResetTurn()
	if err != nil || (resetTurn == turn && saved != "") {
		return empty, errAntigravityRecords
	}
	outcome, found, err := row.antigravityOutcome()
	if err != nil || (found && (outcome.turn != turn || (hasHold && outcome.session != "" && outcome.session != hold.SessionID) || (outcome.returned && (!hasHold || outcome.session == "" || outcome.failed || outcome.needsUser || hold.NeedsUser)) || (outcome.needsUser && !hold.NeedsUser))) {
		return empty, errAntigravityRecords
	}
	inspectionBeforeRecheck()
	after, err := inspectionDir(string(d))
	child, childErr := inspectionDir(string(dir))
	if err != nil || childErr != nil || !os.SameFile(root, after) || !os.SameFile(sub, child) || !records.unchanged() {
		return empty, errAntigravityRecords
	}
	if !hasHold {
		return empty, nil
	}
	sum := sha256.Sum256([]byte(turn + key))
	return inspectedTurn{AntigravityAssignment{Session: hold.SessionID, Revision: hex.EncodeToString(sum[:])}, hold.NeedsUser, resetTurn == turn}, nil
}
