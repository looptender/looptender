package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
	"github.com/looptender/looptender/internal/away"
	"github.com/looptender/looptender/internal/config"
)

const (
	hookSaysTurn  = "[looptender:away example=turn-"
	hookSaysStart = "[looptender:away example=start-"
)

func TestDeviceTheAwayHooksTextReachesTheModel(t *testing.T) {
	d := NewDeviceTools(t)
	var mu sync.Mutex
	var bodies []string
	d.bench.server.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(io.LimitReader(r.Body, 64<<20))
		mu.Lock()
		if r.URL.Path == "/v1/messages" {
			bodies = append(bodies, string(body))
		}
		mu.Unlock()
		r.Body = io.NopCloser(bytes.NewReader(body))
		d.serve(w, r)
	})
	calls := filepath.Join(d.Root, "hook-calls")
	standIn := "#!/bin/sh\nread -r given && given=input\nprintf '%s [%s]\\n' \"$*\" \"$given\" >> " + shellQuoted(calls) + "\nn=$(($(wc -l < " + shellQuoted(calls) + ")))\ncase \"$*\" in\n*'--event turn') echo '" + hookSaysTurn + "'$n']' ;;\n*'--event start') echo '" + hookSaysStart + "'$n']' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(d.Bin, "looptender"), []byte(standIn), 0o700); err != nil {
		t.Fatal(err)
	}
	settings := map[string]any{}
	if err := json.Unmarshal([]byte(d.bench.helperSettings()), &settings); err != nil {
		t.Fatal(err)
	}
	for k, v := range away.HookSettings() {
		settings[k] = v
	}
	b, err := json.Marshal(settings)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(d.claude.account, "settings.json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
	h := NewClaude(config.Claude{CLI: d.claude.cli, Workdir: d.claude.work, Model: deviceModel, Env: map[string]string{"CLAUDE_CONFIG_DIR": d.claude.account}, ExtraArgs: []string{"--strict-mcp-config", "--tools", "Read"}}, d.claude.state)
	inRequest := func(step, says string, n int) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		last := ""
		for _, body := range bodies {
			if strings.Contains(body, "example prompt") {
				last = body
			}
		}
		if !strings.Contains(last, fmt.Sprintf("%s%d]", says, n)) {
			t.Errorf("%s: %s%d] is not in the request", step, says, n)
		}
	}
	turn := func() {
		t.Helper()
		mu.Lock()
		bodies = nil
		mu.Unlock()
		if err := runDeviceTurn(context.Background(), h, 0); err != nil {
			t.Fatal(err)
		}
	}
	turn()
	inRequest("first turn", hookSaysStart, 1)
	inRequest("first turn", hookSaysTurn, 2)
	turn()
	inRequest("resumed turn", hookSaysStart, 3)
	inRequest("resumed turn", hookSaysTurn, 4)
	if err := h.Send(context.Background(), "/compact", adapter.ModeAuto); err != nil {
		t.Fatal(err)
	}
	for until := time.Now().Add(time.Minute); ; time.Sleep(50 * time.Millisecond) {
		if running, err := h.TurnRunning(); err == nil && !running {
			break
		}
		if time.Now().After(until) {
			h.Stop(context.Background())
			t.Fatal("the summary did not finish")
		}
	}
	got, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	const start, message = "away line --hook claude-code --event start []\n", "away line --hook claude-code --event turn []\n"
	if string(got) != start+message+start+message+start+start {
		t.Fatalf("the entries ran as:\n%s", got)
	}
	before := strings.Count(string(got), "\n")
	turn()
	inRequest("turn after a summary", hookSaysTurn, before+2)
	inRequest("turn after a summary", hookSaysStart, before)
	mu.Lock()
	last := bodies[len(bodies)-1]
	mu.Unlock()
	for _, old := range []string{hookSaysStart + "1]", hookSaysTurn + "2]", hookSaysStart + "3]", hookSaysTurn + "4]"} {
		if strings.Contains(last, old) {
			t.Errorf("turn after a summary: %s is still in the request", old)
		}
	}
	if err := d.bench.onlyTheFictionalKey(); err != nil {
		t.Fatal(err)
	}
}
