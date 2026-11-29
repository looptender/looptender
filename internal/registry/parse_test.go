package registry

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestRegistryParseCapturedParity(t *testing.T) {
	dir := privateDir(t)
	bodies := [][]byte{
		[]byte(`{"schemaVersion":1,"entries":[]}`),
		[]byte(`{"schemaVersion":2,"schemaVersion":1,"entries":[]}`), // preserve historic last-key policy
		[]byte(`{"schemaVersion":1,"entries":[],"unknown":true}`),
		[]byte(`{"schemaVersion":1,"entries":null}`), []byte(`null`),
		[]byte(`{"schemaVersion":1,"entries":[]} {}`),
	}
	entries := []Entry{}
	for i := 0; i <= MaxEntries; i++ {
		entries = append(entries, Entry{ID: fmt.Sprintf("loop_%032x", i), Loop: fmt.Sprintf("example-%d", i), ConfigPath: filepath.Join(dir, fmt.Sprintf("%d.yaml", i)), StateDir: filepath.Join(dir, fmt.Sprintf("state%d", i))})
		if i == MaxEntries-1 || i == MaxEntries {
			b, _ := json.Marshal(File{1, entries})
			bodies = append(bodies, b)
		}
	}
	repeated, _ := json.Marshal(File{1, []Entry{entries[0], entries[0]}})
	bodies = append(bodies, repeated)
	exact := append([]byte(`{"schemaVersion":1,"entries":[]}`), bytes.Repeat([]byte(" "), maxBytes-len(`{"schemaVersion":1,"entries":[]}`))...)
	bodies = append(bodies, exact, append(append([]byte{}, exact...), ' '))
	for i, b := range bodies {
		t.Run(fmt.Sprint(i), func(t *testing.T) {
			path := filepath.Join(dir, FileName)
			if err := os.WriteFile(path, b, 0600); err != nil {
				t.Fatal(err)
			}
			fromFile, e1 := Load(dir)
			fromBytes, e2 := Parse(b)
			if (e1 == nil) != (e2 == nil) || !reflect.DeepEqual(fromFile, fromBytes) {
				t.Fatal("parser changed Load policy", e1, e2)
			}
			if i == 1 && e2 != nil {
				t.Fatal("historical duplicate-key policy changed")
			}
			if len(b) > maxBytes && e2 == nil {
				t.Fatal("Parse size limit missing")
			}
			if bytes.Equal(b, exact) && e2 != nil {
				t.Fatal("exact size rejected")
			}
		})
	}
}
func TestRegistryParseDoesNotAcquire(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "not-created")
	e := Entry{ID: "loop_00000000000000000000000000000001", Loop: "example", ConfigPath: filepath.Join(missing, "loop.yaml"), StateDir: filepath.Join(missing, "state")}
	b, _ := json.Marshal(File{1, []Entry{e}})
	got, err := Parse(b)
	if err != nil || !reflect.DeepEqual(got.Entries, []Entry{e}) {
		t.Fatal(err)
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatal("parser acquired referenced paths")
	}
	f, err := Load(missing)
	if err != nil || len(f.Entries) != 0 {
		t.Fatal("ordinary missing registry semantics changed")
	}
}
