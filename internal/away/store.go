package away

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	DirName     = "away"
	LockName    = "away"
	StateName   = "state.json"
	HistoryName = "history.jsonl"
	DigestsName = "digests.jsonl"
	maxBytes    = 64 << 10
	historyTail = 1 << 20
)

var (
	ErrUnreadable = errors.New("the away record could not be read")
	ErrUnsafe     = errors.New("the away directory is not a private directory")
	ErrBusy       = errors.New("another command is changing away mode; try again")
)

func Load(dir string) (*Record, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	b, err := snapshot.ReadRecord(filepath.Join(dir, StateName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	var r Record
	if err != nil || len(b) > maxBytes || json.Unmarshal(b, &r) != nil || !r.Valid() {
		return nil, ErrUnreadable
	}
	return &r, nil
}

type Change struct {
	Next *Record
}

func Update(dir string, fn func(cur *Record, unreadable bool) (Change, error)) (*Record, error) {
	if err := checkDir(dir, true); err != nil {
		return nil, err
	}
	l, err := acquire(dir)
	if err != nil {
		return nil, err
	}
	defer l.Release()
	cur, err := Load(dir)
	unreadable := errors.Is(err, ErrUnreadable)
	if err != nil && !unreadable {
		return nil, err
	}
	c, err := fn(cur, unreadable)
	if err != nil {
		return cur, err
	}
	if c.Next == nil {
		return cur, nil
	}
	next := *c.Next
	next.Version = next.format()
	if !next.Valid() {
		return cur, errors.New("refusing to write an invalid away record")
	}
	if cur != nil && next.ID == cur.ID && next.Generation <= cur.Generation {
		return cur, errors.New("refusing to write an older away record")
	}
	b, err := json.Marshal(next)
	if err != nil {
		return cur, err
	}
	if err := snapshot.AppendLineSync(filepath.Join(dir, HistoryName), append(b, '\n'), 0o600); err != nil {
		return cur, err
	}
	if err := snapshot.WriteFileAtomic(filepath.Join(dir, StateName), append(b, '\n'), 0o600, true); err != nil {
		return cur, err
	}
	return &next, nil
}

var lockWait = 3 * time.Second

func acquire(dir string) (*lock.Lock, error) {
	deadline := time.Now().Add(lockWait)
	for {
		l, err := lock.AcquireNamed(dir, LockName)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, lock.ErrHeld) {
			return nil, err
		}
		if !time.Now().Before(deadline) {
			return nil, ErrBusy
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func Current(dir string, now time.Time) (*Record, error) {
	cur, err := Load(dir)
	if err != nil && !errors.Is(err, ErrUnreadable) {
		return nil, err
	}
	if err == nil && cur == nil {
		return nil, nil
	}
	if err == nil {
		if _, _, lapsed := cur.Lapse(now); !lapsed {
			return cur, nil
		}
	}
	return Update(dir, func(cur *Record, unreadable bool) (Change, error) {
		if unreadable {
			return Change{}, ErrUnreadable
		}
		if cur == nil {
			return Change{}, nil
		}
		why, at, lapsed := cur.Lapse(now)
		if !lapsed {
			return Change{}, nil
		}
		next, ok := Finish(*cur, why, at)
		if !ok {
			return Change{}, nil
		}
		return Change{Next: &next}, nil
	})
}

func History(dir string, limit int) ([]Record, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	data, err := readTail(filepath.Join(dir, HistoryName))
	if data == nil || err != nil {
		return nil, err
	}
	latest := map[string]Record{}
	order := []string{}
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), maxBytes)
	for sc.Scan() {
		var r Record
		if json.Unmarshal(sc.Bytes(), &r) != nil || !r.Valid() {
			continue
		}
		if prev, ok := latest[r.ID]; ok && prev.Generation >= r.Generation {
			continue
		}
		if _, ok := latest[r.ID]; !ok {
			order = append(order, r.ID)
		}
		latest[r.ID] = r
	}
	out := make([]Record, 0, len(order))
	for i := len(order) - 1; i >= 0 && (limit <= 0 || len(out) < limit); i-- {
		out = append(out, latest[order[i]])
	}
	return out, nil
}

func readTail(path string) ([]byte, error) {
	f, err := snapshot.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return nil, err
	}
	start := max(int64(0), info.Size()-historyTail)
	if _, err := f.Seek(start, io.SeekStart); err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, historyTail))
	if err != nil {
		return nil, err
	}
	if start > 0 {
		if i := bytes.IndexByte(data, '\n'); i >= 0 {
			data = data[i+1:]
		}
	}
	return data, nil
}

type DigestEntry struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	N        int       `json:"n"`
	NeedsYou int       `json:"needsYou"`
	Decided  int       `json:"decided"`
	Failed   int       `json:"failed"`
	Held     int       `json:"held"`
	Accepted bool      `json:"accepted"`
}

func (d DigestEntry) valid() bool {
	return ValidID(d.ID) && !d.At.IsZero() && d.N >= 1 && d.N <= MaxDigests && d.NeedsYou >= 0 && d.Decided >= 0 && d.Failed >= 0 && d.Held >= 0
}

func AppendDigest(dir string, d DigestEntry) error {
	if !d.valid() {
		return errors.New("refusing to record an invalid digest")
	}
	if err := checkDir(dir, true); err != nil {
		return err
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	return snapshot.AppendLineSync(filepath.Join(dir, DigestsName), append(b, '\n'), 0o600)
}

func Digests(dir, id string) ([]DigestEntry, error) {
	if err := checkDir(dir, false); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	data, err := readTail(filepath.Join(dir, DigestsName))
	if data == nil || err != nil {
		return nil, err
	}
	var out []DigestEntry
	sc := bufio.NewScanner(bytes.NewReader(data))
	sc.Buffer(make([]byte, 0, 4096), maxBytes)
	for sc.Scan() {
		var d DigestEntry
		if json.Unmarshal(sc.Bytes(), &d) != nil || !d.valid() || d.ID != id {
			continue
		}
		out = append(out, d)
	}
	if len(out) > MaxDigests {
		out = out[len(out)-MaxDigests:]
	}
	return out, nil
}

func Find(dir, id string) (*Record, error) {
	all, err := History(dir, 0)
	if err != nil {
		return nil, err
	}
	for _, r := range all {
		if r.ID == id {
			return &r, nil
		}
	}
	return nil, nil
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
