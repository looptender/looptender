package conformance

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/decide"
)

// This fictional token is deliberately not an inspected provider version. It
// grants no fresh-start exception after an unidentified attempt.
const cursorFixtureVersion = "2099.01.01-0000000"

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
	fmt.Println(`{"type":"system","subtype":"init","session_id":"` + standInSession + `"}`)
	success := `{"type":"result","subtype":"success","is_error":false,"session_id":"` + standInSession + `"}`
	switch situation {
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
