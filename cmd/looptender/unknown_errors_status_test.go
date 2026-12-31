package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/state"
)

func TestStatusShowsUnknownErrorsAsCodes(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	if unknownErrorsOf(dir) != nil {
		t.Fatal("an empty record is shown")
	}
	exit := 1
	u := &state.UnknownErrors{}
	for i, code := range []string{"one", "two", "three", "four", "five", "six"} {
		u.Record(state.UnknownErrorKind{App: "bb", Provider: "codex", Code: "example_" + code, HTTPStatus: 418}, "0.52.0", "", at.Add(time.Duration(i)*time.Minute))
	}
	for i := range 2 {
		u.Record(state.UnknownErrorKind{App: "claude", Provider: "claude-code", Type: "some free text", ExitCode: &exit}, "2.1.9", "", at.Add(time.Duration(i+10)*time.Minute))
	}
	if err := state.SaveUnknownErrors(dir, u); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	printUnknownErrors(&out, unknownErrorsOf(dir))
	text := out.String()
	for _, want := range []string{"claude (claude-code) 2.1.9: type not a code, exit code 1; seen 2 times", "bb (codex) 0.52.0: code example_six, HTTP status 418; seen once", "2 more in status --json", "To copy the full message"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, state.UnknownErrorsName), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	if printUnknownErrors(&out, unknownErrorsOf(dir)); !strings.Contains(out.String(), "could not be read") {
		t.Fatal(out.String())
	}
}

func TestTheAppVersionIsReadWithoutATurn(t *testing.T) {
	cli, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		agent config.Agent
		out   string
		err   error
		want  string
		calls int
	}{
		"BB":              {config.Agent{Adapter: "bb", BB: &config.BB{CLI: cli}}, "0.52.0\n", nil, "0.52.0", 1},
		"Claude Code":     {config.Agent{Adapter: "claude", Claude: &config.Claude{CLI: cli}}, "2.1.9 (Claude Code)", nil, "2.1.9", 1},
		"Codex":           {config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: cli}}, "codex-cli 0.9.1", nil, "0.9.1", 1},
		"other output":    {config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: cli}}, "please sign in", nil, "", 1},
		"it fails":        {config.Agent{Adapter: "codex", Codex: &config.Codex{CLI: cli}}, "", errors.New("example"), "", 1},
		"a person's tool": {config.Agent{Adapter: "process", Process: &config.Process{}}, "1.2.3", nil, "", 0},
	} {
		calls := 0
		got := appVersionBy(context.Background(), c.agent, func(_ context.Context, _ string, args []string, _ map[string]string, _ string) ([]byte, error) {
			calls++
			if !slices.Equal(args, []string{"--version"}) {
				t.Errorf("%s ran %v", name, args)
			}
			return []byte(c.out), c.err
		})
		if got != c.want || calls != c.calls {
			t.Errorf("%s: %q after %d calls", name, got, calls)
		}
	}
}
