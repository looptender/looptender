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
	// RouteAccountFromSupervisor: the environment of a supervisor that was
	// started from a BB thread, which BB gave the thread's own agent.
	RouteAccountFromSupervisor = "supervisor_environment"
	// RouteAccountFromThread: a command a person or agent ran in a BB thread.
	RouteAccountFromThread = "thread_command"
	// RouteAccountFromPlugin: the BB plugin passed the directory it runs with.
	RouteAccountFromPlugin = "plugin"
)

// RouteAccountObservation is what was seen for one provider.
type RouteAccountObservation struct {
	Provider string `json:"provider"`
	// Selection is explicit_directory (the provider's directory variable was
	// set) or inherited (it was not: the provider's default login).
	Selection string `json:"selection"`
	// DirectoryDigest is RouteDirectoryDigest of the directory; empty for
	// inherited.
	DirectoryDigest string    `json:"directoryDigest,omitempty"`
	ObservedAt      time.Time `json:"observedAt"`
	Source          string    `json:"source"`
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
		case o.Source != RouteAccountFromSupervisor && o.Source != RouteAccountFromThread && o.Source != RouteAccountFromPlugin:
			return false
		case o.Selection == "inherited" && o.DirectoryDigest != "":
			return false
		case o.Selection == "explicit_directory" && (err != nil || len(digest) != 16):
			return false
		case o.Selection != "inherited" && o.Selection != "explicit_directory":
			return false
		}
		seen[o.Provider] = true
	}
	return true
}

// LoadRouteAccount reads the record; nil, nil when there is none. A record
// that is not understood is an error, never a guess.
func LoadRouteAccount(stateDir string) (*RouteAccount, error) {
	r, err := snapshot.OpenRecord(filepath.Join(stateDir, RouteAccountFileName))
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

// routeAccountRefresh is how long an unchanged observation stands before it
// is written again with a new time: a check every few minutes does not
// rewrite the file each time.
const routeAccountRefresh = 10 * time.Minute

// NoteRouteAccount records that provider's directory was observed at now:
// dir is the provider's directory variable as seen, "" when it was unset
// (the inherited login). It reports whether the file was written. An
// unchanged observation newer than ten minutes is left as it is. A record
// that cannot be read is replaced.
func NoteRouteAccount(stateDir, provider, dir, source string, now time.Time) (bool, error) {
	rec, err := LoadRouteAccount(stateDir)
	if err != nil || rec == nil {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return false, err
		}
		rec = &RouteAccount{SchemaVersion: 1, Key: hex.EncodeToString(key)}
	}
	o := RouteAccountObservation{Provider: provider, Selection: "inherited", ObservedAt: now.UTC(), Source: source}
	if dir != "" {
		o.Selection, o.DirectoryDigest = "explicit_directory", RouteDirectoryDigest(rec.Key, provider, dir)
		if o.DirectoryDigest == "" {
			return false, fmt.Errorf("%s: the directory is not an absolute path", RouteAccountFileName)
		}
	}
	kept := []RouteAccountObservation{}
	for _, have := range rec.Observations {
		if have.Provider != provider {
			kept = append(kept, have)
			continue
		}
		if have.Selection == o.Selection && have.DirectoryDigest == o.DirectoryDigest && have.Source == o.Source &&
			!now.Before(have.ObservedAt) && now.Sub(have.ObservedAt) < routeAccountRefresh {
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
