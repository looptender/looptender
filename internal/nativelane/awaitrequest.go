package nativelane

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	AwaitRequestName     = "await-user.request"
	MaxAwaitNote         = 8 << 10
	maxAwaitRequestBytes = 6*MaxAwaitNote + 4<<10
)

var (
	ErrAwaitPending = errors.New("a request for a person is already pending")
	ErrAwaitNote    = fmt.Errorf("a requested note must be valid UTF-8 text of at most %d bytes", MaxAwaitNote)
)

type AwaitRequest struct {
	Version     int       `json:"version"`
	Loop        string    `json:"loop"`
	RequestedAt time.Time `json:"requestedAt"`
	Note        string    `json:"note"`
}

func (r AwaitRequest) ExpiresAt() time.Time { return r.RequestedAt.Add(RequestTTL) }

func (r AwaitRequest) Expired(now time.Time) (bool, string) {
	return fixedRequestExpired(r.RequestedAt, now)
}

func fixedRequestExpired(requestedAt, now time.Time) (bool, string) {
	switch {
	case requestedAt.After(now.Add(RequestSkew)):
		return true, "it is dated in the future"
	case !now.Before(requestedAt.Add(RequestTTL)):
		return true, fmt.Sprintf("it expired: not applied within %s of the request", RequestTTL)
	}
	return false, ""
}

func validAwaitNote(note string) bool {
	return len(note) <= MaxAwaitNote && utf8.ValidString(note)
}

func requestFolderPresent(stateDir string) bool {
	for _, p := range []string{Dir(stateDir), RequestsDir(stateDir)} {
		if fi, err := os.Lstat(p); err != nil || !fi.IsDir() {
			return false
		}
	}
	return true
}

func RequestAwait(stateDir, loop, note string, now time.Time) (AwaitRequest, error) {
	if !validAwaitNote(note) {
		return AwaitRequest{}, ErrAwaitNote
	}
	if !requestFolderPresent(stateDir) {
		return AwaitRequest{}, ErrNoRequestFolder
	}
	r := AwaitRequest{Version: RequestVersion, Loop: loop, RequestedAt: now.UTC(), Note: note}
	b, err := json.Marshal(r)
	if err != nil {
		return AwaitRequest{}, err
	}
	err = writeExclusive(RequestsDir(stateDir), AwaitRequestName, append(b, '\n'), nil)
	if errors.Is(err, fs.ErrExist) {
		return AwaitRequest{}, ErrAwaitPending
	}
	return r, err
}

func PendingAwait(stateDir, loop string) (req *AwaitRequest, bad string) {
	return readFixedRequest(stateDir, AwaitRequestName, maxAwaitRequestBytes, func(r AwaitRequest) bool {
		return r.Version == RequestVersion && r.Loop == loop && validAwaitNote(r.Note)
	})
}

func readFixedRequest[T any](stateDir, name string, limit int64, valid func(T) bool) (*T, string) {
	if !requestFolderPresent(stateDir) {
		return nil, ""
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RequestsDir(stateDir), name), limit)
	if errors.Is(err, textfile.ErrNotExist) {
		return nil, ""
	}
	if err != nil {
		return nil, "it is unreadable, not a regular file, or too large"
	}
	var r T
	if !utf8.Valid(b) || json.Unmarshal(b, &r) != nil || !control.ExactJSONShape(json.NewDecoder(bytes.NewReader(b)), reflect.TypeOf(r)) || !valid(r) {
		return nil, "it is not a request for this loop that this build can read"
	}
	return &r, ""
}

func RemoveAwait(stateDir string) error {
	return removeRequest(stateDir, AwaitRequestName)
}
