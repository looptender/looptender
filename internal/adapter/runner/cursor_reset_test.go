package runner

import (
	"context"
	"errors"
	"os"
	"reflect"
	"testing"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/decide"
)

func cursorTestArgs(resume bool) []string {
	args := []string{"-p", "--output-format", "stream-json", "--model", "example-model"}
	if resume {
		args = append(args, "--resume="+cursorSession)
	}
	return args
}

func TestCursorResetStartsANewConversationOnTheNextSend(t *testing.T) {
	ctx := context.Background()
	c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
	rebuilt := func() *Cursor { return NewCursor(c.cfg, string(c.dir)) }
	if had, err := rebuilt().ResetSession(); had || err != nil {
		t.Fatalf("reset before any turn: %v %v", had, err)
	}
	if err := c.Send(ctx, "fictional task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, cursorTestArgs(false)) {
		t.Fatalf("first argv %q", got)
	}
	waitFor(t, c.dir, Finished)
	if obs, err := rebuilt().Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("first turn: %+v %v", obs, err)
	}
	if saved, err := c.dir.InspectSession(); err != nil || saved != cursorSession {
		t.Fatalf("saved session %q %v", saved, err)
	}
	if had, err := rebuilt().ResetSession(); !had || err != nil {
		t.Fatalf("reset: %v %v", had, err)
	}
	for i := 0; i < 3; i++ {
		obs, err := rebuilt().Observe(ctx)
		if saved, _ := c.dir.InspectSession(); err != nil || obs.State != decide.Idle || saved != "" {
			t.Fatalf("a check after the reset restored the session or changed the turn: %+v %v %q", obs, err, saved)
		}
	}
	if had, err := rebuilt().ResetSession(); had || err != nil {
		t.Fatalf("second reset: %v %v", had, err)
	}
	if err := os.Remove(capture); err != nil {
		t.Fatal(err)
	}
	if err := rebuilt().Send(ctx, "fictional new start", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, cursorTestArgs(false)) {
		t.Fatalf("the turn after the reset resumed a session: %q", got)
	}
	waitFor(t, c.dir, Finished)
	if obs, err := rebuilt().Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("turn after the reset: %+v %v", obs, err)
	}
	if err := os.Remove(capture); err != nil {
		t.Fatal(err)
	}
	if err := rebuilt().Send(ctx, "fictional follow-up", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, cursorTestArgs(true)) {
		t.Fatalf("the new conversation was not resumed: %q", got)
	}
	waitFor(t, c.dir, Finished)
}

func TestCursorResetFreesATargetWhoseFailedTurnLeftNoSession(t *testing.T) {
	ctx := context.Background()
	for _, tc := range []struct{ name, exit, stdout, version string }{
		{"output_without_a_session", "1", "fictional notice\n", "2026.09.18-9a7762b\n"},
		{"no_output_on_an_unlisted_version", "1", "", "grok 1.2.3 (0123456789ab)\n"},
		{"no_output_and_no_recorded_version", "1", "", ""},
		{"another_exit_code", "2", "", "2026.09.18-9a7762b\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
			if err := os.MkdirAll(string(c.dir), 0o700); err != nil {
				t.Fatal(err)
			}
			files := map[string]string{"run.json": "{}", "exit": tc.exit, "stdout": tc.stdout}
			if tc.version != "" {
				files[cursorTurnVersionName] = tc.version
			}
			for name, content := range files {
				if err := os.WriteFile(c.dir.path(name), []byte(content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if err := c.Send(ctx, "fictional task", adapter.ModeAuto); err == nil {
				t.Fatal("a turn started without a reset")
			}
			if _, err := os.Stat(capture); !os.IsNotExist(err) {
				t.Fatal("the refused send still started a turn")
			}
			if had, err := NewCursor(c.cfg, string(c.dir)).ResetSession(); had || err != nil {
				t.Fatalf("reset: %v %v", had, err)
			}
			if obs, err := NewCursor(c.cfg, string(c.dir)).Observe(ctx); err != nil || obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown {
				t.Fatalf("the failed turn after the reset: %+v %v", obs, err)
			}
			if err := NewCursor(c.cfg, string(c.dir)).Send(ctx, "fictional task", adapter.ModeAuto); err != nil {
				t.Fatalf("send after the reset: %v", err)
			}
			if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, cursorTestArgs(false)) {
				t.Fatalf("argv %q", got)
			}
			waitFor(t, c.dir, Finished)
		})
	}
}

func TestCursorResetRefusesWhileATurnRuns(t *testing.T) {
	ctx := context.Background()
	c, capture, release := cursorFixture(t, cursorSuccess, "0", true)
	if err := c.Send(ctx, "fictional task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	readCursorCapture(t, capture)
	if had, err := NewCursor(c.cfg, string(c.dir)).ResetSession(); had || !errors.Is(err, ErrTurnRunning) {
		t.Fatalf("reset during a turn: %v %v", had, err)
	}
	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c.dir, Finished)
	if obs, err := c.Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("the turn the reset refused: %+v %v", obs, err)
	}
	if saved, err := c.dir.InspectSession(); err != nil || saved != cursorSession {
		t.Fatalf("saved session %q %v", saved, err)
	}
}

func TestCursorResetThatCouldNotRemoveTheSessionIsRefusedUntilItIsRunAgain(t *testing.T) {
	ctx := context.Background()
	c, capture, _ := cursorFixture(t, cursorSuccess, "0", false)
	rebuilt := func() *Cursor { return NewCursor(c.cfg, string(c.dir)) }
	if err := c.Send(ctx, "fictional task", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	waitFor(t, c.dir, Finished)
	if obs, err := rebuilt().Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("first turn: %+v %v", obs, err)
	}
	if err := os.Remove(capture); err != nil {
		t.Fatal(err)
	}
	original := removeResetSession
	t.Cleanup(func() { removeResetSession = original })
	removeResetSession = func(string) error { return os.ErrPermission }
	if _, err := rebuilt().ResetSession(); err == nil {
		t.Fatal("a reset that removed nothing reported success")
	}
	if saved, err := c.dir.InspectSession(); err != nil || saved != cursorSession {
		t.Fatalf("saved session %q %v", saved, err)
	}
	for i := 0; i < 2; i++ {
		if obs, err := rebuilt().Observe(ctx); !errors.Is(err, errCursorResetIncomplete) || obs.State != decide.Unknown || obs.ErrorClass != decide.ErrUnknown {
			t.Fatalf("check on an unfinished reset: %+v %v", obs, err)
		}
		var notStarted adapter.ErrNotStarted
		if err := rebuilt().Send(ctx, "fictional new start", adapter.ModeAuto); !errors.As(err, &notStarted) || notStarted.Reason != errCursorResetIncomplete.Error() {
			t.Fatalf("send on an unfinished reset: %v", err)
		}
		if _, err := os.Stat(capture); !os.IsNotExist(err) {
			t.Fatal("a turn started on an unfinished reset")
		}
	}
	removeResetSession = original
	if had, err := rebuilt().ResetSession(); !had || err != nil {
		t.Fatalf("second reset: %v %v", had, err)
	}
	if obs, err := rebuilt().Observe(ctx); err != nil || obs.State != decide.Idle {
		t.Fatalf("check after the finished reset: %+v %v", obs, err)
	}
	if err := rebuilt().Send(ctx, "fictional new start", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if got := readCursorCapture(t, capture).Args; !reflect.DeepEqual(got, cursorTestArgs(false)) {
		t.Fatalf("the turn after the finished reset resumed a session: %q", got)
	}
	waitFor(t, c.dir, Finished)
}
