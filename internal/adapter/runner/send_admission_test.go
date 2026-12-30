package runner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/lock/admission"
)

const sendFixtureVersion = "2099.02.02-abcde12"

func cursorSendEvidence(t *testing.T, c *Cursor, output string, finished bool, exit string) {
	t.Helper()
	c.dir = identityStoppedFixture(t, output, finished)
	if finished {
		if err := os.WriteFile(c.dir.path("exit"), []byte(exit+"\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(c.dir.path(cursorTurnVersionName), []byte(sendFixtureVersion+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
}

func versionReceipt(c *Cursor) string {
	p := filepath.Join(c.cfg.Workdir, "version-receipt")
	c.cfg.Env["KEEPGOING_CURSOR_FIXTURE_VERSION_RECEIPT"] = p
	return p
}

func sendRecords(t *testing.T, d Dir) map[string]string {
	t.Helper()
	result := map[string]string{}
	for _, name := range []string{"run.json", "session", "session-reset", cursorTurnVersionName, "stdout", "exit"} {
		b, err := os.ReadFile(d.path(name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		result[name] = string(b)
	}
	return result
}

func TestCursorSendAdmissionRejectsBeforeVersion(t *testing.T) {
	for _, kind := range []string{"unsafe", "conflict", "metadata", "version", "exit", "crash", "reset"} {
		t.Run(kind, func(t *testing.T) {
			c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
			output := ""
			if kind == "unsafe" {
				output = "{\"type\":\"system\",\"subtype\":\"init\",\"session_id\":\"bad\"}"
			}
			if kind == "conflict" {
				output = cursorSuccess
			}
			code := "1"
			if kind == "exit" {
				code = "2"
			}
			cursorSendEvidence(t, c, output, kind != "crash", code)
			receipt := versionReceipt(c)
			want := errCursorNoSession.Error()
			switch kind {
			case "unsafe":
				want = "cursor: conflicting or invalid session identity; inspect the private turn records"
			case "conflict":
				if err := c.dir.SaveSession("00000000-0000-4000-8000-0000000000c2"); err != nil {
					t.Fatal(err)
				}
				want = "cursor: returned session differs from the saved session"
			case "metadata":
				if err := os.WriteFile(c.dir.path("session"), []byte("invalid"), 0600); err != nil {
					t.Fatal(err)
				}
				want = "cursor: saved session identity is unavailable"
			case "reset":
				st, err := c.dir.Status()
				if err != nil {
					t.Fatal(err)
				}
				if _, err := c.dir.resetSession(st); err != nil {
					t.Fatal(err)
				}
				fallthrough
			case "version":
				want = ""
			}
			calls := 0
			policy := c.spec.missingSession
			c.spec.missingSession = func(st Status) error { calls++; return policy(st) }
			before := sendRecords(t, c.dir)
			err := c.Send(context.Background(), "fictional task", adapter.ModeAuto)
			if err == nil || (want != "" && err.Error() != want) || (want == "" && !strings.Contains(err.Error(), "fresh_start_versions")) {
				t.Fatalf("refusal: %v", err)
			}
			expectedCalls := 1
			if kind == "unsafe" || kind == "conflict" || kind == "metadata" {
				expectedCalls = 0
			}
			if calls != expectedCalls {
				t.Fatalf("missing-ID policy calls %d, want %d", calls, expectedCalls)
			}
			if !reflect.DeepEqual(before, sendRecords(t, c.dir)) {
				t.Fatal("refusal changed prior-turn records")
			}
			for _, p := range []string{receipt, capture} {
				if _, err := os.Stat(p); !errors.Is(err, os.ErrNotExist) {
					t.Fatalf("refused send queried version or launched: %v", err)
				}
			}
		})
	}
}

func TestCursorTestAdmissionOutlastsSlowFilesystem(t *testing.T) {
	if cursorAdmissionBudget != time.Second {
		t.Fatalf("production admission budget changed: %s", cursorAdmissionBudget)
	}
	c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
	io := c.coordinationIO()
	var stall time.Duration
	io.now = func() time.Time { return time.Now().Add(stall) }
	acquire := io.acquire
	io.acquire = func(ctx context.Context, dir string) (*admission.Guard, error) {
		g, e := acquire(ctx, dir)
		stall = 2 * cursorAdmissionBudget
		return g, e
	}
	c.coordination = &io
	if err := c.Send(context.Background(), "fictional slow-disk task", adapter.ModeAuto); err != nil {
		t.Fatalf("admission slower than the production budget refused a test send: %v", err)
	}
	waitFor(t, c.dir, Finished)
	if got := readCursorCapture(t, capture); got.Prompt != "fictional slow-disk task" {
		t.Fatalf("wrong delivery: %+v", got)
	}
}

func TestCursorSendAdmissionInstanceIsolationAndConfigUpdate(t *testing.T) {
	a, aCapture, _ := cursorFixture(t, cursorSuccess, "0", false)
	b, bCapture, _ := cursorFixture(t, cursorSuccess, "0", false)
	a.cfg.FreshStartVersions = []string{sendFixtureVersion}
	cursorSendEvidence(t, a, "", true, "1")
	cursorSendEvidence(t, b, "", true, "1")
	aReceipt, bReceipt := versionReceipt(a), versionReceipt(b)
	if cursorTurnSpec.missingSession != nil {
		t.Fatal("constructor mutated global template")
	}
	if a.spec.missingSession == nil || b.spec.missingSession == nil {
		t.Fatal("constructor did not bind private policy")
	}
	if err := b.Send(context.Background(), "fictional refused task", adapter.ModeAuto); err == nil {
		t.Fatal("allowlist leaked between instances")
	}
	if _, err := os.Stat(bReceipt); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("other instance queried version on refusal")
	}
	if err := a.Send(context.Background(), "fictional allowed task", adapter.ModeAuto); err != nil {
		t.Fatalf("first private policy: %v", err)
	}
	waitFor(t, a.dir, Finished)
	if got := readCursorCapture(t, aCapture); got.Prompt != "fictional allowed task" {
		t.Fatal("wrong first delivery")
	}
	if _, err := os.Stat(aReceipt); err != nil {
		t.Fatal("allowed send did not reach version query")
	}
	a.cfg.FreshStartVersions = nil
	b.cfg.FreshStartVersions = []string{sendFixtureVersion}
	cursorSendEvidence(t, a, "", true, "1")
	if err := os.Remove(aReceipt); err != nil {
		t.Fatal(err)
	}
	before := sendRecords(t, a.dir)
	if err := a.Send(context.Background(), "fictional now-refused task", adapter.ModeAuto); err == nil {
		t.Fatal("policy captured old allowlist")
	}
	if !reflect.DeepEqual(before, sendRecords(t, a.dir)) {
		t.Fatal("updated-config refusal mutated turn")
	}
	if _, err := os.Stat(aReceipt); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("updated-config refusal queried version")
	}
	rebuilt := NewCursor(b.cfg, string(b.dir))
	if err := rebuilt.Send(context.Background(), "fictional reconstructed task", adapter.ModeAuto); err != nil {
		t.Fatalf("reconstructed updated policy: %v", err)
	}
	waitFor(t, rebuilt.dir, Finished)
	if got := readCursorCapture(t, bCapture); got.Prompt != "fictional reconstructed task" {
		t.Fatal("wrong reconstructed delivery")
	}
	if cursorTurnSpec.missingSession != nil {
		t.Fatal("send mutated global template")
	}
}

func TestCursorSendAdmissionSkipsPolicyForNewOrInitialized(t *testing.T) {
	for _, initialized := range []bool{false, true} {
		c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
		if initialized {
			cursorSendEvidence(t, c, cursorSuccess, true, "0")
		}
		c.spec.missingSession = func(Status) error {
			t.Error("policy called without missing prior identity")
			return errors.New("must not run")
		}
		if err := c.Send(context.Background(), "fictional private task", adapter.ModeAuto); err != nil {
			t.Fatal(err)
		}
		waitFor(t, c.dir, Finished)
		got := readCursorCapture(t, capture)
		resumed := false
		for _, arg := range got.Args {
			if arg == "--resume="+cursorSession {
				resumed = true
			}
		}
		if resumed != initialized || got.Prompt != "fictional private task" {
			t.Fatalf("wrong delivery/resume: %+v", got)
		}
	}
}

func TestSendAdmissionLostFirstAndCursorResetCannotBypass(t *testing.T) {
	c, _, _ := cursorFixture(t, cursorSuccess, "0", false)
	cursorSendEvidence(t, c, "", true, "1")
	st, err := c.dir.Status()
	if err != nil {
		t.Fatal(err)
	}
	if err := admitSendIdentity(&c.spec, st, sendIdentity{reset: true}); err == nil {
		t.Fatal("generic reset bypassed Cursor version refusal")
	}
	calls := 0
	spec := &Spec{missingSession: func(Status) error { calls++; return nil }}
	if err := admitSendIdentity(spec, st, sendIdentity{session: "opaque", lost: true, reset: true}); !errors.Is(err, errSessionLost) || calls != 0 {
		t.Fatalf("lost-first admission: %v, calls %d", err, calls)
	}
}

func TestHeadlessObserveNeverCallsSendPolicy(t *testing.T) {
	dir := identityStoppedFixture(t, "{}", true)
	h := &Headless{dir: dir, spec: &Spec{Capabilities: Capabilities{ExactResume: true}, Read: func(Status) Reading { return Reading{Completed: true} },
		missingSession: func(Status) error { t.Error("Observe called send policy"); return errors.New("must not run") }}}
	obs, err := h.Observe(context.Background())
	if err != nil || obs.State != decide.Idle || !obs.SessionLost {
		t.Fatalf("data-only recovery observation: %+v %v", obs, err)
	}
	if _, err := h.ResetSession(); err != nil {
		t.Fatal(err)
	}
	obs, err = h.Observe(context.Background())
	if err != nil || obs.State != decide.Idle || obs.SessionLost {
		t.Fatalf("reset observation: %+v %v", obs, err)
	}
}

func TestHeadlessSendNilPolicyCompatibility(t *testing.T) {
	for _, kind := range []string{"finished missing", "crashed missing", "reset", "abandoned", "non-exact", "lost after reset"} {
		t.Run(kind, func(t *testing.T) {
			c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
			dir := identityStoppedFixture(t, "{}", kind != "crashed missing")
			if kind == "abandoned" {
				st, err := dir.Status()
				if err != nil {
					t.Fatal(err)
				}
				st.Record.Abandoned = true
				if err := dir.saveRecord(st.Record); err != nil {
					t.Fatal(err)
				}
			}
			args := 0
			spec := &Spec{Name: "fictional", Prompt: PromptStdin, Capabilities: Capabilities{ExactResume: kind != "non-exact", Stoppable: true},
				Read:         func(Status) Reading { return Reading{} },
				ValidSession: func(id string) bool { return sessionIDPattern.MatchString(id) },
				Argv:         func(_ Settings, id, _ string) []string { args++; return c.args(id, "") },
			}
			h := &Headless{spec: spec, dir: dir, set: Settings{Workdir: c.cfg.Workdir, Env: c.cfg.Env}}
			t.Cleanup(func() { _ = h.Stop(context.Background()) })
			if kind == "reset" || kind == "lost after reset" {
				if _, err := h.ResetSession(); err != nil {
					t.Fatal(err)
				}
			}
			if kind == "lost after reset" {
				if err := dir.SaveSession("malformed"); err != nil {
					t.Fatal(err)
				}
			}
			allowed := kind == "reset" || kind == "abandoned" || kind == "non-exact"
			err := h.Send(context.Background(), "fictional generic task", adapter.ModeAuto)
			if !allowed {
				if !errors.Is(err, errSessionLost) || args != 0 {
					t.Fatalf("generic refusal: %v, argv calls %d", err, args)
				}
				if _, err := os.Stat(capture); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("refused generic send reached agent")
				}
			} else {
				if err != nil || args != 1 {
					t.Fatalf("generic exception: %v, argv calls %d", err, args)
				}
				waitFor(t, dir, Finished)
				if got := readCursorCapture(t, capture); got.Prompt != "fictional generic task" {
					t.Fatal("wrong generic delivery")
				}
			}
		})
	}
}
