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
	Version     int           `json:"version"`
	Loop        string        `json:"loop"`
	RequestedAt time.Time     `json:"requestedAt"`
	Note        string        `json:"note"`
	Via         string        `json:"-"`
	Binding     ThreadBinding `json:"-"`
}

type threadAwaitRequest struct {
	Version     int           `json:"version"`
	Loop        string        `json:"loop"`
	RequestedAt time.Time     `json:"requestedAt"`
	Via         string        `json:"via"`
	Binding     ThreadBinding `json:"binding"`
	Note        string        `json:"note"`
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
	return r, writeAwait(stateDir, r)
}

func RequestThreadAwait(stateDir, loop, via, note string, b ThreadBinding, now time.Time) (AwaitRequest, error) {
	if !validAwaitNote(note) {
		return AwaitRequest{}, ErrAwaitNote
	}
	if !KnownThreadVia(via) || !b.valid() {
		return AwaitRequest{}, errors.New("native lanes: incomplete request for a person")
	}
	if err := readyRequestFolder(stateDir); err != nil {
		return AwaitRequest{}, err
	}
	r := AwaitRequest{Version: ThreadRequestVersion, Loop: loop, RequestedAt: now.UTC(), Note: note, Via: via, Binding: b}
	return r, writeAwait(stateDir, threadAwaitRequest{Version: r.Version, Loop: r.Loop, RequestedAt: r.RequestedAt, Via: r.Via, Binding: r.Binding, Note: r.Note})
}

func writeAwait(stateDir string, r any) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	err = writeExclusive(RequestsDir(stateDir), AwaitRequestName, append(b, '\n'), nil)
	if errors.Is(err, fs.ErrExist) {
		return ErrAwaitPending
	}
	return err
}

func PendingAwait(stateDir, loop string) (req *AwaitRequest, bad string) {
	raw, version, bad := readRequestFile(stateDir, AwaitRequestName, maxAwaitRequestBytes)
	if raw == nil {
		return nil, bad
	}
	if version == ThreadRequestVersion {
		r, bad := decodeFixedRequest[threadAwaitRequest](raw)
		if r == nil {
			return nil, bad
		}
		if r.Loop != loop || !KnownThreadVia(r.Via) || !r.Binding.valid() || !validAwaitNote(r.Note) {
			return nil, unusableRequest
		}
		return &AwaitRequest{Version: r.Version, Loop: r.Loop, RequestedAt: r.RequestedAt, Note: r.Note, Via: r.Via, Binding: r.Binding}, ""
	}
	r, bad := decodeFixedRequest[AwaitRequest](raw)
	if r == nil {
		return nil, bad
	}
	if r.Version != RequestVersion || r.Loop != loop || !validAwaitNote(r.Note) {
		return nil, unusableRequest
	}
	return r, ""
}

const unusableRequest = "it is not a request for this loop that this build can read"

func readRequestFile(stateDir, name string, limit int64) (raw []byte, version int, bad string) {
	if !requestFolderPresent(stateDir) {
		return nil, 0, ""
	}
	raw, _, err := textfile.ReadRegularNoFollow(filepath.Join(RequestsDir(stateDir), name), limit)
	if errors.Is(err, textfile.ErrNotExist) {
		return nil, 0, ""
	}
	if err != nil {
		return nil, 0, "it is unreadable, not a regular file, or too large"
	}
	var head struct {
		Version int `json:"version"`
	}
	if !utf8.Valid(raw) || json.Unmarshal(raw, &head) != nil {
		return nil, 0, unusableRequest
	}
	return raw, head.Version, ""
}

func decodeFixedRequest[T any](raw []byte) (*T, string) {
	var r T
	if json.Unmarshal(raw, &r) != nil || !control.ExactJSONShape(json.NewDecoder(bytes.NewReader(raw)), reflect.TypeOf(r)) {
		return nil, unusableRequest
	}
	return &r, ""
}

func RemoveAwait(stateDir string) error {
	return removeRequest(stateDir, AwaitRequestName)
}
