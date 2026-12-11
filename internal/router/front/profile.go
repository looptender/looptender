package front

import (
	"bytes"
	"encoding/json"
	"net/http"
	"path"
	"regexp"
	"strings"
)

type Profile struct {
	Name               string
	Forwarded          []string
	Refused            []string
	Routed             map[string]bool
	ConversationHeader string
	AccountHeader      string
	DropWithLogin      []string
	LimitPrefixes      []string
	Body               func(body []byte) (model, conversation string)
	Rewrite            func(body []byte, to string) (out []byte, ok bool)
	LimitAnswer        func(header http.Header, body []byte) bool
}

var accountID = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func ClaudeCode() Profile {
	return Profile{
		Name:               "claude-code",
		Forwarded:          []string{"/v1/", "/api/"},
		Refused:            []string{"create_api_key", "/oauth/token", "/oauth/authorize", "/auth/trusted_devices", "billing", "payment", "prepaid"},
		Routed:             map[string]bool{"/v1/messages": true, "/v1/messages/count_tokens": true},
		ConversationHeader: "X-Claude-Code-Session-Id",
		DropWithLogin:      []string{"X-Api-Key"},
		LimitPrefixes:      []string{"anthropic-ratelimit-"},
		Body:               func(body []byte) (string, string) { m, c, _, _, _ := claudeBody(body); return m, c },
		Rewrite:            claudeRewrite,
		LimitAnswer:        claudeLimitAnswer,
	}
}

func Codex() Profile {
	return Profile{
		Name:               "codex",
		Forwarded:          []string{"/"},
		Refused:            []string{"/oauth/", "/token", "api_key", "api-key", "apikey", "billing", "payment", "checkout"},
		Routed:             map[string]bool{"/responses": true, "/responses/compact": true},
		ConversationHeader: "Session-Id",
		AccountHeader:      "Chatgpt-Account-Id",
		DropWithLogin:      []string{"Openai-Organization", "Openai-Project"},
		LimitPrefixes:      []string{"x-codex-"},
		Body:               func(body []byte) (string, string) { return topString(body, "model"), "" },
		LimitAnswer:        codexLimitAnswer,
	}
}

var claudeLimitStatus = regexp.MustCompile(`^anthropic-ratelimit-unified-([0-9a-z_]+-)?status$`)

func claudeLimitAnswer(header http.Header, _ []byte) bool {
	if values, ok := header[http.CanonicalHeaderKey("anthropic-ratelimit-unified-status")]; ok {
		return rejected(values)
	}
	for name, values := range header {
		lower := strings.ToLower(name)
		if claudeLimitStatus.MatchString(lower) && !strings.Contains(lower, "overage") && rejected(values) {
			return true
		}
	}
	return false
}

func rejected(values []string) bool {
	for _, v := range values {
		if strings.EqualFold(strings.TrimSpace(v), "rejected") {
			return true
		}
	}
	return false
}

func codexLimitAnswer(_ http.Header, body []byte) bool {
	var answer struct {
		Error *struct {
			Type string `json:"type"`
		} `json:"error"`
	}
	return json.Unmarshal(body, &answer) == nil && answer.Error != nil && answer.Error.Type == "usage_limit_reached"
}

func (p Profile) forwards(decoded string) bool {
	if decoded == "" || path.Clean(decoded) != decoded || strings.Contains(decoded, "%") {
		return false
	}
	lower := strings.ToLower(decoded)
	for _, part := range p.Refused {
		if strings.Contains(lower, part) {
			return false
		}
	}
	for _, prefix := range p.Forwarded {
		if decoded == prefix || strings.HasPrefix(decoded, strings.TrimSuffix(prefix, "/")+"/") {
			return true
		}
	}
	return false
}

func (p Profile) limit(header string) bool {
	for _, prefix := range p.LimitPrefixes {
		if strings.HasPrefix(header, prefix) {
			return true
		}
	}
	return false
}

func topString(body []byte, key string) string {
	dec := json.NewDecoder(bytes.NewReader(body))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return ""
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return ""
		}
		if t == key {
			var s string
			if dec.Decode(&s) != nil {
				return ""
			}
			return s
		}
		if skip(dec) != nil {
			return ""
		}
	}
	return ""
}

func claudeBody(body []byte) (model, conversation, account string, from, to int64) {
	dec := json.NewDecoder(bytes.NewReader(body))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", "", "", 0, 0
	}
	var user string
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			break
		}
		switch t {
		case "model":
			if dec.Decode(&model) != nil {
				return "", "", "", 0, 0
			}
		case "metadata":
			var ok bool
			if user, from, to, ok = claudeUserID(dec); !ok {
				return model, "", "", 0, 0
			}
		default:
			if skip(dec) != nil {
				return model, "", "", 0, 0
			}
		}
	}
	var id struct {
		Account string `json:"account_uuid"`
		Session string `json:"session_id"`
	}
	if json.Unmarshal([]byte(user), &id) != nil {
		return model, "", "", 0, 0
	}
	return model, id.Session, id.Account, from, to
}

func claudeUserID(dec *json.Decoder) (user string, from, to int64, ok bool) {
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return "", 0, 0, false
	}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return "", 0, 0, false
		}
		if t != "user_id" {
			if skip(dec) != nil {
				return "", 0, 0, false
			}
			continue
		}
		start := dec.InputOffset()
		v, err := dec.Token()
		s, isString := v.(string)
		if err != nil || !isString || user != "" {
			return "", 0, 0, false
		}
		user, from, to = s, start, dec.InputOffset()
	}
	if _, err := dec.Token(); err != nil {
		return "", 0, 0, false
	}
	return user, from, to, user != ""
}

func claudeRewrite(body []byte, to string) ([]byte, bool) {
	model, conversation, own, from, end := claudeBody(body)
	if !accountID.MatchString(own) || !accountID.MatchString(to) || own == to {
		return body, false
	}
	at := int64(bytes.Index(body, []byte(own)))
	if bytes.Count(body, []byte(own)) != 1 || at < from || at+int64(len(own)) > end {
		return body, false
	}
	out := make([]byte, len(body))
	copy(out, body)
	copy(out[at:], to)
	if m, c, a, _, _ := claudeBody(out); m != model || c != conversation || a != to || bytes.Contains(out, []byte(own)) {
		return body, false
	}
	return out, true
}
