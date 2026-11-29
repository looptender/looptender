package config

import (
	"bytes"
	"errors"
	"github.com/looptender/looptender/internal/textfile"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptFileAdmission(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  []byte
		want error
	}{
		{"under", bytes.Repeat([]byte("x"), PromptFileMaxBytes-1), nil},
		{"exact", append(bytes.Repeat([]byte("x"), PromptFileMaxBytes-4), []byte("界 ")...), nil},
		{"over", bytes.Repeat([]byte("x"), PromptFileMaxBytes+1), textfile.ErrTooLarge},
		{"invalid", []byte{'x', 255}, ErrPromptUTF8}, {"blank", []byte("\u2003\t\n"), ErrPromptEmpty},
	} {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "prompt.md")
			if e := os.WriteFile(path, tc.raw, 0600); e != nil {
				t.Fatal(e)
			}
			raw, e := ReadPromptFile(path)
			if !errors.Is(e, tc.want) {
				t.Fatal(e)
			}
			if e != nil {
				if raw != nil {
					t.Fatal("prefix escaped")
				}
			} else if !bytes.Equal(raw, tc.raw) {
				t.Fatal("raw changed")
			}
			text, e := (Loop{PromptFile: path}).PromptText()
			if !errors.Is(e, tc.want) {
				t.Fatal(e)
			}
			if tc.want == nil && text != strings.TrimSpace(string(tc.raw)) {
				t.Fatal("delivery trim changed")
			}
			saved, _ := os.ReadFile(path)
			if !bytes.Equal(saved, tc.raw) {
				t.Fatal("source changed")
			}
		})
	}
}

func TestPromptFileOnlyScope(t *testing.T) {
	path := filepath.Join(t.TempDir(), "input")
	raw := []byte{'x', 255}
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	// This limit change must not silently change inline or handoff contracts.
	l := Loop{Prompt: string(raw)}
	if s, e := l.PromptText(); e != nil || s != string(raw) {
		t.Fatal("inline changed")
	}
	l.HandoffFile = path
	if s, e := l.HandoffText(); e != nil || s != string(raw) {
		t.Fatal("handoff changed")
	}
}
