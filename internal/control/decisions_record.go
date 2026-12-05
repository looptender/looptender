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

// DecisionsRecordFileName is a loop's reference to its decisions record:
// decisions-record.json in the loop's state directory. The record itself is
// a file the person owns, outside every repository, where the agent writes
// the person's standing decisions. looptender keeps only the reference and
// what lstat says about the file: it never opens, reads, copies or writes
// the record, and never puts its path in a report. Like
// successor-thread.json it is a file of its own, so a build from before it
// neither reads nor rewrites it, and no other record's format changes.
const DecisionsRecordFileName = "decisions-record.json"

const decisionsRecordFileLimit = 8 << 10

// maxDecisionsRecordPath bounds the referenced path. It goes into every full
// prompt_goal wake, so it is kept short.
const maxDecisionsRecordPath = 1024

// DecisionsRecordStamp is what lstat said about the record: never its content.
type DecisionsRecordStamp struct {
	ModTime time.Time `json:"modTime"`
	Size    int64     `json:"size"`
}

// DecisionsRecord is the reference. By is "person", "supervised session",
// "setup", or the BB thread that named it. Baseline is the record's stamp
// when it was named, so "unchanged since it was named" needs no content.
type DecisionsRecord struct {
	Version  int                  `json:"version"`
	Path     string               `json:"path"`
	By       string               `json:"by"`
	NamedAt  time.Time            `json:"namedAt"`
	Baseline DecisionsRecordStamp `json:"baseline"`
}

// ErrDecisionsRecordUnreadable is a reference that exists and cannot be read.
var ErrDecisionsRecordUnreadable = errors.New("decisions-record.json could not be read")

// LoadDecisionsRecord reads the reference: nil with no error when there is none.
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

// SaveDecisionsRecord replaces the reference.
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

// ClearDecisionsRecord removes the reference, never the record; none is not an error.
func ClearDecisionsRecord(stateDir string) error {
	err := os.Remove(filepath.Join(stateDir, DecisionsRecordFileName))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

// validDecisionsRecordPath is an absolute, clean path of at most
// maxDecisionsRecordPath bytes of valid UTF-8 with only graphic characters
// and spaces: no newline, escape, NUL, other control or format character,
// so the path cannot add lines or terminal sequences to a wake or a screen.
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

// DecisionsRecordPathText is the path as it may be printed: unchanged when
// it is valid, quoted with escapes otherwise. It is the second line of
// defence behind validDecisionsRecordPath.
func DecisionsRecordPathText(p string) string {
	if validDecisionsRecordPath(p) {
		return p
	}
	return strconvQuote(p)
}

// States of a decisions record, as an observation finds it.
const (
	DecisionsRecordPresent     = "present"
	DecisionsRecordMissing     = "missing"
	DecisionsRecordUnsupported = "unsupported"
	DecisionsRecordUnavailable = "unavailable"
)

// DecisionsRecordObservation is what one lstat of the record found. Reason
// explains unsupported and unavailable without naming the path.
type DecisionsRecordObservation struct {
	State  string
	Stamp  DecisionsRecordStamp
	Reason string
}

// Lstat and the worktree probe are the only file-system calls an observation
// makes. They are variables so a test can prove nothing else is called:
// there is deliberately no open.
var (
	decisionsLstat = os.Lstat
	// decisionsResolve resolves symbolic links in the record's folder
	// path. It reads link targets, never the record.
	decisionsResolve = filepath.EvalSymlinks
	// decisionsStat and decisionsSame compare folders by file identity
	// (device and inode, or the volume's file ID on Windows), so a path
	// spelled in another letter case, or reached through a symbolic link,
	// still matches the directory it names. Metadata only; nothing is opened.
	decisionsStat = os.Stat
	decisionsSame = os.SameFile
)

// ObserveDecisionsRecord lstats the record and its parent directories. It
// never opens the record, and never follows a symbolic link to it or to any
// folder on its path: the folder path is resolved before and after the
// lstat, and a path whose folders are, or become, symbolic links is
// unsupported. Each observation checks again; a swap between two
// observations is seen by the next one. Nothing here can bind what the
// agent opens later.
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

// resolvedFolder says whether dir resolves to itself: no folder on the path
// is a symbolic link. When not, the observation it returns says why.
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

// forbiddenFolder is why a record may not live in dir or below, or "": a
// Git worktree (a .git entry), or a loop's state directory (control.json
// or state.json). Only the entries' existence is checked.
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

// DecisionsRecordUnder says whether path lies in one of roots or below:
// a loop's state or configuration directory, or looptender's own. Roots
// are resolved when they exist; a root that cannot be resolved is compared
// as written. An existing root also matches by file identity: path or any
// existing folder above it that is the same directory as the root, so a
// case-insensitive volume's other spellings and symbolic links to the root
// are inside it too.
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

// decisionsSameUnder says whether path, or an existing folder above it, is
// the same file as one of roots. A path too deep to walk counts as inside.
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

// DecisionsRecordFolderProblem is why a record may not be created in dir,
// or "": dir must resolve to itself and lie outside any Git worktree and
// any loop's state directory.
func DecisionsRecordFolderProblem(dir string) string {
	if o, ok := resolvedFolder(dir); !ok {
		if o.State == DecisionsRecordMissing {
			return "its folder does not exist; create the folder first"
		}
		return o.Reason
	}
	return forbiddenFolder(dir)
}

// Unchanged says whether a present record still has the stamp it had when
// it was named: same modification time and size. A content change that
// keeps both is not detected; that is the limit of never reading it.
func (r DecisionsRecord) Unchanged(o DecisionsRecordObservation) bool {
	return o.State == DecisionsRecordPresent && o.Stamp.Size == r.Baseline.Size && o.Stamp.ModTime.Equal(r.Baseline.ModTime)
}

func strconvQuote(s string) string { return strconv.QuoteToGraphic(s) }
