package cortexrecords

import "testing"

func TestHasRecordFenceMatchesWhatTheParserTreatsAsARecordFence(t *testing.T) {
	cases := []struct {
		content string
		want    bool
	}{
		{"```cortex-record\n{}\n```\n", true},
		{"  ```cortex-record\r\n", true},
		{"~~~cortex-record\n", true},
		{"```` cortex-record\n", true},
		{"Write typed records in a `cortex-record` block.\n", false},
		{"The cortex-record format is described elsewhere.\n", false},
		{"``cortex-record``\n", false},
		{"```json\n{\"kind\":\"cortex-record\"}\n```\n", false},
		{"", false},
		{"````markdown\n```cortex-record\n{}\n```\n````\n", false},
		{"~~~text\n```cortex-record\n~~~\n", false},
		{"```text\n```cortex-record\n```\n", false},
		{"```text\n```\n```cortex-record\n{}\n```\n", true},
		{"````markdown\n```\n````\n```cortex-record\n", true},
	}
	for _, c := range cases {
		if got := HasRecordFence([]byte(c.content)); got != c.want {
			t.Errorf("%q: got %v, want %v", c.content, got, c.want)
		}
		records, err := extract(MarkdownFile{RelativePath: "m.md", Content: []byte(c.content)})
		if !c.want && (err != nil || len(records) > 0) {
			t.Errorf("%q: not a record fence, but the parser found %d records or refused it: %v", c.content, len(records), err)
		}
		if c.want && err == nil && len(records) == 0 {
			t.Errorf("%q: called a record fence, but the parser found no record and did not refuse", c.content)
		}
	}
}
