package runner

import (
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

// The runner re-runs the current executable as the turn wrapper;
// under go test that executable is the test binary.
func TestMain(m *testing.M) {
	// Faults for a process started as a turn wrapper. The agent it starts does
	// not get the wrapper's variables, so these never apply to the agent.
	// Probe faults include an older wrapper contract and an unknown question.
	if os.Getenv(envTurnProbe) != "" {
		switch os.Getenv("KEEPGOING_TEST_WRAPPER") {
		case "protocol-2": // old completion contract, valid probe response
			os.Stdout.WriteString("keepgoing-turn-wrapper 2\n")
			os.Exit(0)
		case "other-build":
			os.Stdout.WriteString("usage: keepgoing <command>\n")
			os.Exit(2)
		case "silent": // never answers
			time.Sleep(20 * time.Second)
			os.Exit(0)
		}
	}
	if os.Getenv(envTurnDir) != "" {
		switch fault := os.Getenv("KEEPGOING_TEST_WRAPPER"); fault {
		case "dead": // ends before it takes the turn lock
			os.Exit(3)
		case "late": // takes the turn lock long after Start stopped waiting
			time.Sleep(1500 * time.Millisecond)
			onDecline = func() { os.WriteFile(os.Getenv("KEEPGOING_TEST_DECLINED"), nil, 0o600) }
		case "cursor-stop-barrier":
			// Only this owned test wrapper installs the barrier. watchStop has
			// persisted its acknowledgement before killOwnedChild invokes it.
			registerOwnedChildTerminator(func() {
				ready := os.Getenv("KEEPGOING_TEST_STOP_BARRIER")
				if err := os.WriteFile(ready, nil, 0600); err != nil {
					os.Exit(2)
				}
				deadline := time.Now().Add(15 * time.Second)
				for time.Now().Before(deadline) {
					if _, err := os.Stat(ready + ".release"); err == nil {
						return
					}
					time.Sleep(10 * time.Millisecond)
				}
				return // bounded fallback; never leave an indefinitely blocked watcher
			})
		case "linger": // stays alive after its exit code can be seen
			afterPublish = func() { time.Sleep(3 * time.Second) }
		}
	}
	MaybeRunTurn()
	switch os.Getenv("KEEPGOING_TEST_HELPER") {
	case "cursor-admission-observer":
		cursorAdmissionObserverFixture()
		os.Exit(0)
	case "antigravity-acp":
		antigravityStandIn()
	case "antigravity-sleeper":
		marker := os.Getenv("KEEPGOING_AGY_CHILD_MARKER")
		if marker != "" {
			_ = os.WriteFile(marker+".ready", nil, 0o600)
		}
		time.Sleep(3000 * time.Millisecond)
		if marker != "" {
			_ = os.WriteFile(marker+".survived", nil, 0o600)
		}
		os.Exit(0)
	case "cursor-crash":
		// The fixture exits on release or its own deadline even if the wrapper
		// dies. No surviving child writes to a later turn's stdout file.
		_, _ = io.ReadAll(os.Stdin)
		_, _ = os.Stdout.WriteString(cursorInit + "\n")
		ready := os.Getenv("KEEPGOING_TEST_RESULT")
		if os.WriteFile(ready, []byte(strconv.Itoa(os.Getpid())), 0600) != nil {
			os.Exit(2)
		}
		deadline := time.Now().Add(10 * time.Second)
		for time.Now().Before(deadline) {
			if _, err := os.Stat(ready + ".release"); err == nil {
				os.Exit(0)
			}
			time.Sleep(10 * time.Millisecond)
		}
		os.Exit(3)
	case "cursor":
		// The version query is not a turn and reads no prompt. An optional
		// receipt lets admission tests prove a refusal did not even query it.
		if len(os.Args) == 2 && os.Args[1] == "--version" {
			if receipt := os.Getenv("KEEPGOING_CURSOR_FIXTURE_VERSION_RECEIPT"); receipt != "" {
				if err := os.WriteFile(receipt, []byte("version queried"), 0600); err != nil {
					os.Exit(2)
				}
			}
			switch v := os.Getenv("KEEPGOING_CURSOR_FIXTURE_VERSION"); v {
			case "":
				_, _ = os.Stdout.WriteString("2026.09.18-9a7762b\n")
			case "fail":
				os.Exit(1)
			case "burst":
				_, _ = os.Stdout.WriteString("2026.09.18-9a7762b")
				chunk := make([]byte, 4096)
				for i := range chunk {
					chunk[i] = ' '
				}
				for i := 0; i < 256; i++ {
					if _, err := os.Stdout.Write(chunk); err != nil {
						os.Exit(2)
					}
				}
			case "block":
				time.Sleep(30 * time.Second) // caller cancels this owned fixture
			default:
				_, _ = os.Stdout.WriteString(v + "\n")
			}
			os.Exit(0)
		}
		input, _ := io.ReadAll(os.Stdin)
		cwd, _ := os.Getwd()
		capture, _ := json.Marshal(map[string]any{"args": os.Args[1:], "prompt": string(input), "cwd": cwd, "value": os.Getenv("KEEPGOING_CURSOR_FIXTURE_VALUE")})
		if os.WriteFile(os.Getenv("KEEPGOING_TEST_RESULT"), capture, 0600) != nil {
			os.Exit(2)
		}
		if log := os.Getenv("KEEPGOING_CURSOR_FIXTURE_DELIVERIES"); log != "" {
			f, err := os.OpenFile(log, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0600)
			if err != nil {
				os.Exit(2)
			}
			_, err = f.WriteString("x")
			closeErr := f.Close()
			if err != nil || closeErr != nil {
				os.Exit(2)
			}
		}
		if os.Getenv("KEEPGOING_CURSOR_FIXTURE_WAIT") != "" {
			deadline := time.Now().Add(30 * time.Second)
			for time.Now().Before(deadline) {
				if _, err := os.Stat(os.Getenv("KEEPGOING_CURSOR_FIXTURE_WAIT")); err == nil {
					break
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		_, _ = os.Stdout.WriteString(os.Getenv("KEEPGOING_CURSOR_FIXTURE_STDOUT"))
		_, _ = os.Stderr.WriteString("fictional rate limit 429 authentication network failure")
		code, _ := strconv.Atoi(os.Getenv("KEEPGOING_CURSOR_FIXTURE_EXIT"))
		os.Exit(code)
	case "environment":
		input, _ := io.ReadAll(os.Stdin)
		value := os.Getenv(envTurnDir) + os.Getenv(envTurnACP) + "|" + os.Getenv(envTurnArgv) + "|" + os.Getenv(envTurnKey) + "|" + string(input)
		if os.WriteFile(os.Getenv("KEEPGOING_TEST_RESULT"), []byte(value), 0600) != nil {
			os.Exit(2)
		}
		os.Exit(0)
	case "tree":
		self, _ := os.Executable()
		cmd := exec.Command(self)
		cmd.Env = append(os.Environ(), "KEEPGOING_TEST_HELPER=leaf")
		if cmd.Run() != nil {
			os.Exit(2)
		}
		os.Exit(0)
	case "leaf":
		path := os.Getenv("KEEPGOING_TEST_RESULT")
		if os.WriteFile(path+".ready", nil, 0600) != nil {
			os.Exit(2)
		}
		time.Sleep(2 * time.Second)
		_ = os.WriteFile(path, nil, 0600)
		os.Exit(0)
	}
	// Wrappers and stand-in agents are this binary again, and inherit this
	// environment. Built with the race detector, each would wait a second at
	// exit by default; this process read GORACE when it started, so only they
	// are affected.
	if os.Getenv("GORACE") == "" {
		os.Setenv("GORACE", "atexit_sleep_ms=0")
	}
	os.Exit(m.Run())
}
