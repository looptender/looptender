package runner

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
)

func coordinationBytes(t *testing.T, c *Cursor) map[string]string {
	t.Helper()
	m := map[string]string{}
	for _, n := range []string{"run.json", "session", cursorTurnVersionName} {
		b, e := os.ReadFile(c.dir.path(n))
		if e == nil {
			m[n] = string(b)
		} else if !os.IsNotExist(e) {
			t.Fatal(e)
		}
	}
	return m
}
func requireNoProvider(t *testing.T, c *Cursor, deliveries string) {
	t.Helper()
	if deliveryCount(t, deliveries) != 0 {
		t.Fatal("refusal delivered")
	}
	if _, e := os.Stat(c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION_RECEIPT"]); !os.IsNotExist(e) {
		t.Fatal("refusal queried version", e)
	}
}
func waitCoord(t *testing.T, c <-chan struct{}) {
	t.Helper()
	select {
	case <-c:
	case <-time.After(5 * time.Second):
		t.Fatal("coordination handshake timed out")
	}
}
func receipt(t *testing.T, p string) {
	t.Helper()
	until := time.Now().Add(5 * time.Second)
	for time.Now().Before(until) {
		if _, e := os.Stat(p); e == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("receipt not produced", filepath.Base(p))
}
func writeAdmissionReceipt(p string) {
	if e := os.WriteFile(p, nil, 0600); e != nil {
		os.Exit(2)
	}
}
func cursorAdmissionObserverFixture() {
	dir, report := os.Getenv("KEEPGOING_ADMISSION_DIR"), os.Getenv("KEEPGOING_ADMISSION_REPORT")
	c := NewCursor(config.Cursor{}, dir)
	io := c.coordinationIO()
	original := io.operation
	io.operation = func() (*lock.Lock, error) {
		s, e := admission.Query(context.Background(), dir)
		if e == nil && s == admission.Pending {
			writeAdmissionReceipt(report + ".overtook")
		}
		return original()
	}
	c.coordination = &io
	writeAdmissionReceipt(report + ".ready")
	until := time.Now().Add(5 * time.Second)
	for {
		if _, e := os.Stat(report + ".stop"); e == nil {
			return
		}
		if _, e := os.Stat(report + ".go"); e == nil {
			break
		}
		if time.Now().After(until) {
			os.Exit(2)
		}
		time.Sleep(time.Millisecond)
	}
	until = time.Now().Add(5 * time.Second)
	for i := 0; time.Now().Before(until); i++ {
		if _, e := os.Stat(report + ".stop"); e == nil {
			return
		}
		_, _ = c.Observe(context.Background())
		if i == 2 {
			writeAdmissionReceipt(report + ".observing")
		}
		time.Sleep(time.Millisecond)
	}
	os.Exit(2)
}
func TestCursorAdmissionFiniteObserverAndRepeatingProcess(t *testing.T) {
	for _, stopped := range []bool{false, true} {
		t.Run(map[bool]string{false: "never", true: "finished"}[stopped], func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
			if stopped {
				c.dir = identityStoppedFixture(t, cursorSuccess, false)
			}
			owner := NewCursor(c.cfg, string(c.dir))
			reached, resume := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(resume) }) }
			owner.operationTest = func(stage string, _ Status) {
				if stage == "sampled" {
					close(reached)
					<-resume
				}
			}
			observed := make(chan error, 1)
			go func() { _, e := owner.Observe(context.Background()); observed <- e }()
			defer func() {
				release()
				select {
				case e := <-observed:
					if e != nil {
						t.Error(e)
					}
				case <-time.After(5 * time.Second):
					t.Error("owner stuck")
				}
			}()
			waitCoord(t, reached)
			before := coordinationBytes(t, c)
			waiting := make(chan struct{})
			var waitOnce sync.Once
			c.operationTest = func(stage string, _ Status) {
				if stage == "operation-wait" {
					waitOnce.Do(func() { close(waiting) })
				}
			}
			report := filepath.Join(t.TempDir(), "observer")
			ctx, cancel := context.WithTimeout(context.Background(), 7*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0])
			cmd.Env = append(os.Environ(), "KEEPGOING_TEST_HELPER=cursor-admission-observer", "KEEPGOING_ADMISSION_DIR="+string(c.dir), "KEEPGOING_ADMISSION_REPORT="+report)
			if e := cmd.Start(); e != nil {
				t.Fatal(e)
			}
			var stopOnce sync.Once
			stopReader := func() {
				stopOnce.Do(func() {
					writeAdmissionReceipt(report + ".stop")
					if e := cmd.Wait(); e != nil {
						t.Error("observer process", e)
					}
				})
			}
			defer stopReader()
			receipt(t, report+".ready")
			sent := make(chan error, 1)
			go func() { sent <- c.Send(context.Background(), "fictional admitted send", adapter.ModeAuto) }()
			defer func() {
				release()
				select {
				case <-sent:
				case <-time.After(5 * time.Second):
					t.Error("sender stuck")
				}
			}()
			waitCoord(t, waiting)
			writeAdmissionReceipt(report + ".go")
			receipt(t, report+".observing")
			if _, e := os.Stat(report + ".overtook"); !os.IsNotExist(e) {
				t.Fatal("pending reader attempted operation ownership")
			}
			requireNoProvider(t, c, deliveries)
			if !reflect.DeepEqual(before, coordinationBytes(t, c)) {
				t.Fatal("waiting changed turn bytes")
			}
			other := NewCursor(c.cfg, string(c.dir))
			e := other.Send(context.Background(), "fictional second send", adapter.ModeAuto)
			var no adapter.ErrNotStarted
			if !errors.As(e, &no) || no.Reason != errCursorAdmissionBusy.Error() {
				t.Fatal("second sender queued", e)
			}
			release()
			e = <-sent
			sent <- nil
			if e != nil {
				t.Fatal(e)
			}
			waitFor(t, c.dir, Finished)
			if deliveryCount(t, deliveries) != 1 {
				t.Fatal("wrong delivery count")
			}
			if _, e := os.Stat(report + ".overtook"); !os.IsNotExist(e) {
				t.Fatal("reader overtook pending sender")
			}
			stopReader()
			if _, e := other.Observe(context.Background()); e != nil {
				t.Fatal(e)
			}
			if stopped {
				got := readCursorCapture(t, c.cfg.Env["KEEPGOING_TEST_RESULT"])
				found := false
				for _, arg := range got.Args {
					if arg == "--resume="+cursorSession {
						found = true
					}
				}
				if !found {
					t.Fatal("finite recovery did not resume exact identity", got.Args)
				}
			}
			b, e := c.dir.InspectSession()
			if e != nil || b == "" {
				t.Fatal("identity not retained", b, e)
			}
		})
	}
}
func TestCursorAdmissionSecondQueryRejectsPrecheckedReader(t *testing.T) {
	c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
	prechecked, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	defer release()
	c.operationTest = func(stage string, _ Status) {
		if stage == "admission-clear" {
			close(prechecked)
			<-resume
		}
	}
	done := make(chan error, 1)
	go func() {
		o, e := c.Observe(context.Background())
		if o.State != decide.Unknown {
			e = errors.New("prechecked reader became actionable")
		}
		done <- e
	}()
	waitCoord(t, prechecked)
	a, e := admission.Acquire(context.Background(), string(c.dir))
	if e != nil {
		t.Fatal(e)
	}
	defer a.Release()
	release()
	select {
	case e := <-done:
		if e != errCursorOperationBusy {
			t.Fatal(e)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("reader stuck")
	}
	requireNoProvider(t, c, deliveries)
}
func TestCursorAdmissionIncompleteRecoveryClassification(t *testing.T) {
	for _, kind := range []string{"bare", "joined-cleanup", "joined-cancel", "joined-deadline", "wrapped", "corrupt", "pending", "nil-unknown", "recovery-cleanup", "cancel-recovery"} {
		t.Run(kind, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
			if e := os.MkdirAll(string(c.dir), 0700); e != nil {
				t.Fatal(e)
			}
			p := filepath.Join(string(c.dir), admission.Name)
			os.WriteFile(p, nil, 0600)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			io := c.coordinationIO()
			originalAcquire, originalRelease := io.acquire, io.release
			calls := 0
			io.acquire = func(ctx context.Context, d string) (*admission.Guard, error) {
				calls++
				g, e := originalAcquire(ctx, d)
				if kind == "cancel-recovery" {
					cancel()
				}
				return g, e
			}
			switch kind {
			case "joined-cleanup":
				io.query = func(context.Context, string) (admission.State, error) {
					return admission.Unknown, errors.Join(admission.ErrIncomplete, admission.ErrCleanup)
				}
			case "joined-cancel":
				io.query = func(context.Context, string) (admission.State, error) {
					return admission.Unknown, errors.Join(admission.ErrIncomplete, context.Canceled)
				}
			case "joined-deadline":
				io.query = func(context.Context, string) (admission.State, error) {
					return admission.Unknown, errors.Join(admission.ErrIncomplete, context.DeadlineExceeded)
				}
			case "wrapped":
				io.query = func(context.Context, string) (admission.State, error) {
					return admission.Unknown, errors.Join(admission.ErrIncomplete)
				}
			case "corrupt":
				os.WriteFile(p, []byte("x"), 0600)
			case "pending":
				io.query = func(context.Context, string) (admission.State, error) { return admission.Pending, nil }
			case "nil-unknown":
				io.query = func(context.Context, string) (admission.State, error) { return admission.Unknown, nil }
			case "recovery-cleanup":
				io.release = func(g *admission.Guard) admission.ReleaseResult {
					r := originalRelease(g)
					r.CloseFailed = true
					return r
				}
			}
			c.coordination = &io
			before := coordinationBytes(t, c)
			obs, e := c.Observe(ctx)
			if kind == "bare" {
				if e != nil || obs.State != decide.Idle || calls != 1 {
					t.Fatal(obs, e, calls)
				}
				b, _ := os.ReadFile(p)
				if string(b) != "1" {
					t.Fatal("not initialized")
				}
			} else {
				if e == nil || obs.State != decide.Unknown {
					t.Fatal("unknown admitted", obs, e)
				}
				want := 0
				if kind == "recovery-cleanup" || kind == "cancel-recovery" {
					want = 1
				}
				if calls != want {
					t.Fatal("recovery authority widened", calls)
				}
			}
			if !reflect.DeepEqual(before, coordinationBytes(t, c)) {
				t.Fatal("recovery changed turn state")
			}
			requireNoProvider(t, c, deliveries)
		})
	}
}
func TestCursorAdmissionCancellationBudgetAndTypedContention(t *testing.T) {
	for _, kind := range []string{"pre", "owned", "acquired", "elapsed", "timeout", "joined-busy", "unknown"} {
		t.Run(kind, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			io := c.coordinationIO()
			if kind == "timeout" {
				io.budget = 20 * time.Millisecond
			}
			before := coordinationBytes(t, c)
			var holder *lock.Lock
			if kind == "timeout" {
				holder, _ = lock.AcquireNamed(string(c.dir), lock.CursorOperation)
				defer holder.Release()
			}
			if kind == "pre" {
				cancel()
			}
			c.operationTest = func(stage string, _ Status) {
				if kind == "owned" && stage == "admission-owned" || kind == "acquired" && stage == "operation-acquired" {
					cancel()
				}
			}
			if kind == "elapsed" {
				io.budget = cursorAdmissionBudget
				expired := false
				io.now = func() time.Time {
					if expired {
						return time.Now().Add(2 * time.Second)
					}
					return time.Now()
				}
				original := io.operation
				io.operation = func() (*lock.Lock, error) { g, e := original(); expired = true; return g, e }
			}
			attempts := 0
			if kind == "joined-busy" || kind == "unknown" {
				io.operation = func() (*lock.Lock, error) {
					attempts++
					if kind == "joined-busy" {
						return nil, errors.Join(errCursorOperationBusy, admission.ErrCleanup)
					}
					return nil, errors.New("fixture unavailable")
				}
			}
			c.coordination = &io
			e := c.Send(ctx, "fictional canceled prompt", adapter.ModeAuto)
			var no adapter.ErrNotStarted
			if !errors.As(e, &no) {
				t.Fatal("no-start missing", e)
			}
			if (kind == "joined-busy" || kind == "unknown") && attempts != 1 {
				t.Fatal("unknown was retried", attempts)
			}
			if !reflect.DeepEqual(before, coordinationBytes(t, c)) {
				t.Fatal("refusal changed turn")
			}
			requireNoProvider(t, c, deliveries)
			if kind != "pre" {
				a, e := admission.Acquire(context.Background(), string(c.dir))
				if e != nil {
					t.Fatal("admission leaked", e)
				}
				a.Release()
			}
		})
	}
}
func precreateCursorLocks(t *testing.T, c *Cursor) {
	t.Helper()
	a, e := admission.Acquire(context.Background(), string(c.dir))
	if e != nil {
		t.Fatal(e)
	}
	if e := a.Release().Err(); e != nil {
		t.Fatal(e)
	}
	o, e := c.operation()
	if e != nil {
		t.Fatal(e)
	}
	if e := o.Release(); e != nil {
		t.Fatal(e)
	}
}

func TestCursorAdmissionOriginalContextAfterAdmission(t *testing.T) {
	c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
	precreateCursorLocks(t, c)
	io := c.coordinationIO()
	io.budget = cursorAdmissionBudget
	original := io.acquire
	var child context.Context
	io.acquire = func(ctx context.Context, dir string) (*admission.Guard, error) {
		child = ctx
		return original(ctx, dir)
	}
	c.coordination = &io
	c.operationTest = func(stage string, _ Status) {
		if stage == "work-admitted" {
			select {
			case <-child.Done():
			case <-time.After(2 * time.Second):
				t.Error("admission context did not expire")
			}
		}
	}
	if e := c.Send(context.Background(), "fictional original context", adapter.ModeAuto); e != nil {
		t.Fatal(e)
	}
	waitFor(t, c.dir, Finished)
	if deliveryCount(t, deliveries) != 1 {
		t.Fatal("no delivery")
	}
	b, e := os.ReadFile(c.dir.path(cursorTurnVersionName))
	if e != nil || string(b) != "2026.09.18-9a7762b\n" {
		t.Fatalf("admission child changed version %q %v", b, e)
	}
}

func TestCursorAdmissionPostStartCleanupNeverRefunds(t *testing.T) {
	for _, kind := range []string{"operation", "admission", "both", "ambiguous", "prelaunch"} {
		t.Run(kind, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
			io := c.coordinationIO()
			ro, ra, start := io.releaseOperation, io.release, io.start
			if kind == "operation" || kind == "both" || kind == "ambiguous" || kind == "prelaunch" {
				io.releaseOperation = func(g *lock.Lock) error { ro(g); return errors.New("fixture release") }
			}
			if kind == "admission" || kind == "both" || kind == "ambiguous" || kind == "prelaunch" {
				io.release = func(g *admission.Guard) admission.ReleaseResult { r := ra(g); r.CloseFailed = true; return r }
			}
			if kind == "prelaunch" {
				old := removeCursorVersion
				defer func() { removeCursorVersion = old }()
				removeCursorVersion = func(string) error { return errors.New("fixture removal refusal") }
			}
			if kind == "ambiguous" {
				io.start = func(a []string, w, p string, e []string) error {
					if err := start(a, w, p, e); err != nil {
						return err
					}
					return errors.Join(errors.New("fixture unknown start"), adapter.ErrNotStarted{Reason: "incorrect claim"})
				}
			}
			c.coordination = &io
			e := c.Send(context.Background(), "fictional spent attempt", adapter.ModeAuto)
			var no adapter.ErrNotStarted
			if e == nil {
				t.Fatal("cleanup hidden")
			}
			knownStart := errors.Is(e, errCursorTurnStarted) || strings.Contains(e.Error(), "cursor: turn started")
			if kind == "prelaunch" {
				if !errors.As(e, &no) || knownStart || deliveryCount(t, deliveries) != 0 {
					t.Fatal("prelaunch outcome misstated", e)
				}
			} else {
				if errors.As(e, &no) {
					t.Fatal("started outcome refunded", e)
				}
				if kind == "ambiguous" {
					if knownStart || !errors.Is(e, errCursorStartUnknown) {
						t.Fatal("ambiguous launch claimed success", e)
					}
				} else if !knownStart {
					t.Fatal("successful Start outcome missing", e)
				}
				waitFor(t, c.dir, Finished)
				if deliveryCount(t, deliveries) != 1 {
					t.Fatal("not actually started")
				}
			}
			wantOperation := kind != "admission"
			wantAdmission := kind != "operation"
			if errors.Is(e, errCursorCleanup) != wantOperation || errors.Is(e, admission.ErrCleanup) != wantAdmission {
				t.Fatal("guard cleanup information lost", e)
			}
		})
	}
}

func TestCursorAdmissionDirectStopDoesNotCancelPendingLaunch(t *testing.T) {
	c, capture, deliveries := operationFixture(t, cursorSuccess, "0", true)
	if e := os.MkdirAll(string(c.dir), 0700); e != nil {
		t.Fatal(e)
	}
	if e := c.dir.SaveSession(cursorSession); e != nil {
		t.Fatal(e)
	}
	if e := c.Send(context.Background(), "fictional first turn", adapter.ModeAuto); e != nil {
		t.Fatal(e)
	}
	checkDelivery := func(want int, prompt string) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for deliveryCount(t, deliveries) < want && time.Now().Before(until) {
			time.Sleep(time.Millisecond)
		}
		if count := deliveryCount(t, deliveries); count != want {
			t.Fatalf("got %d deliveries, want %d", count, want)
		}
		if got := readCursorCapture(t, capture); got.Prompt != prompt {
			t.Fatalf("unexpected prompt for delivery %d", want)
		}
		if count := deliveryCount(t, deliveries); count != want {
			t.Fatalf("after reading prompt got %d deliveries, want %d", count, want)
		}
	}
	checkDelivery(1, "fictional first turn")
	owner := NewCursor(c.cfg, string(c.dir))
	reached, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	defer release()
	owner.operationTest = func(at string, _ Status) {
		if at == "sampled" {
			close(reached)
			<-resume
		}
	}
	done := make(chan error, 1)
	go func() { _, e := owner.Observe(context.Background()); done <- e }()
	defer func() {
		release()
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			t.Error("stop owner stuck")
		}
	}()
	waitCoord(t, reached)
	waiting := make(chan struct{})
	var waitOnce sync.Once
	c.operationTest = func(at string, _ Status) {
		if at == "operation-wait" {
			waitOnce.Do(func() { close(waiting) })
		}
	}
	sent := make(chan error, 1)
	go func() { sent <- c.Send(context.Background(), "fictional future turn", adapter.ModeAuto) }()
	defer func() {
		release()
		select {
		case <-sent:
		case <-time.After(5 * time.Second):
			t.Error("pending launch stuck")
		}
	}()
	waitCoord(t, waiting)
	if e := c.Stop(context.Background()); e != nil {
		t.Fatal("owned stop blocked by admission", e)
	}
	waitFor(t, c.dir, Crashed)
	release()
	e := <-sent
	sent <- nil
	if e != nil {
		t.Fatal(e)
	}
	checkDelivery(2, "fictional future turn")
}

func TestCursorAdmissionObserveCleanupRetainsEvidence(t *testing.T) {
	c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
	c.dir = identityStoppedFixture(t, cursorSuccess, false)
	io := c.coordinationIO()
	release := io.releaseOperation
	io.releaseOperation = func(g *lock.Lock) error {
		if e := release(g); e != nil {
			t.Fatal(e)
		}
		return errors.New("fixture cleanup uncertainty")
	}
	c.coordination = &io
	obs, e := c.Observe(context.Background())
	if e == nil || obs.State != decide.Unknown || obs.ErrorClass != decide.ErrUnknown || obs.Evidence.Source != "cursor_events" {
		t.Fatal("actionable observation or lost evidence after cleanup uncertainty", obs, e)
	}
	if session, e := c.dir.InspectSession(); e != nil || session != cursorSession {
		t.Fatal("successful remember lost", session, e)
	}
	requireNoProvider(t, c, deliveries)
	g, e := c.operation()
	if e != nil {
		t.Fatal("fixture did not release actual ownership", e)
	}
	g.Release()
}
