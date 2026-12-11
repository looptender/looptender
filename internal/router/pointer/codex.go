package pointer

import (
	"bytes"
	"fmt"
	"strings"
)

const (
	CodexProfile     = "looptender"
	CodexProfileFile = CodexProfile + ".config.toml"
	CodexProviderURL = "https://chatgpt.com/backend-api/codex"
	CodexTrustEnv    = "CODEX_CA_CERTIFICATE"
	KindCodex        = "codex-profile"
	KindCodexConfig  = "codex-config"
	CodexStoreLine   = "cli_auth_credentials_store = \"file\"\n"
)

func IsCodex(kind string) bool {
	return kind == KindCodex || kind == KindCodexConfig
}

const codexTable = "[model_providers." + CodexProfile + "]"

func CodexConfigFile(baseURL, secret string) []byte {
	return codexFile(KindCodexConfig, baseURL, secret)
}

func CodexPointerPresent(b []byte) bool {
	for _, line := range strings.Split(string(b), "\n") {
		if strings.TrimSpace(line) == codexTable {
			return true
		}
	}
	return false
}

func CodexPointerLines() string {
	return "the line `model_provider = \"" + CodexProfile + "\"` and the whole `" + codexTable + "` table, from that header to the next line starting with `[` or the end of the file"
}

func codexFile(kind, baseURL, secret string) []byte {
	if kind == KindCodexConfig {
		return append([]byte(CodexStoreLine+"\n"), codexProfile(baseURL, secret)...)
	}
	return codexProfile(baseURL, secret)
}

func codexProfile(baseURL, secret string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "model_provider = %s\n\n", quoted(CodexProfile))
	fmt.Fprintf(&b, "%s\n", codexTable)
	fmt.Fprintf(&b, "name = %s\n", quoted("OpenAI"))
	fmt.Fprintf(&b, "base_url = %s\n", quoted(baseURL))
	b.WriteString("wire_api = \"responses\"\n")
	b.WriteString("requires_openai_auth = true\n")
	b.WriteString("supports_websockets = false\n")
	b.WriteString("supports_standalone_web_search = true\n")
	b.WriteString("include_internal_metadata = true\n")
	if secret != Unpointed {
		fmt.Fprintf(&b, "http_headers = { %s = %s }\n", quoted(SecretHeader), quoted(secret))
	}
	b.WriteString("env_http_headers = { \"OpenAI-Organization\" = \"OPENAI_ORGANIZATION\", \"OpenAI-Project\" = \"OPENAI_PROJECT\" }\n")
	return b.Bytes()
}

func plain(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if r < 0x21 || r > 0x7e || r == '"' || r == '\\' {
			return false
		}
	}
	return true
}

func pointCodex(existing []byte, p Pointer) ([]byte, Record, error) {
	if !plain(p.BaseURL) || !plain(p.Secret) || !strings.HasPrefix(p.BaseURL, "https://") {
		return nil, Record{}, fmt.Errorf("a Codex pointer needs an https address and a plain secret")
	}
	kind := KindCodex
	if p.CodexConfig {
		kind = KindCodexConfig
		if len(existing) != 0 && string(existing) != CodexStoreLine {
			return nil, Record{}, fmt.Errorf("%w: config.toml already holds settings", ErrForeign)
		}
	} else if len(existing) != 0 {
		return nil, Record{}, fmt.Errorf("%w: %s already exists", ErrForeign, CodexProfileFile)
	}
	out := codexFile(kind, p.BaseURL, p.Secret)
	rec := Record{Kind: kind, Absent: len(existing) == 0, Written: digest(out), BaseURL: p.BaseURL, TrustFile: p.TrustFile, SecretDigest: digest([]byte(p.Secret))}
	if !rec.Absent {
		rec.Original = append([]byte(nil), existing...)
	}
	return out, rec, nil
}

func unpointCodex(current []byte, rec Record) ([]byte, Record, error) {
	if digest(current) != rec.Written {
		return nil, rec, ErrChanged
	}
	if rec.Unpointed {
		return current, rec, nil
	}
	out := codexFile(rec.Kind, CodexProviderURL, Unpointed)
	rec.Unpointed, rec.Written = true, digest(out)
	return out, rec, nil
}

func removeCodex(current []byte, rec Record) ([]byte, bool, error) {
	if digest(current) != rec.Written {
		return current, false, nil
	}
	if rec.Absent {
		return nil, true, nil
	}
	return append([]byte(nil), rec.Original...), false, nil
}
