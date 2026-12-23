package cortexrecords

import (
	"reflect"
	"strings"
	"testing"
)

func TestRefusedFilesNamesOnlyFilesRefusedOnTheirOwn(t *testing.T) {
	record := func(version, id, extra string) string {
		return "```cortex-record\n" + `{"schemaVersion":` + version + `,"id":"` + id + `","kind":"fact","scope":"example/project","claim":"A fictional fact","status":"active","observedAt":"2030-01-04T00:00:00Z","provenance":{"kind":"agent_claim","sourceRef":"example"}` + extra + "}\n```\n"
	}
	files := []MarkdownFile{
		{RelativePath: "good.md", Content: []byte(record("1", "good", ""))},
		{RelativePath: "later.md", Content: []byte(record("1", "first", "") + record("9", "later", ""))},
		{RelativePath: "dangling.md", Content: []byte(record("1", "dangling", `,"supersedes":["absent"]`))},
		{RelativePath: "scope.md", Content: []byte(strings.Replace(record("1", "scope", ""), "example/project", "example project", 1))},
		{RelativePath: "bytes.md", Content: []byte("\xff")},
	}
	want := []RefusedFile{{"later.md", RefusalUnsupportedSchema}, {"scope.md", RefusalInvalidField}, {"bytes.md", RefusalInvalidUTF8}}
	if got := RefusedFiles(files); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if got := RefusedFiles(files[:1]); got != nil {
		t.Fatalf("valid file refused: %+v", got)
	}
}
