package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/looptender/looptender/internal/snapshot"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/textfile"
)

// promptPolicyCommand shows where a loop's standing wake policy comes from,
// and, only when a person runs apply, rewrites its prompt file so that it
// follows the built-in policy. Sends never write the file.
func promptPolicyCommand(e env, args []string) int {
	const usage = "usage: prompt-policy show|apply -c CONFIG [--refresh-prefix [--yes]] [--json]"
	if len(args) > 0 && (args[0] == "-h" || args[0] == "--help" || args[0] == "help") {
		fmt.Fprintln(e.stdout, usage)
		return exitOK
	}
	if len(args) == 0 || (args[0] != "show" && args[0] != "apply") {
		e.errf(usage)
		return exitUsage
	}
	sub := args[0]
	fs := flag.NewFlagSet("prompt-policy "+sub, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", "config path")
	asJSON := fs.Bool("json", false, "print JSON")
	refresh := fs.Bool("refresh-prefix", false, "apply: also rewrite the command prefix of the prompt's commands to this program's path; previews unless --yes is given")
	yes := fs.Bool("yes", false, "apply --refresh-prefix: write the rewrite instead of previewing it")
	if err := fs.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		return exitOK
	} else if err != nil || fs.NArg() != 0 || *path == "" {
		e.errf(usage)
		return exitUsage
	}
	if sub == "show" && (*refresh || *yes) || *yes && !*refresh {
		e.errf(usage)
		return exitUsage
	}
	abs, err := filepath.Abs(*path)
	if err != nil {
		e.errf("prompt-policy: cannot resolve config path")
		return exitUsage
	}
	cfg, err := config.Load(abs)
	if err != nil {
		e.errf("config: %v", err)
		return exitUsage
	}
	if sub == "show" {
		s := describeWakePolicy(cfg.Loop, abs)
		if s == nil {
			e.errf("prompt-policy: the prompt cannot be read")
			return exitFailed
		}
		code := exitOK
		if s.Source == prompt.PolicyUnavailable || s.RecordState == "unavailable" {
			code = exitFailed
		}
		if *asJSON {
			if writeJSON(e, s) != exitOK {
				return exitFailed
			}
		} else {
			printWakePolicy(e.stdout, s)
		}
		return code
	}
	r, err := applyPromptPolicy(cfg, abs, time.Now(), promptApplyOptions{RefreshPrefix: *refresh, Write: !*refresh || *yes})
	if err != nil {
		e.errf("prompt-policy apply: %v", err)
		return exitFailed
	}
	if *asJSON {
		return writeJSON(e, r)
	}
	fmt.Fprintln(e.stdout, r.Message)
	return exitOK
}

// promptApplyOptions: RefreshPrefix also rewrites the prompt's command prefix
// to this program's path; Write false only previews what would change.
type promptApplyOptions struct {
	RefreshPrefix bool
	Write         bool
}

type promptPolicyApplied struct {
	// Preview is set when nothing was written because only a preview was asked
	// for; Changed then says whether a write would change the file.
	Preview bool `json:"preview,omitempty"`
	// PreviousPrefix and TaskOccurrences are set by --refresh-prefix: the
	// prefix the file had, and how many times it also appears in the task
	// text, which is never rewritten.
	PreviousPrefix  string `json:"previousPrefix,omitempty"`
	TaskOccurrences int    `json:"taskOccurrences,omitempty"`
	Changed         bool   `json:"changed"`
	Backup          string `json:"backup,omitempty"`
	Version         int    `json:"version"`
	// Prefix is the command prefix written into the file's commands.
	Prefix  string `json:"prefix"`
	Message string `json:"message"`
}

func writeJSON(e env, v any) int {
	enc := json.NewEncoder(e.stdout)
	enc.SetIndent("", "  ")
	if err := enc.Encode(v); err != nil {
		return exitFailed
	}
	return exitOK
}

type promptPolicyFiles struct {
	backup  func(string, []byte, os.FileMode, bool) error
	replace func(string, []byte, os.FileMode) error
	record  func(string, []byte) error
}

// applyPromptPolicy makes the loop follow policy updates, on a person's
// command: it rewrites the prompt file to the current wording followed by
// its task, and records the result beside it (prompt.RecordPolicy).
// The calling thread must own the loop, and no check may be running: the
// tick lock is held while the file and the record are written. A file that
// reads as a wording setup wrote keeps its command prefix and configuration
// path; any other file keeps the text after its first line reading exactly
// "Task:" and gets this command's own path, which is reported. The
// previous file is kept beside it.
func applyPromptPolicy(cfg *config.Config, cfgPath string, now time.Time, opts promptApplyOptions) (promptPolicyApplied, error) {
	return applyPromptPolicyFiles(cfg, cfgPath, now, opts, promptPolicyFiles{snapshot.WriteFileAtomic, replacePromptFile, prompt.RecordPolicy})
}

func applyPromptPolicyFiles(cfg *config.Config, cfgPath string, now time.Time, opts promptApplyOptions, files promptPolicyFiles) (promptPolicyApplied, error) {
	l := cfg.Loop
	r := promptPolicyApplied{Version: prompt.CurrentPolicyVersion()}
	if l.PromptFile == "" {
		return r, errors.New("the prompt is set in the configuration (loop.prompt), not in a prompt file; move it to a file named by loop.prompt_file first")
	}
	if opts.Write {
		if err := checkOwnership(l.StateDir, nil); err != nil {
			return r, fmt.Errorf("%v; nothing written", err)
		}
		if err := checkTransferSources(cfg, false); err != nil {
			return r, fmt.Errorf("%v; nothing written", err)
		}
		tick, err := lock.Acquire(l.StateDir)
		if errors.Is(err, lock.ErrHeld) {
			return r, errors.New("a check is running; nothing written. Try again in a moment")
		}
		if err != nil {
			return r, fmt.Errorf("lock: %v; nothing written", err)
		}
		defer tick.Release()
	}
	raw, info, err := textfile.ReadRegularNoFollow(l.PromptFile, config.PromptFileMaxBytes)
	if err != nil {
		return r, fmt.Errorf("prompt file unavailable (%s); prompt and record unchanged", config.PromptFileProblem(err))
	}
	if err = config.ValidatePromptFileBytes(raw); err != nil {
		return r, fmt.Errorf("prompt file refused (%s); prompt and record unchanged", config.PromptFileProblem(err))
	}

	var text string
	if m, ok := prompt.MatchPolicy(string(raw)); ok {
		r.Prefix = m.Prefix
		if opts.RefreshPrefix {
			// Only the policy part's commands are rewritten. The same prefix
			// in the task text is the person's and is only counted.
			r.PreviousPrefix, r.Prefix = m.Prefix, promptRefreshPrefix()
			r.TaskOccurrences = strings.Count(m.Task, m.Prefix)
		}
		text = prompt.PolicyHead(r.Prefix, m.ConfigPath) + m.Task + "\n"
	} else {
		task, ok := taskAfterLine(string(raw))
		if !ok {
			return r, errors.New("the prompt file has no line reading exactly `Task:` with the task after it; put the task after such a line and run this again. Nothing was written")
		}
		r.Prefix = initCommandPrefix()
		text = prompt.GeneratedPrompt(r.Prefix, commandQuote(cfgPath), task)
	}
	if err := prompt.ValidatePolicyOutput([]byte(text)); err != nil {
		return r, fmt.Errorf("prospective prompt refused (%s); prompt, record and backups unchanged", config.PromptFileProblem(err))
	}
	if !opts.Write {
		r.Preview, r.Changed = true, text != string(raw)
		switch {
		case !r.Changed:
			r.Message = "Preview: the prompt file's commands already run this program; nothing would change."
		default:
			r.Message = fmt.Sprintf("Preview: the commands in the prompt's policy part would run %s instead of %s.", r.Prefix, r.PreviousPrefix)
			if r.TaskOccurrences > 0 {
				r.Message += fmt.Sprintf(" The old path also appears %d time(s) in the task text, which is not rewritten.", r.TaskOccurrences)
			}
			r.Message += " Nothing was written; add --yes to write it (the previous file is kept beside it)."
		}
		return r, nil
	}
	if text != string(raw) {
		backup := l.PromptFile + ".before-policy-" + now.UTC().Format("20060102T150405Z")
		if err := files.backup(backup, raw, info.Mode().Perm(), true); err != nil {
			return r, errors.New("the previous prompt file could not be kept; prompt and record were not changed by this operation")
		}
		if err := files.replace(l.PromptFile, []byte(text), info.Mode().Perm()); err != nil {
			return r, fmt.Errorf("prompt replacement was not confirmed (%v); the previous copy is %s", err, backup)
		}
		r.Changed, r.Backup = true, backup
	}
	if err := files.record(l.PromptFile, []byte(text)); err != nil {
		if r.Changed {
			return r, fmt.Errorf("the prompt file was rewritten but the record could not be saved (%v), following updates was not confirmed by this save. Inspect the files before retrying. The previous copy is %s", err, r.Backup)
		}
		return r, fmt.Errorf("the record could not be saved (%v); the prompt file was unchanged", err)
	}
	if r.Changed {
		r.Message = fmt.Sprintf("The prompt file now follows policy updates (version %d) with its task kept; its commands run %s. The previous file is %s.", r.Version, r.Prefix, r.Backup)
	} else {
		r.Message = fmt.Sprintf("The prompt file already held the current wording (version %d); it now follows policy updates. The file was not changed.", r.Version)
	}
	return r, nil
}

// taskAfterLine returns the trimmed text after the first line that is exactly
// "Task:".
func taskAfterLine(text string) (string, bool) {
	text = strings.ReplaceAll(text, "\r\n", "\n")
	var i int
	switch {
	case strings.HasPrefix(text, "Task:\n"):
		i = len("Task:\n")
	default:
		j := strings.Index(text, "\nTask:\n")
		if j < 0 {
			return "", false
		}
		i = j + len("\nTask:\n")
	}
	task := strings.TrimSpace(text[i:])
	return task, task != ""
}

func replacePromptFile(path string, data []byte, mode os.FileMode) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".prompt-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Chmod(mode); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}
