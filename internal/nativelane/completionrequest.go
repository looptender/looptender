package nativelane

import (
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"time"
)

const (
	CompletionRequestName     = "complete.request"
	maxCompletionRequestBytes = maxAwaitRequestBytes
)

var ErrCompletionPending = errors.New("a completion request is already pending")

var (
	completionSession = regexp.MustCompile(`^[0-9a-fA-F-]{1,64}$`)
	completionTask    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	completionGoal    = regexp.MustCompile(`^goal_[0-9a-f]{32}$`)
)

type CompletionBinding struct {
	Session      string    `json:"session"`
	ControlAt    time.Time `json:"controlAt"`
	Task         string    `json:"task"`
	GoalID       string    `json:"goalId"`
	GoalRevision uint64    `json:"goalRevision"`

	Thread ThreadBinding `json:"-"`
}

type CompletionRequest struct {
	Version     int               `json:"version"`
	Loop        string            `json:"loop"`
	RequestedAt time.Time         `json:"requestedAt"`
	Binding     CompletionBinding `json:"binding"`
	Note        string            `json:"note"`
	Via         string            `json:"-"`
}

type threadCompletionBinding struct {
	Thread          string    `json:"thread"`
	OwnerThread     string    `json:"ownerThread"`
	OwnerGeneration uint64    `json:"ownerGeneration"`
	ControlAt       time.Time `json:"controlAt"`
	Task            string    `json:"task"`
	GoalID          string    `json:"goalId"`
	GoalRevision    uint64    `json:"goalRevision"`
}

type threadCompletionRequest struct {
	Version     int                     `json:"version"`
	Loop        string                  `json:"loop"`
	RequestedAt time.Time               `json:"requestedAt"`
	Via         string                  `json:"via"`
	Binding     threadCompletionBinding `json:"binding"`
	Note        string                  `json:"note"`
}

func (b CompletionBinding) valid() bool {
	return completionSession.MatchString(b.Session) && b.Thread == (ThreadBinding{}) && b.validWork()
}

func (b CompletionBinding) validForThread() bool {
	return b.Session == "" && b.Thread.valid() && b.validWork()
}

func (b CompletionBinding) validWork() bool {
	goal := b.GoalID == "" && b.GoalRevision == 0 || completionGoal.MatchString(b.GoalID) && b.GoalRevision > 0
	return !b.ControlAt.IsZero() && completionTask.MatchString(b.Task) && goal
}

func (r CompletionRequest) ExpiresAt() time.Time { return r.RequestedAt.Add(RequestTTL) }

func (r CompletionRequest) Expired(now time.Time) (bool, string) {
	return fixedRequestExpired(r.RequestedAt, now)
}

func RequestCompletion(stateDir, loop, note string, b CompletionBinding, now time.Time) (CompletionRequest, error) {
	if !validAwaitNote(note) {
		return CompletionRequest{}, ErrAwaitNote
	}
	if !b.valid() {
		return CompletionRequest{}, errors.New("native lanes: incomplete completion request")
	}
	if !requestFolderPresent(stateDir) {
		return CompletionRequest{}, ErrNoRequestFolder
	}
	r := CompletionRequest{Version: RequestVersion, Loop: loop, RequestedAt: now.UTC(), Binding: b, Note: note}
	return r, writeCompletion(stateDir, r)
}

func RequestThreadCompletion(stateDir, loop, via, note string, b CompletionBinding, now time.Time) (CompletionRequest, error) {
	if !validAwaitNote(note) {
		return CompletionRequest{}, ErrAwaitNote
	}
	if !KnownThreadVia(via) || !b.validForThread() {
		return CompletionRequest{}, errors.New("native lanes: incomplete completion request")
	}
	if err := readyRequestFolder(stateDir); err != nil {
		return CompletionRequest{}, err
	}
	r := CompletionRequest{Version: ThreadRequestVersion, Loop: loop, RequestedAt: now.UTC(), Binding: b, Note: note, Via: via}
	return r, writeCompletion(stateDir, threadCompletionRequest{Version: r.Version, Loop: r.Loop, RequestedAt: r.RequestedAt, Via: r.Via, Note: r.Note,
		Binding: threadCompletionBinding{Thread: b.Thread.Thread, OwnerThread: b.Thread.OwnerThread, OwnerGeneration: b.Thread.OwnerGeneration,
			ControlAt: b.ControlAt, Task: b.Task, GoalID: b.GoalID, GoalRevision: b.GoalRevision}})
}

func writeCompletion(stateDir string, r any) error {
	raw, err := json.Marshal(r)
	if err != nil {
		return err
	}
	err = writeExclusive(RequestsDir(stateDir), CompletionRequestName, append(raw, '\n'), nil)
	if errors.Is(err, fs.ErrExist) {
		return ErrCompletionPending
	}
	return err
}

func PendingCompletion(stateDir, loop string) (req *CompletionRequest, bad string) {
	raw, version, bad := readRequestFile(stateDir, CompletionRequestName, maxCompletionRequestBytes)
	if raw == nil {
		return nil, bad
	}
	if version == ThreadRequestVersion {
		r, bad := decodeFixedRequest[threadCompletionRequest](raw)
		if r == nil {
			return nil, bad
		}
		out := CompletionRequest{Version: r.Version, Loop: r.Loop, RequestedAt: r.RequestedAt, Note: r.Note, Via: r.Via,
			Binding: CompletionBinding{Thread: ThreadBinding{Thread: r.Binding.Thread, OwnerThread: r.Binding.OwnerThread, OwnerGeneration: r.Binding.OwnerGeneration},
				ControlAt: r.Binding.ControlAt, Task: r.Binding.Task, GoalID: r.Binding.GoalID, GoalRevision: r.Binding.GoalRevision}}
		if r.Loop != loop || !KnownThreadVia(r.Via) || !out.Binding.validForThread() || !validAwaitNote(r.Note) {
			return nil, unusableRequest
		}
		return &out, ""
	}
	r, bad := decodeFixedRequest[CompletionRequest](raw)
	if r == nil {
		return nil, bad
	}
	if r.Version != RequestVersion || r.Loop != loop || !r.Binding.valid() || !validAwaitNote(r.Note) {
		return nil, unusableRequest
	}
	return r, ""
}

func RemoveCompletion(stateDir string) error {
	return removeRequest(stateDir, CompletionRequestName)
}
