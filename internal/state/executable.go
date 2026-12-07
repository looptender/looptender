package state

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

const CheckExecutableName = "check-executable.json"

const maxCheckExecutable = 8 << 10

var ErrCheckExecutable = errors.New("check executable record unavailable")

type FileIdentity struct {
	Dev   uint64 `json:"dev"`
	Ino   uint64 `json:"ino"`
	Size  int64  `json:"size"`
	ModNs int64  `json:"modNs"`
	Nlink uint64 `json:"nlink"`
}

func IdentityOf(info os.FileInfo) (FileIdentity, bool) {
	dev, ino, nlink, ok := fileIDs(info)
	if !ok {
		return FileIdentity{}, false
	}
	return FileIdentity{Dev: dev, Ino: ino, Size: info.Size(), ModNs: info.ModTime().UnixNano(), Nlink: nlink}, true
}

type CheckExecutable struct {
	Version  int          `json:"version"`
	Path     string       `json:"path"`
	Label    string       `json:"label"`
	At       time.Time    `json:"at"`
	Identity FileIdentity `json:"identity"`
}

func CleanPath(p string) bool {
	return filepath.IsAbs(p) && filepath.Clean(p) == p && len(p) <= 4096 && !strings.ContainsFunc(p, func(r rune) bool { return r < 0x20 || r == 0x7f })
}

func SaveCheckExecutable(dir, path, label string, at time.Time, expected ...FileIdentity) error {
	if !CleanPath(path) || len(label) > 256 {
		return ErrCheckExecutable
	}
	info, err := os.Lstat(path)
	if err != nil {
		return ErrCheckExecutable
	}
	id, ok := IdentityOf(info)
	if !ok || (len(expected) > 0 && id != expected[0]) {
		return ErrCheckExecutable
	}
	if cur, err := LoadCheckExecutable(dir); err == nil && cur != nil && cur.Path == path && cur.Label == label && cur.Identity == id {
		return nil
	}
	b, err := json.Marshal(CheckExecutable{Version: 1, Path: path, Label: label, At: at.UTC(), Identity: id})
	if err != nil {
		return ErrCheckExecutable
	}
	return saveAllowance(dir, CheckExecutableName, b)
}

func LoadCheckExecutable(dir string) (*CheckExecutable, error) {
	path := filepath.Join(dir, CheckExecutableName)
	if info, err := snapshot.LstatRecord(path); errors.Is(err, os.ErrNotExist) {
		return nil, nil
	} else if err != nil || !info.Mode().IsRegular() || info.Size() > maxCheckExecutable {
		return nil, ErrCheckExecutable
	}
	b, err := snapshot.ReadRecord(path)
	if err != nil || len(b) > maxCheckExecutable {
		return nil, ErrCheckExecutable
	}
	var r CheckExecutable
	if StrictKeys(b, "version", "path", "label", "at", "identity") != nil || StrictDecode(b, &r) != nil ||
		StrictIdentity(b) != nil || r.Version != 1 || !CleanPath(r.Path) || r.At.IsZero() || r.Identity.Ino == 0 ||
		strings.ContainsFunc(r.Label, func(r rune) bool { return r < 0x20 || r == 0x7f }) {
		return nil, ErrCheckExecutable
	}
	return &r, nil
}

func StrictKeys(b []byte, keys ...string) error {
	allowed := map[string]bool{}
	for _, k := range keys {
		allowed[k] = true
	}
	d := json.NewDecoder(bytes.NewReader(b))
	if t, err := d.Token(); err != nil || t != json.Delim('{') {
		return errors.New("not an object")
	}
	seen := map[string]bool{}
	for d.More() {
		t, err := d.Token()
		k, ok := t.(string)
		if err != nil || !ok || !allowed[k] || seen[strings.ToLower(k)] {
			return fmt.Errorf("key %q", k)
		}
		seen[strings.ToLower(k)] = true
		var v json.RawMessage
		if err := d.Decode(&v); err != nil {
			return err
		}
		if bytes.HasPrefix(bytes.TrimSpace(v), []byte("{")) {
			if err := StrictNested(v); err != nil {
				return err
			}
		}
	}
	if t, err := d.Token(); err != nil || t != json.Delim('}') {
		return errors.New("not one object")
	}
	if _, err := d.Token(); err != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func StrictNested(b []byte) error {
	var m map[string]json.RawMessage
	if json.Unmarshal(b, &m) != nil {
		return errors.New("not an object")
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	return StrictKeys(b, keys...)
}

func StrictDecode(b []byte, v any) error {
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(v); err != nil {
		return err
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("trailing data")
	}
	return nil
}

func StrictIdentity(b []byte) error {
	var fields map[string]json.RawMessage
	if json.Unmarshal(b, &fields) != nil {
		return ErrCheckExecutable
	}
	return StrictKeys(fields["identity"], "dev", "ino", "size", "modNs", "nlink")
}
