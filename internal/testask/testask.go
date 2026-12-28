package testask

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	standIn  = "__ask-stand-in"
	leftover = "__ask-leftover"

	lifetime = 2 * time.Minute

	Answers       = "answers"
	LoadsMore     = "loads-more"
	KeepsRunning  = "keeps-running"
	AnswerText    = "fictional answer"
	snapshotTool  = "mcp__ask__snapshot"
	forbiddenTool = "Bash"
)

func init() {
	if len(os.Args) > 2 && os.Args[1] == leftover {
		time.Sleep(lifetime)
		os.Exit(0)
	}
	if len(os.Args) > 2 && os.Args[1] == standIn {
		if err := run(os.Args[2], os.Args[3:]); err != nil {
			_ = os.WriteFile(filepath.Join(os.Args[2], "failure"), []byte(err.Error()), 0o600)
			os.Exit(3)
		}
		os.Exit(0)
	}
}

type Call struct {
	Args         []string
	Stdin        string
	Instructions string
	Leftover     int
}

type Program struct {
	Path, folder string
}

func Install(t testing.TB, folder, behaviour string) Program {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(folder, 0o700); err != nil {
		t.Fatal(err)
	}
	p := Program{Path: filepath.Join(folder, "claude"), folder: folder}
	script := "#!/bin/sh\nexec '" + self + "' " + standIn + " \"$(dirname \"$0\")\" \"$@\"\n"
	if runtime.GOOS == "windows" {
		p.Path += ".cmd"
		script = "@ECHO off\r\nSETLOCAL\r\n\"" + self + "\" " + standIn + " \"%~dp0.\" %*\r\n"
	}
	if err := os.WriteFile(p.Path, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	p.Behave(t, behaviour)
	return p
}

func (p Program) Behave(t testing.TB, behaviour string) {
	t.Helper()
	_ = os.Remove(filepath.Join(p.folder, "call"))
	if err := os.WriteFile(filepath.Join(p.folder, "behaviour"), []byte(behaviour), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (p Program) Started() bool {
	_, err := os.Stat(filepath.Join(p.folder, "call"))
	return err == nil
}

func (p Program) Call(t testing.TB) Call {
	t.Helper()
	for end := time.Now().Add(30 * time.Second); !p.Started(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			failure, _ := os.ReadFile(filepath.Join(p.folder, "failure"))
			t.Fatalf("the stand-in did not start: %s", failure)
		}
	}
	raw, err := os.ReadFile(filepath.Join(p.folder, "call"))
	if err != nil {
		t.Fatal(err)
	}
	var c Call
	if err := json.Unmarshal(raw, &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func after(args []string, flag string) string {
	if i := slices.Index(args, flag); i >= 0 && i+1 < len(args) {
		return args[i+1]
	}
	return ""
}

func run(folder string, args []string) error {
	behaviour, err := os.ReadFile(filepath.Join(folder, "behaviour"))
	if err != nil {
		return err
	}
	self, err := os.Executable()
	if err != nil {
		return err
	}
	child := exec.Command(self, leftover, folder)
	if err := child.Start(); err != nil {
		return err
	}
	stdin, err := io.ReadAll(os.Stdin)
	if err != nil {
		return err
	}
	call := Call{Args: args, Stdin: string(stdin), Leftover: child.Process.Pid}
	if path := after(args, "--system-prompt-file"); path != "" {
		text, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		call.Instructions = string(text)
	}
	raw, err := json.Marshal(call)
	if err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(folder, "new-call"), raw, 0o600); err != nil {
		return err
	}
	if err := os.Rename(filepath.Join(folder, "new-call"), filepath.Join(folder, "call")); err != nil {
		return err
	}
	tools := []string{snapshotTool}
	if string(behaviour) == LoadsMore {
		tools = append(tools, forbiddenTool)
	}
	if err := emit(map[string]any{"type": "system", "subtype": "init", "tools": tools}); err != nil {
		return err
	}
	if string(behaviour) != Answers {
		time.Sleep(lifetime)
		return errors.New("the stand-in was not stopped")
	}
	cites := []any{}
	id, err := readSnapshot(after(args, "--mcp-config"))
	if err != nil {
		return err
	}
	if id != "" {
		cites = append(cites, map[string]string{"call": id})
		use := map[string]any{"type": "tool_use", "id": "toolu_example", "name": snapshotTool, "input": map[string]any{}}
		if err := emit(map[string]any{"type": "assistant", "message": map[string]any{"content": []any{use}}}); err != nil {
			return err
		}
	}
	answer, err := json.Marshal(map[string]any{"parts": []any{map[string]string{"t": AnswerText}}, "cites": cites})
	if err != nil {
		return err
	}
	return emit(map[string]any{"type": "result", "subtype": "success", "is_error": false, "result": string(answer), "usage": map[string]int{"input_tokens": 1, "output_tokens": 1}})
}

func emit(event any) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	_, err = os.Stdout.Write(append(raw, '\n'))
	return err
}

func readSnapshot(config string) (string, error) {
	raw, err := os.ReadFile(config)
	if err != nil {
		return "", err
	}
	var file struct {
		Servers map[string]struct {
			Command string            `json:"command"`
			Args    []string          `json:"args"`
			Env     map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return "", err
	}
	server := file.Servers["ask"]
	if server.Command == "" {
		return "", nil
	}
	cmd := exec.Command(server.Command, server.Args...)
	cmd.Env = os.Environ()
	for name, value := range server.Env {
		cmd.Env = append(cmd.Env, name+"="+value)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", err
	}
	if err := cmd.Start(); err != nil {
		return "", err
	}
	defer cmd.Wait()
	defer in.Close()
	replies := bufio.NewReader(out)
	ask := func(id int, method, params string) (string, error) {
		if _, err := fmt.Fprintf(in, `{"jsonrpc":"2.0","id":%s,"method":%q,"params":%s}`+"\n", strconv.Itoa(id), method, params); err != nil {
			return "", err
		}
		return replies.ReadString('\n')
	}
	if _, err := ask(1, "initialize", `{"protocolVersion":"2025-06-18"}`); err != nil {
		return "", err
	}
	line, err := ask(2, "tools/call", `{"name":"snapshot","arguments":{}}`)
	if err != nil {
		return "", err
	}
	var reply struct {
		Result struct {
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &reply); err != nil {
		return "", err
	}
	if len(reply.Result.Content) == 0 {
		return "", errors.New("no snapshot: " + strings.TrimSpace(line))
	}
	var body struct {
		CallID string `json:"callId"`
	}
	if err := json.Unmarshal([]byte(reply.Result.Content[0].Text), &body); err != nil {
		return "", err
	}
	return body.CallID, nil
}
