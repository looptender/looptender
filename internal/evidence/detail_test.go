package evidence

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDetailPrivacyAndNumericAvailability(t *testing.T) {
	d := Clean(Detail{Source: "bb_provider_error", Category: "stream-disconnected", Code: "responseStreamDisconnected", HTTPStatus: Number(503), ExitCode: Number(-1)})
	if d.Category != "stream-disconnected" || d.Code != "responsestreamdisconnected" || d.HTTPStatus == nil || *d.HTTPStatus != 503 || d.ExitCode != nil {
		t.Fatal(d)
	}
	for _, source := range []string{"bb_provider_error", "SECRET_BODY"} {
		d = Clean(Detail{Source: source, Category: "SECRET_BODY", Code: "https://example.com/SECRET_BODY", HTTPStatus: Number(999), ExitCode: Number(-1)})
		b, _ := json.Marshal(d)
		if strings.Contains(string(b), "SECRET_BODY") || d.HTTPStatus != nil || d.ExitCode != nil {
			t.Fatal(string(b))
		}
	}
	zero := Clean(Detail{Source: "process_exit", ExitCode: Number(0)})
	if zero.ExitCode == nil || *zero.ExitCode != 0 {
		t.Fatal("zero exit became unavailable")
	}
}

func TestGenericThreadFailureCode(t *testing.T) {
	for _, raw := range []string{"thread_command_failed", "thread_command_failed PRIVATE_DETAIL"} {
		d := Clean(Detail{Source: "bb_system_error", Code: raw})
		want := "unavailable"
		if raw == "thread_command_failed" {
			want = raw
		}
		if d.Code != want || d.Category != "unavailable" || d.HTTPStatus != nil {
			t.Fatal(d)
		}
	}
}

func TestAllowlistedProviderErrorCodesAndScrubbing(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{"model_not_found", "model_not_found"},
		{"  UNSUPPORTED_MODEL  ", "unsupported_model"},
		{"invalid_model", "invalid_model"},
		{"invalid_request_error", "invalid_request_error"},
		{"not_found_error", "not_found_error"},
		{"bad_request", "bad_request"},
		{"billing_error", "billing_error"},
		{"context_length_exceeded", "context_length_exceeded"},
		{"api_error", "api_error"},
		{"server_error", "server_error"},
		{"internal_server_error", "internal_server_error"},
		{"no_credential", "no_credential"},
		{"model_not_found: secret-model-name", "unavailable"},
		{"Bearer sk-secret-example", "unavailable"},
		{"/Users/example/private/path", "unavailable"},
	} {
		if got := Code(tc.raw); got != tc.want {
			t.Errorf("Code(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestTOS2AccountCategoryEvidenceCodes(t *testing.T) {
	for _, code := range []string{"account_on_hold", "oauth_org_not_allowed", "billing_error", "authentication_failed"} {
		d := Clean(Detail{Source: "bb_provider_error", Category: code, Code: code})
		if d.Category != code || d.Code != code {
			t.Errorf("%s: got %+v", code, d)
		}
		prose := Clean(Detail{Source: "bb_provider_error", Category: code + " private note", Code: code + " private note"})
		if prose.Category != "unavailable" || prose.Code != "unavailable" {
			t.Errorf("%s prose leaked: %+v", code, prose)
		}
	}
}
