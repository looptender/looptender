package conformance

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
)

// This fictional token is deliberately not an inspected provider version. It
// grants no fresh-start exception after an unidentified attempt.
const cursorFixtureVersion = "2099.01.01-0000000"

// Cursor-only lifecycle faults are deliberately outside the generic situation
// capability list: none invents a provider error code or permission signal.
const (
	cursorChangedTerminal   Situation = "cursor_changed_terminal"
	cursorDuplicateSession  Situation = "cursor_duplicate_session"
	cursorResultWithoutInit Situation = "cursor_result_without_init"
	cursorChangedTurn       Situation = "cursor_changed_turn"
	cursorEmptyFailure      Situation = "cursor_empty_failure"
	otherCursorSession                = "00000000-0000-4000-8000-0000000000c1"
)

// standInCursor plays the documented print-mode init/result lifecycle. Cursor
// has no typed error/wait contract; failure prose is never a class signal.
func standInCursor(dir string, situation Situation, args []string, generation string) int {
	session := ""
	for _, arg := range args {
		if value, ok := strings.CutPrefix(arg, "--resume="); ok {
			session = value
		}
	}
	prompt, _ := io.ReadAll(os.Stdin)
	record(dir, Sent{Prompt: string(prompt), Argv: args, Session: session})
	if situation == Garbage {
		fmt.Println("All done! The task is complete.")
		return 0
	}
	switch situation {
	case cursorEmptyFailure:
		return 1
	case cursorResultWithoutInit:
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"session_id":"` + standInSession + `"}`)
		return 0
	case cursorChangedTurn:
		fmt.Println(`{"type":"system","subtype":"init","session_id":"` + otherCursorSession + `"}`)
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"session_id":"` + otherCursorSession + `"}`)
		return 0
	}
	fmt.Println(`{"type":"system","subtype":"init","session_id":"` + standInSession + `"}`)
	success := `{"type":"result","subtype":"success","is_error":false,"session_id":"` + standInSession + `"}`
	switch situation {
	case cursorChangedTerminal:
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"session_id":"` + otherCursorSession + `"}`)
	case cursorDuplicateSession:
		fmt.Println(`{"type":"result","subtype":"success","is_error":false,"session_id":"` + standInSession + `","session_id":"` + standInSession + `"}`)
	case Idle:
		fmt.Println(success)
	case ExitNonZero:
		fmt.Println(success)
		return 3
	case MissingTerminal:
		// An initialized session is not a successful terminal result.
	case FailedProse:
		fmt.Println(`{"type":"result","subtype":"error","is_error":true,"session_id":"` + standInSession + `","result":"Rate limit (429), auth restricted or refused; try another account"}`)
		return 1
	case FailedStderr:
		fmt.Fprintln(os.Stderr, "Rate limit (429), auth restricted or refused; try another account")
		return 1
	case Active, Hanging, Crashed:
		work(dir, generation)
	case Oversized:
		filler(oversize)
		fmt.Println(success)
	default:
		return 97 // No invented typed errors or waiting lifecycle.
	}
	return 0
}

func TestCursorConformanceVersionIsNotATurn(t *testing.T) {
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "--version")
	cmd.Stdin = strings.NewReader(Token)
	cmd.Env = append(os.Environ(), envPart+"=cursor", envDir+"="+dir, "GORACE=atexit_sleep_ms=0")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != cursorFixtureVersion {
		t.Fatalf("version output %q", out)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("version inspection recorded turn files: %v", entries)
	}
	if runner.CursorInspectedVersions[cursorFixtureVersion] {
		t.Fatal("fictional version grants a fresh-start exception")
	}
}

func TestCursorConformanceUnknownFailures(t *testing.T) {
	for _, situation := range []Situation{FailedProse, FailedStderr} {
		t.Run(string(situation), func(t *testing.T) {
			s := subject(t, "cursor")
			if s.Declared.StructuredErrors || s.Declared.StructuredWaiting || !s.Declared.ExactResume || !s.Declared.Stoppable {
				t.Fatalf("dishonest capabilities: %+v", s.Declared)
			}
			if s.Rig.Supports(FailedCoded) || s.Rig.Supports(FailedUnmapped) || s.Rig.Supports(Waiting) {
				t.Fatal("fixture invents an unsupported Cursor signal")
			}
			a, err := s.New()
			if err != nil {
				t.Fatal(err)
			}
			if err := s.Rig.Stage(context.Background(), a, situation); err != nil {
				t.Fatal(err)
			}
			obs, err := a.Observe(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.AwaitingInput {
				t.Fatalf("untyped failure misclassified: %+v", obs)
			}
		})
	}
}

// A complete initialization identifies the interrupted conversation even without
// terminal success. Exercise factory reconstruction, rather than only the parser
// or handcrafted turn files, before delivering the retry over private stdin.
func TestCursorConformanceInitializedFailureResumesExactly(t *testing.T) {
	s := subject(t, "cursor")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	a, err := s.New()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Rig.Stage(ctx, a, MissingTerminal); err != nil {
		t.Fatal(err)
	}
	a, err = s.New()
	if err != nil {
		t.Fatal(err)
	}
	obs, err := a.Observe(ctx)
	if err != nil || obs.State != decide.Error || obs.ErrorClass != decide.ErrUnknown || obs.AwaitingInput {
		t.Fatalf("initialized failure: %+v, %v", obs, err)
	}
	a, err = s.New()
	if err != nil {
		t.Fatal(err)
	}
	r := s.Rig.(turnRig)
	if err := r.set(Idle); err != nil {
		t.Fatal(err)
	}
	prompt := CheckPrompt + "\nfictional résumé 漢字 retry\n"
	if err := a.Send(ctx, prompt, adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	if err := s.Rig.Settle(ctx, a); err != nil {
		t.Fatal(err)
	}
	obs, err = a.Observe(ctx)
	if err != nil || obs.State != decide.Idle || obs.ErrorClass != decide.ErrNone {
		t.Fatalf("retry: %+v, %v", obs, err)
	}
	sent, err := s.Rig.Sent()
	if err != nil {
		t.Fatal(err)
	}
	if len(sent) != 2 || sent[0].Session != "" || sent[1].Session != standInSession || sent[1].Prompt != prompt || sent[1].InEnv {
		t.Fatalf("retry did not preserve exact session/private prompt: %+v", sent)
	}
	for _, arg := range sent[1].Argv {
		if strings.Contains(arg, Token) {
			t.Fatal("prompt leaked into argv")
		}
	}
	// Repeated reads/reconstruction deliver nothing further.
	a, err = s.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.Observe(ctx); err != nil {
		t.Fatal(err)
	}
	after, err := s.Rig.Sent()
	if err != nil || len(after) != len(sent) {
		t.Fatalf("read replayed a prompt: %v, %v", after, err)
	}
}

func TestCursorConformanceUnsafeLifecycleNeverReplays(t *testing.T) {
	for _, tc := range []struct {
		situation Situation
		seeded    bool
	}{
		{cursorChangedTerminal, false}, {cursorChangedTerminal, true},
		{cursorDuplicateSession, false}, {cursorDuplicateSession, true},
		{cursorResultWithoutInit, false}, {cursorResultWithoutInit, true},
		{cursorChangedTurn, true}, {cursorEmptyFailure, false},
	} {
		t.Run(fmt.Sprintf("%s/seeded=%t", tc.situation, tc.seeded), func(t *testing.T) {
			s := subject(t, "cursor")
			ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer cancel()
			a, err := s.New()
			if err != nil {
				t.Fatal(err)
			}
			if tc.seeded {
				if err := s.Rig.Stage(ctx, a, Idle); err != nil {
					t.Fatal(err)
				}
				if obs, err := a.Observe(ctx); err != nil || obs.State != decide.Idle {
					t.Fatalf("seed: %+v, %v", obs, err)
				}
			}
			if err := s.Rig.Stage(ctx, a, tc.situation); err != nil {
				t.Fatal(err)
			}
			before, err := s.Rig.Sent()
			if err != nil {
				t.Fatal(err)
			}
			a, err = s.New()
			if err != nil {
				t.Fatal(err)
			}
			obs, _ := a.Observe(ctx) // Refusal may carry an error; never health or a class.
			if (obs.State != decide.Unknown && obs.State != decide.Error) || obs.ErrorClass != decide.ErrUnknown || obs.AwaitingInput {
				t.Fatalf("unsafe lifecycle classified as healthy/known: %+v", obs)
			}
			turnDir := filepath.Join(s.StateDir, "targets", "primary")
			recordBefore, err := os.ReadFile(filepath.Join(turnDir, "run.json"))
			if err != nil {
				t.Fatal(err)
			}
			a, err = s.New()
			if err != nil {
				t.Fatal(err)
			}
			if err := a.Send(ctx, CheckPrompt, adapter.ModeAuto); err == nil {
				t.Fatal("unsafe lifecycle allowed another send")
			}
			recordAfter, err := os.ReadFile(filepath.Join(turnDir, "run.json"))
			if err != nil || !bytes.Equal(recordBefore, recordAfter) {
				t.Fatalf("refused send replaced the turn record: %v", err)
			}
			after, err := s.Rig.Sent()
			if err != nil || len(after) != len(before) {
				t.Fatalf("refused send reached agent: %v, %v", after, err)
			}
			// Refusing ambiguity must neither replace nor invent the saved session.
			session, err := runner.Dir(filepath.Join(s.StateDir, "targets", "primary")).InspectSession()
			want := ""
			if tc.seeded {
				want = standInSession
			}
			if err != nil || session != want {
				t.Fatalf("saved session = %q, %v; want %q", session, err, want)
			}
		})
	}
}
