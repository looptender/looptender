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

	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/turncheck"
)

const (
	exitUnrecordedCommitment = 3
	checkTurnMaxInputBytes   = 16 << 20
	checkTurnHookClaudeStop  = "claude-code-stop"
	cortexCheckTurnUsage     = "usage: looptender cortex check-turn (--text TEXT | --text-file FILE|-) --since RFC3339 [-c looptender.yaml | --project DIR | --slug NAME] [--json]\n       looptender cortex check-turn --hook claude-code-stop [-c looptender.yaml | --project DIR | --slug NAME]"
	cortexHookUsage          = "usage: looptender cortex hook print claude-code [-c looptender.yaml | --slug NAME]"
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

type checkTurnOptions struct {
	text, textFile, since, cfgPath, hook string
	where                                checkTurnWhere
	asJSON                               bool
}

type checkTurnWhere struct {
	cfgPath, project, slug string
	projectSet, slugSet    bool
}

func parseCheckTurnArgs(args []string) (checkTurnOptions, error) {
	var o checkTurnOptions
	fl := flag.NewFlagSet("cortex check-turn", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	fl.StringVar(&o.text, "text", "", "the assistant text of the turn")
	fl.StringVar(&o.textFile, "text-file", "", "file holding the assistant text of the turn, or - for standard input")
	fl.StringVar(&o.since, "since", "", "when the turn began, RFC 3339")
	fl.StringVar(&o.where.cfgPath, "c", "", "loop configuration naming the memory directory")
	fl.StringVar(&o.where.project, "project", "", "project directory registered with cortex init")
	fl.StringVar(&o.where.slug, "slug", "", "registered project slug")
	fl.BoolVar(&o.asJSON, "json", false, "print JSON")
	fl.StringVar(&o.hook, "hook", "", "run as a harness hook: claude-code-stop")
	if err := fl.Parse(args); err != nil {
		return o, err
	}
	fl.Visit(func(f *flag.Flag) {
		o.where.projectSet = o.where.projectSet || f.Name == "project"
		o.where.slugSet = o.where.slugSet || f.Name == "slug"
	})
	if fl.NArg() != 0 || (o.where.cfgPath != "" && (o.where.projectSet || o.where.slugSet)) {
		return o, errors.New("give at most one of -c and --project/--slug")
	}
	if o.hook != "" {
		if o.hook != checkTurnHookClaudeStop || o.text != "" || o.textFile != "" || o.since != "" || o.asJSON {
			return o, errors.New("hook mode takes only -c, --project or --slug")
		}
		return o, nil
	}
	if (o.text == "") == (o.textFile == "") || o.since == "" {
		return o, errors.New("give --text or --text-file, and --since")
	}
	return o, nil
}

func checkTurnHookRequested(args []string) bool {
	for _, a := range args {
		if a == "--hook" || a == "-hook" || strings.HasPrefix(a, "--hook=") || strings.HasPrefix(a, "-hook=") {
			return true
		}
	}
	return false
}

func cortexCheckTurnCommand(e env, args []string) int {
	if checkTurnHookRequested(args) {
		return checkTurnHookFailOpen(e, args)
	}
	o, err := parseCheckTurnArgs(args)
	if errors.Is(err, flag.ErrHelp) {
		fmt.Fprintln(e.stdout, cortexCheckTurnUsage)
		return exitOK
	}
	if err != nil {
		e.errf("cortex check-turn: %v\n%s", err, cortexCheckTurnUsage)
		return exitUsage
	}
	start, err := time.Parse(time.RFC3339Nano, o.since)
	if err != nil {
		e.errf("cortex check-turn: --since must be an RFC 3339 time")
		return exitUsage
	}
	body := o.text
	if o.textFile != "" {
		if body, err = readCheckTurnText(o.textFile); err != nil {
			e.errf("cortex check-turn: %v", err)
			return exitFailed
		}
	}
	target, err := resolveCheckTurnTarget(o.where, "")
	if err != nil {
		e.errf("cortex check-turn: %v", err)
		return exitFailed
	}
	result, err := turncheck.Check(body, start, target.paths)
	if err != nil {
		e.errf("cortex check-turn: %v", err)
		return exitFailed
	}
	writeCheckTurnResult(e, result, target, o.asJSON)
	if result.Status == turncheck.StatusUnrecorded {
		return exitUnrecordedCommitment
	}
	return exitOK
}

func checkTurnHookFailOpen(e env, args []string) (code int) {
	defer func() {
		if recover() != nil {
			code = exitOK
		}
	}()
	o, err := parseCheckTurnArgs(args)
	if err != nil {
		return exitOK
	}
	claudeStopHook(e, o.where)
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

func claudeStopHook(e env, where checkTurnWhere) {
	raw, ok := readClaudeCodeHookPayload(checkTurnStdin)
	if !ok {
		return
	}
	var p claudeStopPayload
	if json.Unmarshal(raw, &p) != nil || p.StopHookActive || p.TranscriptPath == "" {
		return
	}
	turn, err := turncheck.ClaudeCodeTurn(p.TranscriptPath, turncheck.DefaultMaxScanBytes)
	if err != nil {
		return
	}
	text := turn.Text
	if last := strings.TrimSpace(p.LastAssistantMessage); last != "" && !strings.Contains(text, last) {
		text += "\n\n" + last
	}
	if len(turncheck.Commitments(text)) == 0 {
		return
	}
	target, err := resolveCheckTurnTarget(where, p.Cwd)
	if err != nil {
		return
	}
	result, err := turncheck.Check(text, turn.Start, target.paths)
	if err != nil || result.Status != turncheck.StatusUnrecorded {
		return
	}
	b, err := json.Marshal(struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}{"block", checkTurnBlockReason(result.Phrases, target.memoryDir)})
	if err != nil {
		return
	}
	fmt.Fprintln(e.stdout, string(b))
}

func checkTurnBlockReason(phrases []string, memoryDir string) string {
	return fmt.Sprintf("Looptender Cortex check: this turn reads as a standing commitment (matched %s), and nothing in %s has changed since the turn began. "+
		"If it is a standing commitment, record it there (a note and its line in MEMORY.md) before you stop. "+
		"If it is not (a one-off promise, a quotation, or text about this check), say so in one line; the next stop is let through.",
		quotedPhrases(phrases), memoryDir)
}

func resolveCheckTurnTarget(where checkTurnWhere, cwd string) (checkTurnTarget, error) {
	switch {
	case where.cfgPath != "":
		return checkTurnTargetFromConfig(where.cfgPath)
	case where.projectSet || where.slugSet:
		proj, err := resolveRegisteredCortexProject(where.project, where.projectSet, where.slug, where.slugSet)
		if err != nil {
			return checkTurnTarget{}, err
		}
		return checkTurnTarget{memoryDir: proj.MemoryDir, paths: []string{proj.MemoryDir}}, nil
	}
	return checkTurnTargetFromRegistry(cwd)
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
	slug := fl.String("slug", "", "registered project slug")
	if err := fl.Parse(args[2:]); err != nil || fl.NArg() != 0 || (*cfgPath != "" && *slug != "") {
		e.errf("%s", cortexHookUsage)
		return exitUsage
	}
	command := "looptender cortex check-turn --hook " + checkTurnHookClaudeStop
	switch {
	case *cfgPath != "":
		abs, err := filepath.Abs(*cfgPath)
		if err != nil {
			e.errf("cortex hook print: the configuration path cannot be resolved")
			return exitUsage
		}
		command += " -c " + shellQuote(abs)
	case *slug != "":
		if !control.ValidCortexSlug(*slug) {
			e.errf("cortex hook print: --slug must match [a-z0-9][a-z0-9-]{0,47}")
			return exitUsage
		}
		command += " --slug " + *slug
	}
	command += " 2>/dev/null || true"
	return writeClaudeCodeHookSettings(e, claudeCodeHookSettings("Stop", "", command))
}
