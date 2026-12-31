package state

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestUnknownErrorsKeepCodesAndNeverText(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	exit := 3
	u, err := LoadUnknownErrors(dir)
	if err != nil {
		t.Fatal(err)
	}
	secrets := []string{"You asked me to read /example/private/notes.md", "https://example.com/hook", "sk-example-000000000000", "/example/private", strings.Repeat("a", 60)}
	for i, s := range secrets {
		u.Record(UnknownErrorKind{App: "claude", Provider: "claude-code", Type: s, Code: s, HTTPStatus: 418 + i, ExitCode: &exit}, s, "", at)
	}
	u.Record(UnknownErrorKind{App: "codex", Code: "example_new_code"}, "1.2.3", "turn", at.Add(time.Hour))
	u.Record(UnknownErrorKind{App: "codex", Code: "example_new_code"}, "1.2.4", "turn2", at.Add(2*time.Hour))
	u.Record(UnknownErrorKind{App: "codex", Code: "example_new_code"}, "", "turn3", at.Add(3*time.Hour))
	if err := SaveUnknownErrors(dir, u); err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(filepath.Join(dir, UnknownErrorsName))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range secrets {
		if strings.Contains(string(b), s) {
			t.Fatalf("kept %q", s)
		}
	}
	got, err := LoadUnknownErrors(dir)
	if err != nil || len(got.Kinds) != len(secrets)+1 {
		t.Fatalf("%+v %v", got, err)
	}
	if e := got.Kinds[0]; e.Type != NotACode || e.Code != NotACode || e.Version != "" {
		t.Fatalf("%+v", e)
	}
	if e := got.Kinds[len(secrets)]; e.Count != 3 || e.Version != "1.2.4" || !e.FirstAt.Equal(at.Add(time.Hour)) || !e.LastAt.Equal(at.Add(3*time.Hour)) {
		t.Fatalf("%+v", e)
	}
}

func TestUnknownErrorsKeepAtMostFiftyKinds(t *testing.T) {
	dir, at := t.TempDir(), time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	u := &UnknownErrors{}
	for i := range 60 {
		u.Record(UnknownErrorKind{App: "codex", Provider: "codex", Type: strings.Repeat("t", 48), Code: fmt.Sprintf("%s_%d", strings.Repeat("c", 40), i)}, "1.2.3", "", at.Add(time.Duration(i)*time.Minute))
	}
	if len(u.Kinds) != UnknownErrorsMaxKinds || u.Dropped != 10 || !strings.HasSuffix(u.Kinds[0].Code, "_10") {
		t.Fatalf("%d kinds, %d dropped, first %q", len(u.Kinds), u.Dropped, u.Kinds[0].Code)
	}
	if err := SaveUnknownErrors(dir, u); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadUnknownErrors(dir); err != nil || len(got.Kinds) != UnknownErrorsMaxKinds {
		t.Fatalf("%v", err)
	}
}

func TestADamagedUnknownErrorsRecordIsNotRead(t *testing.T) {
	for name, body := range map[string]string{
		"not JSON":      "{",
		"other version": `{"version":2,"kinds":[]}`,
		"free text":     `{"version":1,"kinds":[{"app":"codex","code":"some free text","count":1,"firstAt":"2030-01-02T03:00:00Z","lastAt":"2030-01-02T03:00:00Z"}]}`,
		"no count":      `{"version":1,"kinds":[{"app":"codex","count":0,"firstAt":"2030-01-02T03:00:00Z","lastAt":"2030-01-02T03:00:00Z"}]}`,
		"too large":     `{"version":1,"kinds":[]}` + strings.Repeat(" ", maxUnknownErrorsBytes),
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, UnknownErrorsName), []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
			if u, err := LoadUnknownErrors(dir); err == nil {
				t.Fatalf("read %+v", u)
			}
		})
	}
}

func TestValuesThatAreNotCodesShareOneKind(t *testing.T) {
	at := time.Date(2030, 1, 2, 3, 0, 0, 0, time.UTC)
	u := &UnknownErrors{}
	u.Record(UnknownErrorKind{App: "codex", Code: "example_new_code"}, "", "", at)
	for i := range 80 {
		for _, code := range []string{fmt.Sprintf("example/run/%d", i), fmt.Sprintf("example:%d", i), fmt.Sprintf("00000000-0000-4000-8000-%012d", i), fmt.Sprintf("thr_example%c", 'a'+i%26), fmt.Sprintf("req_example%04d", i)} {
			u.Record(UnknownErrorKind{App: "codex", Code: code}, "", "", at.Add(time.Duration(i)*time.Minute))
		}
	}
	if len(u.Kinds) != 2 || u.Dropped != 0 || u.Kinds[0].Code != "example_new_code" || u.Kinds[1].Code != NotACode || u.Kinds[1].Count != 400 {
		t.Fatalf("%+v", u)
	}
}
