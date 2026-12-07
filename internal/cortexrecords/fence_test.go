package cortexrecords

import "testing"

func TestHasRecordFenceMatchesWhatTheParserTreatsAsARecordFence(t *testing.T) {
	cases := map[string]bool{
		"```cortex-record\n{}\n```\n":                        true,
		"  ```cortex-record\r\n":                             true,
		"~~~cortex-record\n":                                 true,
		"```` cortex-record\n":                               true,
		"Write typed records in a `cortex-record` block.\n":  false,
		"The cortex-record format is described elsewhere.\n": false,
		"``cortex-record``\n":                                false,
		"```json\n{\"kind\":\"cortex-record\"}\n```\n":       false,
		"": false,
	}
	for content, want := range cases {
		if got := HasRecordFence([]byte(content)); got != want {
			t.Errorf("%q: got %v, want %v", content, got, want)
		}
		if _, err := extract(MarkdownFile{RelativePath: "m.md", Content: []byte(content)}); !want && err != nil {
			t.Errorf("%q: not a record fence, but the parser refused it: %v", content, err)
		}
	}
}
