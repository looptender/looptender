package pointer

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func refusedOnWindows(t *testing.T, err error) {
	t.Helper()
	if runtime.GOOS != "windows" {
		return
	}
	if !errors.Is(err, ErrFile) {
		t.Fatalf("err = %v, want %v", err, ErrFile)
	}
	t.Skip("documented in docs/studio-api.md: subscription switching is not available on Windows")
}

func pointedFile(t *testing.T, original string) (string, Record, *Clients) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "example")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "settings.json")
	if original != "" {
		if err := os.WriteFile(path, []byte(original), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rec, err := PointFile(path, made)
	refusedOnWindows(t, err)
	if err != nil {
		t.Fatal(err)
	}
	return path, rec, &Clients{Digests: map[string]string{"client-one": digest([]byte(made.Secret))}}
}

func contents(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestDirectFileKeepsEveryOtherByteAndUndoes(t *testing.T) {
	path, rec, clients := pointedFile(t, layouts["own headers"])
	before := contents(t, path)
	next, written, err := DirectFile(path, rec, clients, "client-one")
	if err != nil || !next.Unpointed {
		t.Fatalf("%+v %v", next, err)
	}
	want := strings.Replace(strings.Replace(before, made.BaseURL, ProviderURL, 1), made.Secret, Unpointed, 1)
	if got := contents(t, path); got != want {
		t.Fatalf("got\n%s\nwant\n%s", got, want)
	}
	if _, ok := clients.Lookup(made.Secret); ok {
		t.Fatal("the old secret still works")
	}
	if err := written.Undo(); err != nil || contents(t, path) != before {
		t.Fatalf("undo: %v\n%s", err, contents(t, path))
	}
}

func TestDirectFileRecognisesItsOwnUnrecordedWrite(t *testing.T) {
	path, rec, clients := pointedFile(t, layouts["two-space indent"])
	if _, _, err := DirectFile(path, rec, clients, "client-one"); err != nil {
		t.Fatal(err)
	}
	direct := contents(t, path)
	next, written, err := DirectFile(path, rec, clients, "client-one")
	if err != nil || !next.Unpointed || written != nil || contents(t, path) != direct {
		t.Fatalf("%+v %v %v", next, written, err)
	}
	if err := RemoveFile(path, next, 0o600); err != nil || contents(t, path) != layouts["two-space indent"] {
		t.Fatalf("%v\n%s", err, contents(t, path))
	}
}

func TestReplaceRefusesAFileThatChangedMeanwhile(t *testing.T) {
	path, _, _ := pointedFile(t, "{}\n")
	before := []byte(contents(t, path))
	if err := os.WriteFile(path, []byte(`{"edited":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := replace(path, []byte("{}"), 0o600, unchanged(path, before, true)); !errors.Is(err, ErrChanged) || contents(t, path) != `{"edited":true}` {
		t.Fatalf("%v %s", err, contents(t, path))
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 1 {
		t.Fatalf("a temporary file was left: %v", entries)
	}
}

func TestRepointFile(t *testing.T) {
	for name, original := range map[string]string{"a file": layouts["own headers"], "no file": ""} {
		t.Run(name, func(t *testing.T) {
			path, rec, clients := pointedFile(t, original)
			rec, _, err := DirectFile(path, rec, clients, "client-one")
			if err != nil {
				t.Fatal(err)
			}
			direct := contents(t, path)
			again := made
			again.Secret = "another-made-up-secret"
			next, written, err := RepointFile(path, rec, again)
			if err != nil || next.Unpointed || envOf(t, []byte(contents(t, path)))[KeyBaseURL] != made.BaseURL {
				t.Fatalf("%+v %v\n%s", next, err, contents(t, path))
			}
			if err := written.Undo(); err != nil || contents(t, path) != direct {
				t.Fatalf("undo: %v", err)
			}
			if next, _, err = RepointFile(path, rec, again); err != nil {
				t.Fatal(err)
			}
			if err := RemoveFile(path, next, 0o600); err != nil {
				t.Fatal(err)
			}
			if b, err := os.ReadFile(path); (original == "") != os.IsNotExist(err) || string(b) != original {
				t.Fatalf("%v %s", err, b)
			}
		})
	}
}

func TestRepointFileRefusesAnAddressSomeoneElseSet(t *testing.T) {
	path, rec, clients := pointedFile(t, "{}\n")
	rec, _, err := DirectFile(path, rec, clients, "client-one")
	if err != nil {
		t.Fatal(err)
	}
	other := strings.Replace(contents(t, path), ProviderURL, "http://127.0.0.1:9", 1)
	if err := os.WriteFile(path, []byte(other), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := RepointFile(path, rec, made); !errors.Is(err, ErrForeign) || contents(t, path) != other {
		t.Fatalf("%v %s", err, contents(t, path))
	}
}

func TestDirectAndRepointACodexProfile(t *testing.T) {
	path := filepath.Join(t.TempDir(), CodexProfileFile)
	p := made
	p.Codex = true
	rec, err := PointFile(path, p)
	refusedOnWindows(t, err)
	if err != nil {
		t.Fatal(err)
	}
	clients := &Clients{}
	next, _, err := DirectFile(path, rec, clients, "client-one")
	if err != nil || contents(t, path) != string(codexProfile(CodexProviderURL, Unpointed)) {
		t.Fatalf("%v\n%s", err, contents(t, path))
	}
	if again, _, err := DirectFile(path, rec, clients, "client-one"); err != nil || !again.Unpointed {
		t.Fatalf("its own unrecorded write: %v", err)
	}
	if next, _, err = RepointFile(path, next, p); err != nil || next.Unpointed || !strings.Contains(contents(t, path), made.Secret) {
		t.Fatalf("%v\n%s", err, contents(t, path))
	}
	if err := os.WriteFile(path, []byte("model = \"example\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := DirectFile(path, next, clients, "client-one"); !errors.Is(err, ErrChanged) {
		t.Fatalf("an edited profile: %v", err)
	}
}
