package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
)

// Real control commands and fresh command/report instances, absent provider
// executables, fictional receiver. Reporting must never infer release of a hold.
func TestSessionpipeReportTestRetainsControlAndStream(t *testing.T) {
	for _, command := range []string{"await-user", "complete"} {
		t.Run(command, func(t *testing.T) {
			type receivedEvent struct {
				Type    string `json:"type"`
				Session struct {
					ID  string `json:"id"`
					Seq int    `json:"seq"`
				} `json:"session"`
			}
			var events []receivedEvent
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == "GET" {
					w.Write([]byte(`{"protocol":[1],"max_tier":0,"capabilities":["events"],"auth":["bearer"],"endpoints":{"events":"/events"}}`))
					return
				}
				var b struct {
					Events []json.RawMessage `json:"events"`
				}
				if err := json.NewDecoder(r.Body).Decode(&b); err != nil {
					t.Error(err)
				}
				for _, raw := range b.Events {
					events = append(events, receivedEvent{})
					if err := json.Unmarshal(raw, &events[len(events)-1]); err != nil {
						t.Error(err)
					}
					if bytes.Contains(raw, []byte("fictional private")) {
						t.Error("private report text leaked")
					}
				}
				w.WriteHeader(202)
				json.NewEncoder(w).Encode(map[string]any{"accepted": len(b.Events), "duplicates": 0, "rejected": []any{}, "max_tier": 0})
			}))
			defer srv.Close()
			t.Setenv("KEEPGOING_WEBHOOK_URL", srv.URL)
			t.Setenv("KEEPGOING_WEBHOOK_SECRET", "fictional-token")
			path, _ := sessionResetFixture(t, func(s string) string {
				return strings.Replace(s, "state_dir: state", "state_dir: state\n  report: {format: sessionpipe, scheme: bearer, events: [all]}", 1)
			})
			cfg, err := config.Load(path)
			if err != nil {
				t.Fatal(err)
			}
			if code, _, errs := runKeepgoing(command, "-c", path, "--note", "fictional private reason"); code != 0 {
				t.Fatal(errs)
			}
			ctl, err := control.Load(cfg.Loop.StateDir)
			if err != nil || (command == "await-user" && !ctl.AwaitingUser) || (command == "complete" && !ctl.Completed) {
				t.Fatalf("control %+v: %v", ctl, err)
			}
			controlPath := filepath.Join(cfg.Loop.StateDir, control.FileName)
			before, err := os.ReadFile(controlPath)
			if err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if code, _, errs := runKeepgoing("report", "test", "-c", path); code != 0 {
					t.Fatal(errs)
				}
				after, err := os.ReadFile(controlPath)
				if err != nil || !bytes.Equal(before, after) {
					t.Fatal("report test changed controls")
				}
			}
			want := "attention.needed"
			if command == "complete" {
				want = "session.ended"
			}
			if len(events) != 4 {
				t.Fatalf("repeated lifecycle announcement: %+v", events)
			}
			for i, kind := range []string{"session.started", want, "looptender.test", "looptender.test"} {
				if events[i].Type != kind || events[i].Session.ID != events[0].Session.ID || events[i].Session.Seq != []int{1, 2, 4, 6}[i] {
					t.Fatalf("event %d: %+v", i, events[i])
				}
			}
		})
	}
}
