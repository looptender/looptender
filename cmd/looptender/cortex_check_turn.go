package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/turncheck"
)

const (
	exitUnrecordedCommitment = 3
	checkTurnMaxInputBytes   = 16 << 20
	checkTurnHookClaudeStop  = "claude-code-stop"
	cortexCheckTurnUsage     = "usage: looptender cortex check-turn (--text TEXT | --text-file FILE|-) --since RFC3339 [-c looptender.yaml | --project DIR] [--json]\n       looptender cortex check-turn --hook claude-code-stop [-c looptender.yaml | --project DIR]"
	cortexHookUsage          = "usage: looptender cortex hook print claude-code [-c looptender.yaml]"
)

var checkTurnStdin io.Reader = os.Stdin

type checkTurnTarget struct {
	memoryDir string
	paths     []string
}

type claudeStopPayload struct {
	TranscriptPath       string `json:"transcript_path"`
	StopHookActive       bool   `json:"stop_hook_active"`
	LastAssistantMessage string `json:"last_assistant_message"`
	Cwd                  string `json:"cwd"`
}

func cortexCheckTurnCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex check-turn", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	text := fl.String("text", "", "the assistant text of the turn")
	textFile := fl.String("text-file", "", "file holding the assistant text of the turn, or - for standard input")
	since := fl.String("since", "", "when the turn began, RFC 3339")
	cfgPath := fl.String("c", "", "loop configuration naming the memory directory")
	project := fl.String("project", "", "project directory registered with cortex init (default: the working directory)")
	asJSON := fl.Bool("json", false, "print JSON")
	hook := fl.String("hook", "", "run as a harness hook: claude-code-stop")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexCheckTurnUsage)
			return exitOK
		}
		e.errf("cortex check-turn: %v\n%s", err, cortexCheckTurnUsage)
		return exitUsage
	}
	if fl.NArg() != 0 || (*cfgPath != "" && *project != "") {
		e.errf("%s", cortexCheckTurnUsage)
		return exitUsage
	}
	if *hook != "" {
		if *hook != checkTurnHookClaudeStop || *text != "" || *textFile != "" || *since != "" || *asJSON {
			e.errf("%s", cortexCheckTurnUsage)
			return exitUsage
		}
		return claudeStopHook(e, *cfgPath, *project)
	}
	if (*text == "") == (*textFile == "") || *since == "" {
		e.errf("%s", cortexCheckTurnUsage)
		return exitUsage
	}
	start, err := time.Parse(time.RFC3339Nano, *since)
	if err != nil {
		e.errf("cortex check-turn: --since must be an RFC 3339 time")
		return exitUsage
	}
	body := *text
	if *textFile != "" {
		if body, err = readCheckTurnText(*textFile); err != nil {
			e.errf("cortex check-turn: %v", err)
			return exitFailed
		}
	}
	target, err := resolveCheckTurnTarget(*cfgPath, *project)
	if err != nil {
		e.errf("cortex check-turn: %v", err)
		return exitFailed
	}
	result := turncheck.Check(body, start, target.paths)
	writeCheckTurnResult(e, result, target, *asJSON)
	if result.Status == turncheck.StatusUnrecorded {
		return exitUnrecordedCommitment
	}
	return exitOK
}

func readCheckTurnText(name string) (string, error) {
	var r io.Reader
	if name == "-" {
		r = checkTurnStdin
	} else {
		f, err := os.Open(name)
		if err != nil {
			return "", errors.New("the text file cannot be read")
		}
		defer f.Close()
		r = f
	}
	b, err := io.ReadAll(io.LimitReader(r, checkTurnMaxInputBytes+1))
	if err != nil {
		return "", errors.New("the text cannot be read")
	}
	if len(b) > checkTurnMaxInputBytes {
		return "", fmt.Errorf("the text is longer than %d bytes", checkTurnMaxInputBytes)
	}
	return string(b), nil
}

func writeCheckTurnResult(e env, r turncheck.Result, target checkTurnTarget, asJSON bool) {
	if asJSON {
		b, _ := json.Marshal(r)
		fmt.Fprintln(e.stdout, string(b))
		return
	}
	switch {
	case len(r.Phrases) == 0:
		fmt.Fprintln(e.stdout, "ok: no standing commitment found")
	case r.Status == turncheck.StatusOK:
		fmt.Fprintf(e.stdout, "ok: commitment (%s) with a memory change since the turn began: %s\n", quotedPhrases(r.Phrases), r.ChangedPath)
	default:
		fmt.Fprintf(e.stdout, "unrecorded commitment (%s): nothing in %s changed since the turn began\n", quotedPhrases(r.Phrases), target.memoryDir)
	}
}

func quotedPhrases(phrases []string) string {
	q := make([]string, len(phrases))
	for i, p := range phrases {
		q[i] = fmt.Sprintf("%q", p)
	}
	return strings.Join(q, ", ")
}

func claudeStopHook(e env, cfgPath, project string) int {
	raw, err := io.ReadAll(io.LimitReader(checkTurnStdin, checkTurnMaxInputBytes))
	if err != nil {
		return exitOK
	}
	var p claudeStopPayload
	if json.Unmarshal(raw, &p) != nil || p.StopHookActive || p.TranscriptPath == "" {
		return exitOK
	}
	turn, err := turncheck.ClaudeCodeTurn(p.TranscriptPath, turncheck.DefaultMaxScanBytes)
	if err != nil {
		return exitOK
	}
	text := turn.Text
	if last := strings.TrimSpace(p.LastAssistantMessage); last != "" && !strings.Contains(text, last) {
		text += "\n\n" + last
	}
	if len(turncheck.Commitments(text)) == 0 {
		return exitOK
	}
	if project == "" && cfgPath == "" {
		project = p.Cwd
	}
	target, err := resolveCheckTurnTarget(cfgPath, project)
	if err != nil {
		return exitOK
	}
	result := turncheck.Check(text, turn.Start, target.paths)
	if result.Status != turncheck.StatusUnrecorded {
		return exitOK
	}
	b, err := json.Marshal(struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}{"block", checkTurnBlockReason(result.Phrases, target.memoryDir)})
	if err != nil {
		return exitOK
	}
	fmt.Fprintln(e.stdout, string(b))
	return exitOK
}

func checkTurnBlockReason(phrases []string, memoryDir string) string {
	return fmt.Sprintf("Looptender Cortex check: this turn reads as a standing commitment (matched %s), and nothing in %s has changed since the turn began. "+
		"If it is a standing commitment, record it there (a note and its line in MEMORY.md) before you stop. "+
		"If it is not (a one-off promise, a quotation, or text about this check), say so in one line; the next stop is let through.",
		quotedPhrases(phrases), memoryDir)
}

func resolveCheckTurnTarget(cfgPath, project string) (checkTurnTarget, error) {
	if cfgPath != "" {
		return checkTurnTargetFromConfig(cfgPath)
	}
	return checkTurnTargetFromRegistry(project)
}

func checkTurnTargetFromConfig(cfgPath string) (checkTurnTarget, error) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return checkTurnTarget{}, errors.New("the loop configuration cannot be loaded")
	}
	ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil || ref == nil {
		return checkTurnTarget{}, errors.New("the loop names no memory directory; run looptender memory-dir set")
	}
	target := checkTurnTarget{memoryDir: ref.Path, paths: []string{ref.Path}}
	loaders := []func(string) (*control.DecisionsRecord, error){
		control.LoadSharedRulesRecord,
		control.LoadDecisionsRecord,
		control.LoadFeedbackRecords,
	}
	for _, load := range loaders {
		if rec, err := load(cfg.Loop.StateDir); err == nil && rec != nil && rec.Path != "" && !pathWithin(ref.Path, rec.Path) {
			target.paths = append(target.paths, rec.Path)
		}
	}
	return target, nil
}

func checkTurnTargetFromRegistry(project string) (checkTurnTarget, error) {
	if strings.TrimSpace(project) == "" {
		cwd, err := os.Getwd()
		if err != nil {
			return checkTurnTarget{}, errors.New("cannot determine the working directory")
		}
		project = cwd
	}
	base, err := cortexProjectsRoot()
	if err != nil {
		return checkTurnTarget{}, err
	}
	reg, err := loadCortexRegistry(base)
	if err != nil {
		return checkTurnTarget{}, err
	}
	for _, candidate := range checkTurnProjectCandidates(project) {
		canon, ok := canonicalizeRepoForCortexMatch(candidate)
		if !ok {
			continue
		}
		if ent, found := reg.Projects[canon]; found {
			dir := filepath.Join(base, ent.Slug, "memory")
			return checkTurnTarget{memoryDir: dir, paths: []string{dir}}, nil
		}
	}
	return checkTurnTarget{}, errors.New("the project is not registered with Cortex; run looptender cortex init, or pass -c")
}

func checkTurnProjectCandidates(project string) []string {
	abs, err := filepath.Abs(project)
	if err != nil {
		return nil
	}
	var out []string
	for dir := abs; ; dir = filepath.Dir(dir) {
		out = append(out, dir)
		if main := worktreeMainCheckout(dir); main != "" {
			out = append(out, main)
		}
		if filepath.Dir(dir) == dir {
			return out
		}
	}
}

func worktreeMainCheckout(dir string) string {
	info, err := os.Lstat(filepath.Join(dir, ".git"))
	if err != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return ""
	}
	b, err := os.ReadFile(filepath.Join(dir, ".git"))
	if err != nil {
		return ""
	}
	gitdir, ok := strings.CutPrefix(string(bytes.TrimSpace(b)), "gitdir: ")
	if !ok {
		return ""
	}
	if !filepath.IsAbs(gitdir) {
		gitdir = filepath.Join(dir, gitdir)
	}
	worktrees := filepath.Dir(filepath.Clean(gitdir))
	if filepath.Base(worktrees) != "worktrees" {
		return ""
	}
	common := filepath.Dir(worktrees)
	if filepath.Base(common) != ".git" {
		return ""
	}
	return filepath.Dir(common)
}

func cortexHookCommand(e env, args []string) int {
	if len(args) >= 1 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(e.stdout, cortexHookUsage)
		return exitOK
	}
	if len(args) < 2 || args[0] != "print" || args[1] != "claude-code" {
		e.errf("%s", cortexHookUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("cortex hook print", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", "loop configuration naming the memory directory")
	if err := fl.Parse(args[2:]); err != nil || fl.NArg() != 0 {
		e.errf("%s", cortexHookUsage)
		return exitUsage
	}
	command := "looptender cortex check-turn --hook " + checkTurnHookClaudeStop
	if *cfgPath != "" {
		abs, err := filepath.Abs(*cfgPath)
		if err != nil {
			e.errf("cortex hook print: the configuration path cannot be resolved")
			return exitUsage
		}
		command += " -c " + shellQuote(abs)
	}
	snippet := map[string]any{
		"hooks": map[string]any{
			"Stop": []any{
				map[string]any{
					"hooks": []any{
						map[string]any{"type": "command", "command": command, "timeout": 10},
					},
				},
			},
		},
	}
	b, _ := json.MarshalIndent(snippet, "", "  ")
	fmt.Fprintln(e.stdout, string(b))
	return exitOK
}
