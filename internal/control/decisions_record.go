package control

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/snapshot"
)

const DecisionsRecordFileName = "decisions-record.json"

const decisionsRecordFileLimit = 8 << 10

const maxDecisionsRecordPath = 1024

type DecisionsRecordStamp struct {
	ModTime time.Time `json:"modTime"`
	Size    int64     `json:"size"`
}

type DecisionsRecord struct {
	Version  int                  `json:"version"`
	Path     string               `json:"path"`
	By       string               `json:"by"`
	NamedAt  time.Time            `json:"namedAt"`
	Baseline DecisionsRecordStamp `json:"baseline"`
}

var ErrDecisionsRecordUnreadable = errors.New("decisions-record.json could not be read")

func LoadDecisionsRecord(stateDir string) (*DecisionsRecord, error) {
	reader, err := snapshot.OpenRecord(filepath.Join(stateDir, DecisionsRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, ErrDecisionsRecordUnreadable
	}
	defer reader.Close()
	b, err := io.ReadAll(io.LimitReader(reader, decisionsRecordFileLimit+1))
	var r DecisionsRecord
	if err != nil || len(b) > decisionsRecordFileLimit || json.Unmarshal(b, &r) != nil || r.Version != 1 || !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() || r.Baseline.Size < 0 {
		return nil, ErrDecisionsRecordUnreadable
	}
	return &r, nil
}

func SaveDecisionsRecord(stateDir string, r DecisionsRecord) error {
	if !validDecisionsRecordPath(r.Path) || r.By == "" || r.NamedAt.IsZero() || r.Baseline.ModTime.IsZero() {
		return errors.New("invalid decisions record reference")
	}
	r.Version = 1
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(stateDir, 0o700); err != nil {
		return err
	}
	return writeAtomic(filepath.Join(stateDir, DecisionsRecordFileName), append(b, '\n'), 0o600)
}

func ClearDecisionsRecord(stateDir string) error {
	err := snapshot.Remove(filepath.Join(stateDir, DecisionsRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func validDecisionsRecordPath(p string) bool {
	if p == "" || len(p) > maxDecisionsRecordPath || !utf8.ValidString(p) || !filepath.IsAbs(p) || filepath.Clean(p) != p {
		return false
	}
	for _, r := range p {
		if !unicode.IsGraphic(r) {
			return false
		}
	}
	return true
}

func DecisionsRecordPathText(p string) string {
	if validDecisionsRecordPath(p) {
		return p
	}
	return strconvQuote(p)
}

const (
	DecisionsRecordPresent     = "present"
	DecisionsRecordMissing     = "missing"
	DecisionsRecordUnsupported = "unsupported"
	DecisionsRecordUnavailable = "unavailable"
)

type DecisionsRecordObservation struct {
	State  string
	Stamp  DecisionsRecordStamp
	Reason string
}

var (
	decisionsLstat   = os.Lstat
	decisionsResolve = filepath.EvalSymlinks
	decisionsStat    = os.Stat
	decisionsSame    = os.SameFile
)

func ObserveDecisionsRecord(path string) DecisionsRecordObservation {
	if !validDecisionsRecordPath(path) {
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "the reference is not an absolute, clean path of graphic characters"}
	}
	dir := filepath.Dir(path)
	if o, ok := resolvedFolder(dir); !ok {
		return o
	}
	info, err := decisionsLstat(path)
	if o, ok := resolvedFolder(dir); !ok {
		return o
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return DecisionsRecordObservation{State: DecisionsRecordMissing}
	case err != nil:
		return DecisionsRecordObservation{State: DecisionsRecordUnavailable, Reason: "the file could not be examined"}
	case info.Mode()&fs.ModeSymlink != 0:
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "it is a symbolic link"}
	case !info.Mode().IsRegular():
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "it is not a regular file"}
	}
	if reason := forbiddenFolder(dir); reason != "" {
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: reason}
	}
	return DecisionsRecordObservation{State: DecisionsRecordPresent, Stamp: DecisionsRecordStamp{ModTime: info.ModTime().UTC(), Size: info.Size()}}
}

func resolvedFolder(dir string) (DecisionsRecordObservation, bool) {
	resolved, err := decisionsResolve(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return DecisionsRecordObservation{State: DecisionsRecordMissing}, false
	case err != nil:
		return DecisionsRecordObservation{State: DecisionsRecordUnavailable, Reason: "its folder could not be examined"}, false
	case resolved != dir:
		return DecisionsRecordObservation{State: DecisionsRecordUnsupported, Reason: "a folder on its path is a symbolic link; name the resolved path"}, false
	}
	return DecisionsRecordObservation{}, true
}

func forbiddenFolder(dir string) string {
	for i := 0; i < 256; i++ {
		if _, err := decisionsLstat(filepath.Join(dir, ".git")); err == nil {
			return "it is inside a Git worktree, which could publish it"
		}
		for _, name := range []string{FileName, "state.json"} {
			if _, err := decisionsLstat(filepath.Join(dir, name)); err == nil {
				return "it is inside a loop's state directory"
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
	return "its path is too deep"
}

func DecisionsRecordUnder(path string, roots []string) bool {
	var ids []fs.FileInfo
	for _, root := range roots {
		if root == "" {
			continue
		}
		if r, err := decisionsResolve(root); err == nil {
			root = r
		}
		rel, err := filepath.Rel(filepath.Clean(root), path)
		if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel) {
			return true
		}
		if fi, err := decisionsStat(root); err == nil {
			ids = append(ids, fi)
		}
	}
	if len(ids) == 0 {
		return false
	}
	return decisionsSameUnder(path, ids)
}

func decisionsSameUnder(path string, roots []fs.FileInfo) bool {
	dir := filepath.Clean(path)
	for i := 0; i < 256; i++ {
		if fi, err := decisionsStat(dir); err == nil {
			for _, r := range roots {
				if decisionsSame(fi, r) {
					return true
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return false
		}
		dir = parent
	}
	return true
}

func DecisionsRecordFolderProblem(dir string) string {
	if o, ok := resolvedFolder(dir); !ok {
		if o.State == DecisionsRecordMissing {
			return "its folder does not exist; create the folder first"
		}
		return o.Reason
	}
	return forbiddenFolder(dir)
}

func (r DecisionsRecord) Unchanged(o DecisionsRecordObservation) bool {
	return o.State == DecisionsRecordPresent && o.Stamp.Size == r.Baseline.Size && o.Stamp.ModTime.Equal(r.Baseline.ModTime)
}

func strconvQuote(s string) string { return strconv.QuoteToGraphic(s) }
