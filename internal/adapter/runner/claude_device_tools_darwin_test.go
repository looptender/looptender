package runner

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

type DeviceCall struct {
	Tool  string
	Input map[string]any
}

type DeviceOutcome struct {
	Denied  bool
	IsError bool
}

type DeviceTools struct {
	Root, Work, Bin string

	bench  *deviceBench
	claude deviceClaude
	calls  []DeviceCall
	mu     sync.Mutex
	failed map[string]bool
}

func NewDeviceTools(t *testing.T) *DeviceTools {
	t.Helper()
	b, _ := deviceSetup(t)
	l, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	b.close()
	d := &DeviceTools{bench: b, failed: map[string]bool{}}
	b.deviceEndpoint = &deviceEndpoint{URL: "http://" + l.Addr().String()}
	b.server = &http.Server{Handler: http.HandlerFunc(d.serve), ReadHeaderTimeout: 30 * time.Second}
	go b.server.Serve(l)
	if d.claude, err = b.claude(b.helperSettings()); err != nil {
		t.Fatal(err)
	}
	sandboxCase(t, b, d.claude)
	d.Work, d.Root = d.claude.work, filepath.Dir(d.claude.work)
	d.Bin = d.claude.scratchPrograms(t)
	return d
}

func (d deviceClaude) scratchPrograms(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(filepath.Dir(d.work), "bin")
	if err := os.Mkdir(bin, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "security"), []byte("#!/bin/sh\nexit 44\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	launcher, err := os.ReadFile(d.cli)
	if err != nil {
		t.Fatal(err)
	}
	withBin := strings.Replace(string(launcher), " PATH=", " PATH="+shellQuoted(bin)+":", 1)
	if withBin == string(launcher) {
		t.Fatal("the launcher sets no PATH")
	}
	if err := os.WriteFile(d.cli, []byte(withBin), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

func (d *DeviceTools) serve(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Model    string            `json:"model"`
		Tools    []json.RawMessage `json:"tools"`
		Messages []struct {
			Content json.RawMessage `json:"content"`
		} `json:"messages"`
	}
	json.NewDecoder(io.LimitReader(r.Body, 64<<20)).Decode(&in)
	d.mu.Lock()
	for _, m := range in.Messages {
		var blocks []struct {
			Type    string `json:"type"`
			ID      string `json:"tool_use_id"`
			IsError bool   `json:"is_error"`
		}
		json.Unmarshal(m.Content, &blocks)
		for _, b := range blocks {
			if b.Type == "tool_result" {
				d.failed[b.ID] = b.IsError
			}
		}
	}
	next, calls := len(d.failed), d.calls
	d.mu.Unlock()
	key := r.Header.Get("X-Api-Key")
	if key == "" {
		key = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	}
	e := d.bench.deviceEndpoint
	e.mu.Lock()
	e.requests = append(e.requests, deviceRequest{r.URL.Path, in.Model, key})
	n := len(e.requests)
	e.mu.Unlock()
	if r.URL.Path != "/v1/messages" {
		http.NotFound(w, r)
		return
	}
	if len(in.Tools) == 0 || next >= len(calls) {
		streamDeviceAnswer(w, deviceAnswer{stop: "end_turn", input: 10, output: 10}, n, in.Model, `{"type":"text","text":""}`, `{"type":"text_delta","text":"example answer"}`)
		return
	}
	input, _ := json.Marshal(calls[next].Input)
	partial, _ := json.Marshal(string(input))
	streamDeviceAnswer(w, deviceAnswer{stop: "tool_use", input: 10, output: 10}, n, in.Model,
		fmt.Sprintf(`{"type":"tool_use","id":%q,"name":%q,"input":{}}`, deviceCallID(next), calls[next].Tool),
		`{"type":"input_json_delta","partial_json":`+string(partial)+`}`)
}

func (d *DeviceTools) Endpoint() string { return "127.0.0.1:" + d.bench.port() }

func deviceCallID(i int) string { return fmt.Sprintf("toolu_example%d", i) }

func (d *DeviceTools) Run(t *testing.T, route config.Claude, calls []DeviceCall) []DeviceOutcome {
	t.Helper()
	d.mu.Lock()
	d.calls = calls
	d.mu.Unlock()
	route.CLI, route.Model = d.claude.cli, deviceModel
	route.Env = map[string]string{"CLAUDE_CONFIG_DIR": d.claude.account}
	h := NewClaude(route, d.claude.state)
	if err := runDeviceTurn(context.Background(), h, 0); err != nil {
		t.Fatal(err)
	}
	st, _, err := h.status()
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Subtype string `json:"subtype"`
		IsError bool   `json:"is_error"`
		Denials []struct {
			Tool string `json:"tool_name"`
			ID   string `json:"tool_use_id"`
		} `json:"permission_denials"`
	}
	if err := json.Unmarshal(st.Stdout, &result); err != nil || result.Subtype != "success" || result.IsError {
		t.Fatalf("the turn did not succeed: %v subtype %q", err, result.Subtype)
	}
	if err := d.bench.onlyTheFictionalKey(); err != nil {
		t.Fatal(err)
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DeviceOutcome, len(calls))
	for i := range calls {
		isError, answered := d.failed[deviceCallID(i)]
		if !answered {
			t.Fatalf("call %d was never answered", i)
		}
		out[i].IsError = isError
	}
	for _, denial := range result.Denials {
		for i := range calls {
			if denial.ID == deviceCallID(i) {
				if denial.Tool != calls[i].Tool {
					t.Errorf("call %d: the denial names %q", i, denial.Tool)
				}
				out[i].Denied = true
			}
		}
	}
	return out
}
