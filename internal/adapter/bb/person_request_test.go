package bb

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter"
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
			c.apply(event{Seq: 7, Type: "client/turn/requested", Data: json.RawMessage(tc.data)}, cursorSeen)
			if got := len(c.PersonSeqs) == 1 && c.PersonSeqs[0] == 7; got != tc.person {
				t.Fatalf("recorded %v", c.PersonSeqs)
			}
		})
	}
	var c Cursor
	c.apply(event{Seq: 1, Type: "turn/started", Data: json.RawMessage(`{"source":"tell","initiator":"user"}`)}, cursorSeen)
	if len(c.PersonSeqs) != 0 {
		t.Fatal("recorded an event that is not a turn request")
	}
	for i := range int64(maxPersonSeqs + 5) {
		c.apply(event{Seq: i + 10, Type: "client/turn/requested", Data: json.RawMessage(`{"source":"tell","initiator":"user"}`)}, cursorSeen)
	}
	if len(c.PersonSeqs) != maxPersonSeqs || c.PersonSeqs[0] != 15 || c.PersonSeqs[maxPersonSeqs-1] != maxPersonSeqs+14 {
		t.Fatalf("kept %d sequences from %d", len(c.PersonSeqs), c.PersonSeqs[0])
	}
}

func TestSendKeepsTheSequenceBBReturnsForADeliveredTell(t *testing.T) {
	for name, tc := range map[string]struct {
		out   string
		err   error
		seq   int64
		fails bool
	}{
		"sent with its sequence":          {`{"threadId":"thr_example123","ok":true,"delivery":"sent","messageSequence":412,"mode":"auto"}`, nil, 412, false},
		"queued: no sequence":             {`{"threadId":"thr_example123","ok":true,"delivery":"queued","queuedMessage":{"id":"qm_example"},"mode":"queue"}`, nil, 0, false},
		"sent with nothing recorded":      {`{"ok":true,"delivery":"sent","messageSequence":null}`, nil, 0, false},
		"output that cannot be read":      {`not json`, nil, 0, false},
		"a refusal":                       {`{"ok":false,"error":{"code":"thread_busy"}}`, errors.New("exit 1"), 0, true},
		"a sequence with a failed exit":   {`{"ok":true,"delivery":"sent","messageSequence":9}`, errors.New("exit 1"), 0, true},
		"a sequence that is not positive": {`{"ok":true,"delivery":"sent","messageSequence":0}`, nil, 0, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, _ := newFake(`{}`, `[]`, false)
			a.sentSeq = 77
			a.run = func(context.Context, string, ...string) ([]byte, error) { return []byte(tc.out), tc.err }
			err := a.Send(context.Background(), "keep going", adapter.ModeAuto)
			if (err != nil) != tc.fails {
				t.Fatalf("error %v", err)
			}
			seq, known := a.SentSequence()
			if seq != tc.seq || known != (tc.seq > 0) {
				t.Fatalf("sequence %d %t", seq, known)
			}
		})
	}
}
