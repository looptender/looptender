package session

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
	"github.com/looptender/looptender/internal/userdir"
)

const DirEnv = envvar.Prefix + string(envvar.SessionDir)

func StateHome() (string, error) { return userdir.StateHome() }

type UndeterminedError struct{ Reason string }

func (e *UndeterminedError) Error() string { return e.Reason }

func (e *UndeterminedError) Fix() string {
	return "set HOME, or " + DirEnv + " to a private directory"
}

type UnsafeError struct {
	Path    string
	Problem string
	fix     string
}

func (e *UnsafeError) Error() string { return e.Path + " " + e.Problem }

func (e *UnsafeError) Fix() string {
	if e.fix != "" {
		return e.fix
	}
	return "remove " + e.Path + " if it is not keepgoing's, or set " + DirEnv + " to a private directory of your own"
}

func Dir(repair ...bool) (dir string, tightened bool, err error) {
	if dir, err = dirPath(); err != nil {
		return "", false, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		if info, lerr := os.Lstat(dir); lerr == nil && !info.IsDir() {
			return "", false, &UnsafeError{Path: dir, Problem: "is not a directory"}
		}
		return "", false, &UnsafeError{Path: dir, Problem: "cannot be created"}
	}
	info, err := os.Lstat(dir)
	switch {
	case err != nil:
		return "", false, &UnsafeError{Path: dir, Problem: "cannot be read"}
	case info.Mode()&os.ModeSymlink != 0:
		return "", false, &UnsafeError{Path: dir, Problem: "is a symbolic link"}
	case !info.IsDir():
		return "", false, &UnsafeError{Path: dir, Problem: "is not a directory"}
	case !ownedByMe(info):
		return "", false, &UnsafeError{Path: dir, Problem: "belongs to another user"}
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o700 {
		if len(repair) == 0 || !repair[0] {
			return dir, false, nil
		}
		if err := os.Chmod(dir, 0o700); err != nil {
			return "", false, &UnsafeError{Path: dir, Problem: "is not private and cannot be made private"}
		}
		return dir, true, nil
	}
	return dir, false, nil
}

func dirPath() (string, error) {
	dir, _, err := envvar.SessionDir.Path()
	if err != nil {
		v := envvar.SessionDir
		return "", &UnsafeError{Path: "the session claim directory", Problem: "is named twice: " + v.Name() + " and " + v.Legacy() + " are set to different directories",
			fix: "unset one of them, or set both to the same directory"}
	}
	if dir == "" {
		dir, err = userdir.State("sessions")
		if err != nil {
			return "", &UndeterminedError{Reason: "no user state directory: HOME and XDG_STATE_HOME are not set"}
		}
	}
	if !filepath.IsAbs(dir) {
		return "", &UnsafeError{Path: dir, Problem: "is not an absolute path"}
	}
	return dir, nil
}

func Lookup() (dir string, exists bool, err error) {
	if dir, err = dirPath(); err != nil {
		return "", false, err
	}
	info, err := os.Lstat(dir)
	switch {
	case snapshot.Missing(dir, err):
		return dir, false, nil
	case err != nil:
		return "", false, &UnsafeError{Path: dir, Problem: "cannot be read"}
	case info.Mode()&os.ModeSymlink != 0:
		return "", false, &UnsafeError{Path: dir, Problem: "is a symbolic link"}
	case !info.IsDir():
		return "", false, &UnsafeError{Path: dir, Problem: "is not a directory"}
	case !ownedByMe(info):
		return "", false, &UnsafeError{Path: dir, Problem: "belongs to another user"}
	}
	return dir, true, nil
}

var HeadlessKinds = []string{"claude", "codex", "cursor", "custom", "antigravity", "acp"}

func Private(dir string) bool {
	info, err := os.Lstat(dir)
	return err == nil && (runtime.GOOS == "windows" || info.Mode().Perm() == 0o700)
}

type Identity struct {
	Kind string
	ID   string
}

func Of(a config.Agent) (Identity, bool) {
	switch a.Adapter {
	case "bb":
		if a.BB == nil || a.BB.Thread == "" {
			return Identity{}, false
		}
		return Identity{Kind: "bb", ID: a.BB.Thread}, true
	case "process":
		if a.Process == nil || len(a.Process.ResumeCommand) == 0 {
			return Identity{}, false
		}
		b, _ := json.Marshal(a.Process.ResumeCommand)
		return Identity{Kind: "process", ID: string(b)}, true
	}
	if dir := Workdir(a); dir != "" {
		return Identity{Kind: a.Adapter, ID: dir}, true
	}
	return Identity{}, false
}

func Observed(a config.Agent) (Identity, bool) {
	if a.Adapter != config.SessionpipeAdapter || a.Sessionpipe == nil || a.Sessionpipe.Session == "" {
		return Identity{}, false
	}
	return Identity{Kind: config.SessionpipeAdapter, ID: a.Sessionpipe.Session}, true
}

func Workdir(a config.Agent) string {
	var dir string
	switch {
	case a.Claude != nil:
		dir = a.Claude.Workdir
	case a.Codex != nil:
		dir = a.Codex.Workdir
	case a.Cursor != nil:
		dir = a.Cursor.Workdir
	case a.Custom != nil:
		dir = a.Custom.Workdir
	case a.Antigravity != nil:
		dir = a.Antigravity.Workdir
	case a.ACP != nil:
		dir = a.ACP.Workdir
	}
	return CleanPath(dir)
}

func CleanPath(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return ""
	}
	if real, err := filepath.EvalSymlinks(abs); err == nil {
		return canonical(real)
	}
	return filepath.Clean(abs)
}

func (i Identity) Key() string {
	sum := sha256.Sum256([]byte("keepgoing-session\x00" + i.Kind + "\x00" + i.ID))
	return hex.EncodeToString(sum[:16])
}

func (i Identity) Describe() string {
	switch i.Kind {
	case "bb":
		return "BB thread " + i.ID
	case "process":
		return "the process session this loop's resume command continues"
	case config.SessionpipeAdapter:
		return "the observed session " + i.ID
	}
	return i.Kind + " session in " + i.ID
}

type Holder struct {
	Loop  string    `json:"loop"`
	PID   int       `json:"pid"`
	Since time.Time `json:"since"`
	Until time.Time `json:"until"`
}

type ClaimedError struct {
	Session Identity
	Holder  *Holder
	Now     time.Time
}

func (e *ClaimedError) Is(target error) bool { return target == lock.ErrHeld }

func (e *ClaimedError) Stuck() bool {
	return e.Holder != nil && !e.Holder.Until.IsZero() && e.Now.After(e.Holder.Until)
}

func (e *ClaimedError) Error() string {
	what := e.Session.Describe()
	if e.Holder == nil {
		return what + " is being checked by another loop; skipping, nothing sent"
	}
	who := fmt.Sprintf("loop %s (pid %d)", e.Holder.Loop, e.Holder.PID)
	if e.Stuck() {
		return fmt.Sprintf("%s is still claimed by %s, which passed its own time limit at %s and is stuck; skipping, nothing sent. Find process %d and stop it; keepgoing does not break the claim", what, who, e.Holder.Until.Local().Format("15:04"), e.Holder.PID)
	}
	return fmt.Sprintf("%s is being checked by %s since %s; skipping, nothing sent", what, who, e.Holder.Since.Local().Format("15:04:05"))
}

type Claim struct {
	lk     *lock.Lock
	holder string
}

func Take(dir string, id Identity, me Holder) (*Claim, error) {
	key := id.Key()
	lockPath := filepath.Join(dir, key+".lock")
	if info, err := os.Lstat(lockPath); err == nil && (!info.Mode().IsRegular() || !ownedByMe(info)) {
		return nil, &UnsafeError{Path: lockPath, Problem: "is not a claim file of this user's"}
	}
	claimed := func(in string) *ClaimedError {
		e := &ClaimedError{Session: id, Now: time.Now()}
		var h Holder
		if readJSON(filepath.Join(in, key+".holder"), 4096, &h) == nil && h.PID > 0 {
			e.Holder = &h
		}
		return e
	}
	lk, err := lock.AcquireNamed(dir, key)
	if errors.Is(err, lock.ErrHeld) {
		return nil, claimed(dir)
	}
	if err != nil {
		return nil, &UnsafeError{Path: lockPath, Problem: "cannot be opened as a claim file"}
	}
	if other := Sibling(dir); other != "" {
		held, err := lock.Held(other, key)
		if held || err != nil {
			_ = lk.Release()
			if held {
				return nil, claimed(other)
			}
			return nil, &UnsafeError{Path: filepath.Join(other, key+".lock"), Problem: "cannot be checked for a claim"}
		}
	}
	c := &Claim{lk: lk, holder: filepath.Join(dir, key+".holder")}
	_ = writeJSON(dir, c.holder, me)
	return c, nil
}

func (c *Claim) Release() {
	if c == nil || c.lk == nil {
		return
	}
	_ = snapshot.Remove(c.holder)
	_ = c.lk.Release()
	c.lk = nil
}

type Supervisor struct {
	Loop     string    `json:"loop"`
	Config   string    `json:"config"`
	StateDir string    `json:"stateDir"`
	SeenAt   time.Time `json:"seenAt"`
}

const (
	maxSupervisors = 16
	maxRecordBytes = 64 << 10
)

func Note(dir string, id Identity, s Supervisor, wait time.Duration) error {
	s.Config, s.StateDir = CleanPath(s.Config), CleanPath(s.StateDir)
	if s.StateDir == "" || s.Config == "" {
		return errors.New("a supervisor needs its configuration and state paths")
	}
	key := id.Key()
	var lk *lock.Lock
	for deadline := time.Now().Add(wait); ; time.Sleep(20 * time.Millisecond) {
		var err error
		if lk, err = lock.AcquireNamed(dir, key+"-record"); err == nil {
			break
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			return err
		}
	}
	defer lk.Release()
	list := known(dir, id)
	out := []Supervisor{s}
	for _, e := range list {
		if e.StateDir != s.StateDir && CleanPath(e.StateDir) != s.StateDir {
			out = append(out, e)
		}
	}
	sort.SliceStable(out[1:], func(i, j int) bool { return out[1+i].SeenAt.After(out[1+j].SeenAt) })
	if len(out) > maxSupervisors {
		out = out[:maxSupervisors]
	}
	return writeJSON(dir, filepath.Join(dir, key+".json"), record{SchemaVersion: 1, Kind: id.Kind, ID: id.ID, Supervisors: out})
}

type record struct {
	SchemaVersion int          `json:"schemaVersion"`
	Kind          string       `json:"kind"`
	ID            string       `json:"id"`
	Supervisors   []Supervisor `json:"supervisors"`
}

func Sibling(dir string) string {
	base, err := userdir.StateHome()
	if err != nil || base == "" || dir == "" {
		return ""
	}
	for _, names := range [][2]string{{userdir.Name, userdir.LegacyName}, {userdir.LegacyName, userdir.Name}} {
		mine := filepath.Join(base, names[0], "sessions")
		if filepath.Clean(dir) != mine && CleanPath(dir) != CleanPath(mine) {
			continue
		}
		other := filepath.Join(base, names[1], "sessions")
		theirs, err := os.Stat(other)
		if err != nil || !theirs.IsDir() {
			return ""
		}
		if ours, err := os.Stat(mine); err == nil && os.SameFile(ours, theirs) {
			return ""
		}
		return other
	}
	return ""
}

func resolvedKey(dir string) string {
	if key := CleanPath(dir); key != "" {
		return key
	}
	return dir
}

func both(dir string) []string {
	if other := Sibling(dir); other != "" {
		return []string{dir, other}
	}
	return []string{dir}
}

func Known(dir string, id Identity) []Supervisor {
	var out []Supervisor
	seen := map[string]bool{}
	for _, d := range both(dir) {
		for _, s := range known(d, id) {
			if key := resolvedKey(s.StateDir); !seen[key] && len(out) < maxSupervisors {
				seen[key] = true
				out = append(out, s)
			}
		}
	}
	return out
}

func known(dir string, id Identity) []Supervisor {
	var r record
	if readJSON(filepath.Join(dir, id.Key()+".json"), maxRecordBytes, &r) != nil || r.SchemaVersion != 1 || r.Kind != id.Kind || r.ID != id.ID {
		return nil
	}
	if len(r.Supervisors) > maxSupervisors {
		r.Supervisors = r.Supervisors[:maxSupervisors]
	}
	return r.Supervisors
}

func Recorded(dir string, id Identity) ([]Supervisor, error) {
	var out []Supervisor
	seen := map[string]bool{}
	for _, d := range both(dir) {
		list, err := recorded(d, id)
		if err != nil {
			return nil, err
		}
		for _, s := range list {
			if key := resolvedKey(s.StateDir); !seen[key] {
				seen[key] = true
				out = append(out, s)
			}
		}
	}
	return out, nil
}

func recorded(dir string, id Identity) ([]Supervisor, error) {
	path := filepath.Join(dir, id.Key()+".json")
	if _, err := snapshot.LstatRecord(path); snapshot.Missing(path, err) {
		return nil, nil
	} else if err != nil {
		return nil, fmt.Errorf("the session record of %s cannot be read", id.Describe())
	}
	var r record
	if err := readJSON(path, maxRecordBytes, &r); err != nil {
		return nil, fmt.Errorf("the session record of %s cannot be read", id.Describe())
	}
	if r.SchemaVersion != 1 || r.Kind != id.Kind || r.ID != id.ID || len(r.Supervisors) > maxSupervisors {
		return nil, fmt.Errorf("the session record of %s is not one this build reads", id.Describe())
	}
	return r.Supervisors, nil
}

func All(dir string, limit int) []Supervisor {
	seen := map[string]bool{}
	var out []Supervisor
	for _, d := range both(dir) {
		out = all(d, limit, seen, out)
	}
	return out
}

func all(dir string, limit int, seen map[string]bool, out []Supervisor) []Supervisor {
	for _, r := range records(dir) {
		for _, s := range r.Supervisors {
			if key := resolvedKey(s.StateDir); !seen[key] && len(out) < limit {
				seen[key] = true
				out = append(out, s)
			}
		}
	}
	return out
}

func records(dir string) []record {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []record
	for _, e := range entries {
		name := e.Name()
		if !strings.HasSuffix(name, ".json") || len(name) != 32+len(".json") {
			continue
		}
		var r record
		if readJSON(filepath.Join(dir, name), maxRecordBytes, &r) != nil || r.SchemaVersion != 1 || (Identity{Kind: r.Kind, ID: r.ID}).Key()+".json" != name {
			continue
		}
		out = append(out, r)
	}
	return out
}

func LastSupervised(dir, stateDir string) (id Identity, at time.Time, ok bool) {
	want := resolvedKey(stateDir)
	for _, d := range both(dir) {
		for _, r := range records(d) {
			here := Identity{Kind: r.Kind, ID: r.ID}
			for _, s := range r.Supervisors {
				if s.SeenAt.IsZero() || s.SeenAt.Before(at) || resolvedKey(s.StateDir) != want {
					continue
				}
				ok = s.SeenAt.After(at) || (ok && here == id)
				id, at = here, s.SeenAt
			}
		}
	}
	return id, at, ok
}

func readJSON(path string, limit int64, v any) error {
	info, err := snapshot.LstatRecord(path)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("not a readable record")
	}
	f, err := snapshot.OpenRecord(path)
	if err != nil {
		return err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return errors.New("not a readable record")
	}
	return json.Unmarshal(b, v)
}

func writeJSON(dir, path string, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".session-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(append(b, '\n')); err == nil {
		err = f.Chmod(0o600)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return snapshot.Replace(f.Name(), path)
}

func Peek(dir string, id Identity) *Holder {
	for _, d := range both(dir) {
		if h := peek(d, id); h != nil {
			return h
		}
	}
	return nil
}

func peek(dir string, id Identity) *Holder {
	var h Holder
	if readJSON(filepath.Join(dir, id.Key()+".holder"), 4096, &h) != nil || h.PID <= 0 || !alive(h.PID) {
		return nil
	}
	if !heldByOther(filepath.Join(dir, id.Key()+".lock")) {
		return nil
	}
	return &h
}
