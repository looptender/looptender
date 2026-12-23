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
	switch {
	case r.RequestedAt.After(now.Add(RequestSkew)):
		return true, "it is dated in the future"
	case !now.Before(r.ExpiresAt()):
		return true, fmt.Sprintf("it expired: not applied within %s of the request", RequestTTL)
	}
	return false, ""
}

func validAwaitNote(note string) bool {
	return len(note) <= MaxAwaitNote && utf8.ValidString(note)
}

func requestFolderPresent(stateDir string) bool {
	fi, err := os.Lstat(RequestsDir(stateDir))
	return err == nil && fi.IsDir()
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
	if !requestFolderPresent(stateDir) {
		return nil, ""
	}
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RequestsDir(stateDir), AwaitRequestName), maxAwaitRequestBytes)
	if errors.Is(err, textfile.ErrNotExist) {
		return nil, ""
	}
	if err != nil {
		return nil, "it is unreadable, not a regular file, or too large"
	}
	var r AwaitRequest
	if !utf8.Valid(b) || json.Unmarshal(b, &r) != nil || !control.ExactJSONShape(json.NewDecoder(bytes.NewReader(b)), reflect.TypeOf(r)) ||
		r.Version != RequestVersion || r.Loop != loop || !validAwaitNote(r.Note) {
		return nil, "it is not a request for this loop that this build can read"
	}
	return &r, ""
}

func RemoveAwait(stateDir string) error {
	return os.Remove(filepath.Join(RequestsDir(stateDir), AwaitRequestName))
}
