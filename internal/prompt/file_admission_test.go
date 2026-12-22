package prompt

import (
	"bytes"
	"encoding/json"
	"errors"
	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/textfile"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPromptCapturedFallback(t *testing.T) {
	raw := []byte(" \nfictional task\n ")
	for _, recordErr := range []error{nil, errPolicyRecord, textfile.ErrTooLarge, textfile.ErrRead, textfile.ErrClose} {
		reads, records := 0, 0
		st, b, e := readPolicy(config.Loop{PromptFile: "fictional"}, func(string) ([]byte, error) {
			reads++
			if reads > 1 {
				t.Fatal("reread")
			}
			return raw, nil
		}, func(string) (*PolicyRecord, error) { records++; return nil, recordErr })
		got, e := capturedWakeText(st, b, e, WakeFacts{})
		if e != nil || got != strings.TrimSpace(string(raw)) || reads != 1 || records != 1 || st.Source != PolicyCustom {
			t.Fatal("fallback changed", e)
		}
		if recordErr != nil && (st.RecordState != "unavailable" || st.Recorded) {
			t.Fatal("record all-clear")
		}
	}
	for _, err := range []error{textfile.ErrRead, textfile.ErrTooLarge, config.ErrPromptUTF8, config.ErrPromptEmpty} {
		st, b, e := readPolicy(config.Loop{PromptFile: "fictional"}, func(string) ([]byte, error) { return nil, err }, func(string) (*PolicyRecord, error) { t.Fatal("record read after refusal"); return nil, nil })
		got, e := capturedWakeText(st, b, e, WakeFacts{})
		if got != "" || !errors.Is(e, err) || st.Source != PolicyUnavailable || st.RecordState != "not_checked" {
			t.Fatal("prompt failure bypass")
		}
	}
}

func TestPromptRecordBoundariesAndCompatibility(t *testing.T) {
	path := filepath.Join(t.TempDir(), "prompt.md")
	raw := []byte(GeneratedPromptVersion(1, "looptender", "CONFIG", "fictional"))
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	compact, _ := policyRecordBytes(raw)
	for _, n := range []int{PolicyRecordMaxBytes - 1, PolicyRecordMaxBytes, PolicyRecordMaxBytes + 1} {
		b := append(append([]byte{}, compact...), bytes.Repeat([]byte(" "), n-len(compact))...)
		if e := os.WriteFile(PolicyRecordPath(path), b, 0600); e != nil {
			t.Fatal(e)
		}
		st, _, e := ReadPolicy(config.Loop{PromptFile: path})
		if e != nil {
			t.Fatal(e)
		}
		msg, e := ComposeWake(config.Loop{PromptFile: path})
		if e != nil {
			t.Fatal(e)
		}
		if n <= PolicyRecordMaxBytes {
			if st.Source != PolicyFollowing || !strings.Contains(msg.Text, "For a coordinator") {
				t.Fatal("valid record lost")
			}
		} else if st.RecordState != "unavailable" || st.RecordProblem != "too_large" || msg.Text != strings.TrimSpace(string(raw)) {
			t.Fatal("overflow followed")
		}
	}
	for _, b := range [][]byte{[]byte("{bad"), []byte(`{"version":0,"version":1,"PolicyVersion":7,"SHA256":"` + policyDigest(raw) + `","unknown":"` + string([]byte{255}) + `"}`)} {
		if e := os.WriteFile(PolicyRecordPath(path), b, 0600); e != nil {
			t.Fatal(e)
		}
		r, e := LoadPolicyRecord(path)
		if json.Valid(b) {
			if e != nil || r == nil {
				t.Fatal("legacy parser narrowed", e)
			}
		} else if e == nil {
			t.Fatal("malformed accepted")
		}
	}
	if e := os.Remove(PolicyRecordPath(path)); e != nil {
		t.Fatal(e)
	}
	if r, e := LoadPolicyRecord(path); r != nil || e != nil {
		t.Fatal("absence changed")
	}
	if e := os.Mkdir(PolicyRecordPath(path), 0700); e != nil {
		t.Fatal(e)
	}
	st, _, e := ReadPolicy(config.Loop{PromptFile: path})
	if e != nil || st.RecordState != "unavailable" {
		t.Fatal("nonregular is not absence")
	}
	msg, e := ComposeWake(config.Loop{PromptFile: path})
	if e != nil || msg.Text != strings.TrimSpace(string(raw)) {
		t.Fatal("accepted raw lost")
	}
}

func TestPromptWholeDigestAndOutputBoundaries(t *testing.T) {
	for v := 1; v <= CurrentPolicyVersion(); v++ {
		raw := []byte(GeneratedPromptVersion(v, "looptender", "CONFIG", strings.Repeat("x", 1<<20)))
		record := &PolicyRecord{Version: 1, SHA256: policyDigest(raw)}
		state, _, e := readPolicy(config.Loop{PromptFile: "fictional"}, func(string) ([]byte, error) { return raw, nil }, func(string) (*PolicyRecord, error) { return record, nil })
		if e != nil || state.Source != PolicyFollowing {
			t.Fatal("historical format")
		}
		raw[len(raw)-2] = 'y'
		state, _, e = readPolicy(config.Loop{PromptFile: "fictional"}, func(string) ([]byte, error) { return raw, nil }, func(string) (*PolicyRecord, error) { return record, nil })
		if e != nil || state.Source == PolicyFollowing {
			t.Fatal("prefix-only digest")
		}
	}
	overhead := len(GeneratedPrompt("looptender", "CONFIG", ""))
	for _, delta := range []int{-1, 0, 1} {
		old := GeneratedPromptVersion(1, "looptender", "CONFIG", strings.Repeat("x", config.PromptFileMaxBytes-overhead+delta))
		text, _, _ := CurrentWording(old)
		err := ValidatePolicyOutput([]byte(text + "\n"))
		if (err == nil) != (delta <= 0) {
			t.Fatal("output boundary", delta, err)
		}
	}
	path := filepath.Join(t.TempDir(), "prompt")
	if e := RecordPolicy(path, bytes.Repeat([]byte("x"), config.PromptFileMaxBytes+1)); e == nil {
		t.Fatal("writer bypass")
	}
	if entries, _ := os.ReadDir(filepath.Dir(path)); len(entries) != 0 {
		t.Fatal("refused writer created files")
	}
}

func TestPromptStoredBoundIsNotComposedMessageBound(t *testing.T) {
	raw := []byte(GeneratedPromptVersion(1, "looptender", "CONFIG", strings.Repeat("x", config.PromptFileMaxBytes-len(GeneratedPromptVersion(1, "looptender", "CONFIG", "")))))
	path := filepath.Join(t.TempDir(), "prompt.md")
	if e := os.WriteFile(path, raw, 0600); e != nil {
		t.Fatal(e)
	}
	if e := RecordPolicy(path, raw); e != nil {
		t.Fatal(e)
	}
	m, e := ComposeWake(config.Loop{PromptFile: path})
	if e != nil || len(m.Text) <= config.PromptFileMaxBytes {
		t.Fatal("stored bound narrowed composed message", e)
	}
	if e := ValidatePolicyOutput([]byte(m.Text + "\n")); !errors.Is(e, textfile.ErrTooLarge) {
		t.Fatal("oversize prospective storage accepted")
	}
}
