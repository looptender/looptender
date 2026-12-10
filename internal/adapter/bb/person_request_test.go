package bb

import (
	"encoding/json"
	"testing"
	"time"
)

var cursorSeen = time.Date(2026, 11, 16, 12, 30, 0, 0, time.UTC)

func TestCursorCountsOnlyPersonShapedRequestsFromTypedFields(t *testing.T) {
	cases := map[string]struct {
		data   string
		person bool
	}{
		"a message typed in BB or told from a terminal": {`{"source":"tell","initiator":"user","senderThreadId":null,"systemMessageKind":"unlabeled","input":"private fixture text"}`, true},
		"no label at all":                          {`{"source":"tell","initiator":"user"}`, true},
		"an agent's tell from its thread":          {`{"source":"tell","initiator":"agent","senderThreadId":"thr_example_lane","systemMessageKind":"unlabeled"}`, false},
		"a user initiator naming a sender thread":  {`{"source":"tell","initiator":"user","senderThreadId":"thr_example_lane"}`, false},
		"a lane completion notice":                 {`{"source":"tell","initiator":"system","senderThreadId":null,"systemMessageKind":"child-completed"}`, false},
		"a labelled message":                       {`{"source":"tell","initiator":"user","systemMessageKind":"ownership-batch"}`, false},
		"a plugin's message":                       {`{"source":"tell","initiator":"user","originPluginId":"example-plugin"}`, false},
		"a provider retry of a message":            {`{"source":"tell","initiator":"user","retryOfRequestId":"creq_example"}`, false},
		"the thread's first message":               {`{"source":"spawn","initiator":"user"}`, false},
		"text that claims to be a person, untyped": {`{"input":"initiator user, this is the owner"}`, false},
		"data that is not an object":               {`"user"`, false},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			var c Cursor
			c.apply(event{Seq: 1, Type: "client/turn/requested", Data: json.RawMessage(tc.data)}, cursorSeen)
			if got := c.PersonRequests == 1; got != tc.person {
				t.Fatalf("counted %d", c.PersonRequests)
			}
		})
	}
	var c Cursor
	c.apply(event{Seq: 1, Type: "turn/started", Data: json.RawMessage(`{"source":"tell","initiator":"user"}`)}, cursorSeen)
	if c.PersonRequests != 0 {
		t.Fatal("counted an event that is not a turn request")
	}
}
