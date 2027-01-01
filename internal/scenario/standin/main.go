package main

import (
	"encoding/json"
	"fmt"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/envvar"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	liftFileSizeLimit()
	world := os.Getenv("SCENARIO_WORLD")
	if world == "" {
		fmt.Fprintln(os.Stderr, "standin: SCENARIO_WORLD is not set")
		os.Exit(97)
	}
	mark(world, "standin.started")
	code := play(world, strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), os.Args[1:])
	mark(world, "standin.ended")
	os.Exit(code)
}

func mark(world, name string) {
	f, err := os.OpenFile(filepath.Join(world, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	f.Write([]byte{'.'})
	f.Close()
}

func play(world, name string, args []string) int {
	switch name {
	case "claude":
		if isClaudeTurn(args) {
			return turn(world, name, args)
		}
		return claude(world, args)
	case "codex":
		if len(args) > 0 && args[0] == "app-server" {
			return 1
		}
		if isCodexProbe(args) {
			return codexProbe(world, args)
		}
		if len(args) == 0 || args[0] != "exec" {
			fmt.Fprintln(os.Stderr, "fictional: the stand-in runs only exec turns")
			return 1
		}
		return turn(world, name, args)
	case "agent":
		if len(args) == 1 && args[0] == "--version" {
			fmt.Println("2026.09.18-9a7762b")
			return 0
		}
		return turn(world, "cursor", args)
	}
	if name == "example-agent" {
		return exampleAgent(world, args)
	}
	if name == "git" {
		return gitProxy(world, args)
	}
	if len(args) > 1 && args[0] == "thread" && os.Remove(filepath.Join(world, "killbefore."+args[1])) == nil {
		mark(world, "standin.ended")
		killParent()
		os.Exit(1)
	}
	if len(args) > 1 && args[0] == "thread" {
		unwritable(filepath.Join(world, "readonly."+args[1]))
		holdUntilReleased(world, args[1])
	}
	code := run(world, args)
	if len(args) > 1 && args[0] == "thread" {
		unwritable(filepath.Join(world, "readonlyafter."+args[1]))
	}
	if len(args) > 1 && args[0] == "thread" && killDue(filepath.Join(world, "kill."+args[1])) {
		if os.Remove(filepath.Join(world, "kill."+args[1])) == nil {
			os.Stdout.Sync()
			mark(world, "standin.ended")
			killParent()
			os.Exit(code)
		}
	}
	return code
}

func run(world string, args []string) int {
	appendLine(filepath.Join(world, "calls.jsonl"), args)
	if len(args) > 1 && args[0] == "thread" {
		hangOnce(world, "bb."+args[1])
	}
	if _, err := os.Stat(filepath.Join(world, "bb.down")); err == nil {
		fmt.Fprintln(os.Stderr, "fictional: bb is unavailable")
		return 1
	}
	if b, err := os.ReadFile(filepath.Join(world, "kill.next")); err == nil && len(args) > 1 && strings.TrimSpace(string(b)) == args[1] {
		os.Remove(filepath.Join(world, "kill.next"))
		killSelf()
	}
	if len(args) >= 3 && args[0] == "provider-retry" {
		switch args[1] {
		case "explain":
			b, _ := json.Marshal(map[string]any{"threadId": args[2], "diagnostic": nil})
			return emit(world, args[2]+".retry-decision", string(b))
		case "status":
			return emit(world, args[2]+".retries", `{"retries":[]}`)
		case "cancel":
			var rows []map[string]any
			readJSON(filepath.Join(world, args[2]+".queue"), &rows)
			for _, r := range rows {
				if p, _ := r["payload"].(map[string]any); p["kind"] == "retry" {
					return deleteQueued(world, args[2], fmt.Sprint(r["id"]))
				}
			}
			fmt.Println(`{"ok":false,"error":{"code":"no_pending_retry","message":"fictional"}}`)
			return 1
		}
	}
	if len(args) == 3 && args[0] == "concurrency-limit" && args[1] == "status" && args[2] == "--json" {
		return emit(world, "concurrency-limit", `{"globalLimit":null,"hosts":[{"id":"host_example","status":"connected","availableParallelism":8,"automaticLimit":8,"effectiveLimit":8,"override":null}]}`)
	}
	if len(args) >= 2 && args[0] == "provider" {
		switch args[1] {
		case "list":
			return emit(world, "providers.list", "[]")
		case "models":
			if len(args) >= 3 {
				return emit(world, "models."+args[2], "[]")
			}
		}
	}
	if len(args) < 2 || args[0] != "thread" {
		fmt.Println(`{"ok":true}`)
		return 0
	}
	if failOnce(world, args[1]) {
		fmt.Fprintln(os.Stderr, "fictional: bb could not answer")
		return 1
	}
	switch args[1] {
	case "show":
		if !gate(world) {
			fmt.Fprintln(os.Stderr, "standin: the show gate was never opened")
			return 1
		}
		return showThread(world, arg(args, 2))
	case "list":
		if p := flagValue(args, "--parent-thread"); p != "" {
			if showsNotices(world) {
				return listWithNotices(world, p)
			}
			return listChildren(world, p, flagValue(args, "--limit"))
		}
		return emit(world, "place.list", `[]`)
	case "queue":
		switch arg(args, 2) {
		case "list":
			return emit(world, arg(args, 3)+".queue", `[]`)
		case "delete":
			return deleteQueued(world, arg(args, 3), arg(args, 4))
		}
	case "interactions":
		return emit(world, arg(args, 3)+".interactions", `[]`)
	case "log":
		return emitLog(world, arg(args, 2), flagValue(args, "--after-seq"))
	case "tell":
		msg, _ := io.ReadAll(os.Stdin)
		appendLine(filepath.Join(world, "sends.jsonl"), map[string]string{
			"kind": "tell", "thread": arg(args, 2), "mode": flagValue(args, "--mode"), "message": string(msg),
		})
		fmt.Println(`{"ok":true}`)
		return 0
	case "retry":
		return retry(world, arg(args, 2))
	case "spawn":
		return spawn(world, args)
	case "update":
		if value := flagValue(args, "--parent-notifications"); value != "" {
			if !showsNotices(world) {
				fmt.Println(`{"ok":false,"error":{"code":"unknown_option","message":"fictional"}}`)
				return 1
			}
			os.WriteFile(filepath.Join(world, arg(args, 2)+".notices"), []byte(value), 0o600)
			appendLine(filepath.Join(world, "notices.jsonl"), map[string]string{"child": arg(args, 2), "value": value})
		}
		if parent := flagValue(args, "--parent-thread"); parent != "" {
			return moveChild(world, arg(args, 2), parent)
		}
		if model := flagValue(args, "--model"); model != "" {
			setModel(world, arg(args, 2), model, flagValue(args, "--reasoning-level"))
		}
	}
	fmt.Println(`{"ok":true}`)
	return 0
}

func showsNotices(world string) bool {
	_, err := os.Stat(filepath.Join(world, "notifications"))
	return err == nil
}

func noticesOf(world, thread string) string {
	b, err := os.ReadFile(filepath.Join(world, thread+".notices"))
	if err != nil {
		return "auto"
	}
	return string(b)
}

func listWithNotices(world, parent string) int {
	rows := []map[string]any{}
	readJSON(filepath.Join(world, parent+".children"), &rows)
	for _, r := range rows {
		id, _ := r["id"].(string)
		var show map[string]map[string]any
		readJSON(filepath.Join(world, id+".show"), &show)
		r["status"], r["parentNotifications"] = show["thread"]["status"], noticesOf(world, id)
	}
	b, _ := json.Marshal(rows)
	fmt.Println(string(b))
	return 0
}

func showThread(world, thread string) int {
	var show map[string]any
	readJSON(filepath.Join(world, thread+".show"), &show)
	var options map[string]string
	readJSON(filepath.Join(world, thread+".options"), &options)
	if show == nil || options == nil {
		return emit(world, thread+".show", `{"thread":{"status":"idle"}}`)
	}
	show["executionOptions"] = options
	b, _ := json.Marshal(show)
	fmt.Println(string(b))
	return 0
}

func setModel(world, thread, model, reasoning string) {
	path := filepath.Join(world, thread+".options")
	var options map[string]string
	readJSON(path, &options)
	if options == nil {
		return
	}
	options["model"] = model
	if reasoning != "" {
		options["reasoningLevel"] = reasoning
	}
	writeJSON(path, options)
}

func modelLimited(world, model string) bool {
	_, err := os.Stat(filepath.Join(world, "probe-limited."+model))
	return model != "" && err == nil
}

func deleteQueued(world, thread, id string) int {
	path := filepath.Join(world, thread+".queue")
	var rows []map[string]any
	readJSON(path, &rows)
	kept := []map[string]any{}
	for _, r := range rows {
		if r["id"] != id {
			kept = append(kept, r)
		}
	}
	if len(kept) == len(rows) {
		fmt.Println(`{"ok":false,"error":{"code":"invalid_request","message":"fictional"}}`)
		return 1
	}
	writeJSON(path, kept)
	var show map[string]map[string]any
	readJSON(filepath.Join(world, thread+".show"), &show)
	if n, ok := show["thread"]["queuedMessageCount"].(float64); ok && n > 0 {
		show["thread"]["queuedMessageCount"] = n - 1
		writeJSON(filepath.Join(world, thread+".show"), show)
	}
	fmt.Println(`{"ok":true}`)
	return 0
}

func writeUntil(end time.Time) {
	for n := 0; time.Now().Before(end); n++ {
		if os.WriteFile(fmt.Sprintf("late-%d", n), nil, 0o600) != nil {
			return
		}
	}
}

func killSelf() {
	if p, err := os.FindProcess(os.Getpid()); err == nil {
		p.Kill()
	}
	select {}
}

func killDue(path string) bool {
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || n <= 1 {
		return true
	}
	os.WriteFile(path, []byte(strconv.Itoa(n-1)), 0o600)
	return false
}

func listChildren(world, parent, limit string) int {
	var listed []json.RawMessage
	readJSON(filepath.Join(world, parent+".children"), &listed)
	page := 200
	if n, err := strconv.Atoi(limit); err == nil {
		page = n
	}
	if len(listed) <= page {
		return emit(world, parent+".children", `[]`)
	}
	out, err := json.Marshal(listed[:page])
	if err != nil {
		return 1
	}
	fmt.Println(string(out))
	return 0
}

func moveChild(world, child, parent string) int {
	var show map[string]map[string]any
	readJSON(filepath.Join(world, child+".show"), &show)
	t := show["thread"]
	if t == nil {
		fmt.Println(`{"ok":false,"error":{"code":"not_found","message":"fictional"}}`)
		return 1
	}
	from, _ := t["parentThreadId"].(string)
	if from != "" && from != parent {
		var listed []map[string]any
		readJSON(filepath.Join(world, from+".children"), &listed)
		kept := []map[string]any{}
		for _, c := range listed {
			if c["id"] != child {
				kept = append(kept, c)
			}
		}
		writeJSON(filepath.Join(world, from+".children"), kept)
	}
	var listed []map[string]any
	readJSON(filepath.Join(world, parent+".children"), &listed)
	present := false
	for _, c := range listed {
		present = present || c["id"] == child
	}
	if !present {
		listed = append(listed, map[string]any{"id": child, "visibility": "hidden"})
	}
	if listed == nil {
		listed = []map[string]any{}
	}
	writeJSON(filepath.Join(world, parent+".children"), listed)
	t["parentThreadId"] = parent
	writeJSON(filepath.Join(world, child+".show"), show)
	appendLine(filepath.Join(world, "moves.jsonl"), map[string]string{"child": child, "from": from, "to": parent})
	fmt.Println(`{"ok":true}`)
	return 0
}

func spawn(world string, args []string) int {
	mode := nextMode(filepath.Join(world, "spawn.modes"))
	if mode == "refuse" {
		fmt.Println(`{"ok":false,"error":{"code":"unknown_option"}}`)
		return 1
	}
	prompt, _ := io.ReadAll(os.Stdin)
	var made []string
	readJSON(filepath.Join(world, "spawned.json"), &made)
	id := fmt.Sprintf("thr_example_new%d", len(made)+1)
	made = append(made, id)
	writeJSON(filepath.Join(world, "spawned.json"), made)
	project, environment, title := flagValue(args, "--project"), flagValue(args, "--environment"), flagValue(args, "--title")
	parent, provider := flagValue(args, "--parent-thread"), flagValue(args, "--provider")
	show := map[string]any{"id": id, "status": "active", "projectId": project, "environmentId": environment, "permissionMode": flagValue(args, "--permission-mode")}
	if provider != "" {
		show["providerId"] = provider
	}
	if parent != "" {
		show["parentThreadId"] = parent
		var listed []map[string]any
		readJSON(filepath.Join(world, parent+".children"), &listed)
		writeJSON(filepath.Join(world, parent+".children"), append(listed, map[string]any{"id": id, "visibility": "hidden"}))
	}
	writeJSON(filepath.Join(world, id+".show"), map[string]any{"thread": show})
	appendLine(filepath.Join(world, "sends.jsonl"), map[string]string{
		"kind": "spawn", "thread": id, "title": title, "mode": flagValue(args, "--permission-mode"), "message": string(prompt),
		"parent": parent, "provider": provider, "model": flagValue(args, "--model"), "reasoning": flagValue(args, "--reasoning-level"),
	})
	if mode != "unlisted" {
		var listed []map[string]any
		readJSON(filepath.Join(world, "place.list"), &listed)
		writeJSON(filepath.Join(world, "place.list"), append(listed, map[string]any{"id": id, "title": title}))
	}
	switch mode {
	case "lost":
		return 1
	case "unlisted":
		fmt.Println(`{"ok":false,"error":{"code":"internal_error"}}`)
		return 1
	}
	b, _ := json.Marshal(map[string]string{"id": id, "projectId": project, "environmentId": environment})
	fmt.Println(string(b))
	return 0
}

func nextMode(path string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return "ok"
	}
	lines := strings.Split(strings.TrimSpace(string(b)), "\n")
	if len(lines) == 0 || lines[0] == "" {
		return "ok"
	}
	os.WriteFile(path, []byte(strings.Join(lines[1:], "\n")), 0o600)
	return strings.TrimSpace(lines[0])
}

func claude(world string, args []string) int {
	appendLine(filepath.Join(world, "probes.jsonl"), args)
	hangOnce(world, "probe")
	model := flagValue(args, "--model")
	if model == "" {
		model = "default"
	}
	if readMode(filepath.Join(world, "net.mode"), "online") != "online" {
		fmt.Fprintln(os.Stderr, "fictional: could not connect")
		return 1
	}
	account := accountOf("claude")
	if len(args) > 0 && args[0] == "-p" {
		appendLine(filepath.Join(world, "probe-accounts.jsonl"), account)
	}
	_, limited := os.Stat(filepath.Join(world, "probe-limited."+model))
	if limited == nil || accountMode(world, account) == "limit" {
		fmt.Println(`{"type":"result","subtype":"error_during_execution","is_error":true,"api_error_status":429,"result":"fictional limit"}`)
		return 1
	}
	fmt.Println(`{"type":"result","subtype":"success","is_error":false,"session_id":"session_example_probe","result":"OK"}`)
	return 0
}

func readJSON(path string, v any) {
	if b, err := os.ReadFile(path); err == nil {
		json.Unmarshal(b, v)
	}
}

func writeJSON(path string, v any) {
	b, _ := json.Marshal(v)
	tmp := path + ".tmp"
	os.WriteFile(tmp, b, 0o600)
	os.Rename(tmp, path)
}

func arg(args []string, i int) string {
	if i < len(args) {
		return args[i]
	}
	return ""
}

func flagValue(args []string, name string) string {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == name {
			return args[i+1]
		}
	}
	return ""
}

func modelOf(args []string) string {
	if m := flagValue(args, "--model"); m != "" {
		return m
	}
	return flagValue(args, "-m")
}

func emit(world, name, fallback string) int {
	b, err := os.ReadFile(filepath.Join(world, name))
	if err != nil {
		b = []byte(fallback)
	}
	os.Stdout.Write(b)
	fmt.Println()
	return 0
}

func emitLog(world, thread, after string) int {
	var events []map[string]any
	if b, err := os.ReadFile(filepath.Join(world, thread+".log")); err == nil {
		if err := json.Unmarshal(b, &events); err != nil {
			fmt.Fprintln(os.Stderr, "standin: bad log fixture:", err)
			return 98
		}
	}
	min, _ := strconv.ParseFloat(after, 64)
	out := []map[string]any{}
	for _, e := range events {
		if seq, _ := e["seq"].(float64); seq > min {
			out = append(out, e)
		}
	}
	b, _ := json.Marshal(out)
	os.Stdout.Write(b)
	fmt.Println()
	return 0
}

func appendLine(path string, v any) {
	b, _ := json.Marshal(v)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	f.Write(append(b, '\n'))
}

func retry(world, thread string) int {
	var show struct {
		Thread struct {
			Status string `json:"status"`
		} `json:"thread"`
	}
	b, _ := os.ReadFile(filepath.Join(world, thread+".show"))
	if json.Unmarshal(b, &show) != nil || show.Thread.Status != "error" {
		fmt.Println(`{"ok":false,"error":{"code":"no_failed_turn","message":"fictional"}}`)
		return 1
	}
	appendLine(filepath.Join(world, "sends.jsonl"), map[string]string{"kind": "retry", "thread": thread})
	fmt.Println(`{"ok":true,"delivery":"sent","attempt":1}`)
	return 0
}

const exampleSession = "sess_example_0001"

func exampleAgent(world string, args []string) int {
	if len(args) < 2 || args[0] != "run" || args[1] != "--json" {
		fmt.Fprintln(os.Stderr, "example-agent: usage: run --json [--session ID]")
		return 64
	}
	prompt, _ := io.ReadAll(os.Stdin)
	appendLine(filepath.Join(world, "sends.jsonl"), map[string]string{
		"kind": "turn", "thread": "example-agent", "mode": flagValue(args, "--session"), "message": string(prompt),
	})
	outcome := "ok"
	path := filepath.Join(world, "example-agent.turns")
	if b, err := os.ReadFile(path); err == nil {
		lines := strings.Split(strings.TrimSpace(string(b)), "\n")
		if len(lines) > 0 && lines[0] != "" {
			outcome = lines[0]
			os.WriteFile(path, []byte(strings.Join(lines[1:], "\n")+"\n"), 0o600)
		}
	}
	if outcome == "ok" && readMode(filepath.Join(world, "net.mode"), "online") != "online" {
		outcome = "failed"
	}
	status, code := "ok", 0
	switch outcome {
	case "failed":
		status, code = "failed", 1
	case "needs_input":
		status, code = "needs_input", 2
	}
	if outcome == "failed_no_session" {
		fmt.Println(`{"type":"result","status":"failed"}`)
		return 1
	}
	fmt.Printf(`{"type":"result","status":%q,"session":%q}`+"\n", status, exampleSession)
	return code
}

const HeadlessSession = "00000000-0000-4000-8000-0000000000aa"

func isCodexProbe(args []string) bool {
	for _, a := range args {
		if a == "--ephemeral" {
			return true
		}
	}
	return false
}

func codexProbe(world string, args []string) int {
	appendLine(filepath.Join(world, "probes.jsonl"), args)
	hangOnce(world, "probe")
	account := accountOf("codex")
	appendLine(filepath.Join(world, "probe-accounts.jsonl"), account)
	if readMode(filepath.Join(world, "net.mode"), "online") != "online" {
		fmt.Fprintln(os.Stderr, "fictional: could not connect")
		return 1
	}
	if accountMode(world, account) == "limit" || modelLimited(world, modelOf(args)) {
		fmt.Println(`{"type":"turn.failed","error":{"type":"usage_limit_reached","status":429}}`)
		return 1
	}
	fmt.Println(`{"type":"turn.completed"}`)
	return 0
}

func isClaudeTurn(args []string) bool {
	return len(args) > 2 && args[0] == "-p" && args[1] == "--output-format" && args[2] == "json"
}

func turn(world, cli string, args []string) int {
	prompt, _ := io.ReadAll(os.Stdin)
	resumed := ""
	switch cli {
	case "claude":
		resumed = flagValue(args, "--resume")
	case "codex":
		if len(args) > 2 && args[0] == "exec" && args[1] == "resume" {
			resumed = args[len(args)-2]
		}
	case "cursor":
		for _, a := range args {
			if strings.HasPrefix(a, "--resume=") {
				resumed = strings.TrimPrefix(a, "--resume=")
			}
		}
	}
	account := accountOf(cli)
	appendLine(filepath.Join(world, "sends.jsonl"), map[string]string{"kind": "turn", "thread": cli, "mode": resumed, "message": string(prompt), "account": account, "model": modelOf(args)})
	var received []string
	for _, n := range append(append([]string{}, envvar.SupervisorSession...), control.SupervisedLoopVar) {
		if _, set := os.LookupEnv(n); set {
			received = append(received, n)
		}
	}
	appendLine(filepath.Join(world, "turn-session-vars.jsonl"), map[string]string{"cli": cli, "received": strings.Join(received, " ")})
	if os.Remove(filepath.Join(world, "kill.turn")) == nil {
		mark(world, "standin.ended")
		killParent()
		os.Exit(1)
	}
	if lasts, err := time.ParseDuration(readMode(filepath.Join(world, "turn.lasts"), "0s")); err == nil {
		time.Sleep(lasts)
	}
	if lasts, err := time.ParseDuration(readMode(filepath.Join(world, "turn.writes"), "0s")); err == nil {
		writeUntil(time.Now().Add(lasts))
	}
	if os.Remove(filepath.Join(world, "turn.killed")) == nil {
		killSelf()
	}
	mode := accountMode(world, account)
	if mode == "" && modelLimited(world, modelOf(args)) {
		mode = "limit"
	}
	if mode == "" {
		mode = readMode(filepath.Join(world, "headless.mode"), "")
	}
	if mode == "" {
		mode = readMode(filepath.Join(world, "net.mode"), "online")
	}
	if mode == "limit" {
		if resets, ok := limitResets(world); ok {
			if !time.Now().Before(resets) {
				mode = "online"
			} else if cli == "claude" {
				fmt.Printf(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","resetsAt":%d}}`+"\n", resets.Unix())
			}
		}
	}
	if declined(cli, mode) {
		if cli == "claude" && mode == "refused" {
			return 0
		}
		return 1
	}
	switch mode {
	case "silent":
		return 1
	case "portal":
		fmt.Println("<html><body>Fictional sign-in page</body></html>")
		return 1
	case "online":
		workStep(world)
		switch cli {
		case "claude":
			fmt.Printf(`{"type":"result","subtype":"success","is_error":false,"session_id":%q,"api_error_status":null}`+"\n", HeadlessSession)
		case "cursor":
			fmt.Printf(`{"type":"system","subtype":"init","session_id":%q}`+"\n"+`{"type":"result","subtype":"success","is_error":false,"session_id":%q}`+"\n", HeadlessSession, HeadlessSession)
		default:
			fmt.Printf(`{"type":"thread.started","thread_id":%q}`+"\n"+`{"type":"turn.completed","usage":{}}`+"\n", HeadlessSession)
		}
		return 0
	}
	switch cli {
	case "claude":
		fmt.Printf(`{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":%q,"api_error_status":null}`+"\n", HeadlessSession)
	case "cursor":
		fmt.Printf(`{"type":"system","subtype":"init","session_id":%q}`+"\n"+`{"type":"connection","subtype":"reconnecting","session_id":%q,"attempt":1}`+"\n", HeadlessSession, HeadlessSession)
		fmt.Fprintln(os.Stderr, "fictional: could not connect")
	default:
		fmt.Printf(`{"type":"thread.started","thread_id":%q}`+"\n"+`{"type":"turn.failed","error":{"type":"stream_disconnected"}}`+"\n", HeadlessSession)
	}
	return 1
}

func limitResets(world string) (time.Time, bool) {
	path := filepath.Join(world, "limit.resets")
	seconds, err := strconv.ParseInt(readMode(path, ""), 10, 64)
	if err == nil && seconds > 0 {
		return time.Unix(seconds, 0), true
	}
	lasts, err := time.ParseDuration(readMode(filepath.Join(world, "limit.lasts"), ""))
	if err != nil || lasts <= 0 {
		return time.Time{}, false
	}
	resets := time.Unix(time.Now().Add(lasts).Unix(), 0)
	if os.WriteFile(path, []byte(strconv.FormatInt(resets.Unix(), 10)), 0o600) != nil {
		return time.Time{}, false
	}
	return resets, true
}

func workStep(world string) {
	tasks, err := os.ReadFile(filepath.Join(world, "tasks.txt"))
	if err != nil {
		return
	}
	done, _ := os.ReadFile(filepath.Join(world, "done.txt"))
	list := strings.Split(strings.TrimSpace(string(tasks)), "\n")
	finished := strings.Count(string(done), "\n")
	if finished >= len(list) {
		return
	}
	f, err := os.OpenFile(filepath.Join(world, "done.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	fmt.Fprintf(f, "%s finished step %d of %d: %s\n", time.Now().UTC().Format("15:04:05Z"), finished+1, len(list), list[finished])
	f.Close()
}

func readMode(path, fallback string) string {
	b, err := os.ReadFile(path)
	if err != nil || strings.TrimSpace(string(b)) == "" {
		return fallback
	}
	return strings.TrimSpace(string(b))
}

func gate(world string) bool {
	b, err := os.ReadFile(filepath.Join(world, "show.gate"))
	if err != nil {
		return true
	}
	want, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	mark(world, "standin.held")
	defer mark(world, "standin.released")
	f, err := os.OpenFile(filepath.Join(world, "show.arrived"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		f.Write([]byte{'.'})
		f.Close()
	}
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		if _, err := os.Stat(filepath.Join(world, "show.open")); err == nil {
			return true
		}
		if info, err := os.Stat(filepath.Join(world, "show.arrived")); err == nil && want > 0 && info.Size() >= int64(want) {
			return true
		}
		time.Sleep(5 * time.Millisecond)
	}
	return false
}

func failOnce(world, command string) bool {
	path := filepath.Join(world, "fail."+command)
	b, err := os.ReadFile(path)
	if err != nil {
		return false
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	if n <= 0 {
		return false
	}
	os.WriteFile(path, []byte(strconv.Itoa(n-1)), 0o600)
	return true
}

func unwritable(path string) {
	b, err := os.ReadFile(path)
	if err != nil {
		return
	}
	os.Remove(path)
	os.Chmod(strings.TrimSpace(string(b)), 0o500)
}

func hangOnce(world, key string) {
	if os.Remove(filepath.Join(world, "hang."+key)) != nil {
		return
	}
	time.Sleep(10 * time.Minute)
}

func gitProxy(world string, args []string) int {
	appendLine(filepath.Join(world, "git-calls.jsonl"), args)
	hangOnce(world, "git")
	if step := laneStartStep(args); step != "" {
		holdUntilReleased(world, step)
	}
	realGit := os.Getenv("SCENARIO_REAL_GIT")
	if realGit == "" {
		fmt.Fprintln(os.Stderr, "standin: SCENARIO_REAL_GIT is not set")
		return 1
	}
	cmd := exec.Command(realGit, args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			return exit.ExitCode()
		}
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return 0
}

func laneStartStep(args []string) string {
	line := " " + strings.Join(args, " ") + " "
	switch {
	case strings.Contains(line, " worktree add "):
		return "lane-worktree"
	case strings.Contains(line, " config ") && strings.HasSuffix(line, " --get remote.origin.url "):
		return "lane-recorded"
	}
	return ""
}

func holdUntilReleased(world, command string) {
	path := filepath.Join(world, "hold."+command)
	if _, err := os.Stat(path); err != nil || !killDue(path) {
		return
	}
	os.Remove(path)
	mark(world, "standin.held")
	defer mark(world, "standin.released")
	os.WriteFile(filepath.Join(world, command+".held"), nil, 0o600)
	for deadline := time.Now().Add(30 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(world, command+".release")); err == nil {
			return
		}
	}
}

func accountOf(cli string) string {
	name := map[string]string{"claude": "CLAUDE_CONFIG_DIR", "codex": "CODEX_HOME"}[cli]
	if dir := os.Getenv(name); name != "" && dir != "" {
		return filepath.Base(dir)
	}
	return ""
}

func accountMode(world, account string) string {
	if account == "" {
		return ""
	}
	return readMode(filepath.Join(world, "account."+account), "")
}

func declined(cli, mode string) bool {
	claude := map[string]string{
		"limit":      `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":%q,"api_error_status":429}`,
		"refused":    `{"type":"result","subtype":"success","is_error":false,"session_id":%q,"stop_reason":"refusal"}`,
		"restricted": `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":%q,"api_error_status":403}`,
		"unknown":    `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":%q,"api_error_status":null}`,
	}
	codex := map[string]string{
		"limit":      `{"type":"turn.failed","error":{"type":"usage_limit_reached","status":429}}`,
		"refused":    `{"type":"turn.failed","error":{"code":"cyberpolicy","type":"invalid_request_error","status":400}}`,
		"restricted": `{"type":"turn.failed","error":{"type":"permission_error","status":403}}`,
		"unknown":    `{"type":"turn.failed","error":{"type":"fictional_unclassified_error"}}`,
	}
	switch cli {
	case "claude":
		line, ok := claude[mode]
		if !ok {
			return false
		}
		fmt.Printf(line+"\n", HeadlessSession)
	case "codex":
		line, ok := codex[mode]
		if !ok {
			return false
		}
		fmt.Printf(`{"type":"thread.started","thread_id":%q}`+"\n"+line+"\n", HeadlessSession)
	default:
		return false
	}
	return true
}
