package prompt

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/looptender/looptender/internal/config"
)

var frozenPolicyHeads = []string{
	"a370eee31b0063e24df94c9151bc434b11f1fe09f10cbd1c7833016fc46265b4",
	"3677baca888fc5da28483f7a4628b3d3989da06c86b35d5e8d698d80d4683fc6",
	"814de92acaf0e2d0951871f8439bda1e33187ba2553ac52b3a8e507ffc0596c4",
	"aaf25014203140f353a18ea1025548fdce6070214c84cb5b7369ceec0987aceb",
	"30e658cf218750f0b84a9c2f915d979bb7bfb84df7a1b35bc6be3a862abe878f",
	"bd85cf2fbdb683264ff51a67a07502571034766db1b969407c6f1e18fa9dae40",
	"01e4c6f1e93bbc9e5886d05b88bd9a663d8034fd1ebf497c1c1fdd98ef99ddc0",
	"f4acc22185c6c809d92c6a31a5a2084bfde23b2f7054515df23ee2ad6489dd6a",
	"d4ff6f4b0d60e2f17b5947a6f916e53053ceea47c7cf8096afa0e9b5d857d38e",
	"bded152c6a807f40df1c8f3c1498ec57f7bc9f70763636d0bf2c06ba9618fdc7",
	"0c43d81dcd83ef934a718dc5397ad547349047034ca1efa7720bb1665eabc80e",
	"f6b8d2895df06b9aebe9329f7a86064c635ff434a16d6c2a29d41b8faedce30d",
	"c0ea0fa33ad00098f5822baa93b410cfac35146b9e8d14aefb696f5f6f85596e",
	"f6915787e82dfd4e2de5f396f30cdaeab7789371e6376cac1fbf543e25a5c35f",
	"127b83a7ada7b4cc8a1bf407d298bdec3d9673d5bd7928cf773afa7907fc2014",
	"af78ca8dd036b10f5073717684de2339235ff670a373772f84e21f1a1e657e45",
	"fe6eca8931719cd69b297785da8ac629e6655481bc90c4a1bcb7852ecc043a6e",
}

func TestDecisionRecordGuidanceReachesOnlyFollowingPrompts(t *testing.T) {
	if CurrentPolicyVersion() < 9 {
		t.Fatalf("CurrentPolicyVersion() = %d, want at least 9", CurrentPolicyVersion())
	}
	rule := "When a person makes a decision that matters beyond this conversation (a wake is not one), record their words, the date and the scope in the same turn in the durable record the person or project instructions name, and say so; if none is named, tell the person."
	handoff := "A ledger in this conversation's own storage is a working record, not the durable one; before handing coordination to another conversation, check that every standing decision is in the durable record."
	if fresh := GeneratedPrompt(unixPrefix, quotedCfg, fictionTask); !strings.Contains(fresh, rule) || !strings.Contains(fresh, handoff) {
		t.Fatal("new setup prompt lacks the decision-record guidance")
	}
	old := GeneratedPromptVersion(8, unixPrefix, quotedCfg, fictionTask)
	if strings.Contains(old, "durable record") {
		t.Fatal("version 8 already carries the decision-record guidance")
	}
	loop := writePrompt(t, old, true)
	got := sent(t, loop)
	for _, want := range []string{rule, handoff,
		`proceed with the next concrete action instead of ending a turn with confirmation questions`,
		"Keep approval-dependent actions held.",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("following wake lacks %q", want)
		}
	}
	if !strings.HasSuffix(got, fictionTask) {
		t.Fatal("lost task in following prompt")
	}
	if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
		t.Fatal("following wake rewrote the saved prompt")
	}
	unrecorded := writePrompt(t, old, false)
	if got := sent(t, unrecorded); got != strings.TrimSpace(old) || strings.Contains(got, "durable record") {
		t.Fatal("unrecorded v8 prompt acquired v9 guidance")
	}
}

func TestAutonomousContinuationGuidanceReachesOnlyFollowingPrompts(t *testing.T) {
	if CurrentPolicyVersion() < 8 {
		t.Fatalf("CurrentPolicyVersion() = %d, want at least 8", CurrentPolicyVersion())
	}
	old := GeneratedPromptVersion(7, unixPrefix, quotedCfg, fictionTask)
	loop := writePrompt(t, old, true)
	got := sent(t, loop)
	for _, rule := range []string{
		`When work is already authorized and non-destructive, proceed with the next concrete action instead of ending a turn with confirmation questions like "Want me to..." or "Should I..."`,
		"reserve questions for genuine human gates using await-user without relaxing holds, approvals, or permission boundaries.",
		"Keep approval-dependent actions held.",
		"Do not use resume, unset caller identity or edit runtime files to bypass a hold.",
	} {
		if !strings.Contains(got, rule) {
			t.Errorf("following wake lacks %q", rule)
		}
	}
	if !strings.HasSuffix(got, fictionTask) {
		t.Fatal("lost task in following prompt")
	}
	if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
		t.Fatal("following wake rewrote the saved prompt")
	}
	unrecorded := writePrompt(t, old, false)
	if got := sent(t, unrecorded); got != strings.TrimSpace(old) || strings.Contains(got, "confirmation questions") {
		t.Fatal("unrecorded v7 prompt acquired v8 guidance")
	}
}

func TestCoordinatorQuestionGuidanceReachesOnlyFollowingPrompts(t *testing.T) {
	old := GeneratedPromptVersion(6, unixPrefix, quotedCfg, fictionTask)
	loop := writePrompt(t, old, true)
	got := sent(t, loop)
	for _, rule := range []string{
		"inventory remaining authorized work, including coordinator-owned and undelegated work",
		"Only the owner thread may withdraw its own now-obsolete question",
		"await-user --withdraw",
		"same owner and generation, unchanged control record and matching last control history",
		"restores any underlying holds",
		"Missing or stale obligation evidence is not proof that all work needs a person",
		"Chat text and child receipts do not automatically release controls",
		"A completed lane, an idle coordinator and a completed supervision loop are different states",
	} {
		if !strings.Contains(got, rule) {
			t.Errorf("following wake lacks %q", rule)
		}
	}
	if strings.Contains(got, "never clear or resume a runtime hold yourself") || !strings.HasSuffix(got, fictionTask) {
		t.Fatal("blanket prohibition or lost task in following prompt")
	}
	if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
		t.Fatal("following wake rewrote the saved prompt")
	}
	unrecorded := writePrompt(t, old, false)
	if got := sent(t, unrecorded); got != strings.TrimSpace(old) || strings.Contains(got, "await-user --withdraw") {
		t.Fatal("unrecorded prompt acquired new guidance")
	}
}

func TestPolicyWordingsAreFrozen(t *testing.T) {
	if len(policyHeads) < len(frozenPolicyHeads) {
		t.Fatalf("a wording was removed: %d < %d", len(policyHeads), len(frozenPolicyHeads))
	}
	for i, want := range frozenPolicyHeads {
		sum := sha256.Sum256([]byte(policyHeads[i]))
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("version %d changed: %s; add a new version instead", i+1, got)
		}
	}
	for i, h := range policyHeads {
		if strings.Count(h, "%s") != 4 || strings.Count(h, "%") != 4 || !strings.HasSuffix(h, "\n\nTask:\n") {
			t.Errorf("version %d has an unexpected shape", i+1)
		}
	}
}

const (
	unixPrefix  = `'/home/fictional/.local/bin/looptender'`
	winPrefix   = `& 'C:\fictional\looptender.exe'`
	quotedCfg   = `'/home/fictional/loops/it'\''s/looptender.yaml'`
	fictionTask = "Ship the fictional widget.\n\nKeep the README current."
)

func oldPrompt(version int, prefix, cfg, task string) string {
	return renderHead(version, prefix, cfg) + task + "\n"
}

func TestMatchPolicyRecognisesEveryGeneratedVersion(t *testing.T) {
	for v := 1; v <= CurrentPolicyVersion(); v++ {
		for _, prefix := range []string{unixPrefix, winPrefix} {
			m, ok := MatchPolicy(oldPrompt(v, prefix, quotedCfg, fictionTask))
			if !ok || m.Version != v || m.Prefix != prefix || m.ConfigPath != quotedCfg || m.Task != fictionTask {
				t.Fatalf("version %d %s: %+v %v", v, prefix, m, ok)
			}
		}
	}
}

func TestCurrentWordingReplacesOnlyThePolicyPart(t *testing.T) {
	current := GeneratedPrompt(unixPrefix, quotedCfg, fictionTask)
	for v := 1; v <= CurrentPolicyVersion(); v++ {
		got, m, ok := CurrentWording(oldPrompt(v, unixPrefix, quotedCfg, fictionTask))
		if !ok || m.Version != v || got != strings.TrimSpace(current) {
			t.Fatalf("version %d:\n%q", v, got)
		}
	}
	edited := oldPrompt(1, unixPrefix, quotedCfg, "A different task, edited by hand.\nTask:\nwith its own Task: line")
	got, _, ok := CurrentWording(edited)
	if !ok || got != PolicyHead(unixPrefix, quotedCfg)+"A different task, edited by hand.\nTask:\nwith its own Task: line" {
		t.Fatalf("edited task: %q", got)
	}
}

func TestHandEditedPolicyIsSentAsWritten(t *testing.T) {
	base := oldPrompt(2, unixPrefix, quotedCfg, fictionTask)
	edits := map[string]string{
		"word changed":       strings.Replace(base, "Honor any newer", "Honour any newer", 1),
		"paragraph added":    strings.Replace(base, "\n\nTask:\n", "\n\nAlways run the tests.\n\nTask:\n", 1),
		"two config paths":   strings.Replace(base, " await-user -c "+quotedCfg, " await-user -c '/other.yaml'", 1),
		"two prefixes":       strings.Replace(base, unixPrefix+" await-user", "'/other' await-user", 1),
		"no task line":       strings.Replace(base, "Task:\n", "", 1),
		"text before policy": "Read me first.\n" + base,
		"not a policy":       "Keep going on the fictional task.",
	}
	for name, text := range edits {
		if _, ok := MatchPolicy(text); ok {
			t.Errorf("%s: matched", name)
		}
		if got, _, ok := CurrentWording(text); ok || got != text {
			t.Errorf("%s: changed", name)
		}
	}
}

func writePrompt(t *testing.T, text string, record bool) config.Loop {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, "prompt.md")
	if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	loop := config.Loop{Name: "fictional", StateDir: filepath.Join(dir, "state"), PromptFile: file}
	if record {
		if err := RecordPolicy(loop.PromptFile, []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	return loop
}

func sent(t *testing.T, loop config.Loop) string {
	t.Helper()
	m, err := ComposeWake(loop)
	if err != nil {
		t.Fatal(err)
	}
	return m.Text
}

func TestOnlyTheRecordedFileFollowsPolicyUpdates(t *testing.T) {
	old := oldPrompt(1, unixPrefix, quotedCfg, fictionTask)
	current := strings.TrimSpace(GeneratedPrompt(unixPrefix, quotedCfg, fictionTask))
	loop := writePrompt(t, old, true)
	if got := sent(t, loop); got != current {
		t.Fatalf("recorded file sent:\n%s", got)
	}
	if b, _ := os.ReadFile(loop.PromptFile); string(b) != old {
		t.Fatal("prompt file was rewritten")
	}
	if s, err := DescribePolicy(loop); err != nil || s.Source != PolicyFollowing || s.FileVersion != 1 || !s.Recorded {
		t.Fatalf("%+v %v", s, err)
	}
	loop = writePrompt(t, old, false)
	if got := sent(t, loop); got != strings.TrimSpace(old) {
		t.Fatalf("unrecorded file upgraded:\n%s", got)
	}
	if s, _ := DescribePolicy(loop); s.Source != PolicyGenerated || s.FileVersion != 1 || s.Recorded {
		t.Fatalf("%+v", s)
	}
	loop = writePrompt(t, old, true)
	edited := old + "One more line of task.\n"
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) {
		t.Fatalf("edited file upgraded:\n%s", got)
	}
	if s, _ := DescribePolicy(loop); s.Source != PolicyGenerated || !s.Recorded {
		t.Fatalf("%+v", s)
	}
	loop = writePrompt(t, "Keep going on the fictional task.", false)
	if s, _ := DescribePolicy(loop); s.Source != PolicyCustom {
		t.Fatalf("%+v", s)
	}
	inline := config.Loop{Name: "fictional", StateDir: t.TempDir(), Prompt: strings.TrimSpace(old)}
	if got := sent(t, inline); got != strings.TrimSpace(old) {
		t.Fatal("inline prompt changed")
	}
	if s, _ := DescribePolicy(inline); s.Source != PolicyInline {
		t.Fatalf("%+v", s)
	}
}

func TestTrimmedCurrentPromptIsNotUpgraded(t *testing.T) {
	current := GeneratedPrompt(unixPrefix, quotedCfg, fictionTask)
	const delegation = "At the start of substantial work"
	i := strings.Index(current, delegation)
	j := strings.Index(current[i:], "\n\n")
	trimmed := current[:i] + current[i+j+2:]
	if m, ok := MatchPolicy(trimmed); ok && m.Version == CurrentPolicyVersion() {
		t.Fatalf("the trim reads as the current wording: %+v", m)
	}
	for _, record := range []bool{false, true} {
		loop := writePrompt(t, current, record)
		if err := os.WriteFile(loop.PromptFile, []byte(trimmed), 0o600); err != nil {
			t.Fatal(err)
		}
		got := sent(t, loop)
		if strings.Contains(got, delegation) || got != strings.TrimSpace(trimmed) {
			t.Fatalf("record %v: removed paragraph sent again", record)
		}
		if s, _ := DescribePolicy(loop); s.Source == PolicyFollowing {
			t.Fatalf("record %v: trimmed prompt called following: %+v", record, s)
		}
	}
}

func TestPolicyRecordIsStrict(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "prompt.md")
	if r, err := LoadPolicyRecord(file); r != nil || err != nil {
		t.Fatalf("%+v %v", r, err)
	}
	if err := os.WriteFile(PolicyRecordPath(file), []byte(`{"version":1,"sha256":"x"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPolicyRecord(file); err == nil {
		t.Fatal("malformed record accepted")
	}
	loop := config.Loop{Name: "fictional", StateDir: dir, PromptFile: file}
	old := oldPrompt(2, unixPrefix, quotedCfg, fictionTask)
	if err := os.WriteFile(loop.PromptFile, []byte(old), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(old) {
		t.Fatal("upgraded with a malformed record")
	}
	if err := RecordPolicy(file, []byte(old)); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(PolicyRecordPath(file)); err != nil || (runtime.GOOS != "windows" && info.Mode().Perm() != 0o600) {
		t.Fatalf("%v %v", info, err)
	}
}

func TestEveryEarlierWordingIsStillRecognised(t *testing.T) {
	for v := 1; v <= CurrentPolicyVersion(); v++ {
		text := GeneratedPromptVersion(v, unixPrefix, quotedCfg, fictionTask)
		if m, ok := MatchPolicy(text); !ok || m.Version != v || m.Task != fictionTask {
			t.Errorf("version %d: %+v %v", v, m, ok)
		}
	}
	head := PolicyHead(unixPrefix, quotedCfg)
	head = strings.Replace(head, mergedWorkflow, "", 1)
	if !strings.Contains(head, "looptender owns this loop.") || strings.Contains(strings.ToLower(head), "keep"+"going") {
		t.Fatalf("current wording:\n%s", head)
	}
}

func TestEngineeringGuidanceVersionAndBound(t *testing.T) {
	if CurrentPolicyVersion() < 10 {
		t.Fatal("expected engineering policy version 10 or later")
	}
	marker := "For authorized coding work, apply the shared agent engineering workflow:"
	old, current := policyHeads[8], policyHeads[9]
	start := strings.Index(current, marker)
	if start < 0 {
		t.Fatal("missing engineering guidance")
	}
	end := strings.Index(current[start:], "\n\n")
	if end < 0 {
		t.Fatal("missing paragraph boundary")
	}
	paragraph := current[start : start+end+2]
	const locator = "https://github.com/looptender/looptender/blob/e92db322ad7b2d2e1b0b3be901a2dd38b7c57ba9/integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md"
	if strings.Count(paragraph, locator) != 1 || !strings.Contains(paragraph, "reference agent-engineering-workflow.md") {
		t.Fatal("missing pinned canonical workflow locator")
	}
	if len(paragraph) > 1024 {
		t.Fatal("engineering paragraph exceeds byte bound")
	}
	if strings.Replace(current, paragraph, "", 1) != old {
		t.Fatal("version 10 changed unrelated standing policy")
	}
	for _, want := range []string{"consumed API", "fast repeatable checks", "confirmed recurring mistakes", "verify behavior", "process improvements", "review intent plus exact source", "not a new grant", "noncoding work or controls"} {
		if !strings.Contains(paragraph, want) {
			t.Errorf("missing engineering boundary %q", want)
		}
	}
}

func TestEngineeringGuidancePreservesFollowingAndCustom(t *testing.T) {
	marker := "For authorized coding work, apply the shared agent engineering workflow:"
	task := "  Fictional task with quoted 'commands' and %s.\nTask:\nKeep internal whitespace."
	for v := 1; v < CurrentPolicyVersion(); v++ {
		for _, prefix := range []string{unixPrefix, winPrefix} {
			old := GeneratedPromptVersion(v, prefix, quotedCfg, task)
			loop := writePrompt(t, old, true)
			record, err := os.ReadFile(PolicyRecordPath(loop.PromptFile))
			if err != nil {
				t.Fatal(err)
			}
			got := sent(t, loop)
			if got != PolicyHead(prefix, quotedCfg)+task || strings.Count(got, marker) != 1 {
				t.Fatal("following policy/task/quoting mismatch", v)
			}
			raw, _ := os.ReadFile(loop.PromptFile)
			after, _ := os.ReadFile(PolicyRecordPath(loop.PromptFile))
			if string(raw) != old || string(after) != string(record) {
				t.Fatal("delivery rewrote saved files")
			}
			unrecorded := writePrompt(t, old, false)
			if got := sent(t, unrecorded); got != strings.TrimSpace(old) || (v < 10 && strings.Contains(got, marker)) {
				t.Fatal("unrecorded prompt upgraded")
			}
		}
	}
	old := GeneratedPromptVersion(9, unixPrefix, quotedCfg, task)
	loop := writePrompt(t, old, true)
	edited := strings.Replace(old, "Continue the authorized", "Continue this authorized", 1)
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) || strings.Contains(got, marker) {
		t.Fatal("edited prompt upgraded")
	}
	if got := sent(t, config.Loop{Prompt: "Report fictional status only."}); got != "Report fictional status only." {
		t.Fatal("inline prompt changed")
	}
}

const (
	objectiveClause = "before choosing next work, read the current goal and its named purpose and tie the step to an evidenced gap in it (purpose is not permission); "
	usageMarker     = "Keep each lane to one pull request or bounded task."
	mergedWorkflow  = "https://github.com/looptender/looptender/blob/c88e9f6bb1d6f0bc096d219be9acd9fe9296db4b/integrations/bb-plugin-keepgoing/skills/keepgoing/references/agent-engineering-workflow.md"
)

func TestVersion11ObjectiveAndUsageOnly(t *testing.T) {
	if CurrentPolicyVersion() < 11 {
		t.Fatal("expected policy version 11 or later")
	}
	old, current := policyHeads[9], policyHeads[10]
	start := strings.Index(current, usageMarker)
	if start < 0 {
		t.Fatal("missing usage paragraph")
	}
	usage := current[start : start+strings.Index(current[start:], "\n\n")+2]
	if len(usage) > 520 {
		t.Fatalf("usage paragraph is %d bytes", len(usage))
	}
	for _, want := range []string{"one blocking command", "when a pull request opens, when blocked or when done", "never polls lanes or CI", "no turn only to check status", "Where authorized, through existing handoff controls", "350-400k tokens", "idle gap over an hour", "grant nothing"} {
		if !strings.Contains(usage, want) {
			t.Errorf("usage paragraph missing %q", want)
		}
	}
	if !(strings.Index(current, "Do not manufacture parallel work") < start && start < strings.Index(current, "After a phase finishes")) {
		t.Fatal("usage paragraph out of place")
	}
	if strings.Contains(current, "reuse a suitable lane before creating another") || !strings.Contains(current, "reuse a lane only for its own unfinished task, start a fresh lane for new work") {
		t.Fatal("version 11 lane reuse contradicts one task per lane")
	}
	if strings.Count(current, mergedWorkflow) != 1 || strings.Contains(current, "e92db322ad7b2d2e1b0b3be901a2dd38b7c57ba9") {
		t.Fatal("workflow reference not pinned to the merged commit")
	}
	back := strings.Replace(current, usage, "", 1)
	back = strings.Replace(back, objectiveClause, "", 1)
	back = strings.Replace(back, "c88e9f6bb1d6f0bc096d219be9acd9fe9296db4b", "e92db322ad7b2d2e1b0b3be901a2dd38b7c57ba9", 1)
	back = strings.Replace(back, "reuse a lane only for its own unfinished task, start a fresh lane for new work, and never duplicate", "reuse a suitable lane before creating another and never duplicate", 1)
	if back != old {
		t.Fatal("version 11 changed more than the objective clause, reference and usage paragraph")
	}
}

func TestVersion11ReachesOnlyRecordedFollowingPrompts(t *testing.T) {
	task := "Fictional lane task.\nTask:\nKeep this line."
	for v := 1; v < CurrentPolicyVersion(); v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		got := sent(t, writePrompt(t, old, true))
		if strings.Count(got, usageMarker) != 1 || strings.Count(got, objectiveClause) != 1 || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("recorded prompt did not follow version 11", v)
		}
		if got := sent(t, writePrompt(t, old, false)); got != strings.TrimSpace(old) {
			t.Fatal("unrecorded prompt upgraded", v)
		}
	}
	old := GeneratedPromptVersion(10, unixPrefix, quotedCfg, task)
	loop := writePrompt(t, old, true)
	edited := old + "Extra fictional line.\n"
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) || strings.Contains(got, usageMarker) {
		t.Fatal("edited prompt upgraded")
	}
	custom := "Custom fictional policy.\n\nTask:\n" + task + "\n"
	if got := sent(t, writePrompt(t, custom, true)); got != strings.TrimSpace(custom) {
		t.Fatal("custom prompt changed")
	}
	if got := sent(t, config.Loop{Prompt: "Report fictional status only."}); got != "Report fictional status only." {
		t.Fatal("inline prompt changed")
	}
}

const docsUpkeep = "Documentation upkeep is standing coordinator work. Where authorized, after every few merged pull requests, have one docs lane refresh the roadmap and capability records against merged work, recheck privacy and data-handling statements against the source, and retire stale or duplicate docs through a reviewed pull request; version control keeps their history. A docs edit does not close unverified acceptance. This grants nothing.\n\n"

func TestVersion12AddsOnlyDocsUpkeep(t *testing.T) {
	if CurrentPolicyVersion() < 12 {
		t.Fatal("expected policy version 12 or later")
	}
	old, current := policyHeads[10], policyHeads[11]
	if strings.Contains(old, "Documentation upkeep") || strings.Count(current, docsUpkeep) != 1 {
		t.Fatal("docs upkeep paragraph missing, duplicated or already in version 11")
	}
	if len(docsUpkeep) > 480 {
		t.Fatalf("docs upkeep paragraph is %d bytes", len(docsUpkeep))
	}
	at := strings.Index(current, docsUpkeep)
	if !(strings.Index(current, usageMarker) < at && at < strings.Index(current, "After a phase finishes")) {
		t.Fatal("docs upkeep paragraph out of place")
	}
	if strings.Replace(current, docsUpkeep, "", 1) != old {
		t.Fatal("version 12 changed more than the docs upkeep paragraph")
	}
	if !strings.HasSuffix(docsUpkeep, "This grants nothing.\n\n") {
		t.Error("docs upkeep paragraph must end by granting nothing")
	}
	for _, bad := range []string{"looptender enforces", "approved", "may merge", "must merge", "without review", "automatically"} {
		if strings.Contains(docsUpkeep, bad) {
			t.Errorf("docs upkeep paragraph says %q", bad)
		}
	}
}

func TestVersion12ReachesOnlyRecordedFollowingPrompts(t *testing.T) {
	task := "Fictional docs task.\nTask:\nKeep this line."
	for v := 1; v < CurrentPolicyVersion(); v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		loop := writePrompt(t, old, true)
		got := sent(t, loop)
		if strings.Contains(got, "Documentation upkeep") || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("recorded prompt still carries docs upkeep", v)
		}
		if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
			t.Fatal("following wake rewrote the saved prompt", v)
		}
		if got := sent(t, writePrompt(t, old, false)); strings.Contains(got, docsUpkeep) != (v >= 12 && v < 16) {
			t.Fatal("unrecorded prompt changed", v)
		}
	}
	old := GeneratedPromptVersion(11, unixPrefix, quotedCfg, task)
	loop := writePrompt(t, old, true)
	edited := old + "Extra fictional line.\n"
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) || strings.Contains(got, "Documentation upkeep") {
		t.Fatal("edited prompt upgraded")
	}
	if got := GeneratedPrompt(unixPrefix, quotedCfg, task); strings.Contains(got, "Documentation upkeep") {
		t.Fatal("new setup prompt still carries docs upkeep")
	}
}

const (
	contextHandoffV11   = "Where authorized, through existing handoff controls, hand coordination on at about 350-400k tokens of context, and before an idle gap over an hour on a large context."
	noContextHandoffV16 = "Do not hand coordination off for context size where the provider compacts automatically. Hand off only for a usage limit, a provider change or a person's request, through existing handoff controls."
	noContextHandoff    = "Do not hand coordination off because of context size; providers compact automatically. Hand off only for a usage limit, a provider change or a person's request, through existing handoff controls."
)

func TestVersion13DropsContextSizeHandoff(t *testing.T) {
	if CurrentPolicyVersion() < 13 {
		t.Fatal("expected policy version 13 or later")
	}
	old, current := policyHeads[11], policyHeads[12]
	if strings.Count(old, contextHandoffV11) != 1 || strings.Contains(old, noContextHandoff) {
		t.Fatal("version 12 does not carry exactly the old context handoff sentence")
	}
	if strings.Count(current, noContextHandoff) != 1 {
		t.Fatal("version 13 lacks the no-context-handoff sentence")
	}
	for _, gone := range []string{"350-400k", "tokens of context", "large context", "idle gap"} {
		if strings.Contains(current, gone) {
			t.Errorf("version 13 still says %q", gone)
		}
	}
	at := strings.Index(current, noContextHandoff)
	if !(strings.Index(current, usageMarker) < at && at < strings.Index(current, "These habits grant nothing.") && at < strings.Index(current, "Documentation upkeep")) {
		t.Fatal("no-context-handoff sentence out of place")
	}
	if strings.Replace(current, noContextHandoff, contextHandoffV11, 1) != old {
		t.Fatal("version 13 changed more than the context handoff sentence")
	}
	for _, bad := range []string{"looptender enforces", "approved", "automatically hands", "may merge"} {
		if strings.Contains(noContextHandoff, bad) {
			t.Errorf("new sentence says %q", bad)
		}
	}
}

func TestVersion13ReachesOnlyRecordedFollowingPrompts(t *testing.T) {
	task := "Fictional coordinator task.\nTask:\nKeep this line."
	for v := 1; v < CurrentPolicyVersion(); v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		loop := writePrompt(t, old, true)
		got := sent(t, loop)
		if strings.Count(got, noContextHandoffV16) != 1 || strings.Contains(got, "350-400k") || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("recorded prompt did not follow version 13", v)
		}
		if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
			t.Fatal("following wake rewrote the saved prompt", v)
		}
		if got := sent(t, writePrompt(t, old, false)); v < 13 && strings.Contains(got, noContextHandoff) {
			t.Fatal("unrecorded prompt upgraded", v)
		}
	}
	old := GeneratedPromptVersion(12, unixPrefix, quotedCfg, task)
	loop := writePrompt(t, old, true)
	edited := old + "Extra fictional line.\n"
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) || !strings.Contains(got, contextHandoffV11) {
		t.Fatal("edited prompt upgraded")
	}
	if got := GeneratedPrompt(unixPrefix, quotedCfg, task); strings.Count(got, noContextHandoffV16) != 1 || strings.Contains(got, "350-400k") {
		t.Fatal("new setup prompt still recommends a context-size handoff")
	}
}

const cortexFirst = "Cortex first: when you need project context, decisions or history, read this loop's Cortex before searching conversation history such as BB threads, transcripts or session logs. Start with the shared rules, decisions record, feedback records, work file and project memory directory the goal context names, or run cortex recall with the command prefix and configuration below. Conversation history supplements Cortex; it does not replace it. This grants nothing.\n\n"

func TestVersion14AddsCortexFirst(t *testing.T) {
	if CurrentPolicyVersion() < 14 {
		t.Fatal("expected policy version 14 or later")
	}
	old, current := policyHeads[12], policyHeads[13]
	if strings.Contains(old, "Cortex first") || strings.Count(current, cortexFirst) != 1 {
		t.Fatal("version 14 does not add exactly one Cortex-first paragraph")
	}
	if strings.Replace(current, cortexFirst, "", 1) != old {
		t.Fatal("version 14 changed more than the Cortex-first paragraph")
	}
	at := strings.Index(current, cortexFirst)
	if !(strings.Index(current, "shared agent engineering workflow") < at && at < strings.Index(current, "At the start of substantial work")) {
		t.Fatal("Cortex-first paragraph out of place")
	}
	if strings.Count(current, "%s") != 4 {
		t.Fatal("version 14 changed the command verbs")
	}
	for _, bad := range []string{"looptender enforces", "approved", "may merge", "must not read"} {
		if strings.Contains(cortexFirst, bad) {
			t.Errorf("new paragraph says %q", bad)
		}
	}
}

func TestVersion14ReachesOnlyRecordedFollowingPrompts(t *testing.T) {
	task := "Fictional coordinator task.\nTask:\nKeep this line."
	for v := 1; v < CurrentPolicyVersion(); v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		loop := writePrompt(t, old, true)
		got := sent(t, loop)
		if strings.Count(got, cortexFirst) != 1 || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("recorded prompt did not follow version 14", v)
		}
		if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
			t.Fatal("following wake rewrote the saved prompt", v)
		}
		if got := sent(t, writePrompt(t, old, false)); v < 14 && strings.Contains(got, "Cortex first") {
			t.Fatal("unrecorded prompt upgraded", v)
		}
	}
	old := GeneratedPromptVersion(13, unixPrefix, quotedCfg, task)
	loop := writePrompt(t, old, true)
	edited := old + "Extra fictional line.\n"
	if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := sent(t, loop); got != strings.TrimSpace(edited) || strings.Contains(got, "Cortex first") {
		t.Fatal("edited prompt upgraded")
	}
	if got := GeneratedPrompt(unixPrefix, quotedCfg, task); strings.Count(got, cortexFirst) != 1 {
		t.Fatal("new setup prompt lacks Cortex first")
	}
}

const laneTrigger = "Where delegation is authorized and you are busy, open a lane straight away for a separate, already authorized item that is ready to start instead of leaving it on a list. Hold back if it overlaps open work, it needs a person's decision, or finished work is already waiting for review. "

func TestVersion15AddsOnlyLaneTrigger(t *testing.T) {
	if CurrentPolicyVersion() < 15 {
		t.Fatal("expected policy version 15 or later")
	}
	old, current := policyHeads[13], policyHeads[14]
	if strings.Count(current, laneTrigger) != 1 || strings.Replace(current, laneTrigger, "", 1) != old {
		t.Fatal("version 15 changed more than the lane trigger")
	}
	at := strings.Index(current, laneTrigger)
	if !strings.HasSuffix(current[:at], "instead of doing every task serially. ") {
		t.Fatal("lane trigger out of place")
	}
	paragraph := current[at : at+strings.Index(current[at:], "\n\n")]
	for _, limit := range []string{
		"Respect configured concurrency and spending bounds;",
		"never duplicate an assignment.",
		"Do not manufacture parallel work when the task is small, dependent or lacks authorization.",
	} {
		if !strings.Contains(paragraph, limit) {
			t.Errorf("lane trigger paragraph lacks %q", limit)
		}
	}
	if strings.Contains(laneTrigger, "roadmap") {
		t.Error("lane trigger treats a roadmap as authorization")
	}
}

func TestVersion15ReachesOnlyRecordedFollowingPrompts(t *testing.T) {
	task := "Fictional coordinator task.\nTask:\nKeep this line."
	if got := GeneratedPrompt(unixPrefix, quotedCfg, task); strings.Count(got, laneTriggerV17) != 1 {
		t.Fatal("new setup prompt lacks the lane trigger")
	}
	for v := 1; v < 15; v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		loop := writePrompt(t, old, true)
		if got := sent(t, loop); strings.Count(got, laneTriggerV17) != 1 || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("recorded prompt did not follow version 15", v)
		}
		if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
			t.Fatal("following wake rewrote the saved prompt", v)
		}
		if got := sent(t, writePrompt(t, old, false)); got != strings.TrimSpace(old) {
			t.Fatal("unrecorded prompt upgraded", v)
		}
		edited := old + "Extra fictional line.\n"
		if err := os.WriteFile(loop.PromptFile, []byte(edited), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := sent(t, loop); got != strings.TrimSpace(edited) {
			t.Fatal("edited prompt upgraded", v)
		}
	}
}

func TestVersion16ChangesOnlyTheReviewedSentences(t *testing.T) {
	if CurrentPolicyVersion() < 16 {
		t.Fatal("expected policy version 16 or later")
	}
	old, current := policyHeads[14], policyHeads[15]
	want := strings.Replace(old, docsUpkeep, "", 1)
	for _, change := range [][2]string{
		{"inside one blocking command and reports", "inside one blocking command, reruns it in the same turn on timeout, and reports"},
		{noContextHandoff, noContextHandoffV16},
		{"objective and authorized work. If", "objective and authorized work. Read each check result yourself on the exact current revision; state neither from memory. If"},
		{"or permission boundaries. ", "or permission boundaries. Where approval is needed, a request to look or report first is not one: wait for an explicit yes naming the change and revision. "},
		{"to bypass a hold.\n", "to bypass a hold. Stop only processes you started, by recorded process or task ID, never name or pattern.\n"},
	} {
		if strings.Count(want, change[0]) != 1 {
			t.Fatalf("version 15 does not carry %q once", change[0])
		}
		want = strings.Replace(want, change[0], change[1], 1)
	}
	if current != want {
		t.Fatal("version 16 differs from version 15 in more than the reviewed sentences")
	}
	if len(current) > len(old) || len(strings.Fields(current)) > len(strings.Fields(old)) {
		t.Fatalf("version 16 is longer: %d bytes, %d words; version 15 is %d bytes, %d words", len(current), len(strings.Fields(current)), len(old), len(strings.Fields(old)))
	}
}

const laneTriggerV17 = "Where delegation is authorized and you are busy, open a lane straight away for a separate, already authorized item that is ready to start instead of leaving it on a list. Hold back if it overlaps open work, it needs a person's decision, or finished work is waiting for your own review. Work that waits only for CI, a runner or a merge queue is no reason to hold back. "

func TestVersion17ChangesOnlyTheHoldBackRule(t *testing.T) {
	if CurrentPolicyVersion() < 17 {
		t.Fatal("expected policy version 17 or later")
	}
	old, current := policyHeads[15], policyHeads[16]
	if strings.Count(old, laneTrigger) != 1 || current != strings.Replace(old, laneTrigger, laneTriggerV17, 1) {
		t.Fatal("version 17 changed more than the hold-back rule")
	}
}

func TestVersion17ReachesARecordedVersion16Prompt(t *testing.T) {
	task := "Fictional coordinator task."
	old := GeneratedPromptVersion(16, unixPrefix, quotedCfg, task)
	if got := sent(t, writePrompt(t, old, true)); strings.Count(got, laneTriggerV17) != 1 || strings.Contains(got, laneTrigger) || !strings.HasSuffix(got, "Task:\n"+task) {
		t.Fatal("recorded version 16 prompt did not follow version 17")
	}
	if got := sent(t, writePrompt(t, old, false)); got != strings.TrimSpace(old) {
		t.Fatal("unrecorded version 16 prompt upgraded")
	}
}

func TestReconcileParagraphIsLeftOutOnlyForFollowingPromptsWithNoChildren(t *testing.T) {
	task := "Fictional task quoting guidance.\n\n" + reconcileChildrenParagraph + "Task:\nKeep this line."
	if strings.Count(PolicyHead(unixPrefix, quotedCfg), reconcileChildrenParagraph) != 1 {
		t.Fatal("the current wording does not carry the reconcile paragraph once")
	}
	compose := func(loop config.Loop, facts WakeFacts) string {
		t.Helper()
		m, err := ComposeWakeWith(loop, facts)
		if err != nil {
			t.Fatal(err)
		}
		return m.Text
	}
	for v := 1; v <= CurrentPolicyVersion(); v++ {
		old := GeneratedPromptVersion(v, unixPrefix, quotedCfg, task)
		loop := writePrompt(t, old, true)
		full := PolicyHead(unixPrefix, quotedCfg) + task
		if got := compose(loop, WakeFacts{}); got != full {
			t.Fatal("unknown children did not keep the whole wording", v)
		}
		if got := compose(loop, WakeFacts{NoChildren: true}); got != strings.Replace(full, reconcileChildrenParagraph, "", 1) || !strings.HasSuffix(got, "Task:\n"+task) {
			t.Fatal("no children: wrong wording or changed task", v)
		}
		if raw, _ := os.ReadFile(loop.PromptFile); string(raw) != old {
			t.Fatal("composing rewrote the saved prompt", v)
		}
		if got := compose(writePrompt(t, old, false), WakeFacts{NoChildren: true}); got != strings.TrimSpace(old) {
			t.Fatal("unrecorded prompt changed", v)
		}
	}
	inline := strings.TrimSpace(GeneratedPrompt(unixPrefix, quotedCfg, task))
	if got := compose(config.Loop{Prompt: inline}, WakeFacts{NoChildren: true}); got != inline {
		t.Fatal("inline prompt changed")
	}
}
