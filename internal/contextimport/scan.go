package contextimport

import (
	"regexp"
	"strings"

	"golang.org/x/text/unicode/norm"
)

type scanRule struct {
	name    string
	pattern *regexp.Regexp
	accept  func(string) bool
}

var scanRules = []scanRule{
	{name: "secret_private_key", pattern: regexp.MustCompile(`-----BEGIN [A-Z ]*PRIVATE KEY-----`)},
	{name: "secret_aws_key", pattern: regexp.MustCompile(`\b(?:AKIA|ASIA)[0-9A-Z]{16}\b`)},
	{name: "secret_github_token", pattern: regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{30,}|github_pat_[A-Za-z0-9_]{30,})`)},
	{name: "secret_slack_token", pattern: regexp.MustCompile(`\bxox[abposr]-[A-Za-z0-9-]{10,}`)},
	{name: "secret_api_key", pattern: regexp.MustCompile(`\b(?:sk-[A-Za-z0-9_-]{20,}|[sr]k_(?:live|test)_[A-Za-z0-9]{16,})`)},
	{name: "secret_gitlab_token", pattern: regexp.MustCompile(`\bglpat-[A-Za-z0-9_-]{20,}`)},
	{name: "secret_npm_token", pattern: regexp.MustCompile(`\bnpm_[A-Za-z0-9]{30,}`)},
	{name: "secret_google_key", pattern: regexp.MustCompile(`\bAIza[0-9A-Za-z_-]{35}\b`)},
	{name: "secret_jwt", pattern: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}\.[A-Za-z0-9_-]{8,}`)},
	{name: "secret_assignment", pattern: regexp.MustCompile(`(?i)\b(?:api[_-]?key|secret|token|password|passwd|pwd|access[_-]?key|client[_-]?secret)\s*[:=]\s*["']?[^\s"',;]{8,}`)},
	{name: "secret_assignment", pattern: regexp.MustCompile(`(?i)[a-z0-9]_(?:api[_-]?key|secret|token|password|passwd|pwd|access[_-]?key|client[_-]?secret)\s*[:=]\s*["']?[^\s"',;]{8,}`), accept: assignedValue},
	{name: "secret_url_credentials", pattern: regexp.MustCompile(`(?i)\b[a-z][a-z0-9+.-]*://[^/\s:@"]+:[^/\s@"]+@`)},
	{name: "secret_connection_string", pattern: regexp.MustCompile(`(?i)\b(?:server|host|data source)=[^;\s]+;[^\n]*(?:password|pwd)=`)},
	{name: "personal_email", pattern: regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+@[a-z0-9.-]+\.[a-z]{2,}\b`)},
	{name: "personal_email", pattern: regexp.MustCompile(`(?i)\b[a-z0-9._%+-]+\s*(?:\(at\)|\[at\]|\s+at\s+)\s*[a-z0-9-]+\s*(?:\(dot\)|\[dot\]|\s+dot\s+)\s*[a-z]{2,}\b`)},
	{name: "personal_phone", pattern: regexp.MustCompile(`(?:\+\d[\d ().-]{7,}\d|\(\d{3}\)\s?\d{3}[ .-]\d{4}|\b\d{3}[ .-]\d{3}[ .-]\d{4}\b)`), accept: phoneDigits},
	{name: "personal_home_path", pattern: regexp.MustCompile(`(?:/Users/|/home/|[A-Za-z]:\\Users\\)[^/\\\s"'` + "`" + `]+`), accept: notPlaceholderHome},
	{name: "personal_home_path", pattern: regexp.MustCompile(`(?:^|[\s"'(=:,])~/[^\s"']+`)},
}

var (
	placeholderValue = regexp.MustCompile(`(?i)^(?:[<$%{\[(` + "`" + `*].*|x{8,}|\.{3,}.*|(?:your|example|placeholder|redacted|changeme|change[_-]me)(?:[^a-z0-9].*)?|(?:process\.env|os\.environ|os\.getenv|env)[.(\[].*)$`)
	plainWords       = regexp.MustCompile(`^[A-Za-z]+(?:[-_./][A-Za-z]+)*[.):!?]*$`)
)

func assignedValue(s string) bool {
	i := strings.IndexAny(s, ":=")
	value := strings.TrimLeft(strings.TrimSpace(s[i+1:]), `"'`)
	if placeholderValue.MatchString(value) {
		return false
	}
	return s[i] == '=' || !plainWords.MatchString(value)
}

func phoneDigits(s string) bool {
	n := 0
	for _, r := range s {
		if r >= '0' && r <= '9' {
			n++
		}
	}
	return n >= 10 && n <= 15
}

func notPlaceholderHome(s string) bool {
	i := strings.LastIndexAny(s, `/\`)
	switch strings.ToLower(s[i+1:]) {
	case "shared", "<name>", "you", "user", "username", "example", "$user", "me":
		return false
	}
	return true
}

func Scan(content []byte) []string {
	return ScanText(string(content))
}

func ScanText(text string) []string {
	var out []string
	for _, s := range []string{text, norm.NFKC.String(text)} {
		out = append(out, scanOnce(s)...)
	}
	return dedupe(out)
}

func scanOnce(s string) []string {
	var out []string
	for _, r := range scanRules {
		for _, m := range r.pattern.FindAllString(s, -1) {
			if r.accept == nil || r.accept(m) {
				out = append(out, r.name)
				break
			}
		}
	}
	return out
}
