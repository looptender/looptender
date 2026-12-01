package state

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/snapshot"
)

// RouteAccountFileName is the record of which account directory a loop's BB
// routes were observed to run under. It is a separate file, like
// usage-limit.json, so the state format does not rise and a build that
// predates it leaves it alone. Nothing decides on it: it is what status, the
// panel and the menu say. It holds no path: a directory is kept only as a
// digest keyed with the record's own random key.
const RouteAccountFileName = "route-account.json"

const maxRouteAccountBytes = 16 << 10

const routeAccountDefinition = "looptender route account directory v1"

// Sources of an observation.
const (
	// RouteAccountFromSupervisor: the environment a supervisor was started
	// with, from a BB thread of the provider. A process's environment is
	// fixed when it starts, so this is as old as the supervisor: weak.
	RouteAccountFromSupervisor = "supervisor_environment"
	// RouteAccountFromThread: a command run in a BB thread of the provider,
	// at one of its turns.
	RouteAccountFromThread = "thread_command"
)

// RouteAccountObservation is what was seen for one provider, in a thread of
// that provider.
type RouteAccountObservation struct {
	Provider string `json:"provider"`
	// Selection is explicit_directory: the provider's directory variable
	// was set. An unset variable is not recorded: it does not show which
	// login BB uses.
	Selection string `json:"selection"`
	// DirectoryDigest is RouteDirectoryDigest of the directory.
	DirectoryDigest string `json:"directoryDigest"`
	// ObservedAt is when the environment was captured: the start of the
	// supervisor, or the moment of the command. It is never moved forward
	// by a later check of the same process.
	ObservedAt time.Time `json:"observedAt"`
	Source     string    `json:"source"`
}

// RouteAccount is the record: at most one observation per provider.
type RouteAccount struct {
	SchemaVersion int `json:"schemaVersion"`
	// Key is the random key directories are digested with, in hexadecimal.
	// It means nothing outside this record.
	Key          string                    `json:"key"`
	Observations []RouteAccountObservation `json:"observations"`
}

// For returns the observation for provider, if there is one.
func (r *RouteAccount) For(provider string) (RouteAccountObservation, bool) {
	if r == nil {
		return RouteAccountObservation{}, false
	}
	for _, o := range r.Observations {
		if o.Provider == provider {
			return o, true
		}
	}
	return RouteAccountObservation{}, false
}

// RouteDirectoryDigest digests a directory under the record's key. The
// directory is cleaned and, when it can be, resolved through symbolic links,
// so two names for one directory digest alike. "" when the key or directory
// is unusable.
func RouteDirectoryDigest(key, provider, dir string) string {
	k, err := hex.DecodeString(key)
	if err != nil || len(k) < 16 || dir == "" || !filepath.IsAbs(dir) || len(dir) > 4096 {
		return ""
	}
	dir = filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	h := hmac.New(sha256.New, k)
	_, _ = h.Write([]byte(routeAccountDefinition + "\n" + provider + "\n" + dir))
	return hex.EncodeToString(h.Sum(nil)[:16])
}

func validRouteAccount(r *RouteAccount) bool {
	if r.SchemaVersion != 1 || len(r.Observations) > 8 {
		return false
	}
	if k, err := hex.DecodeString(r.Key); err != nil || len(k) < 16 || len(k) > 64 {
		return false
	}
	seen := map[string]bool{}
	for _, o := range r.Observations {
		digest, err := hex.DecodeString(o.DirectoryDigest)
		switch {
		case o.Provider == "" || len(o.Provider) > 64 || seen[o.Provider] || o.ObservedAt.IsZero():
			return false
		case o.Source != RouteAccountFromSupervisor && o.Source != RouteAccountFromThread:
			return false
		case o.Selection != "explicit_directory" || err != nil || len(digest) != 16:
			return false
		}
		seen[o.Provider] = true
	}
	return true
}

// LoadRouteAccount reads the record; nil, nil when there is none. A record
// that is not understood, is not a regular file, or that others may read
// is an error, never a guess.
func LoadRouteAccount(stateDir string) (*RouteAccount, error) {
	path := filepath.Join(stateDir, RouteAccountFileName)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0o077 != 0) {
		return nil, fmt.Errorf("%s: not a private regular file", RouteAccountFileName)
	}
	r, err := snapshot.OpenRecord(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	b, err := io.ReadAll(io.LimitReader(r, maxRouteAccountBytes+1))
	r.Close()
	if err != nil {
		return nil, err
	}
	var out RouteAccount
	if len(b) > maxRouteAccountBytes || json.Unmarshal(b, &out) != nil || !validRouteAccount(&out) {
		return nil, fmt.Errorf("%s: not understood", RouteAccountFileName)
	}
	return &out, nil
}

// routeAccountClockSlack is how far ahead of now a stored capture may be
// dated and still count as taken: the same minute a reader allows.
const routeAccountClockSlack = time.Minute

// NoteRouteAccount records that provider's directory variable named dir in
// an environment captured at capturedAt. It reports whether the file was
// written. The newest capture wins: an observation is never replaced by one
// captured earlier or at the same time, so a long-running supervisor, whose
// environment is as old as its start, writes once and never makes its
// observation look newer, and never overwrites one taken in a thread since.
// An unset variable (dir "") is refused: nothing is recorded for it. A
// record that cannot be read is replaced.
//
// now is the present, used to tell captures dated in the future (more than
// a minute ahead): an incoming future-dated capture is ignored, and a stored
// one is replaced by any valid capture.
func NoteRouteAccount(stateDir, provider, dir, source string, capturedAt, now time.Time) (bool, error) {
	if dir == "" {
		return false, fmt.Errorf("%s: no directory was named", RouteAccountFileName)
	}
	rec, err := LoadRouteAccount(stateDir)
	if err != nil || rec == nil {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return false, err
		}
		rec = &RouteAccount{SchemaVersion: 1, Key: hex.EncodeToString(key)}
	}
	o := RouteAccountObservation{Provider: provider, Selection: "explicit_directory", DirectoryDigest: RouteDirectoryDigest(rec.Key, provider, dir), ObservedAt: capturedAt.UTC(), Source: source}
	if o.DirectoryDigest == "" {
		return false, fmt.Errorf("%s: the directory is not an absolute path", RouteAccountFileName)
	}
	if o.ObservedAt.After(now.Add(routeAccountClockSlack)) {
		return false, nil
	}
	kept := []RouteAccountObservation{}
	for _, have := range rec.Observations {
		if have.Provider != provider {
			kept = append(kept, have)
			continue
		}
		// A stored capture dated after this one stands, unless it is dated
		// in the future of now: a clock that jumped forward and was put back
		// must not block every later capture until real time passes it.
		if !o.ObservedAt.After(have.ObservedAt) && !have.ObservedAt.After(now.Add(routeAccountClockSlack)) {
			return false, nil
		}
	}
	rec.Observations = append(kept, o)
	if !validRouteAccount(rec) {
		return false, fmt.Errorf("%s: not saved", RouteAccountFileName)
	}
	b, err := json.Marshal(rec)
	if err != nil {
		return false, err
	}
	tmp, err := os.CreateTemp(stateDir, "."+RouteAccountFileName+"-*")
	if err != nil {
		return false, err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := snapshot.Write(tmp, append(b, '\n')); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return false, err
	}
	if err := tmp.Close(); err != nil {
		return false, err
	}
	return true, snapshot.Replace(name, filepath.Join(stateDir, RouteAccountFileName))
}
