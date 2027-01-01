package conformance

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/runner"
	"github.com/looptender/looptender/internal/testhome"
)

const (
	envPart        = "CONFORMANCE_STANDIN"
	envDir         = "CONFORMANCE_DIR"
	standInSession = "00000000-0000-4000-8000-0000000000c0"
	oversize       = 12 << 20

	unreachable Situation = "unreachable"
)

func TestMain(m *testing.M) {
	if filepath.Base(os.Args[0]) == sessionpipeStandIn {
		dir := filepath.Dir(os.Args[0])
		if !filepath.IsAbs(dir) || os.Getenv("SESSIONPIPE_STATE") != dir {
			os.Exit(95)
		}
		if slices.Equal(os.Args[1:], []string{"control", "status", "--json"}) {
			fmt.Println(`{"version":"0.22.1","waiting":["claude-code:12345678-1234-4123-8123-123456789abc"]}`)
			os.Exit(0)
		}
		prompt, err := io.ReadAll(os.Stdin)
		if err != nil {
			os.Exit(96)
		}
		record(dir, Sent{Prompt: string(prompt), Argv: os.Args[1:]})
		os.Exit(0)
	}
	runner.SetCursorAdmissionBudgetForTest(time.Hour)
	runner.MaybeRunTurn()
	if part := os.Getenv(envPart); part != "" {
		os.Exit(standIn(part, os.Getenv(envDir), os.Args[1:]))
	}
	guard := testhome.Isolate()
	runner.SetLoopTurnDirForTest(guard.DefaultHome(), guard.Shared("running-turns"))
	os.Exit(guard.Finish(m.Run()))
}

func situationOf(dir string) Situation {
	b, _ := os.ReadFile(filepath.Join(dir, "situation"))
	return Situation(strings.TrimSpace(string(b)))
}

func record(dir string, s Sent) {
	for _, kv := range os.Environ() {
		if strings.Contains(kv, Token) {
			s.InEnv = true
		}
	}
	f, err := os.OpenFile(filepath.Join(dir, "sent.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		os.Exit(96)
	}
	defer f.Close()
	b, _ := json.Marshal(s)
	f.Write(append(b, '\n'))
}

func mark(dir, line string) {
	if f, err := os.OpenFile(filepath.Join(dir, "live"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		f.WriteString(line + "\n")
		f.Close()
	}
}

func work(dir, generation string) {
	for deadline := time.Now().Add(10 * time.Minute); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if b, err := os.ReadFile(filepath.Join(dir, "quit")); err == nil && string(b) == fmt.Sprintf("%s %d", generation, os.Getpid()) {
			if _, gateErr := os.Stat(filepath.Join(dir, "consume-gate")); gateErr == nil {
				os.WriteFile(filepath.Join(dir, "quit-blocked"), nil, 0600)
				continue
			}
			if err := os.WriteFile(filepath.Join(dir, "quit-ack"), b, 0600); err != nil {
				os.Exit(93)
			}
			return
		}
	}
}

func filler(n int) {
	w := bufio.NewWriter(os.Stdout)
	line := strings.Repeat("x", 1023) + "\n"
	for written := 0; written < n; written += len(line) {
		w.WriteString(line)
	}
	w.Flush()
}

func standIn(part, dir string, args []string) int {
	situation := situationOf(dir)
	switch part {
	case "sleep":
		time.Sleep(10 * time.Minute)
		return 0
	case "process":
		if situation == Waiting && len(args) == 1 && args[0] == "status" {
			if _, err := os.Stat(filepath.Join(dir, "hide-waiting")); err == nil {
				situation = Idle
			}
		}
		return exampleProcessWrapper(dir, situation, args)
	case "bb":
		return standInBB(dir, situation, args)
	case "claude", "codex", "antigravity", "acp", "cursor", "example-agent":
		if part == "cursor" && len(args) == 1 && args[0] == "--version" {
			fmt.Println(cursorFixtureVersion)
			return 0
		}
		if part == "codex" && len(args) > 0 && args[0] == "app-server" {
			return codexAppServer(situation)
		}
		if part == "example-agent" && len(args) > 0 && args[0] == "limits" {
			return standInExampleLimits()
		}
		generation, err := os.ReadFile(filepath.Join(dir, "stage-generation"))
		if err != nil {
			return 95
		}
		if err := os.WriteFile(filepath.Join(dir, "agent-process"), []byte(fmt.Sprintf("%d %d %s", os.Getpid(), os.Getppid(), generation)), 0600); err != nil {
			return 95
		}
		mark(dir, "begin")
		play := standInClaude
		switch part {
		case "codex":
			play = standInCodex
		case "cursor":
			play = standInCursor
		case "antigravity":
			play = standInAntigravity
		case "acp":
			play = standInGenericACP
		case "example-agent":
			play = standInExampleAgent
		}
		code := play(dir, situation, args, string(generation))
		mark(dir, "finish")
		if situation == Crashed {
			if b, err := os.ReadFile(filepath.Join(dir, "exit-delay")); err == nil {
				ms, _ := strconv.Atoi(string(b))
				if ms < 0 || ms > 3000 {
					return 94
				}
				time.Sleep(time.Duration(ms) * time.Millisecond)
			}
		}
		return code
	}
	return 97
}

func exampleProcessWrapper(dir string, situation Situation, args []string) int {
	if len(args) == 1 && args[0] == "status" && situation == Waiting {
		fmt.Println(`{"state":"idle","awaitingInput":true}`)
		return 0
	}
	return standInProcess(dir, situation, args)
}

func standInProcess(dir string, situation Situation, args []string) int {
	if len(args) == 0 {
		return 97
	}
	switch args[0] {
	case "resume":
		prompt, _ := io.ReadAll(os.Stdin)
		record(dir, Sent{Prompt: string(prompt), Argv: args})
		return 0
	case "stop":
		f, _ := os.OpenFile(filepath.Join(dir, "stops"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		f.WriteString("stop\n")
		f.Close()
		os.WriteFile(filepath.Join(dir, "situation"), []byte(Idle), 0o600)
		return 0
	}
	switch situation {
	case Idle:
		fmt.Println(`{"state":"idle"}`)
	case Active:
		fmt.Println(`{"state":"active"}`)
	case FailedCoded:
		fmt.Println(`{"state":"error","errorClass":"rate_limit"}`)
	case FailedProse:
		fmt.Println(`{"state":"error","errorClass":"You have hit your usage limit, try again later"}`)
	case Garbage:
		fmt.Println("the agent is doing fine, probably idle")
	case ExitNonZero:
		fmt.Println(`{"state":"idle"}`)
		return 3
	case unreachable:
		fmt.Fprintln(os.Stderr, "the fictional machine did not answer")
		return 1
	case FailedUnmapped:
		fmt.Println(`{"state":"error","errorClass":"E_FICTIONAL_17"}`)
	case FailedStderr:
		fmt.Println(`{"state":"error"}`)
		fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
	case Hanging:
		time.Sleep(10 * time.Minute)
	case Oversized:
		fmt.Print(`{"state":"idle","padding":"`)
		w := bufio.NewWriter(os.Stdout)
		chunk := strings.Repeat("x", 1024)
		for written := 0; written < oversize; written += len(chunk) {
			w.WriteString(chunk)
		}
		w.Flush()
		fmt.Println(`"}`)
	}
	return 0
}

func standInClaude(dir string, situation Situation, args []string, generation string) int {
	session := ""
	for i, a := range args {
		if a == "--resume" && i+1 < len(args) {
			session = args[i+1]
		}
	}
	prompt, _ := io.ReadAll(os.Stdin)
	record(dir, Sent{Prompt: string(prompt), Argv: args, Session: session})
	ok := `{"type":"result","subtype":"success","is_error":false,"session_id":"` + standInSession + `","api_error_status":null}`
	switch situation {
	case MissingTerminal:
		fmt.Println(`{"type":"system","subtype":"init","session_id":"` + standInSession + `"}`)
	case RateLimitedSuccess:
		fmt.Println(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":1900000000}}`)
		fmt.Println(ok)
	case Idle:
		fmt.Println(ok)
	case FailedCoded:
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"` + standInSession + `","api_error_status":429}`)
		return 1
	case FailedProse:
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"` + standInSession + `","api_error_status":null,"result":"You have hit your usage limit (429)"}`)
		return 1
	case Garbage:
		fmt.Println("All done! The task is complete.")
	case ExitNonZero:
		fmt.Println(ok)
		return 1
	case FailedUnmapped:
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"` + standInSession + `","api_error_status":418}`)
		return 1
	case FailedStderr:
		fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
		return 1
	case Active, Hanging, Crashed:
		work(dir, generation)
	case Oversized:
		filler(oversize)
		fmt.Println(ok)
	}
	return 0
}

func codexLimitStream() {
	fmt.Println(`{"type":"thread.started","thread_id":"` + standInSession + `"}`)
	fmt.Println(`{"type":"turn.started"}`)
	fmt.Println(`{"type":"error","message":"Example usage limit message, try again later."}`)
	fmt.Println(`{"type":"turn.failed","error":{"message":"Example usage limit message, try again later."}}`)
}

func codexAppServer(situation Situation) int {
	sc := bufio.NewScanner(os.Stdin)
	for sc.Scan() {
		var m struct {
			ID *int `json:"id"`
		}
		if json.Unmarshal(sc.Bytes(), &m) != nil || m.ID == nil {
			continue
		}
		switch {
		case *m.ID == 1:
			fmt.Println(`{"id":1,"result":{"userAgent":"stand-in"}}`)
		case *m.ID == 2 && situation == FailedCoded:
			fmt.Println(`{"id":2,"result":{"ordinaryUsageAllowed":false,"rateLimits":{"rateLimitReachedType":"rate_limit_reached","primary":{"usedPercent":100,"windowDurationMins":10080,"resetsAt":1794393286}}}}`)
		case *m.ID == 2:
			fmt.Println(`{"id":2,"result":{"ordinaryUsageAllowed":true,"rateLimits":{"primary":{"usedPercent":12,"windowDurationMins":10080,"resetsAt":1794393286}}}}`)
		}
	}
	return 0
}

func standInCodex(dir string, situation Situation, args []string, generation string) int {
	session := ""
	if len(args) > 2 && args[1] == "resume" {
		session = args[len(args)-2]
	}
	prompt, _ := io.ReadAll(os.Stdin)
	record(dir, Sent{Prompt: string(prompt), Argv: args, Session: session})
	started := `{"type":"thread.started","thread_id":"` + standInSession + `"}`
	switch situation {
	case MissingTerminal:
		fmt.Println(started)
		fmt.Println(`{"type":"turn.started"}`)
	case Idle:
		fmt.Println(started)
		fmt.Println(`{"type":"turn.completed","usage":{}}`)
	case FailedCoded, FailedProse:
		codexLimitStream()
		return 1
	case FailedUnmapped:
		fmt.Println(started)
		fmt.Println(`{"type":"turn.failed","error":{"code":"fictional_new_code","message":"Example failure."}}`)
		return 1
	case FailedStderr:
		fmt.Println(started)
		fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
		return 1
	case ExitNonZero:
		fmt.Println(started)
		fmt.Println(`{"type":"turn.completed","usage":{}}`)
		return 1
	case Garbage:
		fmt.Println("All done! The task is complete.")
	case Active, Hanging, Crashed:
		work(dir, generation)
	case Oversized:
		fmt.Println(started)
		filler(oversize)
		fmt.Println(`{"type":"turn.completed","usage":{}}`)
	}
	return 0
}
