package nativelane

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
)

func TestSessionHomeComesFromTheTurnsEnvironmentNotItsValue(t *testing.T) {
	claude := func(env map[string]string) config.Agent {
		return config.Agent{Adapter: "claude", Claude: &config.Claude{Env: env}}
	}
	codex := func(env map[string]string) config.Agent {
		return config.Agent{Adapter: "codex", Codex: &config.Codex{Env: env}}
	}
	none := func(string) string { return "" }
	inherited := func(name string) string {
		if name == "CLAUDE_CONFIG_DIR" || name == "CODEX_HOME" {
			return "/example/accounts/second"
		}
		return ""
	}
	for name, c := range map[string]struct {
		agent  config.Agent
		getenv func(string) string
		want   string
	}{
		"claude default":               {claude(nil), none, SessionHomeDefault},
		"claude route":                 {claude(map[string]string{"CLAUDE_CONFIG_DIR": "/example/accounts/first"}), none, SessionHomeRoute},
		"claude route wins":            {claude(map[string]string{"CLAUDE_CONFIG_DIR": "/example/accounts/first"}), inherited, SessionHomeRoute},
		"claude route clears it":       {claude(map[string]string{"CLAUDE_CONFIG_DIR": ""}), inherited, SessionHomeDefault},
		"claude inherited":             {claude(nil), inherited, SessionHomeEnvironment},
		"codex default":                {codex(nil), none, SessionHomeDefault},
		"codex route":                  {codex(map[string]string{"CODEX_HOME": "/example/codex/first"}), none, SessionHomeRoute},
		"codex inherited":              {codex(map[string]string{"OTHER": "1"}), inherited, SessionHomeEnvironment},
		"another provider is not kept": {config.Agent{Adapter: "antigravity"}, inherited, ""},
	} {
		if got := SessionHomeOf(c.agent, c.getenv); got != c.want {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}

func TestSpawnRecordsTheSessionHomeKindAndNoPath(t *testing.T) {
	dir := t.TempDir()
	if err := Enable(dir, 2, 5, "claude-code"); err != nil {
		t.Fatal(err)
	}
	f := &fakeSpawn{}
	d := f.deps(time.Date(2030, 1, 2, 3, 4, 5, 0, time.UTC))
	d.Getenv = func(string) string { return "" }
	req := spawnRequest(t, dir, "docs")
	req.Agent.Claude.Env["CLAUDE_CONFIG_DIR"] = "/example/accounts/first"
	lane, err := Spawn(context.Background(), req, d)
	if err != nil || lane.SessionHome != SessionHomeRoute || lane.SessionID != "" {
		t.Fatalf("spawn: %+v %v", lane, err)
	}
	b, _ := os.ReadFile(filepath.Join(Dir(dir), fileName))
	if !strings.Contains(string(b), `"sessionHome": "route"`) || !strings.Contains(string(b), `"version": 2`) || strings.Contains(string(b), "/example/accounts") {
		t.Fatalf("record:\n%s", b)
	}
}

func TestTheRecordRefusesASessionItCannotTrust(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(Dir(dir), fileName)
	os.MkdirAll(Dir(dir), 0o700)
	for name, c := range map[string]struct {
		body string
		ok   bool
	}{
		"v2 with a session":      {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[{"id":"a","sessionId":"00000000-0000-4000-8000-00000000000a","sessionHome":"default"}]}`, true},
		"v2 with a home only":    {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[{"id":"a","sessionHome":"environment"}]}`, true},
		"v1 with a session":      {`{"version":1,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[{"id":"a","sessionId":"00000000-0000-4000-8000-00000000000a"}]}`, false},
		"a session that is text": {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[{"id":"a","sessionId":"x; rm -rf /"}]}`, false},
		"a home that is a path":  {`{"version":2,"enabled":true,"maxActive":1,"maxPerDay":1,"lanes":[{"id":"a","sessionHome":"/example/accounts/first"}]}`, false},
	} {
		os.WriteFile(p, []byte(c.body), 0o600)
		if _, _, err := Load(dir); (err == nil) != c.ok {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestResumeIsOfferedForASettledLaneWithASession(t *testing.T) {
	base := Lane{ID: "docs", Adapter: "claude", State: Settled, SessionID: "00000000-0000-4000-8000-00000000000a", SessionHome: SessionHomeDefault, Worktree: "/example/state/it's/worktree"}
	r, ok := ResumeOf(base)
	if !ok || r.Command != `cd '/example/state/it'\''s/worktree' && claude --resume 00000000-0000-4000-8000-00000000000a` || r.Note != "" {
		t.Fatalf("claude: %+v %v", r, ok)
	}
	codex := base
	codex.Adapter, codex.SessionHome = "codex", SessionHomeRoute
	if r, ok := ResumeOf(codex); !ok || !strings.HasSuffix(r.Command, "&& codex resume 00000000-0000-4000-8000-00000000000a") || !strings.Contains(r.Note, "CODEX_HOME") {
		t.Fatalf("codex: %+v %v", r, ok)
	}
	for name, l := range map[string]Lane{
		"running":    {ID: "a", Adapter: "claude", State: Running, SessionID: base.SessionID, Worktree: base.Worktree},
		"no session": {ID: "a", Adapter: "claude", State: Settled, Worktree: base.Worktree},
		"bad id":     {ID: "a", Adapter: "claude", State: Settled, SessionID: "--help", Worktree: base.Worktree},
	} {
		if r, ok := ResumeOf(l); ok {
			t.Errorf("%s: offered %+v", name, r)
		}
	}
}
