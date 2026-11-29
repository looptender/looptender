package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/accounts"
)

func TestAccountsConnectProviderChoicesAndSelectedFollowThrough(t *testing.T) {
	for _, provider := range []string{"claude-code", "codex"} {
		t.Run(provider, func(t *testing.T) {
			g := newConnectRig(t, provider)
			// Follow-up commands must keep the exact catalog even with shell quoting.
			quotedDir := g.dir + " choice's"
			if err := os.Rename(g.dir, quotedDir); err != nil {
				t.Fatal(err)
			}
			g.dir = quotedDir
			if code := g.connect(accountConnectOptions{provider: provider, label: "Example personal"}); code != exitOK {
				t.Fatalf("connect: %d %s", code, g.err.String())
			}
			added := g.entries(t)[1]
			text := g.out.String()
			for _, want := range []string{"Google or email sign-in if offered", "Sign-in does not establish available usage", "looptender accounts check --directory " + shellQuote(g.dir) + " --id " + added.ID, "looptender accounts usage --directory " + shellQuote(g.dir) + " --id " + added.ID} {
				if !strings.Contains(text, want) {
					t.Errorf("missing provider choice or selected follow-through: %q", want)
				}
			}
			if len(g.ran) != 1 || g.ran[0].Directory != added.Directory || added.ID == g.template.ID {
				t.Fatal("connection did not retain its isolated selection")
			}
			f, err := accounts.Load(g.dir)
			if err != nil {
				t.Fatal(err)
			}
			if _, accepted := accounts.Bound(f, added, g.deps.environ); !accepted {
				t.Fatal("new selection not bound to reviewed context")
			}
			// Guidance must not acquire usage, enable polling, or borrow old observations.
			if added.Last != nil || added.Attempt != nil {
				t.Fatal("fixture sign-in fabricated a catalog observation")
			}
			for _, name := range []string{accounts.QuotaName, accounts.ClaudeQuotaName, accounts.UsagePollingName} {
				if _, err := os.Stat(filepath.Join(g.dir, name)); !os.IsNotExist(err) {
					t.Fatalf("sign-in created usage/polling state: %s %v", name, err)
				}
			}
		})
	}
}

func TestPanelAccountConnectPreviewExplainsProviderChoices(t *testing.T) {
	c, dir, e := connectFixture(t)
	before, err := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if err != nil {
		t.Fatal(err)
	}
	c.connectRun = nil // Preparing a review must never invoke a provider.
	p := c.prepareAccountConnect("example-session", e.ID)
	if p.Preview == nil {
		t.Fatal("prepare refused")
	}
	raw, _ := json.Marshal(p.Preview.Lines)
	for _, want := range []string{"Google or email sign-in if offered", "Sign-in does not establish available usage", "Retrieve usage separately"} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("missing provider-choice/usage boundary: %s", want)
		}
	}
	after, err := os.ReadFile(filepath.Join(dir, accounts.FileName))
	if err != nil || !bytes.Equal(before, after) {
		t.Fatal("preview changed catalog")
	}
}

func TestAccountsConnectAntigravityStatesImplementationLimit(t *testing.T) {
	g := newConnectRig(t, "antigravity")
	before, _ := os.ReadFile(filepath.Join(g.dir, accounts.FileName))
	if code := g.connect(accountConnectOptions{provider: "antigravity", label: "Example personal"}); code != exitFailed {
		t.Fatal("unsupported connect accepted")
	}
	text := g.err.String()
	if strings.Contains(text, "one login per computer") || !strings.Contains(text, "Looptender does not support isolated Antigravity sign-in") || !strings.Contains(text, "No sign-in was started") {
		t.Fatalf("incorrect provider capability claim: %s", text)
	}
	after, _ := os.ReadFile(filepath.Join(g.dir, accounts.FileName))
	if len(g.ran) != 0 || !bytes.Equal(before, after) {
		t.Fatal("unsupported guidance started sign-in or changed selection")
	}
}

func TestAccountConnectCodexLeavesBrowserChoiceToProvider(t *testing.T) {
	const address = "https://auth.openai.com/oauth/authorize?state=fictional%2Bstate&redirect_uri=https%3A%2F%2Fexample.com%2Fcallback&prompt=select_account"
	input := strings.Replace(connectCodexResponses, "https://auth.openai.com/oauth/authorize?state=fictional", address, 1)
	var requests strings.Builder
	var links []string
	if err := accountConnectCodexExchange(strings.NewReader(input), &requests, func(s string) { links = append(links, s) }); err != nil {
		t.Fatal(err)
	}
	if len(links) != 1 || links[0] != address {
		t.Fatal("provider continuation URL was rewritten")
	}
	dec := json.NewDecoder(strings.NewReader(requests.String()))
	loginRequests := 0
	for dec.More() {
		var frame struct {
			Method string         `json:"method"`
			Params map[string]any `json:"params"`
		}
		if err := dec.Decode(&frame); err != nil {
			t.Fatal(err)
		}
		if frame.Method == "account/login/start" {
			loginRequests++
			if len(frame.Params) != 1 || frame.Params["type"] != "chatgpt" {
				t.Fatal("Looptender selected or supplied an identity-provider/login method")
			}
		}
		if strings.Contains(frame.Method, "rateLimits") || strings.HasPrefix(frame.Method, "turn/") || strings.HasPrefix(frame.Method, "thread/") {
			t.Fatal("sign-in performed unrelated provider work")
		}
	}
	if loginRequests != 1 {
		t.Fatal("sign-in request count changed")
	}
	if strings.Contains(requests.String(), "private@example.com") || strings.Contains(requests.String(), "fictional-secret") {
		t.Fatal("provider identity or secret copied into request")
	}
}
