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
)

func codexProfile(baseURL, secret string) []byte {
	var b bytes.Buffer
	fmt.Fprintf(&b, "model_provider = %s\n\n", quoted(CodexProfile))
	fmt.Fprintf(&b, "[model_providers.%s]\n", CodexProfile)
	fmt.Fprintf(&b, "name = %s\n", quoted("OpenAI"))
	fmt.Fprintf(&b, "base_url = %s\n", quoted(baseURL))
	b.WriteString("wire_api = \"responses\"\n")
	b.WriteString("requires_openai_auth = true\n")
	b.WriteString("supports_websockets = false\n")
	b.WriteString("supports_standalone_web_search = true\n")
	b.WriteString("include_internal_metadata = true\n")
	fmt.Fprintf(&b, "http_headers = { %s = %s }\n", quoted(SecretHeader), quoted(secret))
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
	if len(existing) != 0 {
		return nil, Record{}, fmt.Errorf("%w: %s already exists", ErrForeign, CodexProfileFile)
	}
	out := codexProfile(p.BaseURL, p.Secret)
	return out, Record{Kind: KindCodex, Absent: true, Written: digest(out), BaseURL: p.BaseURL, TrustFile: p.TrustFile, SecretDigest: digest([]byte(p.Secret))}, nil
}

func unpointCodex(current []byte, rec Record) ([]byte, Record, error) {
	if digest(current) != rec.Written {
		return nil, rec, ErrChanged
	}
	if rec.Unpointed {
		return current, rec, nil
	}
	out := codexProfile(CodexProviderURL, Unpointed)
	rec.Unpointed, rec.Written = true, digest(out)
	return out, rec, nil
}

func removeCodex(current []byte, rec Record) ([]byte, bool, error) {
	if digest(current) != rec.Written {
		return current, false, nil
	}
	return nil, true, nil
}
