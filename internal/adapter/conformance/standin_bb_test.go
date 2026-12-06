package conformance

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// standInBB plays the bb command-line interface for one fictional thread.
// Its JSON follows the field shapes of the bb adapter's own synthetic
// fixtures. Every staging of a situation starts a new epoch, so the thread
// log's sequence numbers only grow, as a real thread log's do.
func standInBB(dir string, situation Situation, args []string) int {
	if len(args) < 2 || args[0] != "thread" {
		return unknownBBCommand()
	}
	switch args[1] {
	case "tell":
		prompt, _ := io.ReadAll(os.Stdin)
		record(dir, Sent{Prompt: string(prompt), Argv: args})
		fmt.Println(`{"ok":true}`)
		return 0
	case "stop":
		f, _ := os.OpenFile(filepath.Join(dir, "stops"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		f.WriteString("stop\n")
		f.Close()
		os.WriteFile(filepath.Join(dir, "situation"), []byte(Idle), 0o600)
		fmt.Println(`{"ok":true}`)
		return 0
	case "list":
		fmt.Println(`[]`)
		return 0
	case "interactions":
		if situation == Waiting {
			fmt.Println(`[{"id":"pint_example1","status":"pending"}]`)
		} else {
			fmt.Println(`[]`)
		}
		return 0
	case "log":
		return standInBBLog(dir, situation, args)
	case "show":
		return standInBBShow(situation)
	}
	return unknownBBCommand()
}

func unknownBBCommand() int {
	fmt.Println(`{"ok":false,"error":{"code":"unknown_command"}}`)
	return 1
}

func standInBBShow(situation Situation) int {
	thread := func(status string) {
		fmt.Printf(`{"thread":{"id":"thr_example_conformance","status":%q,"queuedMessageCount":0,"archivedAt":null,"deletedAt":null}}`+"\n", status)
	}
	switch situation {
	case Active:
		thread("active")
	case FailedCoded, FailedProse, FailedUnmapped, FailedStderr:
		thread("error")
	case Garbage:
		fmt.Println("the thread is doing fine, probably idle")
	case Hanging:
		time.Sleep(10 * time.Minute)
	case Oversized:
		fmt.Print(`{"thread":{"id":"thr_example_conformance","status":"idle","padding":"`)
		w := bufio.NewWriter(os.Stdout)
		chunk := strings.Repeat("x", 1024)
		for written := 0; written < oversize; written += len(chunk) {
			w.WriteString(chunk)
		}
		w.Flush()
		fmt.Println(`"}}`)
	case ExitNonZero:
		thread("idle")
		return 3
	default: // Idle, Waiting, and a thread that was never staged
		thread("idle")
	}
	return 0
}

func standInBBLog(dir string, situation Situation, args []string) int {
	providerError := func(category, status, code string) map[string]any {
		var info map[string]any
		_ = json.Unmarshal([]byte(fmt.Sprintf(`{"category":%q,"httpStatusCode":%s,"providerCode":%q}`, category, status, code)), &info)
		return map[string]any{"type": "provider/error", "data": map[string]any{
			"message": "You have hit your usage limit, try again later", "detail": "x", "willRetry": nil, "errorInfo": info}}
	}
	started := map[string]any{"type": "turn/started", "data": map[string]any{"providerThreadId": "p-example"}}
	var events []map[string]any
	switch situation {
	case FailedCoded:
		events = []map[string]any{started, providerError("rate-limit", "429", "rate_limit_event")}
	case FailedProse:
		events = []map[string]any{started, providerError("unknown", "null", "unknown")}
	case FailedUnmapped:
		events = []map[string]any{started, providerError("fictional-17", "null", "E_FICTIONAL_17")}
	case FailedStderr:
		events = []map[string]any{started}
		fmt.Fprintln(os.Stderr, "rate limit exceeded (429), try again later")
	}
	b, _ := os.ReadFile(filepath.Join(dir, "epoch"))
	epoch, _ := strconv.ParseInt(strings.TrimSpace(string(b)), 10, 64)
	after, limit := int64(0), 100
	for i := 0; i+1 < len(args); i++ {
		switch args[i] {
		case "--after-seq":
			after, _ = strconv.ParseInt(args[i+1], 10, 64)
		case "--limit":
			limit, _ = strconv.Atoi(args[i+1])
		}
	}
	out := []map[string]any{}
	for i, e := range events {
		seq := epoch*100 + int64(i) + 1
		if seq > after && len(out) < limit {
			e["seq"] = seq
			out = append(out, e)
		}
	}
	enc, _ := json.Marshal(out)
	fmt.Println(string(enc))
	return 0
}
