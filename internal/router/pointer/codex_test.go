package pointer

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

var madeCodex = Pointer{BaseURL: "https://127.0.0.1:47000/codex", Secret: "made-up-client-secret", TrustFile: "/home/example/.local/state/looptender/router/front-cert.pem", Codex: true}

func TestCodexProfileFile(t *testing.T) {
	home := t.TempDir()
	path := filepath.Join(home, CodexProfileFile)
	config := filepath.Join(home, "config.toml")
	base := []byte("model = \"example\"\n")
	if err := os.WriteFile(config, base, 0o600); err != nil {
		t.Fatal(err)
	}
	rec, err := PointFile(path, madeCodex)
	refusedOnWindows(t, err)
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	text := string(b)
	for _, want := range []string{
		"model_provider = \"looptender\"\n",
		"[model_providers.looptender]\n",
		"name = \"OpenAI\"\n",
		"base_url = \"https://127.0.0.1:47000/codex\"\n",
		"requires_openai_auth = true\n",
		"supports_websockets = false\n",
		"http_headers = { \"X-Looptender-Client\" = \"made-up-client-secret\" }\n",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if Mode(path) != 0o600 || rec.Kind != KindCodex || !rec.Absent || rec.TrustFile != madeCodex.TrustFile {
		t.Fatalf("mode %v, record %+v", Mode(path), rec)
	}
	if got, _ := os.ReadFile(config); string(got) != string(base) {
		t.Fatal("the person's config.toml was changed")
	}
	if _, err := PointFile(path, madeCodex); !errors.Is(err, ErrForeign) {
		t.Fatalf("a second point over an existing profile: %v", err)
	}

	var clients Clients
	clients.Issue("client")
	next, err := UnpointFile(path, rec, &clients, "client")
	if err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(path)
	if !strings.Contains(string(b), "base_url = \""+CodexProviderURL+"\"\n") || strings.Contains(string(b), madeCodex.Secret) || !strings.Contains(string(b), "\""+Unpointed+"\"") {
		t.Fatalf("unpointed profile:\n%s", b)
	}
	if err := RemoveFile(path, next, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(path); !os.IsNotExist(err) {
		t.Fatal("the profile was left behind")
	}

	rec, err = PointFile(path, madeCodex)
	if err != nil {
		t.Fatal(err)
	}
	changed := []byte("model = \"someone else's\"\n")
	if err := os.WriteFile(path, changed, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := UnpointFile(path, rec, &clients, "client"); !errors.Is(err, ErrChanged) {
		t.Fatalf("unpointing a profile someone changed: %v", err)
	}
	if err := RemoveFile(path, rec, 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(changed) {
		t.Fatal("a profile someone changed was removed or rewritten")
	}
}

func TestCodexPointerRefusesUnsafeValues(t *testing.T) {
	for _, p := range []Pointer{
		{BaseURL: "http://127.0.0.1:47000/codex", Secret: "s", Codex: true},
		{BaseURL: "https://127.0.0.1:47000/codex\"\nx = 1", Secret: "s", Codex: true},
		{BaseURL: "https://127.0.0.1:47000/codex", Secret: "s\" }\nmodel = \"x", Codex: true},
		{BaseURL: "https://127.0.0.1:47000/codex", Secret: "", Codex: true},
	} {
		if _, _, err := Point(nil, p); err == nil {
			t.Fatalf("%+v was accepted", p)
		}
	}
}
