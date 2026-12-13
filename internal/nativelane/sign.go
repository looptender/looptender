package nativelane

import (
	"bytes"
	"context"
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

	"github.com/looptender/looptender/internal/recordsign"
	"github.com/looptender/looptender/internal/textfile"
)

const (
	BundleName     = "record.bundle.json"
	SigningName    = "record-signing.json"
	signFailedName = "signature.failed"
	signingFormat  = 1
	maxBundleBytes = 64 << 10
)

const (
	SignNoKey          = recordsign.ReasonNoKey
	SignKeyUnavailable = recordsign.ReasonKeyUnread
	SignKeyMismatch    = recordsign.ReasonKeyDiffers
	SignBuildCommit    = "build_commit_not_40_hex"
	SignFailed         = "sign_failed"
	SignWriteFailed    = "bundle_write_failed"
	SignNotMatching    = "bundle_does_not_match_record"
	SignNoteUnknown    = "failure_noted"
)

var SignReasonText = map[string]string{
	SignNoKey:             "this device has no signing key",
	SignKeyUnavailable:    "the signing key could not be read",
	SignKeyMismatch:       "the stored key does not match this device's public key",
	ReasonBuildNotStamped: "this build has no commit stamped in it",
	ReasonBuildModified:   "this build has local changes",
	SignBuildCommit:       "this build's commit is not a 40-digit Git commit",
	SignFailed:            "the statement could not be signed",
	SignWriteFailed:       "the signed bundle could not be written",
	SignNotMatching:       "the bundle on disk does not match the record beside it",
	SignNoteUnknown:       "a failure note is present that this build does not recognise",
}

var hex40 = regexp.MustCompile(`^[0-9a-f]{40}$`)

var recordKey = func(ctx context.Context) (*recordsign.Key, error) {
	s, err := recordsign.DefaultStore()
	if err != nil {
		return nil, recordsign.ErrNoKey
	}
	k, _, err := s.Load(ctx)
	return k, err
}

var signRandom = func() io.Reader { return rand.Reader }

type Signing struct {
	Format    int       `json:"format"`
	Sign      bool      `json:"sign"`
	ChangedAt time.Time `json:"changedAt"`
}

func SigningPath(stateDir string) string { return filepath.Join(Dir(stateDir), SigningName) }

func SigningOn(stateDir string) bool {
	b, _, err := textfile.ReadRegularNoFollow(SigningPath(stateDir), 1<<10)
	if err != nil {
		return false
	}
	var s Signing
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	return dec.Decode(&s) == nil && s.Format == signingFormat && s.Sign
}

func SetSigning(stateDir string, on bool, now time.Time) error {
	dir := Dir(stateDir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(Signing{Format: signingFormat, Sign: on, ChangedAt: now.UTC().Truncate(time.Second)})
	if err != nil {
		return err
	}
	var suffix [8]byte
	if _, err := rand.Read(suffix[:]); err != nil {
		return err
	}
	tmp := filepath.Join(dir, "."+SigningName+".tmp-"+hex.EncodeToString(suffix[:]))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	if _, err := f.Write(append(b, '\n')); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if fi, err := os.Lstat(SigningPath(stateDir)); err == nil && !fi.Mode().IsRegular() {
		return errors.New("native lanes: the signing setting path is not a regular file")
	}
	return os.Rename(tmp, SigningPath(stateDir))
}

type signer struct {
	off    bool
	loaded bool
	key    *recordsign.Key
	reason string
}

func (s *signer) sign(ctx context.Context, stateDir, id string, publishable []byte, b Build) {
	reason := s.attempt(ctx, stateDir, id, publishable, b)
	if reason == "" || reason == SignNoKey {
		return
	}
	if dir, err := recordsDirFor(stateDir, id); err == nil {
		_ = createRecordFile(dir, signFailedName, []byte(reason+"\n"), 0o600)
	}
}

func (s *signer) attempt(ctx context.Context, stateDir, id string, publishable []byte, b Build) string {
	switch {
	case b.Commit == "" && b.Reason != "":
		return b.Reason
	case b.Commit == "":
		return ReasonBuildNotStamped
	case !hex40.MatchString(b.Commit):
		return SignBuildCommit
	}
	if !s.loaded {
		s.loaded = true
		k, err := recordKey(ctx)
		s.key, s.reason = k, recordsign.LoadReason(err)
		if k == nil && s.reason == "" {
			s.reason = SignKeyUnavailable
		}
	}
	if s.key == nil {
		return s.reason
	}
	bundle, err := recordsign.Sign(s.key, publishable, recordsign.Implementation{Version: b.Version, Commit: b.Commit}, signRandom())
	if err != nil {
		return SignFailed
	}
	dir, err := recordsDirFor(stateDir, id)
	if err == nil {
		err = createRecordFile(dir, BundleName, bundle, 0o400)
	}
	if err != nil {
		return SignWriteFailed
	}
	return ""
}

type SignState struct {
	Signed      bool   `json:"signed"`
	Reason      string `json:"reason,omitempty"`
	KeySha256   string `json:"keySha256,omitempty"`
	Fingerprint string `json:"key,omitempty"`
}

func ReadBundle(stateDir, id string) ([]byte, error) {
	b, _, err := textfile.ReadRegularNoFollow(filepath.Join(RecordsDir(stateDir, id), BundleName), maxBundleBytes)
	return b, err
}

func SignStatus(stateDir, id string) SignState {
	b, err := ReadBundle(stateDir, id)
	switch {
	case err == nil:
		rec, rerr := ReadRecord(stateDir, id, true)
		if rerr != nil {
			return SignState{Reason: SignNotMatching}
		}
		c, cerr := recordsign.Check(b, rec)
		if cerr != nil {
			return SignState{Reason: SignNotMatching}
		}
		return SignState{Signed: true, KeySha256: c.KeySha256, Fingerprint: c.KeySha256[:32]}
	case !errors.Is(err, textfile.ErrNotExist):
		return SignState{Reason: SignNotMatching}
	}
	note, _, err := textfile.ReadRegularNoFollow(filepath.Join(RecordsDir(stateDir, id), signFailedName), 64)
	if err == nil {
		if code := strings.TrimSpace(string(note)); SignReasonText[code] != "" {
			return SignState{Reason: code}
		}
		return SignState{Reason: SignNoteUnknown}
	}
	if !errors.Is(err, textfile.ErrNotExist) {
		return SignState{Reason: SignNoteUnknown}
	}
	return SignState{}
}

func DescribeSignState(s SignState) string {
	switch {
	case s.Signed:
		return "signature: key " + s.Fingerprint + " signed a statement naming this record's bytes"
	case s.Reason != "":
		return "signature: none (" + SignReasonText[s.Reason] + ")"
	}
	return "signature: none"
}
