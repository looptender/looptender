package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"

	"github.com/looptender/looptender/internal/snapshot"
)

const AgreementSentName = "agreement-sent.json"

const maxAgreementSentBytes = 1024

var agreementRevision = regexp.MustCompile(`^[0-9a-f]{16}$`)

type agreementSent struct {
	Version  int    `json:"version"`
	Revision string `json:"revision"`
}

var ErrAgreementSent = errors.New("the record of the working agreement last sent could not be used")

func LoadAgreementSent(dir string) string {
	path := filepath.Join(dir, AgreementSentName)
	info, err := snapshot.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxAgreementSentBytes {
		return ""
	}
	b, err := snapshot.ReadFile(path)
	if err != nil || len(b) > maxAgreementSentBytes {
		return ""
	}
	var r agreementSent
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || d.Decode(new(any)) != io.EOF || r.Version != 1 || !agreementRevision.MatchString(r.Revision) {
		return ""
	}
	return r.Revision
}

func SaveAgreementSent(dir, revision string) error {
	if LoadAgreementSent(dir) == revision {
		return nil
	}
	if revision == "" {
		if err := snapshot.Remove(filepath.Join(dir, AgreementSentName)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return ErrAgreementSent
		}
		return nil
	}
	if !agreementRevision.MatchString(revision) {
		return ErrAgreementSent
	}
	b, err := json.Marshal(agreementSent{Version: 1, Revision: revision})
	if err != nil {
		return ErrAgreementSent
	}
	return saveAllowance(dir, AgreementSentName, b)
}
