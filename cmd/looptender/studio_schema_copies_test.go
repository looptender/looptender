package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/looptender/looptender-studio/test/contract"
)

func studioSchemaDefinitions(t *testing.T, doc []byte) map[string]any {
	t.Helper()
	var root struct {
		Defs map[string]any `json:"$defs"`
	}
	if err := json.Unmarshal(doc, &root); err != nil || len(root.Defs) == 0 {
		t.Fatalf("schema without definitions: %v", err)
	}
	return root.Defs
}

func TestStudioSchemaCopiesAgree(t *testing.T) {
	core, err := os.ReadFile(filepath.Join("..", "..", "docs", "studio-api.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	ours, theirs := studioSchemaDefinitions(t, core), studioSchemaDefinitions(t, contract.Document())
	names := map[string]bool{}
	for name := range ours {
		names[name] = true
	}
	for name := range theirs {
		names[name] = true
	}
	var problems []string
	for name := range names {
		a, inCore := ours[name]
		b, inStudio := theirs[name]
		switch {
		case !inCore:
			problems = append(problems, name+": only in the pinned Studio's schema")
		case !inStudio:
			problems = append(problems, name+": only in docs/studio-api.schema.json")
		case !reflect.DeepEqual(a, b):
			problems = append(problems, name+": defined differently")
		}
	}
	sort.Strings(problems)
	for _, p := range problems {
		t.Error(p)
	}
	if !bytes.Equal(core, contract.Document()) {
		t.Error("docs/studio-api.schema.json is not a byte-for-byte copy of the pinned Studio's test/contract/schema.json; copy that file as it is")
	}
}
