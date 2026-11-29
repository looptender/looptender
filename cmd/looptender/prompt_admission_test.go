package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/snapshot"
)

func TestPromptAdmissionDiagnostics(t *testing.T) {
	for _, kind := range []string{"missing", "oversize", "invalid", "blank", "record malformed", "record oversized", "record absent", "scanner partial"} {
		t.Run(kind, func(t *testing.T) {
			f, path := policyFixture(t)
			var oversized []byte
			switch kind {
			case "missing":
				if e := os.Remove(path); e != nil {
					t.Fatal(e)
				}
			case "oversize":
				oversized = bytes.Repeat([]byte("x"), config.PromptFileMaxBytes+1)
				if e := os.WriteFile(path, oversized, 0600); e != nil {
					t.Fatal(e)
				}
			case "invalid":
				if e := os.WriteFile(path, []byte{'x', 255}, 0600); e != nil {
					t.Fatal(e)
				}
			case "blank":
				if e := os.WriteFile(path, []byte(" \n"), 0600); e != nil {
					t.Fatal(e)
				}
			case "record malformed":
				if e := os.WriteFile(prompt.PolicyRecordPath(path), []byte("{PRIVATE-CONTENT"), 0600); e != nil {
					t.Fatal(e)
				}
			case "record oversized":
				if e := os.WriteFile(prompt.PolicyRecordPath(path), bytes.Repeat([]byte("x"), prompt.PolicyRecordMaxBytes+1), 0600); e != nil {
					t.Fatal(e)
				}
			case "scanner partial":
				if e := os.WriteFile(path, bytes.Repeat([]byte("x"), promptReadLimit+1), 0600); e != nil {
					t.Fatal(e)
				}
			}
			unavailable := kind == "missing" || kind == "oversize" || kind == "invalid" || kind == "blank"
			recordBad := strings.HasPrefix(kind, "record ") && kind != "record absent"
			var out, stderr bytes.Buffer
			code := run(context.Background(), []string{"prompt-policy", "show", "-c", f.config, "--json"}, &out, &stderr)
			if (code != 0) != (unavailable || recordBad) {
				t.Fatalf("show code %d", code)
			}
			var s wakePolicyStatus
			if e := json.Unmarshal(out.Bytes(), &s); e != nil {
				t.Fatal("unparseable show", e, stderr.String())
			}
			if unavailable && (s.Source != prompt.PolicyUnavailable || s.RecordState != "not_checked" || !s.CommandProgramsUnchecked || len(s.CommandPrograms) != 0) {
				t.Fatal("prompt refusal hidden")
			}
			if recordBad && (s.RecordState != "unavailable" || s.Recorded || s.Source == prompt.PolicyFollowing) {
				t.Fatal("record refusal hidden")
			}
			if strings.Contains(out.String(), "PRIVATE-CONTENT") || strings.Contains(s.Message, path) {
				t.Fatal("private diagnostic")
			}
			status, _ := statusWakePolicy(t, f)
			if status == nil || status.Source != s.Source || status.RecordState != s.RecordState {
				t.Fatal("status differs")
			}
			doc := doctorWakePolicy(t, f)
			if unavailable && doc.Status != "error" || recordBad && doc.Status != "warning" {
				t.Fatalf("doctor %s", doc.Status)
			}
			dock := fmt.Sprint(dockWakePolicyText(&s))
			if (unavailable || recordBad) && !strings.Contains(dock, "prompt") {
				t.Fatal("dock omitted warning")
			}
			if kind == "scanner partial" && (!s.CommandProgramsUnchecked || s.Source == prompt.PolicyUnavailable) {
				t.Fatal("scanner cap became admission cap")
			}
			if kind == "oversize" {
				if s.PromptProblem != "too_large" || len(s.CommandPrograms) != 0 || s.CommandProgramsMore != 0 {
					t.Fatal("oversized prompt was not refused without findings")
				}
				saved, err := os.ReadFile(path)
				if err != nil || !bytes.Equal(saved, oversized) {
					t.Fatal("oversized original changed", err)
				}
			}
		})
	}
}

func TestPromptAdmissionApplyOutputAndPreservation(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	for _, delta := range []int{-1, 0, 1} {
		t.Run(fmt.Sprint(delta), func(t *testing.T) {
			f, path := policyFixture(t)
			prefix, cfgPath := "looptender", "CONFIG"
			overhead := len(prompt.GeneratedPrompt(prefix, cfgPath, ""))
			raw := []byte(prompt.GeneratedPromptVersion(1, prefix, cfgPath, strings.Repeat("x", config.PromptFileMaxBytes-overhead+delta)))
			if e := os.WriteFile(path, raw, 0600); e != nil {
				t.Fatal(e)
			}
			if e := os.WriteFile(prompt.PolicyRecordPath(path), []byte("old-record"), 0600); e != nil {
				t.Fatal(e)
			}
			cfg, e := config.Load(f.config)
			if e != nil {
				t.Fatal(e)
			}
			for _, write := range []bool{false, true} {
				calls := 0
				files := promptPolicyFiles{
					backup:  func(string, []byte, os.FileMode, bool) error { calls++; return errors.New("injected backup") },
					replace: func(string, []byte, os.FileMode) error { t.Fatal("replace after backup failure"); return nil },
					record:  func(string, []byte) error { t.Fatal("record after backup failure"); return nil },
				}
				_, e := applyPromptPolicyFiles(cfg, f.config, time.Now(), promptApplyOptions{Write: write}, files)
				if delta > 0 {
					if e == nil || calls != 0 || !strings.Contains(e.Error(), "prospective prompt refused") {
						t.Fatal("output overflow wrote", e)
					}
				} else if write {
					if e == nil || calls != 1 {
						t.Fatal("accepted write did not reach backup")
					}
				} else if e != nil || calls != 0 {
					t.Fatal("preview changed", e)
				}
				saved, _ := os.ReadFile(path)
				record, _ := os.ReadFile(prompt.PolicyRecordPath(path))
				if !bytes.Equal(saved, raw) || string(record) != "old-record" {
					t.Fatal("refusal changed source")
				}
			}
		})
	}
}

func TestPromptAdmissionPartialWrites(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	for _, stage := range []string{"replace", "record"} {
		t.Run(stage, func(t *testing.T) {
			f, path := policyFixture(t)
			raw, _ := os.ReadFile(path)
			cfg, e := config.Load(f.config)
			if e != nil {
				t.Fatal(e)
			}
			files := promptPolicyFiles{snapshot.WriteFileAtomic, replacePromptFile, prompt.RecordPolicy}
			if stage == "replace" {
				files.replace = func(string, []byte, os.FileMode) error { return errors.New("injected replacement") }
			} else {
				files.record = func(string, []byte) error { return errors.New("injected record") }
			}
			r, e := applyPromptPolicyFiles(cfg, f.config, time.Now(), promptApplyOptions{Write: true}, files)
			if e == nil {
				t.Fatal("failure hidden")
			}
			backups, _ := filepath.Glob(path + ".before-policy-*")
			if len(backups) != 1 {
				t.Fatal("backup missing")
			}
			saved, _ := os.ReadFile(backups[0])
			if !bytes.Equal(saved, raw) {
				t.Fatal("backup changed")
			}
			current, _ := os.ReadFile(path)
			if stage == "replace" {
				if !bytes.Equal(current, raw) || r.Changed || !strings.Contains(e.Error(), "not confirmed") {
					t.Fatal("replacement outcome")
				}
			} else if bytes.Equal(current, raw) || !r.Changed || r.Backup == "" || !strings.Contains(e.Error(), "was rewritten") || strings.Contains(e.Error(), "does not follow") {
				t.Fatal("record outcome")
			}
		})
	}
}

func TestPromptAdmissionInitOutput(t *testing.T) {
	f := newSetupFixture(t)
	args := append(f.args(), "--task", strings.Repeat("x", config.PromptFileMaxBytes), "--json")
	for _, dry := range []bool{true, false} {
		a := append([]string{}, args...)
		if dry {
			a = append(a, "--dry-run")
		}
		code, _, _ := f.run(t, a, "")
		if code == 0 {
			t.Fatal("oversize generated setup accepted")
		}
		if _, e := os.Stat(f.destination); !os.IsNotExist(e) {
			t.Fatal("destination changed")
		}
	}
	dir := filepath.Join(t.TempDir(), "absent-parent", "setup")
	if _, e := writeInit(dir, map[string][]byte{"prompt.md": bytes.Repeat([]byte("x"), config.PromptFileMaxBytes+1)}, nil); e == nil {
		t.Fatal("writer bypass")
	}
	if _, e := os.Stat(filepath.Dir(dir)); !os.IsNotExist(e) {
		t.Fatal("refusal created parent")
	}
}

func TestPromptAdmissionInputRefusal(t *testing.T) {
	for _, raw := range [][]byte{[]byte(" \n"), {'x', 255}, bytes.Repeat([]byte("x"), config.PromptFileMaxBytes+1)} {
		f, path := policyFixture(t)
		if e := os.WriteFile(path, raw, 0600); e != nil {
			t.Fatal(e)
		}
		cfg, e := config.Load(f.config)
		if e != nil {
			t.Fatal(e)
		}
		if _, e = applyPromptPolicy(cfg, f.config, time.Now(), promptApplyOptions{}); e == nil {
			t.Fatal("preview accepted invalid prompt")
		}
		got, _ := os.ReadFile(path)
		if !bytes.Equal(got, raw) {
			t.Fatal("source changed")
		}
		matches, _ := filepath.Glob(path + ".before-policy-*")
		if len(matches) != 0 {
			t.Fatal("refusal wrote backup")
		}
	}
	f, path := policyFixture(t)
	if e := os.WriteFile(path, []byte("Task:\nfictional"), 0600); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(f.config)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = applyPromptPolicy(cfg, "invalid\xff", time.Now(), promptApplyOptions{}); e == nil {
		t.Fatal("invalid prospective encoding admitted")
	}
}

func TestPromptAdmissionRecordFailureCanAlreadyMatch(t *testing.T) {
	t.Setenv("BB_THREAD_ID", "")
	f, path := policyFixture(t)
	raw, _ := os.ReadFile(path)
	current, _, _ := prompt.CurrentWording(string(raw))
	current += "\n"
	if e := prompt.RecordPolicy(path, []byte(current)); e != nil {
		t.Fatal(e)
	}
	cfg, e := config.Load(f.config)
	if e != nil {
		t.Fatal(e)
	}
	files := promptPolicyFiles{snapshot.WriteFileAtomic, replacePromptFile, func(string, []byte) error { return errors.New("record save failed") }}
	_, e = applyPromptPolicyFiles(cfg, f.config, time.Now(), promptApplyOptions{Write: true}, files)
	if e == nil || strings.Contains(e.Error(), "does not follow") {
		t.Fatal("false definite outcome")
	}
	st, e := prompt.DescribePolicy(cfg.Loop)
	if e != nil || st.Source != prompt.PolicyFollowing {
		t.Fatal("fixture must already follow despite failure")
	}
}
