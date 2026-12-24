package claim

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	Version     = 1
	DirName     = "claims"
	LockName    = "claims"
	KindSession = "session"
	DefaultFor  = 2 * time.Hour
	MaxFor      = 12 * time.Hour
	MinFor      = time.Minute
	Skew        = 5 * time.Minute
	maxBytes    = 64 << 10
)

const (
	ByPerson  = "person"
	BySession = "session"
	ByArchive = "archive"
)

const (
	Active     = "active"
	Expired    = "expired"
	Released   = "released"
	NotInForce = "not_in_force"
)

var (
	ErrUnreadable = errors.New("the claim record could not be read")
	ErrUnsafe     = errors.New("the claims directory is not a private directory")
	ErrBusy       = errors.New("another command is changing this claim; try again")
)

type By struct {
	Kind   string `json:"kind"`
	Device string `json:"device,omitempty"`
}

type Record struct {
	Version    int       `json:"version"`
	Kind       string    `json:"kind"`
	Loop       string    `json:"loop"`
	Scope      string    `json:"scope"`
	Since      time.Time `json:"since"`
	At         time.Time `json:"at"`
	Until      time.Time `json:"until"`
	By         By        `json:"by"`
	Generation int64     `json:"generation"`
	ReleasedAt time.Time `json:"releasedAt,omitzero"`
	ReleasedBy *By       `json:"releasedBy,omitempty"`
	LongNotice time.Time `json:"longNotice,omitzero"`
}

func (r Record) valid() bool {
	return r.Version == Version && r.Kind == KindSession && !r.Since.IsZero() && r.By.Kind == ByPerson && r.Generation > 0 &&
		(r.ReleasedBy == nil) == r.ReleasedAt.IsZero()
}

func (r Record) bounded() bool {
	return !r.At.IsZero() && !r.Until.IsZero() && !r.At.Before(r.Since) && r.Until.After(r.At) && r.Until.Sub(r.At) <= MaxFor
}

func (r Record) State(now time.Time) string {
	switch {
	case !r.ReleasedAt.IsZero():
		return Released
	case !r.bounded() || r.Since.After(now.Add(Skew)) || r.At.After(now.Add(Skew)):
		return NotInForce
	case !now.Before(r.Until):
		return Expired
	}
	return Active
}

func Dir(base string) string { return filepath.Join(base, DirName) }

func fileName(kind string) (string, error) {
	if kind != KindSession {
		return "", fmt.Errorf("unknown claim kind %q", kind)
	}
	return kind + ".json", nil
}

func Load(dir, kind string) (*Record, error) {
	name, err := fileName(kind)
	if err != nil {
		return nil, err
	}
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	b, err := snapshot.ReadRecord(filepath.Join(dir, name))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r Record
	if err != nil || len(b) > maxBytes || json.Unmarshal(b, &r) != nil || !r.valid() || r.Kind != kind {
		return nil, ErrUnreadable
	}
	return &r, nil
}

func Signature(dir string) string {
	info, err := snapshot.LstatRecord(filepath.Join(dir, KindSession+".json"))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("|claim:%d:%d", info.ModTime().UnixNano(), info.Size())
}

type Change struct {
	Next   *Record
	Remove bool
}

func Update(dir, kind string, fn func(cur *Record, unreadable bool) (Change, error)) (*Record, error) {
	name, err := fileName(kind)
	if err != nil {
		return nil, err
	}
	if err := checkDir(dir, true); err != nil {
		return nil, err
	}
	l, err := lock.AcquireNamed(dir, LockName)
	if errors.Is(err, lock.ErrHeld) {
		return nil, ErrBusy
	}
	if err != nil {
		return nil, err
	}
	defer l.Release()
	cur, err := Load(dir, kind)
	unreadable := errors.Is(err, ErrUnreadable)
	if err != nil && !unreadable {
		return nil, err
	}
	c, err := fn(cur, unreadable)
	if err != nil {
		return cur, err
	}
	if c.Remove {
		if err := snapshot.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return cur, err
		}
		return nil, nil
	}
	next := c.Next
	if next == nil {
		return cur, nil
	}
	next.Version, next.Kind = Version, kind
	next.Generation = 1
	if cur != nil {
		next.Generation = cur.Generation + 1
	}
	if !next.valid() || (next.ReleasedAt.IsZero() && !next.bounded()) {
		return nil, errors.New("refusing to write an invalid claim record")
	}
	return next, save(dir, name, *next)
}

func checkDir(dir string, create bool) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) && create {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return err
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 || openToOthers(info) {
		return ErrUnsafe
	}
	return nil
}

func save(dir, name string, r Record) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+name+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if err = snapshot.Write(tmp, append(b, '\n')); err == nil {
		err = snapshot.Sync(tmp)
	}
	closeErr := tmp.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	return snapshot.Replace(tmp.Name(), filepath.Join(dir, name))
}
