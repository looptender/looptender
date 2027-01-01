package main

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

func TestFallbacksAddWritesAGrokBuildFallback(t *testing.T) {
	flags, wizard := newAddFixture(t), newAddFixture(t)
	code, flagOut, errOut := flags.add(t, "", "--non-interactive", "--agent", "cursor", "--account-dir", flags.account("codex-b"), "--group", "pool-b", "--model", "example-model")
	if code != exitOK {
		t.Fatalf("flags: %d %s", code, errOut)
	}
	code, out, errOut := wizard.add(t, strings.Join([]string{"cursor", "other", "print", "acp", wizard.account("codex-b"), "pool-b", "example-model", "no", "yes"}, "\n")+"\n")
	if code != exitOK {
		t.Fatalf("wizard: %d %s\n%s", code, errOut, out)
	}
	normalize := func(f addFixture) string { return strings.ReplaceAll(f.files(t), f.root, "ROOT") }
	if a, b := normalize(flags), normalize(wizard); a != b {
		t.Fatalf("wizard and flags differ:\n%s\n---\n%s", a, b)
	}
	for _, want := range []string{grokTransportQuestion, grokTransportPrompt, initGrokACPNotice, "! answer print or acp", "! A Grok Build fallback runs through acp"} {
		if !strings.Contains(out, want) {
			t.Errorf("wizard output missing %q:\n%s", want, out)
		}
	}
	for _, text := range []string{flagOut, out} {
		if !strings.Contains(text, "sends nothing to a model") || strings.Contains(text, "may cost money") || strings.Contains(text, "Probe model") {
			t.Errorf("check wording:\n%s", text)
		}
	}
	cfg, err := config.Load(flags.cfg)
	if err != nil {
		t.Fatal(err)
	}
	c := cfg.FallbackSet.Candidates[0]
	if c.Adapter != "cursor" || !c.Cursor.ACP() || filepath.Base(c.Cursor.CLI) != "grok" || c.Probe.Kind != "grok" || c.Group != "pool-b" || c.Model() != "example-model" || c.Cursor.Env["GROK_HOME"] != flags.account("codex-b") || c.Cursor.Workdir != flags.project || c.Cursor.Authenticate {
		t.Fatalf("candidate %+v %+v", c, c.Cursor)
	}
	code, _, errOut = flags.add(t, "", "--non-interactive", "--agent", "cursor", "--account-dir", flags.account("codex-b"), "--group", "pool-c", "--model", "example-model")
	if code != exitUsage || !strings.Contains(errOut, "same login as fallback") {
		t.Fatalf("the same login and model again: %d %s", code, errOut)
	}
}

func TestFallbacksAddAsksAboutGrokTransportOnlyWhenBothCommandsExist(t *testing.T) {
	for name, missing := range map[string]string{"only grok": "agent", "only agent": "grok"} {
		t.Run(name, func(t *testing.T) {
			f := newAddFixture(t)
			look := func(cli string) (string, error) {
				if cli == missing {
					return "", errors.New("not found")
				}
				return f.lookPath(cli)
			}
			var out, errOut bytes.Buffer
			input := "cursor\n\npool-b\n\nno\nno\n"
			fallbacksAdd(env{context.Background(), &out, &errOut}, []string{"-c", f.cfg}, strings.NewReader(input), look, nil)
			if strings.Contains(out.String(), grokTransportPrompt) {
				t.Fatalf("asked with one command installed:\n%s", out.String())
			}
			offered := strings.Contains(out.String(), "(claude/codex/bb/cursor)")
			if offered != (missing == "agent") || strings.Contains(out.String(), "agent was found, but print mode cannot be a fallback") != (missing == "grok") {
				t.Fatalf("offered=%v:\n%s", offered, out.String())
			}
		})
	}
}
