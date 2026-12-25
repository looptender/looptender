package acpregistry

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/testpath"
)

func TestParseSingleAgentAndCatalog(t *testing.T) {
	single := []byte(`{
		"id": "example-acp-agent",
		"name": "Example ACP Agent",
		"version": "1.2.3",
		"description": "Fictional ACP agent for unit tests.",
		"repository": "https://example.com/example-org/example-acp-agent",
		"website": "https://example.com/example-acp-agent",
		"authors": ["Example Maintainer"],
		"license": "Apache-2.0",
		"license_url": "https://example.com/example-acp-agent/LICENSE",
		"preview": {
			"version": "1.3.0-preview.1",
			"distribution": {
				"binary": {
					"linux-x86_64-musl": {
						"archive": "https://example.com/releases/example-acp-agent-1.3.0-preview.1-linux-x86_64-musl.tar.gz",
						"cmd": "./example-acp-agent",
						"args": ["--acp", "--stdio"]
					}
				}
			}
		},
		"distribution": {
			"binary": {
				"darwin-aarch64": {
					"archive": "https://example.com/releases/example-acp-agent-1.2.3-darwin-aarch64.tar.gz",
					"cmd": "./example-acp-agent",
					"args": ["--acp", "--stdio"],
					"env": {
						"EXAMPLE_MODE": "headless"
					}
				}
			},
			"npx": {
				"package": "@example/acp-agent@1.2.3",
				"args": ["--stdio"]
			},
			"uvx": {
				"package": "example-acp-agent==1.2.3",
				"args": ["--stdio"]
			}
		}
	}`)
	cat, err := Parse(single)
	if err != nil {
		t.Fatalf("Parse single agent: %v", err)
	}
	entry, ok := cat.Find("example-acp-agent")
	if !ok {
		t.Fatal("Find(example-acp-agent) returned false")
	}
	if entry.Name != "Example ACP Agent" || entry.Version != "1.2.3" || entry.Preview == nil || entry.Preview.Version != "1.3.0-preview.1" || entry.License != "Apache-2.0" {
		t.Fatalf("unexpected entry metadata: %+v", entry)
	}
	if _, ok := entry.Preview.Distribution.Binary["linux-x86_64-musl"]; !ok {
		t.Fatalf("expected linux-x86_64-musl in preview distribution: %+v", entry.Preview.Distribution)
	}
	if entry.Distribution.Npx == nil || entry.Distribution.Uvx == nil || len(entry.Distribution.Binary) != 1 {
		t.Fatalf("unexpected distribution: %+v", entry.Distribution)
	}

	catalogJSON := []byte(`{
		"version": "1.0.0",
		"agents": [
			{
				"id": "example-acp-one",
				"name": "Example One",
				"version": "0.1.0",
				"distribution": {
					"npx": { "package": "@example/one@0.1.0" }
				}
			},
			{
				"id": "example-acp-two",
				"name": "Example Two",
				"version": "0.2.0",
				"distribution": {
					"binary": {
						"linux-x86_64": {
							"cmd": "example-acp-two",
							"args": ["--stdio"]
						}
					}
				}
			}
		]
	}`)
	cat2, err := Parse(catalogJSON)
	if err != nil {
		t.Fatalf("Parse catalog: %v", err)
	}
	if cat2.Version != "1.0.0" || len(cat2.Agents) != 2 {
		t.Fatalf("unexpected catalog: %+v", cat2)
	}
	if _, ok := cat2.Find("example-acp-two"); !ok {
		t.Fatal("expected example-acp-two in catalog")
	}
	if _, ok := cat2.Find("missing-agent"); ok {
		t.Fatal("unexpected match for missing-agent")
	}
}

func TestParsePreviewChannelAndLinuxMuslTargets(t *testing.T) {
	raw := []byte(`{
		"id": "example-musl-agent",
		"name": "Example Musl Agent",
		"version": "2.1.0",
		"distribution": {
			"binary": {
				"linux-x86_64-musl": {
					"archive": "https://example.com/example-musl-agent-2.1.0-linux-x86_64-musl.tar.gz",
					"cmd": "./example-musl-agent",
					"args": ["--stdio"]
				},
				"linux-aarch64-musl": {
					"archive": "https://example.com/example-musl-agent-2.1.0-linux-aarch64-musl.tar.gz",
					"cmd": "./example-musl-agent",
					"args": ["--stdio"]
				}
			}
		},
		"preview": {
			"version": "2.2.0-rc.1",
			"distribution": {
				"binary": {
					"darwin-aarch64": {
						"cmd": "example-musl-preview",
						"args": ["--stdio"]
					}
				},
				"npx": {
					"package": "@example/musl-agent@2.2.0-rc.1"
				}
			}
		}
	}`)
	cat, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse preview+musl manifest: %v", err)
	}
	entry, ok := cat.Find("example-musl-agent")
	if !ok {
		t.Fatal("missing example-musl-agent")
	}
	if entry.Preview == nil || entry.Preview.Version != "2.2.0-rc.1" || entry.Preview.Distribution.Npx == nil {
		t.Fatalf("unexpected preview channel: %+v", entry.Preview)
	}
	found := func(name string) (string, error) { return "/example/bin/" + name, nil }
	_, err = ResolveInstalled(entry, "darwin", "arm64", found)
	if !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("ResolveInstalled must resolve from stable distribution only, got err=%v", err)
	}
	if !strings.Contains(err.Error(), "linux-x86_64-musl") {
		t.Fatalf("expected musl targets listed in refusal error, got %q", err.Error())
	}
}

func TestParseRejectsInvalidManifests(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want string
	}{
		{
			name: "unknown field in agent",
			raw:  []byte(`{"id":"example-acp","name":"Example","version":"1.0.0","unknown_field":true,"distribution":{}}`),
			want: "unknown field",
		},
		{
			name: "trailing JSON",
			raw:  []byte(`{"id":"example-acp","name":"Example","version":"1.0.0","distribution":{}} {"extra":1}`),
			want: "trailing JSON",
		},
		{
			name: "non-object JSON",
			raw:  []byte(`[]`),
			want: "parse ACP registry manifest",
		},
		{
			name: "invalid UTF-8",
			raw:  []byte{0xff, 0xfe},
			want: "valid UTF-8",
		},
		{
			name: "empty agents array",
			raw:  []byte(`{"version":"1.0.0","agents":[]}`),
			want: "contains no agents",
		},
		{
			name: "duplicate agent IDs",
			raw:  []byte(`{"version":"1.0.0","agents":[{"id":"dup","name":"A","version":"1.0.0","distribution":{}},{"id":"dup","name":"B","version":"2.0.0","distribution":{}}]}`),
			want: "duplicate agent id",
		},
		{
			name: "missing id",
			raw:  []byte(`{"name":"Example","version":"1.0.0","distribution":{}}`),
			want: "id must be a non-empty",
		},
		{
			name: "missing version",
			raw:  []byte(`{"id":"example-acp","name":"Example","distribution":{}}`),
			want: "version must be a non-empty",
		},
		{
			name: "control char in name",
			raw:  []byte(`{"id":"example-acp","name":"Bad\nName","version":"1.0.0","distribution":{}}`),
			want: "name must be a non-empty",
		},
		{
			name: "oversized payload",
			raw:  make([]byte, MaxFileBytes+1),
			want: "exceeds",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(tc.raw)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse error = %v, want substring %q", err, tc.want)
			}
		})
	}
}

func TestLoadFileBoundsAndRegularFileCheck(t *testing.T) {
	dir := t.TempDir()
	if _, err := LoadFile(dir); err == nil || !strings.Contains(err.Error(), "regular file") {
		t.Fatalf("LoadFile(dir) = %v", err)
	}
	if _, err := LoadFile(""); err == nil {
		t.Fatal("LoadFile empty path succeeded")
	}
	big := filepath.Join(dir, "big.json")
	if err := os.WriteFile(big, make([]byte, MaxFileBytes+1), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadFile(big); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Fatalf("LoadFile(big) = %v", err)
	}
	valid := filepath.Join(dir, "agent.json")
	if err := os.WriteFile(valid, []byte(`{"id":"example-acp","name":"Example","version":"1.0.0","distribution":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cat, err := LoadFile(valid)
	if err != nil || len(cat.Agents) != 1 || cat.Agents[0].ID != "example-acp" {
		t.Fatalf("LoadFile(valid) = %+v, %v", cat, err)
	}
}

func TestPlatformTargetMapping(t *testing.T) {
	cases := []struct {
		goos, goarch string
		want         string
	}{
		{"darwin", "arm64", "darwin-aarch64"},
		{"darwin", "amd64", "darwin-x86_64"},
		{"linux", "amd64", "linux-x86_64"},
		{"linux", "arm64", "linux-aarch64"},
		{"windows", "amd64", "windows-x86_64"},
		{"windows", "arm64", "windows-aarch64"},
	}
	for _, tc := range cases {
		got, err := PlatformTarget(tc.goos, tc.goarch)
		if err != nil || got != tc.want {
			t.Fatalf("PlatformTarget(%q, %q) = %q, %v; want %q", tc.goos, tc.goarch, got, err, tc.want)
		}
	}
	if _, err := PlatformTarget("plan9", "amd64"); err == nil {
		t.Fatal("expected unsupported platform error")
	}
}

func TestResolveInstalledSuccess(t *testing.T) {
	entry := Entry{
		ID:      "example-acp-agent",
		Name:    "Example ACP Agent",
		Version: "1.2.3",
		Distribution: Distribution{
			Binary: map[string]BinaryTarget{
				"darwin-aarch64": {
					Archive: "https://example.com/example-acp-agent.tar.gz",
					Cmd:     "./example-acp-agent",
					Args:    []string{"--acp", "--stdio"},
					Env:     map[string]string{"EXAMPLE_PROFILE": "local"},
				},
			},
		},
	}
	var lookedUp string
	lookPath := func(name string) (string, error) {
		lookedUp = name
		if name == "example-acp-agent" {
			return "/example/bin/example-acp-agent", nil
		}
		return "", exec.ErrNotFound
	}
	got, err := ResolveInstalled(entry, "darwin", "arm64", lookPath)
	if err != nil {
		t.Fatalf("ResolveInstalled: %v", err)
	}
	if lookedUp != "example-acp-agent" {
		t.Fatalf("lookedUp = %q, want example-acp-agent", lookedUp)
	}
	wantCmd := []string{"/example/bin/example-acp-agent", "--acp", "--stdio"}
	if !reflect.DeepEqual(got.Command, wantCmd) {
		t.Fatalf("Command = %v, want %v", got.Command, wantCmd)
	}
	if got.Target != "darwin-aarch64" || got.Env["EXAMPLE_PROFILE"] != "local" {
		t.Fatalf("unexpected resolved launch: %+v", got)
	}
}

func TestResolveInstalledRefusesUninstalledAndAutoInstallers(t *testing.T) {
	notFound := func(string) (string, error) { return "", exec.ErrNotFound }

	t.Run("binary archive not installed locally", func(t *testing.T) {
		entry := Entry{
			ID:      "example-binary-agent",
			Name:    "Example Binary Agent",
			Version: "2.0.0",
			Distribution: Distribution{
				Binary: map[string]BinaryTarget{
					"linux-x86_64": {
						Archive: "https://example.com/example-binary-agent.tar.gz",
						Cmd:     "./example-binary-agent",
						Args:    []string{"--stdio"},
					},
				},
			},
		}
		_, err := ResolveInstalled(entry, "linux", "amd64", notFound)
		if !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
		for _, want := range []string{"example-binary-agent", "2.0.0", "binary archive (linux-x86_64)", "never downloads or auto-installs", "--acp-command"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("npx only", func(t *testing.T) {
		entry := Entry{
			ID:      "example-npx-agent",
			Name:    "Example NPX Agent",
			Version: "0.5.0",
			Distribution: Distribution{
				Npx: &PackageTarget{Package: "@example/acp@0.5.0", Args: []string{"--stdio"}},
			},
		}
		_, err := ResolveInstalled(entry, "darwin", "arm64", notFound)
		if !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
		for _, want := range []string{"example-npx-agent", "0.5.0", "npx", "never downloads or auto-installs", "--acp-command"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("uvx only", func(t *testing.T) {
		entry := Entry{
			ID:      "example-uvx-agent",
			Name:    "Example UVX Agent",
			Version: "0.9.0",
			Distribution: Distribution{
				Uvx: &PackageTarget{Package: "example-acp==0.9.0", Args: []string{"--stdio"}},
			},
		}
		_, err := ResolveInstalled(entry, "linux", "arm64", notFound)
		if !errors.Is(err, ErrNotInstalled) {
			t.Fatalf("err = %v, want ErrNotInstalled", err)
		}
		for _, want := range []string{"example-uvx-agent", "0.9.0", "uvx", "never downloads or auto-installs", "--acp-command"} {
			if !strings.Contains(err.Error(), want) {
				t.Fatalf("error %q missing %q", err.Error(), want)
			}
		}
	})

	t.Run("other platform only", func(t *testing.T) {
		entry := Entry{
			ID:      "example-other-os",
			Name:    "Example Other OS",
			Version: "1.0.0",
			Distribution: Distribution{
				Binary: map[string]BinaryTarget{
					"linux-x86_64": {Cmd: "example-other-os"},
				},
			},
		}
		_, err := ResolveInstalled(entry, "darwin", "arm64", notFound)
		if !errors.Is(err, ErrNotInstalled) || !strings.Contains(err.Error(), "binary[linux-x86_64]") {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestResolveInstalledValidatesCmdArgsAndEnv(t *testing.T) {
	found := func(name string) (string, error) { return "/example/bin/" + name, nil }
	makeEntry := func(bin BinaryTarget) Entry {
		return Entry{
			ID:      "example-acp-agent",
			Name:    "Example ACP Agent",
			Version: "1.0.0",
			Distribution: Distribution{
				Binary: map[string]BinaryTarget{
					"darwin-aarch64": bin,
				},
			},
		}
	}
	cases := []struct {
		name string
		bin  BinaryTarget
		want string
	}{
		{"empty cmd", BinaryTarget{Cmd: "   "}, "binary cmd must be non-empty"},
		{"control char in cmd", BinaryTarget{Cmd: "example\nagent"}, "no control characters"},
		{"shell metachar", BinaryTarget{Cmd: "example;rm"}, "shell metacharacters"},
		{"parent traversal", BinaryTarget{Cmd: "../example-agent"}, "parent directory traversal"},
		{"nested relative path", BinaryTarget{Cmd: "bin/example-agent"}, "bare executable name"},
		{"sh wrapper", BinaryTarget{Cmd: "sh"}, "refused shell or package runner wrapper"},
		{"bash wrapper", BinaryTarget{Cmd: testpath.Abs("/bin/bash")}, "refused shell or package runner wrapper"},
		{"cmd.exe wrapper", BinaryTarget{Cmd: "cmd.exe"}, "refused shell or package runner wrapper"},
		{"powershell wrapper", BinaryTarget{Cmd: "powershell.exe"}, "refused shell or package runner wrapper"},
		{"npx wrapper", BinaryTarget{Cmd: "npx"}, "refused shell or package runner wrapper"},
		{"uvx wrapper", BinaryTarget{Cmd: "uvx"}, "refused shell or package runner wrapper"},
		{"empty arg", BinaryTarget{Cmd: "example-agent", Args: []string{"--stdio", ""}}, "binary args[1] must be non-empty"},
		{"control char arg", BinaryTarget{Cmd: "example-agent", Args: []string{"--flag\tbad"}}, "no control characters"},
		{"invalid env key", BinaryTarget{Cmd: "example-agent", Env: map[string]string{"BAD=KEY": "1"}}, "invalid environment variable name"},
		{"control char env value", BinaryTarget{Cmd: "example-agent", Env: map[string]string{"EXAMPLE_VAR": "line1\nline2"}}, "no control characters"},
		{"key shaped env", BinaryTarget{Cmd: "example-agent", Env: map[string]string{"OPENAI_API_KEY": "redacted"}}, "key-shaped and refused"},
		{"custom api key env", BinaryTarget{Cmd: "example-agent", Env: map[string]string{"EXAMPLE_API_KEY": "redacted"}}, "key-shaped and refused"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ResolveInstalled(makeEntry(tc.bin), "darwin", "arm64", found)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ResolveInstalled error = %v, want substring %q", err, tc.want)
			}
		})
	}
}
