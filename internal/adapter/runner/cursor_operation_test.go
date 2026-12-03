package runner

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/lock/admission"
)

func operationFixture(t *testing.T, output, exit string, wait bool) (*Cursor, string, string) {
	t.Helper()
	c, capture, _ := cursorFixture(t, output, exit, wait)
	deliveries := filepath.Join(c.cfg.Workdir, "deliveries")
	c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_DELIVERIES"] = deliveries
	versionReceipt(c)
	return c, capture, deliveries
}
func deliveryCount(t *testing.T, p string) int {
	t.Helper()
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(b)
}
func operationFree(t *testing.T, c *Cursor) {
	t.Helper()
	guard, err := lock.AcquireNamed(string(c.dir), lock.CursorOperation)
	if err != nil {
		t.Fatalf("operation ownership leaked: %v", err)
	}
	guard.Release()
}
func busyOperations(t *testing.T, c *Cursor) {
	t.Helper()
	other := NewCursor(c.cfg, string(c.dir))
	io := other.coordinationIO()
	io.budget = 20 * time.Millisecond
	other.coordination = &io
	obs, err := other.Observe(context.Background())
	if !errors.Is(err, errCursorOperationBusy) || obs.State != decide.Unknown || obs.ErrorClass != decide.ErrUnknown {
		t.Fatalf("observation crossed operation ownership: %+v %v", obs, err)
	}
	err = other.Send(context.Background(), "fictional competing prompt", adapter.ModeAuto)
	var none adapter.ErrNotStarted
	if !errors.As(err, &none) || (none.Reason != errCursorAdmissionBusy.Error() && none.Reason != "cursor: sender admission did not complete") {
		t.Fatalf("send crossed operation ownership: %v", err)
	}
}

func TestCursorOperationExcludesBothMethodsThroughPublication(t *testing.T) {
	for _, tc := range []struct {
		method, stage string
		stopped       bool
	}{
		{"observe", "sampled", false}, {"observe", "sampled", true}, {"observe", "remember", true},
		{"send", "sampled", false}, {"send", "remember", true}, {"send", "version", true}, {"send", "started", true},
	} {
		t.Run(tc.method+"/"+tc.stage+"/"+map[bool]string{true: "stopped", false: "first"}[tc.stopped], func(t *testing.T) {
			c, capture, deliveries := operationFixture(t, cursorSuccess, "0", false)
			if tc.stopped {
				c.dir = identityStoppedFixture(t, cursorSuccess, true)
			}
			reached, resume := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(resume) }) }
			t.Cleanup(release)
			c.operationTest = func(stage string, _ Status) {
				if stage == tc.stage {
					close(reached)
					<-resume
				}
			}
			result := make(chan error, 1)
			finished := make(chan struct{})
			go func() {
				defer close(finished)
				if tc.method == "send" {
					result <- c.Send(context.Background(), "fictional owner prompt", adapter.ModeAuto)
				} else {
					_, err := c.Observe(context.Background())
					result <- err
				}
			}()
			t.Cleanup(func() {
				release()
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
					t.Error("owner did not unwind")
				}
			})
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("owner did not reach interleaving")
			}
			// Only identity/provenance records are stable while a live wrapper may
			// write stdout/exit. The second adapter must not change any of these.
			before := map[string]string{}
			for _, name := range []string{"run.json", "session", cursorTurnVersionName} {
				b, err := os.ReadFile(c.dir.path(name))
				if err == nil {
					before[name] = string(b)
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
			busyOperations(t, c)
			after := map[string]string{}
			for _, name := range []string{"run.json", "session", cursorTurnVersionName} {
				b, err := os.ReadFile(c.dir.path(name))
				if err == nil {
					after[name] = string(b)
				} else if !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("contender changed identity/generation/version")
			}
			release()
			select {
			case err := <-result:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("owner failed to finish")
			}
			operationFree(t, c)
			if tc.method == "send" {
				waitFor(t, c.dir, Finished)
				if deliveryCount(t, deliveries) != 1 {
					t.Fatal("first-send contention duplicated delivery")
				}
				if got := readCursorCapture(t, capture); got.Prompt != "fictional owner prompt" {
					t.Fatal("competing prompt reached agent")
				}
				if b, err := os.ReadFile(c.dir.path(cursorTurnVersionName)); err != nil || string(b) != "2026.09.18-9a7762b\n" {
					t.Fatalf("wrong launch version: %q %v", b, err)
				}
				other := NewCursor(c.cfg, string(c.dir))
				if _, err := other.Observe(context.Background()); err != nil {
					t.Fatal(err)
				}
				if err := other.Send(context.Background(), "fictional next prompt", adapter.ModeAuto); err != nil {
					t.Fatal(err)
				}
				waitFor(t, c.dir, Finished)
				got := readCursorCapture(t, capture)
				if deliveryCount(t, deliveries) != 2 || got.Prompt != "fictional next prompt" || !strings.Contains(strings.Join(got.Args, " "), "--resume="+cursorSession) {
					t.Fatal("legitimate next send failed exact resume")
				}
			} else {
				if deliveryCount(t, deliveries) != 0 {
					t.Fatal("observation delivered a prompt")
				}
				if tc.stopped && c.dir.Session() != cursorSession {
					t.Fatal("observation lost initialized identity")
				}
			}
		})
	}
}

// Only post-admission owner Send cases use this allowance. The real functions
// and clock are copied unchanged; this is not a production timing assertion.
func postAdmissionOwner(t *testing.T, c *Cursor) {
	t.Helper()
	io := c.coordinationIO()
	if io.budget != time.Second {
		t.Fatalf("production admission default changed: %s", io.budget)
	}
	io.budget = 5 * time.Second
	c.coordination = &io
}

func requireOperationHeld(t *testing.T, c *Cursor, stage string) {
	t.Helper()
	probe, err := lock.AcquireNamed(string(c.dir), lock.CursorOperation)
	if probe != nil {
		release := probe.Release()
		t.Fatalf("operation ownership absent at %s: acquire=%v release=%v", stage, err, release)
	}
	if err != lock.ErrHeld {
		t.Fatalf("operation contention unknown at %s: %v", stage, err)
	}
}

func requireCursorGuardsFree(t *testing.T, c *Cursor) {
	t.Helper()
	a, err := admission.Acquire(context.Background(), string(c.dir))
	if err != nil || a == nil {
		t.Fatalf("admission ownership not free: %v", err)
	}
	o, err := lock.AcquireNamed(string(c.dir), lock.CursorOperation)
	if err != nil || o == nil {
		cleanup := a.Release().Err()
		t.Fatalf("operation ownership not free: %v; admission cleanup=%v", err, cleanup)
	}
	operationErr := o.Release()
	admissionErr := a.Release().Err()
	if operationErr != nil || admissionErr != nil {
		t.Fatalf("guard probe cleanup: operation=%v admission=%v", operationErr, admissionErr)
	}
}

func TestCursorOperationHeldInsideSessionPublication(t *testing.T) {
	for _, method := range []string{"observe", "send"} {
		t.Run(method, func(t *testing.T) {
			c, capture, deliveries := operationFixture(t, cursorSuccess, "0", false)
			c.dir = identityStoppedFixture(t, cursorSuccess, true)
			if method == "send" {
				postAdmissionOwner(t, c)
			}
			var receipts []string
			c.operationTest = func(stage string, _ Status) {
				if stage == "work-admitted" || stage == "remember" {
					receipts = append(receipts, stage)
				}
			}
			original := saveCursorSession
			t.Cleanup(func() { saveCursorSession = original })
			saveCursorSession = func(dir Dir, id string) error {
				receipts = append(receipts, "save-entered")
				before := sendRecords(t, dir)
				busyOperations(t, c)
				if !reflect.DeepEqual(before, sendRecords(t, dir)) {
					t.Fatal("contender wrote before strict session publication")
				}
				requireOperationHeld(t, c, "before real save")
				if err := original(dir, id); err != nil {
					return err
				}
				requireOperationHeld(t, c, "after real save")
				after := sendRecords(t, dir)
				busyOperations(t, c)
				if !reflect.DeepEqual(after, sendRecords(t, dir)) {
					t.Fatal("contender wrote after strict session publication")
				}
				receipts = append(receipts, "save-completed")
				return nil
			}
			var err error
			if method == "observe" {
				_, err = c.Observe(context.Background())
			} else {
				err = c.Send(context.Background(), "fictional resume", adapter.ModeAuto)
			}
			wantReceipts := []string{"remember", "save-entered", "save-completed"}
			if method == "send" {
				wantReceipts = append([]string{"work-admitted"}, wantReceipts...)
			}
			if !reflect.DeepEqual(receipts, wantReceipts) {
				t.Fatalf("publication stages not reached in order: got=%v want=%v outcome=%v", receipts, wantReceipts, err)
			}
			if err != nil {
				t.Fatalf("publication operation failed after required stages: %v", err)
			}
			b, err := os.ReadFile(c.dir.path("session"))
			if err != nil || string(b) != cursorSession+"\n" {
				t.Fatalf("wrong saved identity: %q %v", b, err)
			}
			requireCursorGuardsFree(t, c)
			want := 0
			if method == "send" {
				want = 1
				waitFor(t, c.dir, Finished)
				got := readCursorCapture(t, capture)
				argv := []string{"-p", "--output-format", "stream-json", "--model", "example-model", "--resume=" + cursorSession}
				if got.Prompt != "fictional resume" || !reflect.DeepEqual(got.Args, argv) {
					t.Fatalf("wrong intended resume: prompt=%q argv=%q", got.Prompt, got.Args)
				}
			}
			if deliveryCount(t, deliveries) != want {
				t.Fatal("publication contention delivered extra prompt")
			}
		})
	}
}

func TestCursorOperationGenerationReplacementRefuses(t *testing.T) {
	for _, tc := range []struct {
		method, stage string
		stopped       bool
	}{
		{"observe", "sampled", false}, {"observe", "remember", true},
		{"send", "sampled", false}, {"send", "remember", true}, {"send", "version", false},
	} {
		t.Run(tc.method+"/"+tc.stage, func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
			if tc.stopped {
				c.dir = identityStoppedFixture(t, cursorSuccess, true)
			}
			if tc.method == "send" {
				postAdmissionOwner(t, c)
			}
			var receipts []string
			var replacement map[string]string
			c.operationTest = func(stage string, _ Status) {
				if stage == "work-admitted" {
					receipts = append(receipts, stage)
				}
				if stage != tc.stage {
					return
				}
				receipts = append(receipts, "replacement-entered")
				if tc.stage == "version" {
					b, err := os.ReadFile(versionReceipt(c))
					if err != nil || len(b) == 0 {
						t.Fatalf("version replacement preceded query: %v", err)
					}
				}
				// Intentionally bypass operation ownership to test defensive detection.
				if err := os.MkdirAll(string(c.dir), 0700); err != nil {
					t.Fatal(err)
				}
				if err := c.dir.saveRecord(Record{StopKey: "fictional-replacement", Liveness: livenessLock, StartedAt: time.Now().UTC()}); err != nil {
					t.Fatal(err)
				}
				if err := c.dir.SaveSession("00000000-0000-4000-8000-0000000000c2"); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(c.dir.path(cursorTurnVersionName), []byte("2099.02.02-abcde12\n"), 0600); err != nil {
					t.Fatal(err)
				}
				replacement = sendRecords(t, c.dir)
				receipts = append(receipts, "replacement-written")
			}
			var err error
			if tc.method == "observe" {
				var obs decide.Observation
				obs, err = c.Observe(context.Background())
				if obs.State != decide.Unknown || obs.ErrorClass != decide.ErrUnknown {
					t.Fatalf("stale observation: %+v", obs)
				}
			} else {
				err = c.Send(context.Background(), "fictional stale prompt", adapter.ModeAuto)
			}
			wantReceipts := []string{"replacement-entered", "replacement-written"}
			if tc.method == "send" {
				wantReceipts = append([]string{"work-admitted"}, wantReceipts...)
			}
			if !reflect.DeepEqual(receipts, wantReceipts) {
				t.Fatalf("replacement stage %s not reached in order: got=%v want=%v outcome=%v", tc.stage, receipts, wantReceipts, err)
			}
			if !errors.Is(err, errSuperseded) {
				t.Fatalf("generation replacement not refused: %v", err)
			}
			if replacement == nil || !reflect.DeepEqual(replacement, sendRecords(t, c.dir)) {
				t.Fatal("stale operation mutated replacement records")
			}
			if deliveryCount(t, deliveries) != 0 {
				t.Fatal("stale send delivered prompt")
			}
			if tc.stage != "version" {
				if _, err := os.Stat(versionReceipt(c)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("stale operation queried version")
				}
			}
			requireCursorGuardsFree(t, c)
		})
	}
}

func TestCursorOperationExpiryAfterRealAcquisition(t *testing.T) {
	c, capture, deliveries := operationFixture(t, cursorSuccess, "0", false)
	c.dir = identityStoppedFixture(t, cursorSuccess, true)
	before := sendRecords(t, c.dir)
	io := c.coordinationIO()
	if io.budget != time.Second {
		t.Fatalf("production admission default changed: %s", io.budget)
	}
	logicalNow := time.Now()
	io.now = func() time.Time { return logicalNow }
	operation := io.operation
	injected := false
	io.operation = func() (*lock.Lock, error) {
		o, err := operation()
		if err == nil && o != nil {
			injected = true
			logicalNow = logicalNow.Add(io.budget + time.Nanosecond)
		}
		return o, err
	}
	c.coordination = &io
	var receipts []string
	c.operationTest = func(stage string, _ Status) {
		receipts = append(receipts, stage)
		if stage != "admission-owned" && stage != "operation-acquired" {
			t.Fatalf("expired admission reached forbidden stage %s", stage)
		}
	}
	err := c.Send(context.Background(), "fictional expired prompt", adapter.ModeAuto)
	if !injected || !reflect.DeepEqual(receipts, []string{"admission-owned", "operation-acquired"}) {
		t.Fatalf("expiry injection not reached: injected=%t stages=%v outcome=%v", injected, receipts, err)
	}
	var none adapter.ErrNotStarted
	if !errors.As(err, &none) || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expired admission was not typed no-start/deadline: %v", err)
	}
	if !reflect.DeepEqual(before, sendRecords(t, c.dir)) {
		t.Fatal("expired admission changed turn records")
	}
	for _, path := range []string{capture, versionReceipt(c)} {
		if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("expired admission reached version/provider")
		}
	}
	if deliveryCount(t, deliveries) != 0 {
		t.Fatal("expired admission delivered prompt")
	}
	requireCursorGuardsFree(t, c)
}

func TestCursorOperationStopAvailableDuringFinalPublication(t *testing.T) {
	for _, delayed := range []bool{false, true} {
		t.Run(map[bool]string{false: "ordinary", true: "ack-before-termination"}[delayed], func(t *testing.T) {
			c, _, deliveries := operationFixture(t, cursorSuccess, "0", true)
			barrier := filepath.Join(c.cfg.Workdir, "stop-barrier")
			if delayed {
				c.cfg.Env["KEEPGOING_TEST_WRAPPER"] = "cursor-stop-barrier"
				c.cfg.Env["KEEPGOING_TEST_STOP_BARRIER"] = barrier
			}
			reached, resume := make(chan struct{}), make(chan struct{})
			var once sync.Once
			release := func() { once.Do(func() { close(resume) }) }
			releaseTermination := func() {
				if err := os.WriteFile(barrier+".release", nil, 0600); err != nil {
					t.Error(err)
				}
			}
			c.operationTest = func(stage string, _ Status) {
				if stage == "started" {
					close(reached)
					<-resume
				}
			}
			done, finished := make(chan error, 1), make(chan struct{})
			t.Cleanup(func() {
				// Unblock only our owned fixtures even when a negative control
				// fails before Stop or settlement. Never leave Send behind.
				releaseTermination()
				_ = os.WriteFile(c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_WAIT"], nil, 0600)
				release()
				select {
				case <-finished:
				case <-time.After(10 * time.Second):
					t.Error("send did not unwind")
				}
				deadline := time.Now().Add(10 * time.Second)
				for {
					st, err := c.dir.Status()
					if err != nil || st.Phase != Running {
						break
					}
					if time.Now().After(deadline) {
						t.Error("owned fixture wrapper did not settle during cleanup")
						break
					}
					time.Sleep(20 * time.Millisecond)
				}
			})
			go func() {
				defer close(finished)
				done <- c.Send(context.Background(), "fictional running task", adapter.ModeAuto)
			}()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("turn not started")
			}
			// Start's wrapper handshake is not an agent-delivery receipt.
			deadlineDelivery := time.Now().Add(10 * time.Second)
			for deliveryCount(t, deliveries) == 0 {
				if time.Now().After(deadlineDelivery) {
					t.Fatal("agent delivery not observed")
				}
				time.Sleep(20 * time.Millisecond)
			}
			if deliveryCount(t, deliveries) != 1 {
				t.Fatal("first turn was not delivered exactly once")
			}
			running, err := c.dir.Status()
			if err != nil || running.Phase != Running {
				t.Fatal("owned turn not running", running, err)
			}
			busyOperations(t, c)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			if err := NewCursor(c.cfg, string(c.dir)).Stop(ctx); err != nil {
				t.Fatal(err)
			}
			request, requestErr := readStopMessage(c.dir.path("stop-request.json"))
			ack, ackErr := readStopMessage(c.dir.path("stop-ack.json"))
			if requestErr != nil || ackErr != nil || request != ack || request.Key != running.Record.StopKey {
				t.Fatal("Stop did not receive this owned turn's acknowledgement", requestErr, ackErr)
			}
			if delayed {
				receipt(t, barrier)
				st, err := c.dir.Status()
				if err != nil || st.Phase != Running || st.ExitCodeKnown {
					t.Fatal("acknowledgement incorrectly required settled exit", st, err)
				}
			}
			// Acknowledgement is acceptance, not termination. Let the owned
			// stop proceed, then require actual settlement while A/O and final
			// publication remain blocked. Do not retry Stop or enlarge its wait.
			releaseTermination()
			deadline := time.Now().Add(10 * time.Second)
			for {
				st, err := c.dir.Status()
				if err != nil || !reflect.DeepEqual(st.Record, running.Record) {
					t.Fatal("stopped generation changed", st, err)
				}
				if st.Phase != Running {
					if st.Phase != Crashed || st.ExitCodeKnown {
						t.Fatal("stopped turn was treated as completed", st)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("owned stop did not settle while publication was blocked", st)
				}
				time.Sleep(20 * time.Millisecond)
			}
			if _, err := os.Stat(c.dir.path("exit")); !os.IsNotExist(err) {
				t.Fatal("stopped turn published an exit", err)
			}
			if deliveryCount(t, deliveries) != 1 {
				t.Fatal("stop changed delivery count")
			}
			select {
			case <-finished:
				t.Fatal("send escaped final publication barrier")
			default:
			}
			busyOperations(t, c)
			release()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("send did not finish")
			}
			operationFree(t, c)
			if state, err := admission.Query(context.Background(), string(c.dir)); err != nil || state != admission.Free {
				t.Fatal("admission ownership leaked", state, err)
			}
		})
	}
}

func TestCursorOperationFailuresReleaseAndPreserveEvidence(t *testing.T) {
	for _, kind := range []string{"remove", "write", "version", "save-observe", "save-send", "gate", "start", "output", "missing-output", "record", "turn-held"} {
		t.Run(kind, func(t *testing.T) {
			c, capture, deliveries := operationFixture(t, "", "1", false)
			oldRemove, oldPublish, oldSave := removeCursorVersion, publishCursorVersion, saveCursorSession
			t.Cleanup(func() { removeCursorVersion, publishCursorVersion, saveCursorSession = oldRemove, oldPublish, oldSave })
			fault := errors.New("fictional IO failure")
			if kind == "save-observe" || kind == "save-send" || kind == "start" || kind == "turn-held" || kind == "output" || kind == "missing-output" {
				c.dir = identityStoppedFixture(t, cursorSuccess, true)
			}
			if err := os.MkdirAll(string(c.dir), 0700); err != nil {
				t.Fatal(err)
			}
			oldVersion := []byte("2026.09.18-9a7762b\n")
			if err := os.WriteFile(c.dir.path(cursorTurnVersionName), oldVersion, 0600); err != nil {
				t.Fatal(err)
			}
			switch kind {
			case "remove":
				removeCursorVersion = func(string) error { return fault }
			case "write":
				publishCursorVersion = func(string, []byte) error { return fault }
			case "version":
				c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION"] = "fail"
			case "save-observe", "save-send":
				saveCursorSession = func(Dir, string) error { return fault }
			case "gate":
				c.dir = identityStoppedFixture(t, "", true)
				if err := os.WriteFile(c.dir.path("exit"), []byte("2\n"), 0600); err != nil {
					t.Fatal(err)
				}
			case "start":
				c.cfg.Workdir = filepath.Join(c.cfg.Workdir, "nonexistent-workdir")
			case "output":
				if err := os.WriteFile(c.dir.path("stdout"), bytes.Repeat([]byte("x"), cursorMaxOutput+1), 0600); err != nil {
					t.Fatal(err)
				}
			case "missing-output":
				if err := os.Remove(c.dir.path("stdout")); err != nil {
					t.Fatal(err)
				}
			case "record":
				if err := os.WriteFile(c.dir.path("run.json"), []byte("{"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var turn *lock.Lock
			if kind == "turn-held" {
				var err error
				turn, err = lock.AcquireNamed(string(c.dir), turnLock)
				if err != nil {
					t.Fatal(err)
				}
				defer turn.Release()
			}
			before := sendRecords(t, c.dir)
			var err error
			if kind == "save-observe" || kind == "output" || kind == "missing-output" || kind == "record" {
				var obs decide.Observation
				obs, err = c.Observe(context.Background())
				if kind == "missing-output" && (obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown) {
					t.Fatalf("missing output was inferred healthy: %+v", obs)
				}
			} else {
				err = c.Send(context.Background(), "fictional fault task", adapter.ModeAuto)
			}
			if kind == "write" || kind == "version" {
				if err != nil {
					t.Fatalf("version evidence failure wrongly refused admitted launch: %v", err)
				}
				waitFor(t, c.dir, Finished)
				if deliveryCount(t, deliveries) != 1 {
					t.Fatal("admitted launch not delivered")
				}
				if _, err := os.Stat(c.dir.path(cursorTurnVersionName)); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("old marker survived invalidation")
				}
				after := sendRecords(t, c.dir)
				if err := NewCursor(c.cfg, string(c.dir)).Send(context.Background(), "fictional forbidden retry", adapter.ModeAuto); err == nil {
					t.Fatal("missing version authorized fresh retry")
				}
				if deliveryCount(t, deliveries) != 1 || !reflect.DeepEqual(after, sendRecords(t, c.dir)) {
					t.Fatal("conservative retry changed state/delivery")
				}
			} else {
				if err == nil && kind != "missing-output" {
					t.Fatal("failure ignored")
				}
				if deliveryCount(t, deliveries) != 0 {
					t.Fatal("failed operation delivered prompt")
				}
				if _, err := os.Stat(capture); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("failed operation started CLI turn")
				}
				if kind == "start" {
					after := sendRecords(t, c.dir)
					if after["run.json"] != before["run.json"] || after["session"] != cursorSession+"\n" {
						t.Fatal("failed Start corrupted prior generation/identity")
					}
					if _, ok := after[cursorTurnVersionName]; ok {
						t.Fatal("failed Start restored prior version marker")
					}
				} else if !reflect.DeepEqual(before, sendRecords(t, c.dir)) {
					t.Fatal("refusal mutated prior records")
				}
			}
			if turn != nil {
				turn.Release()
			}
			operationFree(t, c)
			// Reconstruction can observe an error, but never a leaked busy guard.
			_, err = NewCursor(c.cfg, string(c.dir)).Observe(context.Background())
			if errors.Is(err, errCursorOperationBusy) {
				t.Fatal("reconstruction stuck busy")
			}
		})
	}
}

func TestCursorOperationHeldInsideVersionPublication(t *testing.T) {
	c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
	original := publishCursorVersion
	t.Cleanup(func() { publishCursorVersion = original })
	checked := false
	publishCursorVersion = func(path string, b []byte) error {
		busyOperations(t, c)
		if err := original(path, b); err != nil {
			return err
		}
		busyOperations(t, c)
		actual, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(actual, b) {
			t.Fatal("publication bytes changed during ownership")
		}
		checked = true
		return nil
	}
	if err := c.Send(context.Background(), "fictional publication task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c.dir, Finished)
	if !checked || deliveryCount(t, deliveries) != 1 || c.turnVersion() != "2026.09.18-9a7762b" {
		t.Fatal("version publication was not isolated")
	}
	operationFree(t, c)
}

func TestCursorOperationStopDoesNotCancelFutureLaunch(t *testing.T) {
	c, _, deliveries := operationFixture(t, cursorSuccess, "0", false)
	reached, resume := make(chan struct{}), make(chan struct{})
	var once sync.Once
	release := func() { once.Do(func() { close(resume) }) }
	finished := make(chan struct{})
	result := make(chan error, 1)
	c.operationTest = func(stage string, _ Status) {
		if stage == "version" {
			close(reached)
			<-resume
		}
	}
	go func() {
		defer close(finished)
		result <- c.Send(context.Background(), "fictional prelaunch task", adapter.ModeAuto)
	}()
	t.Cleanup(func() {
		release()
		select {
		case <-finished:
		case <-time.After(10 * time.Second):
			t.Error("prelaunch send did not unwind")
		}
	})
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("version query not reached")
	}
	if err := NewCursor(c.cfg, string(c.dir)).Stop(context.Background()); err != nil {
		t.Fatal(err)
	}
	if deliveryCount(t, deliveries) != 0 {
		t.Fatal("fixture already launched")
	}
	release()
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("send did not finish")
	}
	waitFor(t, c.dir, Finished)
	if deliveryCount(t, deliveries) != 1 {
		t.Fatal("Stop gained unsupported future-launch cancellation")
	}
	operationFree(t, c)
}
