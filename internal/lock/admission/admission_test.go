package admission

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func requireSupported(t *testing.T) {
	t.Helper()
	if !supported {
		t.Skip("no backend on this platform")
	}
}
func held(t *testing.T, dir string) *Guard {
	t.Helper()
	g, e := Acquire(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { g.Release() })
	return g
}
func state(t *testing.T, dir string, want State) {
	t.Helper()
	s, e := Query(context.Background(), dir)
	if s != want || e != nil {
		t.Fatalf("query %v %v, want %v", s, e, want)
	}
}
func TestAdmissionOwnershipAndNonmutatingQuery(t *testing.T) {
	requireSupported(t)
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "target")
	state(t, dir, Free)
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("query created namespace")
	}
	if _, e := TryHoldExisting(ctx, dir); !errors.Is(e, ErrAbsent) {
		t.Fatal(e)
	}
	g := held(t, dir)
	state(t, dir, Pending)
	if _, e := Acquire(ctx, dir); !errors.Is(e, ErrBusy) {
		t.Fatalf("second sender: %v", e)
	}
	if _, e := TryHoldExisting(ctx, dir); !errors.Is(e, ErrBusy) {
		t.Fatalf("matching migration probe: %v", e)
	}
	r := g.Release()
	if r.Err() != nil || !r.OwnershipReleased || !r.HandleClosed {
		t.Fatal(r)
	}
	for i := 0; i < 20; i++ {
		state(t, dir, Free)
	}
	probe, e := TryHoldExisting(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	state(t, dir, Pending)
	probe.Release()
	b, e := os.ReadFile(filepath.Join(dir, Name))
	if e != nil || string(b) != "1" {
		t.Fatalf("sentinel %q %v", b, e)
	}
	entries, e := os.ReadDir(dir)
	if e != nil || len(entries) != 1 || entries[0].Name() != Name {
		t.Fatalf("namespace %v %v", entries, e)
	}
}
func TestAdmissionSentinelStates(t *testing.T) {
	requireSupported(t)
	for _, b := range []string{"", "x", "11"} {
		t.Run("size"+string(rune('0'+len(b)))+b, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, Name)
			if e := os.WriteFile(p, []byte(b), 0600); e != nil {
				t.Fatal(e)
			}
			want := ErrCorrupt
			if b == "" {
				want = ErrIncomplete
			}
			s, e := Query(context.Background(), dir)
			if s != Unknown || !errors.Is(e, want) {
				t.Fatalf("query %v %v", s, e)
			}
			g, e := Acquire(context.Background(), dir)
			if b == "" {
				if e != nil {
					t.Fatal(e)
				}
				g.Release()
				state(t, dir, Free)
			} else {
				if g != nil || !errors.Is(e, ErrCorrupt) {
					t.Fatal(e)
				}
				after, e := os.ReadFile(p)
				if e != nil || string(after) != b {
					t.Fatal("corruption repaired")
				}
			}
		})
	}
	dir := t.TempDir()
	p := filepath.Join(dir, Name)
	os.WriteFile(p, nil, 0600)
	g, e := TryHoldExisting(context.Background(), dir)
	if e != nil {
		t.Fatal(e)
	}
	g.Release()
	b, e := os.ReadFile(p)
	if e != nil || len(b) != 0 {
		t.Fatal("migration initialized object")
	}
}
func TestAdmissionRejectsUnsafeOrChangedLeaf(t *testing.T) {
	requireSupported(t)
	for _, method := range []string{"query", "acquire"} {
		for _, stage := range []string{"before-open", "after-open", "after-acquire", "after-query"} {
			if method == "query" && stage == "after-acquire" || method == "acquire" && stage == "after-query" {
				continue
			}
			t.Run(method+stage, func(t *testing.T) {
				dir := t.TempDir()
				g := held(t, dir)
				g.Release()
				p := filepath.Join(dir, Name)
				io := defaults()
				var once sync.Once
				io.point = func(at string) {
					if at == stage {
						once.Do(func() {
							if e := os.Rename(p, p+".old"); e != nil {
								t.Fatal(e)
							}
							if e := os.WriteFile(p, []byte("1"), 0600); e != nil {
								t.Fatal(e)
							}
						})
					}
				}
				if method == "query" {
					s, e := query(context.Background(), dir, io)
					if s != Unknown || !errors.Is(e, ErrUnknown) {
						t.Fatalf("changed query %v %v", s, e)
					}
				} else {
					g, e := acquire(context.Background(), dir, true, io)
					if g != nil || !errors.Is(e, ErrUnknown) {
						t.Fatalf("changed acquire %v", e)
					}
				}
				state(t, dir, Free)
			})
		}
	}
	dir := t.TempDir()
	os.Mkdir(filepath.Join(dir, Name), 0700)
	if s, e := Query(context.Background(), dir); s != Unknown || e == nil {
		t.Fatal("directory accepted")
	}
	if g, e := Acquire(context.Background(), dir); g != nil || e == nil {
		t.Fatal("directory adopted")
	}
}
func TestAdmissionSymlinkRefusal(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	other := filepath.Join(t.TempDir(), "foreign")
	os.WriteFile(other, []byte("1"), 0600)
	if e := os.Symlink(other, filepath.Join(dir, Name)); e != nil {
		t.Skip("platform cannot create fixture symlink")
	}
	if s, e := Query(context.Background(), dir); s != Unknown || e == nil {
		t.Fatal("link queried")
	}
	if g, e := Acquire(context.Background(), dir); g != nil || e == nil {
		t.Fatal("link adopted")
	}
	b, _ := os.ReadFile(other)
	if string(b) != "1" {
		t.Fatal("foreign changed")
	}
}

type elapsedContext struct {
	context.Context
	expired bool
}

func (c *elapsedContext) Deadline() (time.Time, bool) {
	if c.expired {
		return time.Now().Add(-time.Second), true
	}
	return time.Now().Add(time.Hour), true
}
func TestAdmissionCancellationAndDelayedAcquisition(t *testing.T) {
	requireSupported(t)
	for _, stage := range []string{"pre", "after-mkdir", "before-open", "after-open", "after-acquire", "after-init", "admitted"} {
		t.Run(stage, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "target")
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			io := defaults()
			if stage == "pre" {
				cancel()
			}
			io.point = func(at string) {
				if at == stage {
					cancel()
				}
			}
			g, e := acquire(ctx, dir, true, io)
			if g != nil || !errors.Is(e, context.Canceled) {
				t.Fatalf("canceled acquired %v", e)
			}
			if stage == "pre" {
				if _, e := os.Stat(dir); !os.IsNotExist(e) {
					t.Fatal("pre-canceled created state")
				}
			}
			next, e := Acquire(context.Background(), dir)
			if e != nil {
				t.Fatal("ownership leaked", e)
			}
			next.Release()
		})
	}
	for _, stage := range []string{"pre", "after-open", "after-acquire", "after-init", "admitted"} {
		t.Run("deadline"+stage, func(t *testing.T) {
			ctx := &elapsedContext{Context: context.Background(), expired: stage == "pre"}
			io := defaults()
			io.point = func(at string) {
				if at == stage {
					ctx.expired = true
				}
			}
			dir := t.TempDir()
			g, e := acquire(ctx, dir, true, io)
			if g != nil || !errors.Is(e, context.DeadlineExceeded) {
				t.Fatalf("elapsed acquired %v", e)
			}
		})
	}
	dir := t.TempDir()
	g := held(t, dir)
	g.Release()
	for _, stage := range []string{"pre", "after-open", "after-query"} {
		ctx, cancel := context.WithCancel(context.Background())
		io := defaults()
		if stage == "pre" {
			cancel()
		}
		io.point = func(at string) {
			if at == stage {
				cancel()
			}
		}
		s, e := query(ctx, dir, io)
		cancel()
		if s != Unknown || !errors.Is(e, context.Canceled) {
			t.Fatalf("query canceled %s: %v %v", stage, s, e)
		}
	}
}
func TestAdmissionIOFailuresAndCheckedRelease(t *testing.T) {
	requireSupported(t)
	for _, fault := range []string{"open", "acquire", "query", "init", "init-after-write", "unlock", "close", "both", "query-close"} {
		t.Run(fault, func(t *testing.T) {
			dir := t.TempDir()
			io := defaults()
			var closes, unlocks atomic.Int32
			io.close = func(f *os.File) error {
				closes.Add(1)
				e := f.Close()
				if fault == "close" || fault == "both" || fault == "query-close" {
					return ErrUnknown
				}
				return e
			}
			io.unlock = func(f *os.File) error {
				unlocks.Add(1)
				if fault == "both" {
					return ErrUnknown
				}
				e := drop(f)
				if fault == "unlock" {
					return ErrUnknown
				}
				return e
			}
			if fault == "open" {
				io.open = func(string, bool, bool) (*os.File, error) { return nil, os.ErrPermission }
			}
			if fault == "acquire" {
				io.acquire = func(*os.File) error { return os.ErrPermission }
			}
			if fault == "init" {
				io.init = func(*os.File) error { return os.ErrPermission }
			}
			if fault == "init-after-write" {
				original := io.init
				io.init = func(f *os.File) error { original(f); return os.ErrPermission }
			}
			if fault == "query" || fault == "query-close" {
				g := held(t, dir)
				g.Release()
				if fault == "query" {
					io.pending = func(*os.File) (bool, error) { return false, os.ErrPermission }
				}
				s, e := query(context.Background(), dir, io)
				if s != Unknown || e == nil {
					t.Fatal("query fault accepted")
				}
				return
			}
			g, e := acquire(context.Background(), dir, true, io)
			switch fault {
			case "open", "acquire", "init", "init-after-write":
				if g != nil || e == nil {
					t.Fatal("fault accepted")
				}
				if fault != "open" {
					next, e := Acquire(context.Background(), dir)
					if e != nil {
						t.Fatal(e)
					}
					next.Release()
				}
				return
			}
			if e != nil {
				t.Fatal(e)
			}
			r := g.Release()
			if r.Err() == nil {
				t.Fatal("cleanup fault hidden")
			}
			if r.UnlockFailed != (fault == "unlock" || fault == "both") || r.CloseFailed != (fault == "close" || fault == "both") {
				t.Fatal(r)
			}
			if r.OwnershipReleased != (fault != "both") || r.HandleClosed != (fault == "unlock") {
				t.Fatal("dishonest release", r)
			}
			if again := g.Release(); again != r || closes.Load() != 1 || unlocks.Load() != 1 {
				t.Fatal("ambiguous cleanup retried", again)
			}
			// The fault reports uncertainty even though fixture Close actually closed.
			// A new independent kernel query/acquisition, not the error, proves free.
			state(t, dir, Free)
			next, e := Acquire(context.Background(), dir)
			if e != nil {
				t.Fatal(e)
			}
			next.Release()
		})
	}
}
func TestAdmissionConcurrentReleaseOnce(t *testing.T) {
	requireSupported(t)
	io := defaults()
	var n atomic.Int32
	io.close = func(f *os.File) error { n.Add(1); return f.Close() }
	g, e := acquire(context.Background(), t.TempDir(), true, io)
	if e != nil {
		t.Fatal(e)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if r := g.Release(); r.Err() != nil {
				t.Error(r)
			}
		}()
	}
	wg.Wait()
	if n.Load() != 1 {
		t.Fatal(n.Load())
	}
}

func TestAdmissionUncertainOwnershipRemainsKernelHeld(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	io := defaults()
	var actual *os.File
	var closes int
	io.unlock = func(*os.File) error { return ErrUnknown }
	// Fixture knows no close was attempted: it owns the sole real cleanup below.
	// Production cannot retry a failed close based on such unavailable knowledge.
	io.close = func(f *os.File) error { actual = f; closes++; return ErrUnknown }
	g, e := acquire(context.Background(), dir, true, io)
	if e != nil {
		t.Fatal(e)
	}
	r := g.Release()
	if r.OwnershipReleased || r.HandleClosed || r.Err() == nil {
		t.Fatal("unknown misreported", r)
	}
	defer actual.Close()
	state(t, dir, Pending)
	if next, e := Acquire(context.Background(), dir); next != nil || !errors.Is(e, ErrBusy) {
		t.Fatal("unknown owner bypassed", e)
	}
	g.Release()
	if closes != 1 {
		t.Fatal("close retried")
	}
}
func TestAdmissionCanceledDelayedErrors(t *testing.T) {
	requireSupported(t)
	for _, method := range []string{"open", "acquire", "init", "query"} {
		t.Run(method, func(t *testing.T) {
			dir := t.TempDir()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			io := defaults()
			switch method {
			case "open":
				io.open = func(string, bool, bool) (*os.File, error) { cancel(); return nil, os.ErrPermission }
			case "acquire":
				io.acquire = func(*os.File) error { cancel(); return os.ErrPermission }
			case "init":
				io.init = func(*os.File) error { cancel(); return os.ErrPermission }
			case "query":
				g := held(t, dir)
				g.Release()
				io.pending = func(*os.File) (bool, error) { cancel(); return false, os.ErrPermission }
				s, e := query(ctx, dir, io)
				if s != Unknown || !errors.Is(e, context.Canceled) {
					t.Fatalf("delayed query %v %v", s, e)
				}
				return
			}
			if g, e := acquire(ctx, dir, true, io); g != nil || !errors.Is(e, context.Canceled) {
				t.Fatalf("delayed cancellation %v", e)
			}
		})
	}
}
func TestAdmissionUnknownBackendNeverFallsBack(t *testing.T) {
	if !supported {
		dir := filepath.Join(t.TempDir(), "absent")
		if _, e := Acquire(context.Background(), dir); !errors.Is(e, ErrUnsupported) {
			t.Fatal(e)
		}
		if _, e := os.Stat(dir); !os.IsNotExist(e) {
			t.Fatal("unsupported created state")
		}
		return
	}
	dir := t.TempDir()
	g := held(t, dir)
	g.Release()
	io := defaults()
	io.pending = func(*os.File) (bool, error) { return false, ErrUnsupported }
	if s, e := query(context.Background(), dir, io); s != Unknown || !errors.Is(e, ErrUnsupported) {
		t.Fatal(s, e)
	}
	io = defaults()
	io.acquire = func(*os.File) error { return ErrUnsupported }
	if g, e := acquire(context.Background(), dir, true, io); g != nil || !errors.Is(e, ErrUnsupported) {
		t.Fatal(e)
	}
}

func TestAdmissionDetectsSizeChangeAfterNativeQuery(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	g := held(t, dir)
	io := defaults()
	io.point = func(at string) {
		if at == "after-query" {
			if _, e := g.file.WriteAt([]byte("11"), 0); e != nil {
				t.Fatal(e)
			}
		}
	}
	if s, e := query(context.Background(), dir, io); s != Unknown || !errors.Is(e, ErrCorrupt) {
		t.Fatalf("changed size: %v %v", s, e)
	}
}

func TestAdmissionCancellationAfterDelayedMetadataAndClose(t *testing.T) {
	requireSupported(t)
	for _, method := range []string{"metadata", "mkdir", "query-close"} {
		t.Run(method, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			dir := t.TempDir()
			io := defaults()
			if method == "query-close" {
				g := held(t, dir)
				g.Release()
				io.close = func(f *os.File) error { e := f.Close(); cancel(); return e }
				s, e := query(ctx, dir, io)
				if s != Unknown || !errors.Is(e, context.Canceled) {
					t.Fatal(s, e)
				}
				return
			}
			if method == "metadata" {
				io.lstat = func(p string) (os.FileInfo, error) { st, e := os.Lstat(p); cancel(); return st, e }
			} else {
				io.mkdir = func(string, os.FileMode) error { cancel(); return os.ErrPermission }
			}
			if g, e := acquire(ctx, dir, true, io); g != nil || !errors.Is(e, context.Canceled) {
				t.Fatal(e)
			}
		})
	}
}

func TestAdmissionInitializationRequiresOwnership(t *testing.T) {
	requireSupported(t)
	ctx := context.Background()
	dir := t.TempDir()
	p := filepath.Join(dir, Name)
	if e := os.WriteFile(p, nil, 0600); e != nil {
		t.Fatal(e)
	}
	owner, e := TryHoldExisting(ctx, dir)
	if e != nil {
		t.Fatal(e)
	}
	defer owner.Release()
	io := defaults()
	original := io.init
	calls := 0
	io.init = func(f *os.File) error { calls++; return original(f) }
	if g, e := acquire(ctx, dir, true, io); g != nil || !errors.Is(e, ErrBusy) || calls != 0 {
		t.Fatalf("busy initialized: calls=%d %v", calls, e)
	}
	owner.Release()
	b, e := os.ReadFile(p)
	if e != nil || len(b) != 0 {
		t.Fatal("busy acquisition wrote sentinel")
	}
	io.init = func(f *os.File) error {
		calls++
		if other, e := TryHoldExisting(ctx, dir); other != nil || !errors.Is(e, ErrBusy) {
			t.Fatal("initialization lacks real ownership", e)
		}
		s, e := Query(ctx, dir)
		if s != Unknown || !errors.Is(e, ErrIncomplete) {
			t.Fatal("partial initialization reported clear", s, e)
		}
		if e := original(f); e != nil {
			return e
		}
		state(t, dir, Pending)
		return nil
	}
	g, e := acquire(ctx, dir, true, io)
	if e != nil || calls != 1 {
		t.Fatalf("initialization %d %v", calls, e)
	}
	g.Release()
	state(t, dir, Free)
}

// The captured FileInfo must describe the old object even if the name is
// replaced before its first SameFile call. Windows os.Lstat alone is lazy.
func TestAdmissionLeafIdentitySnapshotSurvivesReplacement(t *testing.T) {
	requireSupported(t)
	dir := t.TempDir()
	p := filepath.Join(dir, Name)
	if e := os.WriteFile(p, []byte("1"), 0600); e != nil {
		t.Fatal(e)
	}
	before, e := defaults().lstat(p)
	if e != nil {
		t.Fatal(e)
	}
	if e := os.Rename(p, p+".old"); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(p, []byte("1"), 0600); e != nil {
		t.Fatal(e)
	}
	old, e := openFile(p+".old", false, false)
	if e != nil {
		t.Fatal(e)
	}
	defer old.Close()
	oldInfo, e := old.Stat()
	if e != nil {
		t.Fatal(e)
	}
	replacement, e := openFile(p, false, false)
	if e != nil {
		t.Fatal(e)
	}
	defer replacement.Close()
	newInfo, e := replacement.Stat()
	if e != nil {
		t.Fatal(e)
	}
	if os.SameFile(oldInfo, newInfo) {
		t.Fatal("fixture did not create a distinct replacement")
	}
	if !os.SameFile(before, oldInfo) || os.SameFile(before, newInfo) {
		t.Fatal("captured identity was rebound to replacement name")
	}
	// Comparing once must not make a second comparison change its meaning.
	if !os.SameFile(before, oldInfo) {
		t.Fatal("identity snapshot changed")
	}
}
