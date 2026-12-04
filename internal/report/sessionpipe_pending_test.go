package report

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"github.com/looptender/looptender/internal/config"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/lock"
)

func pendingFixture(t *testing.T) (*Webhook, *int, *time.Time) {
	t.Helper()
	if !pendingSupported() {
		t.Skip("pending mode supported only on Darwin/Linux")
	}
	posts := 0
	srv := pipeReceiver(t, "dynamic", func(*http.Request, pipeBatch) { posts++ })
	c := pipeConfig(t, srv.URL)
	c.Delivery = "pending"
	w, e := New(c)
	if e != nil {
		t.Fatal(e)
	}
	w.stateDir = t.TempDir()
	at := time.Now().UTC()
	w.now = func() time.Time { return at }
	if e = os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), []byte(`{"version":1,"id":"00112233445566778899aabbccddeeff","next":1}`), 0600); e != nil {
		t.Fatal(e)
	}
	if e = savePipeGate(w.stateDir, "ready"); e != nil {
		t.Fatal(e)
	}
	return w, &posts, &at
}
func pendingLoad(t *testing.T, w *Webhook) pendingRecord {
	t.Helper()
	r, e := loadPipeJournal(w.stateDir)
	if e != nil {
		t.Fatal(e)
	}
	return r
}
func pendingUnknown(t *testing.T, w *Webhook) {
	t.Helper()
	client := w.client
	w.client = &http.Client{Transport: pipeGateTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == "GET" {
			return client.Do(r)
		}
		return nil, errors.New("fictional lost response")
	})}
	if e := w.Report(context.Background(), Event{Type: "await_user"}); !errors.Is(e, ErrNoRetry) {
		t.Fatal(e)
	}
	w.client = client
}
func TestSessionpipePendingUpgradeAndAccepted(t *testing.T) {
	w, posts, _ := pendingFixture(t)
	before := pendingLoad(t, w)
	if e := w.Report(context.Background(), Event{Type: "await_user", Text: "FICTIONAL_PRIVATE_NOTE"}); e != nil {
		t.Fatal(e)
	}
	r := pendingLoad(t, w)
	if *posts != 1 || r.journal.Version != 2 || r.journal.Pending != nil || r.journal.ID != before.journal.ID || r.journal.Next != 3 || r.journal.Generation != 5 {
		t.Fatalf("posts=%d state=%+v", *posts, r.journal)
	}
	if bytes.Contains(r.raw, []byte("FICTIONAL_PRIVATE_NOTE")) {
		t.Fatal("privacy")
	}
	// An older/default sender must refuse even an empty v2 before discovery.
	w.cfg.Delivery = ""
	w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) { t.Fatal("downgrade network"); return nil, nil })}
	if e := w.Report(context.Background(), Event{Type: "complete"}); e == nil {
		t.Fatal("downgrade accepted")
	}
}
func TestSessionpipePendingUnknownExplicitReplay(t *testing.T) {
	w, posts, now := pendingFixture(t)
	pendingUnknown(t, w)
	r := pendingLoad(t, w)
	body := append([]byte(nil), r.journal.Pending.Body...)
	next := r.journal.Next
	before := append([]byte(nil), r.raw...)
	if e := w.Report(context.Background(), Event{Type: "complete"}); !errors.Is(e, ErrNoRetry) {
		t.Fatal(e)
	}
	if !bytes.Equal(before, pendingLoad(t, w).raw) {
		t.Fatal("occupied slot changed")
	}
	if e := w.pendingReport(context.Background(), nil, nil); e == nil || *posts != 0 {
		t.Fatal("backoff bypass")
	}
	*now = now.Add(3 * time.Second)
	w.client = &http.Client{Transport: pipeGateTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return http.DefaultClient.Do(req)
		}
		b, _ := io.ReadAll(req.Body)
		if !bytes.Equal(b, body) {
			t.Fatal("regenerated payload")
		}
		*posts++
		return &http.Response{StatusCode: 202, Body: io.NopCloser(strings.NewReader(pipeAck)), Header: make(http.Header)}, nil
	})}
	if e := w.pendingReport(context.Background(), nil, nil); e != nil {
		t.Fatal(e)
	}
	r = pendingLoad(t, w)
	if *posts != 1 || r.journal.Pending != nil || r.journal.Next != next {
		t.Fatalf("replay posts=%d %+v", *posts, r.journal)
	}
}
func TestSessionpipePendingMissingStageAndGateRefuse(t *testing.T) {
	for _, what := range []string{"target", "gate", "stage", "unsafe_target", "corrupt_gate", "legacy_pending"} {
		t.Run(what, func(t *testing.T) {
			w, _, _ := pendingFixture(t)
			switch what {
			case "target":
				os.Remove(filepath.Join(w.stateDir, sessionpipeFile))
			case "gate":
				os.Remove(filepath.Join(w.stateDir, SessionpipeGateFile))
			case "stage":
				os.WriteFile(filepath.Join(w.stateDir, pendingStage), []byte("torn"), 0600)
			case "unsafe_target":
				os.Remove(filepath.Join(w.stateDir, sessionpipeFile))
				os.Symlink("fictional-missing", filepath.Join(w.stateDir, sessionpipeFile))
			case "corrupt_gate":
				os.WriteFile(filepath.Join(w.stateDir, SessionpipeGateFile), []byte("{"), 0600)
			case "legacy_pending":
				savePipeGate(w.stateDir, "pending")
			}
			w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) {
				t.Fatal("refused evidence reached network")
				return nil, nil
			})}
			if e := w.Report(context.Background(), Event{Type: "complete"}); e == nil {
				t.Fatal("not refused")
			}
		})
	}
}
func TestSessionpipePendingStrictACK(t *testing.T) {
	good := `{"accepted":1,"duplicates":1,"rejected":[],"max_tier":0}`
	if strictPipeACK(strings.NewReader(good), 2) != nil {
		t.Fatal("valid mixed ACK")
	}
	for _, s := range []string{`{"accepted":0,"Accepted":2,"duplicates":0,"rejected":[],"max_tier":0}`, `{"accepted":0,"accepted":2,"duplicates":0,"rejected":[],"max_tier":0}`, `{"accepted":null,"duplicates":2,"rejected":[],"max_tier":0}`, `{"accepted":2,"duplicates":0,"rejected":null,"max_tier":0}`, `{"accepted":2,"duplicates":0,"rejected":[],"max_tier":0} {}`, `{"accepted":2,"duplicates":0,"rejected":[{}],"max_tier":0}`, `{"accepted":-1,"duplicates":3,"rejected":[],"max_tier":0}`, `{"accepted":2,"duplicates":0,"max_tier":0}`} {
		if strictPipeACK(strings.NewReader(s), 2) == nil {
			t.Fatalf("accepted %s", s)
		}
	}
}
func TestSessionpipePendingUnpersistedResponseRestartsUnknown(t *testing.T) {
	for _, status := range []int{401, 400, 202} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			w, _, now := pendingFixture(t)
			client := w.client
			ops := normalPendingIO()
			ops.write = func(f *os.File, b []byte) error {
				if bytes.Contains(b, []byte(`"auth":true`)) || bytes.Contains(b, []byte(`"protocol":true`)) {
					return errors.New("fictional block publication failure")
				}
				return normalPendingIO().write(f, b)
			}
			w.pendingIO = &ops
			w.client = &http.Client{Transport: pipeGateTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return client.Do(r)
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"bad":true}`))}, nil
			})}
			if e := w.Report(context.Background(), Event{Type: "await_user"}); !errors.Is(e, ErrNoRetry) {
				t.Fatal(e)
			}
			r := pendingLoad(t, w)
			p := r.journal.Pending
			if p.Phase != "uncertain" || p.Auth || p.Protocol || !noPendingStage(w.stateDir) {
				t.Fatalf("unpersisted response claimed durable %+v", p)
			}
			// New receiver object simulates restart: no process-local block survives.
			fresh, e := New(w.cfg)
			if e != nil {
				t.Fatal(e)
			}
			fresh.stateDir = w.stateDir
			*now = now.Add(3 * time.Second)
			fresh.now = w.now
			if e = fresh.pendingReport(context.Background(), nil, nil); e != nil {
				t.Fatal(e)
			}
			if pendingLoad(t, fresh).journal.Pending != nil {
				t.Fatal("explicit retry not settled")
			}
		})
	}
}
func TestSessionpipePendingDurableBlocksAndResume(t *testing.T) {
	for _, status := range []int{401, 400} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			w, _, now := pendingFixture(t)
			client := w.client
			w.client = &http.Client{Transport: pipeGateTransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == "GET" {
					return client.Do(r)
				}
				return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(""))}, nil
			})}
			_ = w.Report(context.Background(), Event{Type: "error"})
			r := pendingLoad(t, w)
			beforeBody := append([]byte(nil), r.journal.Pending.Body...)
			*now = now.Add(3 * time.Second)
			w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) { t.Fatal("durable block bypassed"); return nil, nil })}
			if e := w.pendingReport(context.Background(), nil, nil); e == nil {
				t.Fatal("block absent")
			}
			if e := ResumeSessionpipePending(w.stateDir); e != nil {
				t.Fatal(e)
			}
			p := pendingLoad(t, w).journal.Pending
			if !bytes.Equal(p.Body, beforeBody) || p.Attempts != 1 || p.Auth || p.Protocol != (status == 400) {
				t.Fatalf("resume erased restrictions %+v", p)
			}
			savePipeGate(w.stateDir, "pending")
			if e := ResumeSessionpipePending(w.stateDir); e == nil {
				t.Fatal("legacy pending treated as replayable")
			}
		})
	}
}
func TestSessionpipePendingAcceptedClearFailureNeverPOSTs(t *testing.T) {
	w, posts, now := pendingFixture(t)
	ops := normalPendingIO()
	ops.write = func(f *os.File, b []byte) error {
		var j pipeJournal
		json.Unmarshal(b, &j)
		if j.Generation >= 5 && j.Pending == nil {
			return errors.New("fictional clear failure")
		}
		return normalPendingIO().write(f, b)
	}
	w.pendingIO = &ops
	if e := w.Report(context.Background(), Event{Type: "complete"}); !errors.Is(e, ErrSessionpipeAccepted) || !errors.Is(e, ErrNoRetry) {
		t.Fatal(e)
	}
	r := pendingLoad(t, w)
	if *posts != 1 || r.journal.Pending.Phase != "accepted" {
		t.Fatal("accepted evidence missing")
	}
	// Even restrictive legacy gate and expiry/attempt limits cannot resend it.
	savePipeGate(w.stateDir, "unauthorized")
	*now = now.Add(48 * time.Hour)
	w.pendingIO = nil
	w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) { t.Fatal("accepted target POSTed"); return nil, nil })}
	if e := w.pendingReport(context.Background(), nil, nil); e != nil {
		t.Fatal(e)
	}
	g, _ := LoadSessionpipeGate(w.stateDir)
	if g.Status != "unauthorized" || pendingLoad(t, w).journal.Pending != nil {
		t.Fatal("local settlement changed gate")
	}
}
func TestSessionpipePendingConsumedStageErrorReconciles(t *testing.T) {
	w, posts, now := pendingFixture(t)
	ops := normalPendingIO()
	ops.replace = func(a, b string) error {
		if e := os.Rename(a, b); e != nil {
			return e
		}
		return errors.New("fictional consumed-stage error")
	}
	w.pendingIO = &ops
	if e := w.Report(context.Background(), Event{Type: "error"}); e == nil || *posts != 0 {
		t.Fatal("network after replace error")
	}
	r := pendingLoad(t, w)
	if r.journal.Version != 2 || r.journal.Generation != 1 || !noPendingStage(w.stateDir) {
		t.Fatal("committed upgrade not observable")
	}
	// An interrupted upgrade has no pending event to replay; later new Report
	// can enqueue normally. A consumed prepared commit is explicitly flushable.
	w.pendingIO = nil
	pendingUnknown(t, w)
	*now = now.Add(3 * time.Second)
	if e := w.pendingReport(context.Background(), nil, nil); e != nil {
		t.Fatal(e)
	}
}
func TestSessionpipePendingBoundsAndLocks(t *testing.T) {
	for _, kind := range []string{"age", "attempts", "rollback", "lock", "canceled"} {
		t.Run(kind, func(t *testing.T) {
			w, posts, now := pendingFixture(t)
			pendingUnknown(t, w)
			r := pendingLoad(t, w)
			ctx := context.Background()
			switch kind {
			case "age":
				*now = now.Add(24 * time.Hour)
			case "rollback":
				*now = now.Add(-time.Second)
			case "attempts":
				r.journal.Pending.Attempts = 16
				_, e := publishPending(w.stateDir, r, r.journal, normalPendingIO())
				if e != nil {
					t.Fatal(e)
				}
			case "lock":
				l, e := lock.AcquireNamed(w.stateDir, SessionpipeLock)
				if e != nil {
					t.Fatal(e)
				}
				defer l.Release()
			case "canceled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) { t.Fatal("bound reached network"); return nil, nil })}
			if e := w.pendingReport(ctx, nil, nil); e == nil || *posts != 0 {
				t.Fatal("bound bypass")
			}
		})
	}
}
func TestSessionpipePendingPlatform(t *testing.T) {
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		return
	}
	c := pipeConfig(t, "http://127.0.0.1")
	c.Delivery = "pending"
	c.SecretFile = filepath.Join(t.TempDir(), "missing")
	if _, e := New(c); !errors.Is(e, ErrSessionpipePlatform) {
		t.Fatal(e)
	}
	dir := filepath.Join(t.TempDir(), "absent")
	r, _ := NewRecorded(c, dir)
	if e := r.Report(context.Background(), Event{Type: "error"}); !errors.Is(e, ErrSessionpipePlatform) {
		t.Fatal(e)
	}
	if _, e := os.Stat(dir); !os.IsNotExist(e) {
		t.Fatal("unsupported mode touched state")
	}
}

func TestSessionpipePendingPublisherFailures(t *testing.T) {
	for _, kind := range []string{"write", "sync", "close", "remove", "replace", "consumed_prepared", "changed_stage", "changed_target", "readback"} {
		t.Run(kind, func(t *testing.T) {
			w, posts, _ := pendingFixture(t)
			ops := normalPendingIO()
			base := ops
			switch kind {
			case "write", "remove":
				ops.write = func(*os.File, []byte) error { return errors.New("fictional write failure") }
				if kind == "remove" {
					ops.remove = func(string) error { return errors.New("fictional cleanup unknown") }
				}
			case "sync":
				ops.sync = func(*os.File) error { return errors.New("fictional sync failure") }
			case "close":
				ops.close = func(f *os.File) error { _ = f.Close(); return errors.New("fictional close failure") }
			case "replace":
				ops.replace = func(string, string) error { return errors.New("fictional replace uncertainty") }
			case "consumed_prepared":
				ops.replace = func(a, b string) error {
					raw, _ := os.ReadFile(a)
					var j pipeJournal
					json.Unmarshal(raw, &j)
					if e := base.replace(a, b); e != nil {
						return e
					}
					if j.Pending != nil && j.Pending.Phase == "prepared" {
						return errors.New("fictional consumed prepared error")
					}
					return nil
				}
			case "changed_stage":
				ops.point = func(point string) {
					if point == "stage_closed" {
						path := filepath.Join(w.stateDir, pendingStage)
						_ = os.Rename(path, path+".retained")
						_ = os.WriteFile(path, []byte("foreign-stage"), 0600)
					}
				}
			case "changed_target":
				ops.point = func(point string) {
					if point == "stage_created" {
						_ = os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), []byte("foreign-target"), 0600)
					}
				}
			case "readback":
				ops.point = func(point string) {
					if point == "replaced" {
						_ = os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), []byte("corrupt-target"), 0600)
					}
				}
			}
			w.pendingIO = &ops
			if e := w.Report(context.Background(), Event{Type: "error"}); e == nil || *posts != 0 {
				t.Fatalf("failure network=%d err=%v", *posts, e)
			}
			switch kind {
			case "write", "sync", "close":
				if !noPendingStage(w.stateDir) {
					t.Fatal("known owned prepublication stage not cleaned")
				}
				w.pendingIO = nil
				if e := w.Report(context.Background(), Event{Type: "error"}); e != nil {
					t.Fatal(e)
				}
			case "consumed_prepared":
				r := pendingLoad(t, w)
				if r.journal.Pending == nil || r.journal.Pending.Phase != "prepared" {
					t.Fatal("committed prepared state absent")
				}
				w.pendingIO = nil
				if e := w.pendingReport(context.Background(), nil, nil); e != nil || *posts != 1 {
					t.Fatalf("reconcile %d %v", *posts, e)
				}
			default:
				w.pendingIO = nil
				w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) {
					t.Fatal("unknown evidence reached network")
					return nil, nil
				})}
				if e := w.pendingReport(context.Background(), nil, nil); e == nil {
					t.Fatal("unknown not blocked")
				}
			}
		})
	}
}

func TestSessionpipePendingAcceptedPersistenceFailureIsNotNotSent(t *testing.T) {
	w, posts, now := pendingFixture(t)
	ops := normalPendingIO()
	ops.write = func(f *os.File, b []byte) error {
		if bytes.Contains(b, []byte(`"phase":"accepted"`)) {
			return errors.New("fictional acceptance journal failure")
		}
		return normalPendingIO().write(f, b)
	}
	w.pendingIO = &ops
	if e := w.Report(context.Background(), Event{Type: "complete"}); !errors.Is(e, ErrSessionpipeAccepted) || !errors.Is(e, ErrNoRetry) {
		t.Fatal(e)
	}
	r := pendingLoad(t, w)
	if *posts != 1 || r.journal.Pending.Phase != "uncertain" || !noPendingStage(w.stateDir) {
		t.Fatal("unknown restart classification")
	}
	w.pendingIO = nil
	*now = now.Add(3 * time.Second)
	if e := w.pendingReport(context.Background(), nil, nil); e != nil || *posts != 2 {
		t.Fatalf("explicit replay %d %v", *posts, e)
	}
}

func TestSessionpipePendingResumePreservesIndependentRestrictions(t *testing.T) {
	w, _, _ := pendingFixture(t)
	pendingUnknown(t, w)
	r := pendingLoad(t, w)
	r.journal.Pending.Auth = true
	r.journal.Pending.Protocol = true
	r.journal.Pending.Expired = true
	if _, e := publishPending(w.stateDir, r, r.journal, normalPendingIO()); e != nil {
		t.Fatal(e)
	}
	if e := ResumeSessionpipePending(w.stateDir); e != nil {
		t.Fatal(e)
	}
	p := pendingLoad(t, w).journal.Pending
	if p.Auth || !p.Protocol || !p.Expired {
		t.Fatal("independent restrictions lost")
	}
	for _, kind := range []string{"missing", "corrupt"} {
		path := filepath.Join(w.stateDir, SessionpipeGateFile)
		if kind == "missing" {
			os.Remove(path)
		} else {
			os.WriteFile(path, []byte("{"), 0600)
		}
		if e := ResumeSessionpipePending(w.stateDir); e == nil {
			t.Fatal("invalid gate resumed")
		}
	}
}

func TestSessionpipePendingFiniteConcurrentOwner(t *testing.T) {
	w, _, _ := pendingFixture(t)
	pendingUnknown(t, w)
	r := pendingLoad(t, w)
	r.journal.Pending.NotBefore = r.journal.Pending.LastAttempt
	if _, e := publishPending(w.stateDir, r, r.journal, normalPendingIO()); e != nil {
		t.Fatal(e)
	}
	entered, release := make(chan struct{}), make(chan struct{})
	client := w.client
	w.client = &http.Client{Transport: pipeGateTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return client.Do(req)
		}
		close(entered)
		select {
		case <-release:
		case <-req.Context().Done():
			return nil, req.Context().Err()
		}
		return &http.Response{StatusCode: 202, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(pipeAck))}, nil
	})}
	done := make(chan error, 1)
	go func() { done <- w.pendingReport(context.Background(), nil, nil) }()
	select {
	case <-entered:
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not enter")
	}
	for _, fn := range []func() error{func() error { return w.pendingReport(context.Background(), nil, nil) }, func() error { return w.Report(context.Background(), Event{Type: "complete"}) }, func() error { return ResumeSessionpipePending(w.stateDir) }} {
		if e := fn(); e == nil {
			t.Error("competing call admitted")
		}
	}
	close(release)
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("owner did not settle")
	}
	if l, e := lock.AcquireNamed(w.stateDir, SessionpipeLock); e != nil {
		t.Fatal("guard leaked")
	} else {
		l.Release()
	}
}

func TestSessionpipePendingCrashChild(t *testing.T) {
	stage := os.Getenv("FICTIONAL_PENDING_CRASH")
	if stage == "" {
		return
	}
	dir := os.Getenv("FICTIONAL_PENDING_DIR")
	c := config.Report{Format: "sessionpipe", Scheme: "bearer", Delivery: "pending", URLEnv: "KG_TEST_URL", SecretEnv: "KG_TEST_SECRET", Events: []string{"all"}, Timeout: config.Duration{Duration: 5 * time.Second}}
	w, e := New(c)
	if e != nil {
		os.Exit(79)
	}
	w.stateDir = dir
	w.client = &http.Client{Transport: pipeGateTransport(func(req *http.Request) (*http.Response, error) {
		if req.Method == "GET" {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"protocol":[1],"max_tier":0,"capabilities":["events"],"auth":["bearer"],"endpoints":{"events":"/events"}}`)), Header: make(http.Header)}, nil
		}
		if os.WriteFile(filepath.Join(dir, "fixture-post"), []byte("one"), 0600) != nil {
			os.Exit(79)
		}
		status := 202
		if stage == "unrecorded401" {
			status = 401
		}
		if stage == "unrecorded_protocol" {
			status = 400
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(pipeAck)), Header: make(http.Header)}, nil
	})}
	ops := normalPendingIO()
	ops.sync = (*os.File).Sync
	if strings.HasPrefix(stage, "unrecorded") {
		ops.write = func(f *os.File, b []byte) error {
			if bytes.Contains(b, []byte(`"auth":true`)) || bytes.Contains(b, []byte(`"protocol":true`)) {
				return errors.New("fictional response persistence failure")
			}
			return normalPendingIO().write(f, b)
		}
	}
	ops.point = func(point string) {
		if stage == "torn" && point == "stage_created" {
			if os.WriteFile(filepath.Join(dir, pendingStage), []byte("torn"), 0600) != nil {
				os.Exit(79)
			}
			os.Exit(71)
		}
		if point == "replaced" {
			b, _ := os.ReadFile(filepath.Join(dir, sessionpipeFile))
			var j pipeJournal
			json.Unmarshal(b, &j)
			if j.Pending != nil && j.Pending.Phase == stage {
				os.Exit(71)
			}
		}
	}
	w.pendingIO = &ops
	result := w.Report(context.Background(), Event{Type: "error"})
	if strings.HasPrefix(stage, "unrecorded") && result != nil {
		r, e := loadPipeJournal(dir)
		if e == nil && r.journal.Pending != nil && r.journal.Pending.Phase == "uncertain" && !r.journal.Pending.Auth && !r.journal.Pending.Protocol {
			os.Exit(71)
		}
	}
	os.Exit(78)
}
func TestSessionpipePendingProcessCrashRecovery(t *testing.T) {
	for _, stage := range []string{"torn", "prepared", "uncertain", "accepted", "unrecorded401", "unrecorded_protocol"} {
		t.Run(stage, func(t *testing.T) {
			w, posts, now := pendingFixture(t)
			ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSessionpipePendingCrashChild$", "-test.timeout=8s")
			cmd.Env = append(os.Environ(), "FICTIONAL_PENDING_CRASH="+stage, "FICTIONAL_PENDING_DIR="+w.stateDir)
			b, e := cmd.CombinedOutput()
			var exit *exec.ExitError
			if !errors.As(e, &exit) || exit.ExitCode() != 71 {
				t.Fatalf("crash stage not reached %v %s", e, b)
			}
			_, postErr := os.Stat(filepath.Join(w.stateDir, "fixture-post"))
			if (postErr == nil) != (stage == "accepted" || strings.HasPrefix(stage, "unrecorded")) {
				t.Fatal("wrong crash delivery stage")
			}
			*now = now.Add(3 * time.Second)
			e = w.pendingReport(context.Background(), nil, nil)
			switch stage {
			case "torn":
				if e == nil || *posts != 0 {
					t.Fatal("torn stage admitted")
				}
			case "accepted":
				if e != nil || *posts != 0 || pendingLoad(t, w).journal.Pending != nil {
					t.Fatalf("accepted crash replay %d %v", *posts, e)
				}
			default:
				if e != nil || *posts != 1 || pendingLoad(t, w).journal.Pending != nil {
					t.Fatalf("crash replay %d %v", *posts, e)
				}
			}
		})
	}
}

func TestSessionpipePendingOccupiedAfterBackoff(t *testing.T) {
	w, posts, now := pendingFixture(t)
	pendingUnknown(t, w)
	*now = now.Add(3 * time.Second)
	before := pendingLoad(t, w).raw
	if e := w.Report(context.Background(), Event{Type: "complete"}); !errors.Is(e, ErrNoRetry) {
		t.Fatal(e)
	}
	if *posts != 0 || !bytes.Equal(before, pendingLoad(t, w).raw) {
		t.Fatal("occupied slot overwritten after backoff")
	}
}

func TestSessionpipePendingHistoryFailureDoesNotReplay(t *testing.T) {
	w, posts, _ := pendingFixture(t)
	client := w.client
	w.client = &http.Client{Transport: pipeGateTransport(func(req *http.Request) (*http.Response, error) {
		resp, e := client.Do(req)
		if req.Method == "POST" {
			path := filepath.Join(w.stateDir, DeliveryFile)
			if os.Remove(path) != nil || os.Mkdir(path, 0700) != nil {
				t.Error("history fault fixture")
			}
		}
		return resp, e
	})}
	r := recorded{webhook: w, cfg: w.cfg, dir: w.stateDir}
	if e := r.Report(context.Background(), Event{Type: "complete"}); !errors.Is(e, ErrDeliveryHistory) || !errors.Is(e, ErrNoRetry) || !errors.Is(e, ErrSessionpipeAccepted) {
		t.Fatal(e)
	}
	if *posts != 1 || pendingLoad(t, w).journal.Pending != nil {
		t.Fatal("history became authority")
	}
	if e := w.pendingReport(context.Background(), nil, nil); e != nil || *posts != 1 {
		t.Fatal("history failure retried accepted batch")
	}
}

func TestSessionpipePendingStageBlocksFlushBeforeNetwork(t *testing.T) {
	w, _, now := pendingFixture(t)
	pendingUnknown(t, w)
	*now = now.Add(3 * time.Second)
	os.WriteFile(filepath.Join(w.stateDir, pendingStage), []byte("retained torn stage"), 0600)
	w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("stage reached discovery/network")
		return nil, nil
	})}
	if e := w.pendingReport(context.Background(), nil, nil); e == nil {
		t.Fatal("stage not refused")
	}
}

func TestSessionpipePendingBindingAndMalformedJournal(t *testing.T) {
	for _, kind := range []string{"target", "endpoint", "body", "alias", "missing_field"} {
		t.Run(kind, func(t *testing.T) {
			w, posts, now := pendingFixture(t)
			pendingUnknown(t, w)
			*now = now.Add(3 * time.Second)
			r := pendingLoad(t, w)
			switch kind {
			case "target":
				w.url += "/different-sink"
			case "endpoint":
				r.journal.Pending.Endpoint = pendingHash("http://example.com/other")
				_, e := publishPending(w.stateDir, r, r.journal, normalPendingIO())
				if e != nil {
					t.Fatal(e)
				}
			case "body":
				r.journal.Pending.Body = []byte(`{"events":[]}`)
				b, _ := json.Marshal(r.journal)
				os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), b, 0600)
			case "alias":
				os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), bytes.Replace(r.raw, []byte(`"version":2`), []byte(`"version":2,"Version":2`), 1), 0600)
			case "missing_field":
				os.WriteFile(filepath.Join(w.stateDir, sessionpipeFile), bytes.Replace(r.raw, []byte(`"auth":false,`), nil, 1), 0600)
			}
			if kind != "endpoint" {
				w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) {
					t.Fatal("invalid journal/target reached network")
					return nil, nil
				})}
			}
			if e := w.pendingReport(context.Background(), nil, nil); e == nil || *posts != 0 {
				t.Fatal("unsafe pending admitted")
			}
		})
	}
}

func TestSessionpipePendingInspectionDoesNotClaimReady(t *testing.T) {
	w, _, _ := pendingFixture(t)
	pendingUnknown(t, w)
	r := pendingLoad(t, w)
	r.journal.Pending.Auth = true
	r.journal.Pending.Protocol = true
	if _, e := publishPending(w.stateDir, r, r.journal, normalPendingIO()); e != nil {
		t.Fatal(e)
	}
	s := InspectDeliveries(w.stateDir)
	if s.SessionpipeGate != "ready" || !strings.Contains(s.SessionpipePending, "authentication_required") || !strings.Contains(s.SessionpipePending, "protocol_blocked") {
		t.Fatalf("missing journal restrictions %+v", s)
	}
	if e := os.WriteFile(filepath.Join(w.stateDir, pendingStage), []byte("torn"), 0600); e != nil {
		t.Fatal(e)
	}
	if s = InspectDeliveries(w.stateDir); s.SessionpipePending != "unavailable" {
		t.Fatal("stage hidden")
	}
}

func TestSessionpipePendingUnsupportedDiscoveryPersistsBlock(t *testing.T) {
	w, _, now := pendingFixture(t)
	pendingUnknown(t, w)
	*now = now.Add(3 * time.Second)
	w.client = &http.Client{Transport: pipeGateTransport(func(r *http.Request) (*http.Response, error) {
		if r.Method != "GET" {
			t.Fatal("unsupported discovery reached POST")
		}
		return &http.Response{StatusCode: 200, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"protocol":[99]}`))}, nil
	})}
	if e := w.pendingReport(context.Background(), nil, nil); e == nil {
		t.Fatal("unsupported accepted")
	}
	if !pendingLoad(t, w).journal.Pending.Protocol {
		t.Fatal("discovery block not persisted")
	}
	w.client = &http.Client{Transport: pipeGateTransport(func(*http.Request) (*http.Response, error) {
		t.Fatal("durable discovery block reached network")
		return nil, nil
	})}
	if e := w.pendingReport(context.Background(), nil, nil); e == nil {
		t.Fatal("discovery block lost")
	}
}

func TestSessionpipePendingExpiryDuringAdmission(t *testing.T) {
	for _, point := range []string{"discovery", "publication"} {
		t.Run(point, func(t *testing.T) {
			w, posts, now := pendingFixture(t)
			pendingUnknown(t, w)
			*now = now.Add(3 * time.Second)
			if point == "discovery" {
				client := w.client
				w.client = &http.Client{Transport: pipeGateTransport(func(req *http.Request) (*http.Response, error) {
					resp, e := client.Do(req)
					if req.Method == "GET" {
						*now = now.Add(24 * time.Hour)
					}
					return resp, e
				})}
			} else {
				ops := normalPendingIO()
				ops.point = func(stage string) {
					if stage == "replaced" {
						b, _ := os.ReadFile(filepath.Join(w.stateDir, sessionpipeFile))
						var j pipeJournal
						json.Unmarshal(b, &j)
						if j.Pending != nil && j.Pending.Attempts == 2 && !j.Pending.Expired {
							*now = now.Add(24 * time.Hour)
						}
					}
				}
				w.pendingIO = &ops
			}
			if e := w.pendingReport(context.Background(), nil, nil); e == nil || *posts != 0 {
				t.Fatal("late expired batch POSTed")
			}
			if !pendingLoad(t, w).journal.Pending.Expired {
				t.Fatal("expiry not recorded")
			}
		})
	}
}

func TestSessionpipePendingRealFileSyncPublication(t *testing.T) {
	w, posts, _ := pendingFixture(t)
	ops := normalPendingIO()
	calls := 0
	ops.sync = func(f *os.File) error { calls++; return f.Sync() }
	w.pendingIO = &ops
	if e := w.Report(context.Background(), Event{Type: "complete"}); e != nil {
		t.Fatal(e)
	}
	if calls != 5 || *posts != 1 || pendingLoad(t, w).journal.Pending != nil {
		t.Fatalf("real sync calls=%d posts=%d", calls, *posts)
	}
}
