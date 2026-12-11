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

const RouteAccountFileName = "route-account.json"

const maxRouteAccountBytes = 16 << 10

const routeAccountDefinition = "looptender route account directory v1"

const (
	RouteAccountExplicit  = "explicit_directory"
	RouteAccountInherited = "inherited"
)

const (
	RouteAccountFromSupervisor = "supervisor_environment"
	RouteAccountFromThread     = "thread_command"
)

type RouteAccountObservation struct {
	Provider        string    `json:"provider"`
	Selection       string    `json:"selection"`
	DirectoryDigest string    `json:"directoryDigest"`
	ObservedAt      time.Time `json:"observedAt"`
	Source          string    `json:"source"`
}

type RouteAccount struct {
	SchemaVersion int                       `json:"schemaVersion"`
	Key           string                    `json:"key"`
	Observations  []RouteAccountObservation `json:"observations"`
}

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
		case o.Selection == RouteAccountExplicit && (err != nil || len(digest) != 16):
			return false
		case o.Selection == RouteAccountInherited && o.DirectoryDigest != "":
			return false
		case o.Selection != RouteAccountExplicit && o.Selection != RouteAccountInherited:
			return false
		}
		seen[o.Provider] = true
	}
	return true
}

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

const routeAccountClockSlack = time.Minute

func NoteRouteAccount(stateDir, provider, dir, source string, capturedAt, now time.Time) (bool, error) {
	if dir == "" {
		return false, fmt.Errorf("%s: no directory was named", RouteAccountFileName)
	}
	return noteRouteAccount(stateDir, provider, dir, source, capturedAt, now)
}

func NoteRouteAccountUnset(stateDir, provider, source string, capturedAt, now time.Time) (bool, error) {
	return noteRouteAccount(stateDir, provider, "", source, capturedAt, now)
}

func noteRouteAccount(stateDir, provider, dir, source string, capturedAt, now time.Time) (bool, error) {
	rec, err := LoadRouteAccount(stateDir)
	if err != nil || rec == nil {
		key := make([]byte, 32)
		if _, err := rand.Read(key); err != nil {
			return false, err
		}
		rec = &RouteAccount{SchemaVersion: 1, Key: hex.EncodeToString(key)}
	}
	o := RouteAccountObservation{Provider: provider, Selection: RouteAccountInherited, ObservedAt: capturedAt.UTC(), Source: source}
	if dir != "" {
		o.Selection, o.DirectoryDigest = RouteAccountExplicit, RouteDirectoryDigest(rec.Key, provider, dir)
	}
	if dir != "" && o.DirectoryDigest == "" {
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
