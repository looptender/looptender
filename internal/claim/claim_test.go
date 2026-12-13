package claim

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

var at = time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC)

func set(dir string, since, until time.Time) (*Record, error) {
	return Update(dir, KindSession, func(*Record, bool) (Change, error) {
		return Change{Next: &Record{Loop: "example-loop", Since: since, At: since, Until: until, By: By{Kind: ByPerson, Device: "example-device"}}}, nil
	})
}

func TestState(t *testing.T) {
	r := Record{Since: at, At: at, Until: at.Add(time.Hour)}
	for _, tc := range []struct {
		now  time.Time
		want string
	}{{at, Active}, {at.Add(59 * time.Minute), Active}, {at.Add(time.Hour), Expired}, {at.Add(2 * time.Hour), Expired},
		{at.Add(-Skew), Active}, {at.Add(-Skew - time.Second), NotInForce}} {
		if got := r.State(tc.now); got != tc.want {
			t.Errorf("%v: %s", tc.now, got)
		}
	}
	for name, bad := range map[string]Record{
		"no end":           {Since: at, At: at},
		"no time set":      {Since: at, Until: at.Add(time.Hour)},
		"set before start": {Since: at, At: at.Add(-time.Minute), Until: at.Add(time.Hour)},
		"over 12 hours":    {Since: at, At: at, Until: at.Add(MaxFor + time.Second)},
		"end before set":   {Since: at, At: at, Until: at},
	} {
		if got := bad.State(at); got != NotInForce {
			t.Errorf("%s: %s", name, got)
		}
	}
	if (Record{Since: at, At: at, Until: at.Add(MaxFor)}).State(at) != Active {
		t.Error("exactly 12 hours")
	}
	r.ReleasedAt, r.ReleasedBy = at, &By{Kind: ByPerson}
	if r.State(at) != Released {
		t.Error("released")
	}
}

func TestUpdateWritesPrivateVersionedRecords(t *testing.T) {
	dir := Dir(t.TempDir())
	if r, err := Load(dir, KindSession); r != nil || err != nil {
		t.Fatalf("missing: %v %v", r, err)
	}
	r, err := set(dir, at, at.Add(time.Hour))
	if err != nil || r.Generation != 1 || r.Version != Version || r.Kind != KindSession {
		t.Fatalf("%+v %v", r, err)
	}
	r, err = set(dir, at, at.Add(2*time.Hour))
	if err != nil || r.Generation != 2 {
		t.Fatalf("%+v %v", r, err)
	}
	got, err := Load(dir, KindSession)
	if err != nil || got.Generation != 2 || !got.Until.Equal(at.Add(2*time.Hour)) || got.By.Device != "example-device" {
		t.Fatalf("%+v %v", got, err)
	}
	if runtime.GOOS != "windows" {
		info, _ := os.Stat(filepath.Join(dir, "session.json"))
		d, _ := os.Stat(dir)
		if info.Mode().Perm() != 0o600 || d.Mode().Perm() != 0o700 {
			t.Fatalf("modes %v %v", info.Mode(), d.Mode())
		}
	}
	if _, err := Update(dir, KindSession, func(*Record, bool) (Change, error) { return Change{Remove: true}, nil }); err != nil {
		t.Fatal(err)
	}
	if r, err := Load(dir, KindSession); r != nil || err != nil {
		t.Fatalf("removed: %v %v", r, err)
	}
}

func TestUpdateRefusesInvalidRecordsAndUnknownKinds(t *testing.T) {
	dir := Dir(t.TempDir())
	if _, err := set(dir, at, at.Add(-time.Hour)); err == nil {
		t.Fatal("until before since accepted")
	}
	if _, err := set(dir, at, at.Add(MaxFor+time.Minute)); err == nil {
		t.Fatal("over 12 hours accepted")
	}
	if _, err := Update(dir, KindSession, func(*Record, bool) (Change, error) {
		return Change{Next: &Record{Loop: "example-loop", Since: at, At: at, Until: at.Add(time.Hour), By: By{Kind: "lane"}}}, nil
	}); err == nil {
		t.Fatal("a claim not by a person accepted")
	}
	if _, err := Load(dir, "project"); err == nil {
		t.Fatal("unknown kind")
	}
}

func TestLoadUnreadable(t *testing.T) {
	for name, body := range map[string]string{
		"not json":      "{",
		"wrong version": `{"version":2,"kind":"session","since":"2030-01-02T03:04:05Z","by":{"kind":"person"},"generation":1}`,
		"no generation": `{"version":1,"kind":"session","since":"2030-01-02T03:04:05Z","by":{"kind":"person"}}`,
		"not a person":  `{"version":1,"kind":"session","since":"2030-01-02T03:04:05Z","by":{"kind":"loop"},"generation":1}`,
	} {
		dir := Dir(t.TempDir())
		os.MkdirAll(dir, 0o700)
		os.WriteFile(filepath.Join(dir, "session.json"), []byte(body), 0o600)
		if _, err := Load(dir, KindSession); !errors.Is(err, ErrUnreadable) {
			t.Errorf("%s: %v", name, err)
		}
		var sawUnreadable bool
		Update(dir, KindSession, func(_ *Record, u bool) (Change, error) { sawUnreadable = u; return Change{}, nil })
		if !sawUnreadable {
			t.Errorf("%s: update not told", name)
		}
	}
}

func TestUnsafeDirectoryRefused(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("modes and links differ on Windows")
	}
	base := t.TempDir()
	open := filepath.Join(base, "open")
	os.Mkdir(open, 0o755)
	os.Chmod(open, 0o755)
	if _, err := set(open, at, at.Add(time.Hour)); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("open directory: %v", err)
	}
	if _, err := Load(open, KindSession); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("load from open directory: %v", err)
	}
	real := filepath.Join(base, "real")
	os.Mkdir(real, 0o700)
	link := filepath.Join(base, "link")
	os.Symlink(real, link)
	if _, err := set(link, at, at.Add(time.Hour)); !errors.Is(err, ErrUnsafe) {
		t.Fatalf("linked directory: %v", err)
	}
}

func TestBusyIsRefusedNotWaited(t *testing.T) {
	dir := Dir(t.TempDir())
	if _, err := set(dir, at, at.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	l, err := lock.AcquireNamed(dir, LockName)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if _, err := set(dir, at, at.Add(2*time.Hour)); !errors.Is(err, ErrBusy) {
		t.Fatalf("held lock: %v", err)
	}
}

func TestSignatureChanges(t *testing.T) {
	dir := Dir(t.TempDir())
	if Signature(dir) != "" {
		t.Fatal("signature without a record")
	}
	set(dir, at, at.Add(time.Hour))
	a := Signature(dir)
	Update(dir, KindSession, func(cur *Record, _ bool) (Change, error) {
		next := *cur
		next.ReleasedAt, next.ReleasedBy = at, &By{Kind: ByPerson}
		return Change{Next: &next}, nil
	})
	if a == "" || a == Signature(dir) {
		t.Fatal("signature did not change")
	}
}
