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
	if !strings.Contains(string(b), "base_url = \""+CodexProviderURL+"\"\n") || strings.Contains(string(b), madeCodex.Secret) || strings.Contains(string(b), SecretHeader) {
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

func TestCodexConfigForAFolderUsedOnlyByBB(t *testing.T) {
	bbOnly := madeCodex
	bbOnly.CodexConfig = true
	for _, before := range []string{"", CodexStoreLine} {
		home := t.TempDir()
		path := filepath.Join(home, "config.toml")
		if before != "" {
			if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		rec, err := PointFile(path, bbOnly)
		if err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(path)
		text := string(b)
		if !strings.HasPrefix(text, CodexStoreLine+"\nmodel_provider = \"looptender\"\n") || !strings.Contains(text, "base_url = \"https://127.0.0.1:47000/codex\"\n") || !strings.Contains(text, madeCodex.Secret) {
			t.Fatalf("config.toml:\n%s", text)
		}
		if rec.Kind != KindCodexConfig || rec.Absent != (before == "") || Mode(path) != 0o600 {
			t.Fatalf("record %+v, mode %v", rec, Mode(path))
		}
		var clients Clients
		clients.Issue("client")
		next, err := UnpointFile(path, rec, &clients, "client")
		if err != nil {
			t.Fatal(err)
		}
		b, _ = os.ReadFile(path)
		if !strings.HasPrefix(string(b), CodexStoreLine) || !strings.Contains(string(b), "base_url = \""+CodexProviderURL+"\"\n") || strings.Contains(string(b), madeCodex.Secret) || strings.Contains(string(b), SecretHeader) || !CodexPointerPresent(b) {
			t.Fatalf("unpointed config.toml:\n%s", b)
		}
		if err := RemoveFile(path, next, 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(path)
		if before == "" && !os.IsNotExist(err) {
			t.Fatalf("a config.toml that was not there was left behind: %q", got)
		}
		if before != "" && string(got) != before {
			t.Fatalf("config.toml after removal = %q, want %q", got, before)
		}
	}

	home := t.TempDir()
	path := filepath.Join(home, "config.toml")
	someone := []byte("model = \"example\"\n")
	if err := os.WriteFile(path, someone, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := PointFile(path, bbOnly); !errors.Is(err, ErrForeign) {
		t.Fatalf("pointing a config.toml that holds settings: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != string(someone) {
		t.Fatal("a refused point changed config.toml")
	}
}

func TestCodexPointFileNeverOverwritesAFileThatAppears(t *testing.T) {
	bbOnly := madeCodex
	bbOnly.CodexConfig = true
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := createExclusive(path, []byte("model = \"first\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := createExclusive(path, CodexConfigFile(bbOnly.BaseURL, bbOnly.Secret), 0o600); !errors.Is(err, ErrChanged) {
		t.Fatalf("an exclusive create over a file that appeared: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "model = \"first\"\n" {
		t.Fatalf("the file that appeared was overwritten: %q", got)
	}
	if err := writeChecked(path, []byte("x"), 0o600, func() bool { return false }); !errors.Is(err, ErrChanged) {
		t.Fatalf("a write after the file changed: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "model = \"first\"\n" {
		t.Fatalf("a changed file was overwritten: %q", got)
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Fatalf("temporary files were left behind: %v", entries)
	}
}

func TestCodexPointerPresent(t *testing.T) {
	if !CodexPointerPresent(CodexConfigFile("https://127.0.0.1:47000/codex", "made-up-client-secret")) {
		t.Fatal("a written pointer is not seen")
	}
	if CodexPointerPresent([]byte(CodexStoreLine + "model = \"example\"\n[projects.\"/example\"]\ntrust_level = \"trusted\"\n")) {
		t.Fatal("a file without the pointer is seen as pointed")
	}
}
