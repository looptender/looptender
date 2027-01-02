package cortexusage

import (
	"bufio"
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/snapshot"
)

const (
	FormatVersion    = 1
	DirName          = "usage"
	LogFileName      = "cortex-usage.v1.jsonl"
	SettingsFileName = "cortex-usage.v1.json"
	DefaultMaxBytes  = 2 << 20
	DefaultMaxAge    = 90 * 24 * time.Hour
	MaxLineBytes     = 64 << 10
	MaxQueryBytes    = 512
	MaxIDs           = 64
	LockName         = "cortex-usage"
	lockWait         = 2 * time.Second
	lockRetry        = 20 * time.Millisecond
)

const (
	KindIndexRead   = "index_read"
	KindRecall      = "recall"
	KindDue         = "due"
	KindOpen        = "open"
	KindHistoryRead = "history_read"
)

const (
	ViaCLI  = "cli"
	ViaMCP  = "mcp"
	ViaRead = "read"
)

var (
	ErrUnsafePath = errors.New("cortex usage path is a symbolic link or not a regular file")
	ErrBusy       = errors.New("cortex usage log is busy")
)

func acquire(dir string) (*lock.Lock, error) {
	deadline := time.Now().Add(lockWait)
	for {
		l, err := lock.AcquireNamed(dir, LockName)
		if err == nil {
			return l, nil
		}
		if !errors.Is(err, lock.ErrHeld) || time.Now().After(deadline) {
			if errors.Is(err, lock.ErrHeld) {
				return nil, ErrBusy
			}
			return nil, err
		}
		time.Sleep(lockRetry)
	}
}

type Event struct {
	Version  int       `json:"v"`
	At       time.Time `json:"at"`
	Session  string    `json:"session,omitempty"`
	Host     string    `json:"host,omitempty"`
	Kind     string    `json:"kind"`
	Via      string    `json:"via,omitempty"`
	Query    string    `json:"query,omitempty"`
	Hits     int       `json:"hits"`
	IDs      []string  `json:"ids,omitempty"`
	Cue      string    `json:"cue,omitempty"`
	Unparsed bool      `json:"unparsed,omitempty"`
}

type Limits struct {
	MaxBytes int64
	MaxAge   time.Duration
}

func DefaultLimits() Limits {
	return Limits{MaxBytes: DefaultMaxBytes, MaxAge: DefaultMaxAge}
}

type Settings struct {
	Version   int       `json:"v"`
	Enabled   bool      `json:"enabled"`
	ChangedAt time.Time `json:"changedAt"`
}

func ValidKind(k string) bool {
	switch k {
	case KindIndexRead, KindRecall, KindDue, KindOpen, KindHistoryRead:
		return true
	}
	return false
}

func normalize(ev Event) (Event, bool) {
	if !ValidKind(ev.Kind) {
		return ev, false
	}
	ev.Version = FormatVersion
	ev.At = ev.At.UTC().Truncate(time.Second)
	if len(ev.Query) > MaxQueryBytes {
		ev.Query = truncateUTF8(ev.Query, MaxQueryBytes)
	}
	if len(ev.IDs) > MaxIDs {
		ev.IDs = ev.IDs[:MaxIDs]
	}
	if ev.Hits < 0 {
		ev.Hits = 0
	}
	return ev, true
}

func truncateUTF8(s string, n int) string {
	for n > 0 && n < len(s) && s[n]&0xC0 == 0x80 {
		n--
	}
	return s[:n]
}

func lstatRegularOrMissing(p string) (os.FileInfo, error) {
	fi, err := snapshot.Lstat(p)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() {
		return nil, ErrUnsafePath
	}
	return fi, nil
}

func ensurePrivateDir(dir string) error {
	fi, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return err
		}
		fi, err = os.Lstat(dir)
	}
	if err != nil {
		return err
	}
	if !fi.IsDir() {
		return ErrUnsafePath
	}
	return os.Chmod(dir, 0o700)
}

func ReadSettings(dir string) (Settings, error) {
	p := filepath.Join(dir, SettingsFileName)
	fi, err := lstatRegularOrMissing(p)
	if err != nil || fi == nil {
		return Settings{}, err
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return Settings{}, err
	}
	var s Settings
	if err := json.Unmarshal(b, &s); err != nil || s.Version != FormatVersion {
		return Settings{}, errors.New("cortex usage settings are unreadable")
	}
	return s, nil
}

func Enabled(dir string) bool {
	s, err := ReadSettings(dir)
	return err == nil && s.Enabled
}

func WriteSettings(dir string, enabled bool, now time.Time) error {
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	p := filepath.Join(dir, SettingsFileName)
	if _, err := lstatRegularOrMissing(p); err != nil {
		return err
	}
	b, err := json.Marshal(Settings{Version: FormatVersion, Enabled: enabled, ChangedAt: now.UTC().Truncate(time.Second)})
	if err != nil {
		return err
	}
	return writePrivateAtomic(dir, p, append(b, '\n'))
}

func writePrivateAtomic(dir, p string, data []byte) error {
	tmp, err := os.CreateTemp(dir, ".cortex-usage-*.tmp")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, p)
}

func Append(dir string, ev Event, lim Limits) error {
	ev, ok := normalize(ev)
	if !ok {
		return errors.New("cortex usage event kind is unknown")
	}
	line, err := json.Marshal(ev)
	if err != nil {
		return err
	}
	if len(line) >= MaxLineBytes {
		return errors.New("cortex usage event is too large")
	}
	if err := ensurePrivateDir(dir); err != nil {
		return err
	}
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	size, err := appendLine(dir, line)
	if err != nil {
		return err
	}
	if (lim.MaxBytes > 0 && size > lim.MaxBytes) || oldestPastAge(dir, ev.At, lim) {
		return pruneLocked(dir, ev.At, lim)
	}
	return nil
}

func appendLine(dir string, line []byte) (int64, error) {
	p := filepath.Join(dir, LogFileName)
	before, err := lstatRegularOrMissing(p)
	if err != nil {
		return 0, err
	}
	f, err := os.OpenFile(p, os.O_RDWR|os.O_APPEND|os.O_CREATE, 0o600)
	if err != nil {
		return 0, err
	}
	after, err := f.Stat()
	if err != nil || (before != nil && !os.SameFile(before, after)) || !after.Mode().IsRegular() {
		f.Close()
		return 0, ErrUnsafePath
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return 0, err
	}
	data := append(line, '\n')
	if size := after.Size(); size > 0 {
		last := make([]byte, 1)
		if _, err := f.ReadAt(last, size-1); err != nil {
			f.Close()
			return 0, err
		}
		if last[0] != '\n' {
			data = append([]byte{'\n'}, data...)
		}
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return 0, err
	}
	if err := f.Close(); err != nil {
		return 0, err
	}
	return after.Size() + int64(len(data)), nil
}

func oldestPastAge(dir string, now time.Time, lim Limits) bool {
	if lim.MaxAge <= 0 {
		return false
	}
	f, err := os.Open(filepath.Join(dir, LogFileName))
	if err != nil {
		return false
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 0, 4096), MaxLineBytes)
	if !sc.Scan() {
		return false
	}
	var first struct {
		At time.Time `json:"at"`
	}
	if json.Unmarshal(sc.Bytes(), &first) != nil {
		return true
	}
	return first.At.Before(now.Add(-lim.MaxAge))
}

type ReadStats struct {
	Lines     int `json:"lines"`
	Malformed int `json:"malformed"`
	Newer     int `json:"newerVersion"`
}

func Read(dir string) ([]Event, ReadStats, error) {
	var st ReadStats
	p := filepath.Join(dir, LogFileName)
	fi, err := lstatRegularOrMissing(p)
	if err != nil || fi == nil {
		return nil, st, err
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, st, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(fi, opened) {
		return nil, st, ErrUnsafePath
	}
	return decode(f, &st)
}

func decode(r io.Reader, st *ReadStats) ([]Event, ReadStats, error) {
	var out []Event
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 0, 64<<10), MaxLineBytes)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		st.Lines++
		var ev Event
		if err := json.Unmarshal(line, &ev); err != nil || ev.At.IsZero() || !ValidKind(ev.Kind) {
			if err == nil && ev.Version > FormatVersion {
				st.Newer++
			} else {
				st.Malformed++
			}
			continue
		}
		if ev.Version != FormatVersion {
			if ev.Version > FormatVersion {
				st.Newer++
			} else {
				st.Malformed++
			}
			continue
		}
		out = append(out, ev)
	}
	if err := sc.Err(); err != nil {
		return out, *st, err
	}
	return out, *st, nil
}

func Prune(dir string, now time.Time, lim Limits) error {
	l, err := acquire(dir)
	if err != nil {
		return err
	}
	defer l.Release()
	return pruneLocked(dir, now, lim)
}

func pruneLocked(dir string, now time.Time, lim Limits) error {
	events, _, err := Read(dir)
	if err != nil {
		return err
	}
	kept := pruneEvents(events, now, lim)
	var buf bytes.Buffer
	for _, ev := range kept {
		b, err := json.Marshal(ev)
		if err != nil {
			return err
		}
		buf.Write(b)
		buf.WriteByte('\n')
	}
	return writePrivateAtomic(dir, filepath.Join(dir, LogFileName), buf.Bytes())
}

func pruneEvents(events []Event, now time.Time, lim Limits) []Event {
	sort.SliceStable(events, func(i, j int) bool { return events[i].At.Before(events[j].At) })
	start := 0
	if lim.MaxAge > 0 {
		cutoff := now.Add(-lim.MaxAge)
		for start < len(events) && events[start].At.Before(cutoff) {
			start++
		}
	}
	events = events[start:]
	if lim.MaxBytes <= 0 {
		return events
	}
	budget := lim.MaxBytes / 2
	var size int64
	i := len(events)
	for i > 0 {
		b, err := json.Marshal(events[i-1])
		if err != nil {
			break
		}
		if size+int64(len(b))+1 > budget {
			break
		}
		size += int64(len(b)) + 1
		i--
	}
	return events[i:]
}
