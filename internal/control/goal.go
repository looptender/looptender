package control

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const GoalName = "goal.json"

const GoalInputLimit = 3 << 20

const GoalRecordLimit = 1 << 20

const maxGoalBytes = GoalRecordLimit
const maxGoalRevisions = 128

var ErrGoal = errors.New("goal record unavailable or invalid; restore a valid goal.json before editing")
var goalID = regexp.MustCompile(`^goal_[0-9a-f]{32}$`)

type GoalSpec struct {
	Title             string          `json:"title"`
	ObjectiveRefs     []string        `json:"objectiveRefs"`
	AcceptanceRefs    []string        `json:"acceptanceRefs"`
	ScopeRefs         []string        `json:"scopeRefs,omitempty"`
	AuthorizationRefs []string        `json:"authorizationRefs,omitempty"`
	NextAction        *GoalNextAction `json:"nextAction,omitempty"`
	EvidenceRefs      []string        `json:"evidenceRefs,omitempty"`
}

type GoalNextAction struct {
	Summary string   `json:"summary"`
	Refs    []string `json:"refs,omitempty"`
}

type GoalRevision struct {
	Revision   uint64    `json:"revision"`
	RecordedAt time.Time `json:"recordedAt"`
	Spec       GoalSpec  `json:"spec"`
}

type Goal struct {
	Version    int            `json:"version"`
	ID         string         `json:"id"`
	OwningLoop string         `json:"owningLoop"`
	State      string         `json:"state"`
	Revisions  []GoalRevision `json:"revisions"`
}

type GoalSummary struct {
	ID       string `json:"id"`
	Revision uint64 `json:"revision"`
	State    string `json:"state"`
}

func (g *Goal) Summary() GoalSummary {
	return GoalSummary{ID: g.ID, Revision: g.Revisions[len(g.Revisions)-1].Revision, State: g.State}
}

func decodeGoalJSON(b []byte, dst any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(dst); err != nil {
		return ErrGoal
	}
	if err := d.Decode(new(any)); err != io.EOF {
		return ErrGoal
	}
	return nil
}

func ParseGoalSpec(b []byte) (GoalSpec, error) {
	var spec GoalSpec
	if len(b) > GoalInputLimit {
		return spec, errors.New("goal input exceeds maximum size (3 MiB)")
	}
	if decodeGoalJSON(b, &spec) != nil || !validGoalSpec(spec) {
		return spec, errors.New("invalid goal input: expected a JSON object with title, objectiveRefs and acceptanceRefs")
	}
	return spec, nil
}

func validGoalSpec(s GoalSpec) bool {
	if strings.TrimSpace(s.Title) == "" || len(s.Title) > 256 || len(s.ObjectiveRefs) == 0 || len(s.AcceptanceRefs) == 0 {
		return false
	}
	lists := [][]string{s.ObjectiveRefs, s.AcceptanceRefs, s.ScopeRefs, s.AuthorizationRefs, s.EvidenceRefs}
	if s.NextAction != nil {
		if strings.TrimSpace(s.NextAction.Summary) == "" || len(s.NextAction.Summary) > 1024 {
			return false
		}
		lists = append(lists, s.NextAction.Refs)
	}
	for _, refs := range lists {
		if len(refs) > 32 {
			return false
		}
		for _, ref := range refs {
			if strings.TrimSpace(ref) == "" || len(ref) > 2048 {
				return false
			}
		}
	}
	return true
}

func LoadGoal(dir string) (*Goal, error) {
	path := filepath.Join(dir, GoalName)
	info, err := snapshot.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxGoalBytes {
		return nil, ErrGoal
	}
	f, err := snapshot.Open(path)
	if err != nil {
		return nil, ErrGoal
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxGoalBytes+1))
	if err != nil {
		return nil, ErrGoal
	}
	return ParseGoalRecord(b)
}

func ParseGoalRecord(b []byte) (*Goal, error) {
	var g Goal
	if len(b) > maxGoalBytes || decodeGoalJSON(b, &g) != nil || g.Version != 1 || !goalID.MatchString(g.ID) || strings.TrimSpace(g.OwningLoop) == "" || g.State != "recorded" || len(g.Revisions) == 0 || len(g.Revisions) > maxGoalRevisions {
		return nil, ErrGoal
	}
	for i, r := range g.Revisions {
		if r.Revision != uint64(i+1) || r.RecordedAt.IsZero() || !validGoalSpec(r.Spec) {
			return nil, ErrGoal
		}
	}
	return &g, nil
}

func WriteGoal(dir, loop, caller string, spec GoalSpec, expectedID string, expectedRevision uint64) (*Goal, error) {
	return writeGoal(dir, loop, caller, spec, expectedID, expectedRevision, nil, (*lock.Lock).Release, nil)
}

func WriteGoalLocal(dir, loop, caller string, owner LocalOwner, spec GoalSpec, expectedID string, expectedRevision uint64) (*Goal, error) {
	return writeGoal(dir, loop, caller, spec, expectedID, expectedRevision, nil, (*lock.Lock).Release, &owner)
}

func WriteGoalWithCreation(dir, loop, caller string, spec GoalSpec, g snapshot.CreationGuard) (*Goal, error) {
	if g == nil {
		return nil, snapshot.ErrCreation
	}
	return writeGoal(dir, loop, caller, spec, "", 0, g, (*lock.Lock).Release, nil)
}

func writeGoal(dir, loop, caller string, spec GoalSpec, expectedID string, expectedRevision uint64, scope snapshot.CreationGuard, release func(*lock.Lock) error, local *LocalOwner) (result *Goal, retErr error) {
	if !validGoalSpec(spec) || strings.TrimSpace(loop) == "" {
		return nil, errors.New("invalid goal specification or owning loop")
	}
	var l *lock.Lock
	var err error
	if scope == nil {
		l, err = lock.AcquireNamed(dir, lock.Control)
	} else {
		if scope.Check(snapshot.BeforeValidate, dir) != nil {
			return nil, snapshot.ErrCreation
		}
		l, err = lock.AcquireNamedCreated(dir, lock.Control, scope)
	}
	if err != nil {
		return nil, err
	}
	if scope == nil {
		defer l.Release()
	} else {
		defer func() {
			if release(l) != nil {
				scope.RetainUnknown(dir)
				result = nil
				retErr = snapshot.ErrCreation
			}
		}()
		if scope.Check(snapshot.BeforeValidate, dir) != nil {
			return nil, snapshot.ErrCreation
		}
	}
	if err := CheckControlPath(dir); err != nil {
		return nil, err
	}
	if local != nil {
		o, err := LoadLocalOwner(dir)
		if caller != "" || err != nil || o == nil || *o != *local {
			return nil, errors.New("cannot verify goal ownership: the local claim changed or is not this caller's")
		}
	} else {
		ctl, err := Load(dir)
		if err != nil {
			return nil, errors.New("cannot verify goal ownership: control record unavailable")
		}
		if err := CheckTransferReady(ctl); err != nil {
			return nil, err
		}
		if err := CheckOwner(ctl, caller, false); err != nil {
			return nil, err
		}
	}
	g, err := LoadGoal(dir)
	if err != nil {
		return nil, err
	}
	if expectedID == "" {
		if g != nil || expectedRevision != 0 {
			return nil, errors.New("goal already exists or invalid create revision; inspect goal show before revising")
		}
		var id [16]byte
		if _, err := rand.Read(id[:]); err != nil {
			return nil, errors.New("could not allocate goal identity")
		}
		g = &Goal{Version: 1, ID: "goal_" + hex.EncodeToString(id[:]), OwningLoop: loop, State: "recorded"}
	} else if g == nil || g.ID != expectedID || g.Summary().Revision != expectedRevision {
		return nil, errors.New("goal identity or revision changed; inspect goal show before retrying")
	}
	if g.OwningLoop != loop {
		return nil, errors.New("goal belongs to a different loop name; restore the owning configuration")
	}
	if len(g.Revisions) >= maxGoalRevisions {
		return nil, errors.New("goal revision history is full; no history was discarded")
	}
	g.Revisions = append(g.Revisions, GoalRevision{Revision: uint64(len(g.Revisions) + 1), RecordedAt: time.Now().UTC(), Spec: spec})
	b, err := json.MarshalIndent(g, "", "  ")
	if err != nil || len(b)+1 > maxGoalBytes {
		return nil, errors.New("goal history exceeds maximum size; no history was discarded")
	}
	if scope == nil {
		err = writeAtomic(filepath.Join(dir, GoalName), append(b, '\n'), 0600)
	} else {
		err = snapshot.WriteFileNewScoped(filepath.Join(dir, GoalName), ".goal.json-*", append(b, '\n'), 0600, snapshot.Sync, scope)
	}
	if err != nil {
		return nil, errors.New("could not save goal record")
	}
	return g, nil
}
