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
}

type CompletionRequest struct {
	Version     int               `json:"version"`
	Loop        string            `json:"loop"`
	RequestedAt time.Time         `json:"requestedAt"`
	Binding     CompletionBinding `json:"binding"`
	Note        string            `json:"note"`
}

func (b CompletionBinding) valid() bool {
	goal := b.GoalID == "" && b.GoalRevision == 0 || completionGoal.MatchString(b.GoalID) && b.GoalRevision > 0
	return completionSession.MatchString(b.Session) && !b.ControlAt.IsZero() && completionTask.MatchString(b.Task) && goal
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
	raw, err := json.Marshal(r)
	if err != nil {
		return CompletionRequest{}, err
	}
	err = writeExclusive(RequestsDir(stateDir), CompletionRequestName, append(raw, '\n'), nil)
	if errors.Is(err, fs.ErrExist) {
		return CompletionRequest{}, ErrCompletionPending
	}
	return r, err
}

func PendingCompletion(stateDir, loop string) (req *CompletionRequest, bad string) {
	return readFixedRequest(stateDir, CompletionRequestName, maxCompletionRequestBytes, func(r CompletionRequest) bool {
		return r.Version == RequestVersion && r.Loop == loop && r.Binding.valid() && validAwaitNote(r.Note)
	})
}

func RemoveCompletion(stateDir string) error {
	return removeRequest(stateDir, CompletionRequestName)
}
