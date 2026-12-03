package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/cortexskills"
)

func skillsTemp(t *testing.T) string {
	t.Helper()
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("native acquisition Darwin/Linux only")
	}
	p, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func skillsWrite(t *testing.T, p, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

const skillFixture = "---\nname: fictional-private-name\ndescription: fictional-private-description\n---\nfictional-private-body\n"

func skillsRun(home string, args ...string) (int, string, string) {
	var out, stderr bytes.Buffer
	code := cortexSkillsCommandHome(env{ctx: context.Background(), stdout: &out, stderr: &stderr}, args, func() (string, error) { return home, nil })
	return code, out.String(), stderr.String()
}
func TestCortexSkillsPrivacyOverlapAndDifferences(t *testing.T) {
	home := skillsTemp(t)
	p := filepath.Join(home, ".agents/skills/fictional-private-folder café 界/SKILL.md")
	skillsWrite(t, p, skillFixture)
	skillsWrite(t, filepath.Join(home, ".claude/skills/fictional-private-folder café 界/SKILL.md"), skillFixture+"different")
	skillsWrite(t, filepath.Join(home, ".codex/skills/copy/SKILL.md"), skillFixture)
	for _, private := range []bool{false, true} {
		for _, jsonOutput := range []bool{false, true} {
			args := []string{"inventory", "--project", home}
			if private {
				args = append(args, "--private")
			}
			if jsonOutput {
				args = append(args, "--json")
			}
			code, out, stderr := skillsRun(home, args...)
			if code != 0 || stderr != "" {
				t.Fatalf("%d %s %s", code, out, stderr)
			}
			if !private && (strings.Contains(out, "fictional-private") || strings.Contains(out, home)) {
				t.Fatal("redaction failed")
			}
			if private && !strings.Contains(out, "fictional-private-name") {
				t.Fatal("private negative control missing")
			}
			if strings.Contains(out, "fictional-private-body") || strings.Contains(out, "fictional-private-description") {
				t.Fatal("body leaked")
			}
			if jsonOutput {
				var r cortexskills.Report
				if json.Unmarshal([]byte(out), &r) != nil {
					t.Fatal("JSON")
				}
				if r.UniqueFiles != 3 || r.UniqueContents != 2 || r.ReadableInstallations != 6 || len(r.Roots) != 10 {
					t.Fatalf("overlap counts %+v", r)
				}
				if r.Discovery != "not_verified" || r.Ownership != "unknown" {
					t.Fatal("unsupported evidence")
				}
			}
		}
	}
	after, err := os.ReadFile(p)
	if err != nil || string(after) != skillFixture {
		t.Fatal("input changed")
	}
	code, out, _ := skillsRun(home, "inventory", "--user=false", "--project", home, "--json")
	if code != 0 || strings.Contains(out, `"scope": "user"`) {
		t.Fatal("scope selection")
	}
}
func TestCortexSkillsInvalidArguments(t *testing.T) {
	for _, args := range [][]string{nil, {"fictional-private-command"}, {"inventory", "--fictional-private-flag"}, {"inventory", "--private=fictional-private-value"}, {"inventory", "--user=false"}, {"inventory", "--project", "relative-fictional-private"}, {"inventory", "--project", "/example/../fictional-private"}, {"inventory", "--user=false", "fictional-private-positional"}} {
		code, out, stderr := skillsRun("/example", args...)
		if code == 0 || strings.Contains(out+stderr, "fictional-private") {
			t.Fatal(code, out, stderr)
		}
	}
	var out, stderr bytes.Buffer
	code := cortexSkillsCommandHome(env{stdout: &out, stderr: &stderr}, []string{"inventory"}, func() (string, error) { return "", errors.New("fictional-private-error") })
	if code == 0 || strings.Contains(out.String()+stderr.String(), "fictional-private") {
		t.Fatal("home failure leak")
	}
	code, help, _ := skillsRun("/example", "inventory", "--help")
	if code != 0 || !strings.Contains(help, "deferred") {
		t.Fatal("help boundary")
	}
}
func TestCortexSkillsMissingAndMalformed(t *testing.T) {
	home := skillsTemp(t)
	code, out, _ := skillsRun(home, "inventory", "--json")
	if code != 0 || !strings.Contains(out, `"state": "missing"`) {
		t.Fatal("known missing")
	}
	skillsWrite(t, filepath.Join(home, ".agents/skills/example/SKILL.md"), "---\nname: first\nName: second\n---\nprivate-body")
	code, out, _ = skillsRun(home, "inventory", "--json")
	if code != 1 || !strings.Contains(out, "frontmatter_invalid") || !strings.Contains(out, `"coverage": "incomplete"`) {
		t.Fatal(code, out)
	}
}

func TestCortexSkillsDispatchAndUnsupported(t *testing.T) {
	var out, stderr bytes.Buffer
	code := run(context.Background(), []string{"cortex", "skills", "inventory", "--help"}, &out, &stderr)
	if code != 0 || !strings.Contains(out.String(), "discovery verification and ownership attribution are deferred") {
		t.Fatal("dispatch/help", code, stderr.String())
	}
	if runtime.GOOS == "darwin" || runtime.GOOS == "linux" {
		return
	}
	code, text, _ := skillsRun(t.TempDir(), "inventory", "--json")
	if code != 1 || !strings.Contains(text, "platform_unsupported") {
		t.Fatal("unsupported platform scanned", code, text)
	}
}
