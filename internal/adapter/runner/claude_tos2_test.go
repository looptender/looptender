package runner

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
)

func TestTOS2ClaudeAccountCategories(t *testing.T) {
	for _, tc := range []struct {
		name string
		json string
		want decide.ErrorClass
	}{
		{
			name: "account_on_hold in api_error",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error":"account_on_hold"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "account_on_hold in terminal_reason with 429",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":429,"terminal_reason":"account_on_hold"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "account_on_hold in subtype with refusal",
			json: `{"type":"result","subtype":"account_on_hold","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","stop_reason":"refusal"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "oauth_org_not_allowed in api_error with 429",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":429,"api_error":"oauth_org_not_allowed"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "billing_error in api_error",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error":"billing_error"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "billing_error paired with 429",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":429,"api_error":"billing_error"}`,
			want: decide.ErrRestricted,
		},
		{
			name: "402 without billing_error stays unknown for spend class",
			json: `{"type":"result","subtype":"error_during_execution","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":402}`,
			want: decide.ErrUnknown,
		},
		{
			name: "authentication_failed in subtype",
			json: `{"type":"result","subtype":"authentication_failed","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001"}`,
			want: decide.ErrAuth,
		},
		{
			name: "authentication_failed paired with 429",
			json: `{"type":"result","subtype":"authentication_failed","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":429}`,
			want: decide.ErrAuth,
		},
		{
			name: "authentication_failed paired with 403",
			json: `{"type":"result","subtype":"authentication_failed","is_error":true,"session_id":"00000000-0000-4000-8000-000000000001","api_error_status":403}`,
			want: decide.ErrRestricted,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, ok := ParseClaudeResult([]byte(tc.json))
			if !ok {
				t.Fatalf("failed to parse result")
			}
			if got := r.Class(); got != tc.want {
				t.Fatalf("Class() = %s, want %s", got, tc.want)
			}
		})
	}
}
