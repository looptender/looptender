package main

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/sessionopen"
)

func observedLoopConfig(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "setup")
	var out, errOut bytes.Buffer
	e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
	if code := setupLoop(e, []string{"--non-interactive", "--agent", "sessionpipe", "--session", spSession, "--directory", dir}, strings.NewReader(""), noCLI); code != exitOK {
		t.Fatalf("setup: exit %d: %s", code, errOut.String())
	}
	return filepath.Join(dir, config.FileName)
}

func TestOpenAnObservedSessionpipeSessionOffersNothingAndSaysWhy(t *testing.T) {
	path := observedLoopConfig(t)
	cfg, err := config.Load(path)
	if err != nil {
		t.Fatal(err)
	}
	r, err := buildOpenReport(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if r.Unsupported != sessionopen.SessionpipeObserved || len(r.Ways) != 0 || r.Session != "" || r.Provider != "" || r.Adapter != config.SessionpipeAdapter {
		t.Fatalf("%+v", r)
	}
	_, id, _ := config.SplitSessionpipeRef(spSession)
	for _, asJSON := range []bool{false, true} {
		var out, errOut bytes.Buffer
		e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
		args := []string{"-c", path}
		if asJSON {
			args = append(args, "--json")
		}
		if code := openCommand(e, args); code != exitOK {
			t.Fatalf("json %v: exit %d: %s", asJSON, code, errOut.String())
		}
		text := out.String()
		if asJSON {
			var got openReport
			if err := json.Unmarshal(out.Bytes(), &got); err != nil || got.Unsupported != sessionopen.SessionpipeObserved || len(got.Ways) != 0 {
				t.Fatalf("%v %+v", err, got)
			}
		} else if !strings.Contains(text, sessionopen.SessionpipeObserved) {
			t.Errorf("the page does not give the reason:\n%s", text)
		}
		for _, word := range []string{"--resume", "codex://", "--conversation", id} {
			if strings.Contains(text, word) {
				t.Errorf("json %v: the output holds %q:\n%s", asJSON, word, text)
			}
		}
	}
	old := openByPerson
	openByPerson = func() bool { return true }
	t.Cleanup(func() { openByPerson = old })
	for _, way := range sessionopen.IDs() {
		var out, errOut bytes.Buffer
		e := env{ctx: context.Background(), stdout: &out, stderr: &errOut}
		if code := openCommand(e, []string{"-c", path, "--launch", way}); code == exitOK || !strings.Contains(errOut.String(), "not a way") {
			t.Errorf("--launch %s: exit %d, %q", way, code, errOut.String())
		}
	}
}
