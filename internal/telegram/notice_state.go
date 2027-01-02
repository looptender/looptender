package telegram

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	NoticeFaultsFile = "notice-faults.json"

	noticeFaultsLock     = "telegram-notice-faults"
	noticeFaultsVersion  = 1
	noticeFaultRefresh   = 5 * time.Minute
	noticeFaultLockTries = 50
	noticeFaultLockWait  = 20 * time.Millisecond
	maxNoticeFaultBytes  = 16 * 1024
)

const (
	NoticesNotSetUp          = "not_set_up"
	NoticesReady             = "ready"
	NoticesPairingMissing    = "pairing_missing"
	NoticesPairingUnreadable = "pairing_unreadable"
	NoticesTokenMissing      = "token_missing"
	NoticesTokenUnreadable   = "token_unreadable"
	NoticesTokenNotPrivate   = "token_not_private"
	NoticesTokenMalformed    = "token_malformed"
	NoticesTokenRefused      = "token_refused"
	NoticesChatRefused       = "chat_refused"
	NoticesUnreachable       = "unreachable"
	NoticesUnknown           = "unknown"
)

type NoticeFault struct {
	Since      time.Time `json:"since"`
	At         time.Time `json:"at"`
	HTTPStatus int       `json:"httpStatus,omitempty"`
	ErrorCode  int       `json:"errorCode,omitempty"`
}

type noticeSource struct {
	Token *NoticeFault `json:"token,omitempty"`
	Chat  *NoticeFault `json:"chat,omitempty"`
	Reach *NoticeFault `json:"reach,omitempty"`
}

func (s noticeSource) empty() bool { return s.Token == nil && s.Chat == nil && s.Reach == nil }

type noticeFaults struct {
	SchemaVersion int          `json:"schemaVersion"`
	Saved         noticeSource `json:"saved,omitzero"`
	Environment   noticeSource `json:"environment,omitzero"`
}

type NoticeState struct {
	State       string    `json:"state"`
	Environment bool      `json:"tokenFromEnvironment,omitempty"`
	Since       time.Time `json:"since,omitzero"`
	At          time.Time `json:"at,omitzero"`
	HTTPStatus  int       `json:"httpStatus,omitempty"`
	ErrorCode   int       `json:"errorCode,omitempty"`
}

func (s NoticeState) Broken() bool {
	switch s.State {
	case NoticesNotSetUp, NoticesReady, NoticesUnreachable, NoticesUnknown:
		return false
	}
	return true
}

func (s NoticeState) CannotSend() bool {
	return s.Broken() && s.State != NoticesTokenRefused && s.State != NoticesChatRefused
}

func (s NoticeState) Problem() bool {
	return s.State != NoticesNotSetUp && s.State != NoticesReady
}

func TokenFileProblem(dir string) string {
	_, err := LoadTokenFile(dir)
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrTokenPermissions):
		return NoticesTokenNotPrivate
	case errors.Is(err, ErrInvalidConfig):
		return NoticesTokenMalformed
	}
	if _, err := snapshot.LstatRecord(filepath.Join(dir, TokenFile)); errors.Is(err, os.ErrNotExist) {
		return NoticesTokenMissing
	}
	return NoticesTokenUnreadable
}

func InspectNotices(dir string) NoticeState {
	_, paired, err := LoadPairing(dir)
	problem := TokenFileProblem(dir)
	switch {
	case err != nil:
		return NoticeState{State: NoticesPairingUnreadable}
	case !paired && problem == NoticesTokenMissing:
		return NoticeState{State: NoticesNotSetUp}
	case !paired:
		return NoticeState{State: NoticesPairingMissing}
	}
	if TokenFromEnvironment() {
		if _, err := LoadToken(dir); err != nil {
			return NoticeState{State: NoticesTokenMalformed, Environment: true}
		}
	} else if problem != "" {
		return NoticeState{State: problem}
	}
	f, err := loadNoticeFaults(dir)
	if err != nil {
		return NoticeState{State: NoticesUnknown}
	}
	if info, err := snapshot.LstatRecord(filepath.Join(dir, TokenFile)); err == nil {
		f.Saved.dropBefore(info.ModTime())
	}
	for _, c := range []struct {
		state string
		env   bool
		fault *NoticeFault
	}{
		{NoticesTokenRefused, false, f.Saved.Token}, {NoticesChatRefused, false, f.Saved.Chat},
		{NoticesTokenRefused, true, f.Environment.Token}, {NoticesChatRefused, true, f.Environment.Chat},
		{NoticesUnreachable, false, f.Saved.Reach}, {NoticesUnreachable, true, f.Environment.Reach},
	} {
		if c.fault != nil {
			return NoticeState{State: c.state, Environment: c.env, Since: c.fault.Since, At: c.fault.At, HTTPStatus: c.fault.HTTPStatus, ErrorCode: c.fault.ErrorCode}
		}
	}
	return NoticeState{State: NoticesReady}
}

func (s *noticeSource) dropBefore(t time.Time) {
	for _, f := range []**NoticeFault{&s.Token, &s.Chat, &s.Reach} {
		if *f != nil && (*f).At.Before(t) {
			*f = nil
		}
	}
}

func loadNoticeFaults(dir string) (noticeFaults, error) {
	empty := noticeFaults{SchemaVersion: noticeFaultsVersion}
	path := filepath.Join(dir, NoticeFaultsFile)
	info, err := snapshot.LstatRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	unreadable := errors.New("telegram: the record of refused notices could not be read")
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxNoticeFaultBytes {
		return empty, unreadable
	}
	b, err := snapshot.ReadRecord(path)
	if err != nil {
		return empty, unreadable
	}
	var f noticeFaults
	dec := json.NewDecoder(bytes.NewReader(b))
	if dec.Decode(&f) != nil || dec.Decode(new(any)) != io.EOF || f.SchemaVersion != noticeFaultsVersion {
		return empty, unreadable
	}
	return f, nil
}

func changeNoticeFaults(dir string, change func(*noticeFaults) bool) error {
	if info, err := os.Stat(dir); err != nil || !info.IsDir() {
		return err
	}
	f, err := loadNoticeFaults(dir)
	if err == nil && !change(&f) {
		return nil
	}
	l, err := lock.AcquireNamed(dir, noticeFaultsLock)
	for try := 1; errors.Is(err, lock.ErrHeld) && try < noticeFaultLockTries; try++ {
		time.Sleep(noticeFaultLockWait)
		l, err = lock.AcquireNamed(dir, noticeFaultsLock)
	}
	if err != nil {
		return err
	}
	defer l.Release()
	f, err = loadNoticeFaults(dir)
	if !change(&f) && err == nil {
		return nil
	}
	path := filepath.Join(dir, NoticeFaultsFile)
	if f.Saved.empty() && f.Environment.empty() {
		if err := snapshot.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return nil
	}
	b, err := json.Marshal(f)
	if err != nil {
		return err
	}
	return snapshot.WriteFileAtomic(path, append(b, '\n'), 0o600, true)
}

func ClearNoticeFaults(dir string) error {
	return changeNoticeFaults(dir, func(f *noticeFaults) bool {
		was := *f
		f.Saved, f.Environment = noticeSource{}, noticeSource{}
		return !was.Saved.empty() || !was.Environment.empty()
	})
}

func ClearEnvironmentNoticeFaults(dir string) error {
	return changeNoticeFaults(dir, func(f *noticeFaults) bool {
		had := !f.Environment.empty()
		f.Environment = noticeSource{}
		return had
	})
}

type verdict int

const (
	verdictNone verdict = iota
	verdictClear
	verdictFault
)

type noticeVerdict struct {
	token, chat, reach verdict
	status, code       int
}

func judgeNotice(method string, topic, pairedChat bool, err error) noticeVerdict {
	send := method == "sendMessage" && pairedChat
	if err == nil {
		v := noticeVerdict{token: verdictClear, reach: verdictClear}
		if send {
			v.chat = verdictClear
		}
		return v
	}
	if errors.Is(err, ErrInvalidConfig) || errors.Is(err, context.Canceled) {
		return noticeVerdict{}
	}
	var api *APIError
	if !errors.As(err, &api) {
		return noticeVerdict{reach: verdictFault}
	}
	v := noticeVerdict{token: verdictClear, reach: verdictClear, status: api.HTTPStatus, code: api.ErrorCode}
	switch {
	case api.ErrorCode < 400 || api.ErrorCode >= 500:
		v.token, v.reach = verdictNone, verdictFault
	case api.ErrorCode == http.StatusUnauthorized || api.ErrorCode == http.StatusNotFound:
		v.token = verdictFault
	case send && (api.ErrorCode == http.StatusForbidden || (api.ErrorCode == http.StatusBadRequest && !topic)):
		v.chat = verdictFault
	}
	return v
}

func (s *noticeSource) apply(v noticeVerdict, now time.Time) bool {
	changed := false
	for _, c := range []struct {
		fault   **NoticeFault
		verdict verdict
	}{{&s.Token, v.token}, {&s.Chat, v.chat}, {&s.Reach, v.reach}} {
		old := *c.fault
		switch {
		case c.verdict == verdictClear && old != nil:
			*c.fault, changed = nil, true
		case c.verdict == verdictFault:
			next := &NoticeFault{Since: now, At: now, HTTPStatus: v.status, ErrorCode: v.code}
			if old != nil && !old.Since.After(now) {
				next.Since = old.Since
			}
			if old == nil || old.HTTPStatus != v.status || old.ErrorCode != v.code || now.Sub(old.At) >= noticeFaultRefresh || now.Before(old.At) {
				*c.fault, changed = next, true
			}
		}
	}
	return changed
}

func NewNoticeClient(dir string, pairedChat int64, cfg ClientConfig) (*Client, error) {
	c, err := NewClient(cfg)
	if err != nil {
		return nil, err
	}
	if dir == "" {
		return c, nil
	}
	saved, savedErr := LoadTokenFile(dir)
	fromFile := savedErr == nil && saved == cfg.Token
	c.observe = func(method string, payload any, err error) {
		if fromFile {
			if now, loadErr := LoadTokenFile(dir); loadErr != nil || now != cfg.Token {
				return
			}
		}
		req, _ := payload.(SendMessageRequest)
		v := judgeNotice(method, req.MessageThreadID > 0, req.ChatID == pairedChat && pairedChat != 0, err)
		at := time.Now().UTC()
		_ = changeNoticeFaults(dir, func(f *noticeFaults) bool {
			if !fromFile {
				return f.Environment.apply(v, at)
			}
			before := f.Saved
			if info, err := snapshot.LstatRecord(filepath.Join(dir, TokenFile)); err == nil {
				f.Saved.dropBefore(info.ModTime())
			}
			changed := f.Saved != before
			if v.reach == verdictClear && f.Environment.Reach != nil {
				f.Environment.Reach, changed = nil, true
			}
			return f.Saved.apply(v, at) || changed
		})
	}
	return c, nil
}
