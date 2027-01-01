package adapter

import (
	"testing"

	"github.com/looptender/looptender/internal/decide"
	"github.com/looptender/looptender/internal/evidence"
)

func TestUnfamiliarNamesOnlyWhatLooptenderDoesNotKnow(t *testing.T) {
	none := decide.UnfamiliarError{}
	for name, c := range map[string]struct {
		status   *int
		category string
		code     string
		want     decide.UnfamiliarError
	}{
		"a new code":                       {nil, "", "example_new_code", decide.UnfamiliarError{Code: "example_new_code"}},
		"a new category":                   {nil, "example-new", "", decide.UnfamiliarError{Category: "example-new"}},
		"a new code with a 429":            {evidence.Number(429), "unknown", "example_new_code", decide.UnfamiliarError{Code: "example_new_code"}},
		"a new code with a 500":            {evidence.Number(500), "", "example_new_code", none},
		"a new code with a timeout status": {evidence.Number(408), "", "example_new_code", none},
		"a lost connection":                {nil, "connection-failed", "example_new_code", none},
		"a dropped stream":                 {nil, "stream-disconnected", "example_new_code", none},
		"an overload":                      {nil, "overloaded", "example_new_code", none},
		"nothing":                          {nil, "", "", none},
		"names that say nothing":           {nil, "unknown", "error", none},
		"a number":                         {nil, "", "4711", none},
		"a known turn end":                 {nil, "max-turns", "", none},
		"a known name in capitals":         {nil, "bad-request", "badRequest", none},
		"prose":                            {nil, "", "You have used your allowance", decide.UnfamiliarError{Code: NotACode}},
		"a path":                           {nil, "", "example/private/notes", decide.UnfamiliarError{Code: NotACode}},
		"an address":                       {nil, "", "example:8080", decide.UnfamiliarError{Code: NotACode}},
		"a UUID":                           {nil, "", "00000000-0000-4000-8000-0000000000c1", decide.UnfamiliarError{Code: NotACode}},
		"a thread id":                      {nil, "", "thr_example", decide.UnfamiliarError{Code: NotACode}},
		"a request id":                     {nil, "", "req_0example0000", decide.UnfamiliarError{Code: NotACode}},
		"a code with a digit":              {nil, "", "example_v2_code", decide.UnfamiliarError{Code: "example_v2_code"}},
		"something like a key":             {nil, "", "sk-example-000000000000", decide.UnfamiliarError{Code: NotACode}},
	} {
		if got := Unfamiliar(c.status, c.category, c.code); got != c.want {
			t.Errorf("%s: %+v", name, got)
		}
	}
}
