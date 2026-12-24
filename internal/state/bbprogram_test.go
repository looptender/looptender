package state

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/looptender/looptender/internal/testpath"
)

func TestBBProgramRecord(t *testing.T) {
	dir := t.TempDir()
	if rec, err := LoadBBProgram(dir); rec != nil || err != nil {
		t.Fatalf("no record: %+v %v", rec, err)
	}
	if err := SaveBBProgram(dir, "bb", "/example/bin"); err == nil {
		t.Fatal("a program that is not an absolute path was recorded")
	}
	program := testpath.Abs("/example/bin/bb")
	if err := SaveBBProgram(dir, program, "/example/bin:/usr/bin"); err != nil {
		t.Fatal(err)
	}
	rec, err := LoadBBProgram(dir)
	if err != nil || rec == nil || rec.Path != program || rec.SearchPath != "/example/bin:/usr/bin" {
		t.Fatalf("record %+v %v", rec, err)
	}
	info, err := os.Stat(filepath.Join(dir, BBProgramFileName))
	if err != nil || info.Mode().Perm()&0o077 != 0 {
		t.Fatalf("record mode %v %v", info, err)
	}
	for name, body := range map[string]string{
		"another version":   testpath.InText(`{"version":2,"path":"/example/bin/bb","searchPath":""}`, "/example"),
		"a relative path":   `{"version":1,"path":"bb","searchPath":""}`,
		"not a record":      `[`,
		"a record too long": testpath.InText(`{"version":1,"path":"/example/bin/bb","searchPath":"`, "/example") + string(make([]byte, maxBBProgramBytes)) + `"}`,
	} {
		if err := os.WriteFile(filepath.Join(dir, BBProgramFileName), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if rec, err := LoadBBProgram(dir); rec != nil || err == nil {
			t.Errorf("%s was read: %+v", name, rec)
		}
	}
}
