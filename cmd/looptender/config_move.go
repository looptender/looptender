package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/lock"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/snapshot"
)

const configUsage = "usage: looptender config move -c looptender.yaml --to DIR [--json]"

type configMoveOut struct {
	SchemaVersion    int      `json:"schemaVersion"`
	Outcome          string   `json:"outcome"`
	Config           string   `json:"config"`
	Previous         string   `json:"previous"`
	Copied           []string `json:"copied"`
	RegistryUpdated  bool     `json:"registryUpdated"`
	RegistryProblem  string   `json:"registryProblem,omitempty"`
	NamesPrevious    []string `json:"namesPrevious,omitempty"`
	Changed          bool     `json:"changedSinceRecorded,omitempty"`
	Warning          string   `json:"warning,omitempty"`
	ServiceInstalled bool     `json:"serviceInstalled"`
}

type configCopy struct {
	from, to string
	data     []byte
}

func configCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "move" {
		e.errf(configUsage)
		return exitUsage
	}
	fs := flag.NewFlagSet("config move", flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	path := fs.String("c", "", configFlagHelp("path to the config file"))
	to := fs.String("to", "", "folder for the copies; created when missing")
	directory := fs.String("directory", "", "private registry directory (default: the registry in the user configuration directory)")
	asJSON := fs.Bool("json", false, "print the result as one JSON object")
	if err := fs.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return exitOK
		}
		return exitUsage
	}
	if fs.NArg() != 0 || *to == "" {
		e.errf(configUsage)
		return exitUsage
	}
	if !configDefault(e, "config move", fs, path) {
		return exitUsage
	}
	cfg, err := config.Load(*path)
	if err != nil {
		e.errf("config move: %v", err)
		return exitUsage
	}
	out, err := moveConfig(cfg, *to, *directory)
	if err != nil {
		e.errf("config move refused, nothing changed: %v", err)
		return exitFailed
	}
	if *asJSON {
		_ = json.NewEncoder(e.stdout).Encode(out)
		return exitOK
	}
	fmt.Fprintf(e.stdout, "copied to %s:\n", filepath.Dir(out.Config))
	for _, name := range out.Copied {
		fmt.Fprintf(e.stdout, "  %s\n", name)
	}
	if out.Changed {
		fmt.Fprintln(e.stdout, "The old file changed after looptender recorded it, or that record cannot be read. The copy holds the file as it is now.")
	}
	fmt.Fprintf(e.stdout, "Read %s before you use it: an agent may have edited the old file. Look at every program and command (cli, command, *_command), extra_args, env, and the sandbox and permission settings, there and in a copied fallbacks file.\n", out.Config)
	if out.Warning != "" {
		fmt.Fprintf(e.stdout, "Warning: %s. Another folder is safer.\n", out.Warning)
	}
	if out.RegistryUpdated {
		fmt.Fprintln(e.stdout, "The loop registry now names the new file.")
	}
	if out.RegistryProblem != "" {
		prefix := initCommandPrefix()
		fmt.Fprintf(e.stdout, "The loop registry was not changed (%s). If it lists this loop, it still names the old file. Once the registry can be read, find the loop's ID with: %s registry list --private. Then run: %s registry remove --id ID, and: %s registry add -c %s\n", out.RegistryProblem, prefix, prefix, prefix, commandQuote(out.Config))
	}
	for _, name := range out.NamesPrevious {
		fmt.Fprintf(e.stdout, "Change this by hand: %s names %s in text that is not rewritten. Where it means this loop's configuration, write %s.\n", name, filepath.Base(out.Previous), commandQuote(out.Config))
	}
	fmt.Fprintf(e.stdout, "Use this from now on: -c %s\n", commandQuote(out.Config))
	fmt.Fprintf(e.stdout, "The old files were kept. A running daemon, scheduler entry or script uses %s until you change or restart it.\n", out.Previous)
	if out.ServiceInstalled {
		prefix, state := initCommandPrefix(), cfg.Loop.StateDir
		fmt.Fprintf(e.stdout, "This loop's service still names the old file. To replace it, run: %s service remove --state-dir %s && %s service install -c %s\n", prefix, commandQuote(state), prefix, commandQuote(out.Config))
	}
	return exitOK
}

func moveConfig(cfg *config.Config, to, registryDir string) (configMoveOut, error) {
	out := configMoveOut{SchemaVersion: 1, Outcome: "moved", Previous: cfg.Path()}
	dir, err := canonicalFuturePath(to)
	if err != nil {
		return out, fmt.Errorf("--to cannot be resolved: %w", err)
	}
	writable, _ := sandboxedFolders(cfg)
	record, changed := configChanged(cfg)
	record.addFolders(&writable)
	writable.commons = nil
	out.Changed = changed
	if err := record.linkedElsewhere(cfg.Path()); err != nil {
		return out, err
	}
	if p := writable.problem("the new folder", dir); p != "" {
		return out, errors.New(p + ", so nothing would change; choose a folder the agent does not write")
	}
	if p := agentWritableFolders(cfg).problem("the new folder", dir); p != "" {
		out.Warning = p + "; an agent that may write there can change the configuration"
	}
	copies, named, err := planConfigCopies(cfg, dir, writable)
	if err != nil {
		return out, err
	}
	if err := cfg.CheckSources(); err != nil {
		return out, err
	}
	out.NamesPrevious = named
	_, statErr := os.Lstat(dir)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return out, err
	}
	var written []string
	undo := func() {
		for _, p := range written {
			_ = os.Remove(p)
		}
		if errors.Is(statErr, os.ErrNotExist) {
			_ = os.Remove(dir)
		}
	}
	for _, c := range copies {
		if err := createPrivate(c.to, c.data, &written); err != nil {
			undo()
			return out, err
		}
		out.Copied = append(out.Copied, filepath.Base(c.to))
	}
	out.Config = copies[0].to
	if err := sameLoopMoved(cfg, out.Config, copies); err != nil {
		undo()
		return out, err
	}
	if err := record.noteMove(cfg.Path(), out.Config); err != nil {
		undo()
		return out, err
	}
	if err := carrySavedHold(context.Background(), cfg.Path(), out.Config); err != nil {
		undo()
		_ = record.noteMove(cfg.Path(), "")
		return out, err
	}
	rebased, err := rebaseMovedConfig(registryDir, cfg.Path(), out.Config)
	if errors.Is(err, lock.ErrHeld) {
		undo()
		_ = record.noteMove(cfg.Path(), "")
		return out, errors.New("the loop registry is in use; try again in a moment")
	}
	if err != nil {
		out.RegistryProblem = err.Error()
	}
	out.RegistryUpdated = rebased > 0
	if state, err := canonicalFuturePath(cfg.Loop.StateDir); err == nil {
		_, out.ServiceInstalled, _ = readServicePlan(doctorServiceHostFn(), state)
	}
	return out, nil
}

func rebaseMovedConfig(registryDir, from, to string) (int, error) {
	registryDir, err := registryDirectory(registryDir)
	if err != nil {
		return 0, err
	}
	old, _ := snapshot.Stat(from)
	return registry.Rebase(registryDir, func(p string) string {
		info, err := snapshot.Stat(p)
		if p == from || err == nil && old != nil && os.SameFile(info, old) {
			return to
		}
		return p
	}, false)
}

func createPrivate(path string, data []byte, written *[]string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	*written = append(*written, path)
	_, err = f.Write(data)
	return errors.Join(err, f.Sync(), f.Close())
}

func planConfigCopies(cfg *config.Config, dir string, writable serviceFolders) ([]configCopy, []string, error) {
	path := cfg.Path()
	base := filepath.Dir(path)
	copies := []configCopy{{from: path, to: filepath.Join(dir, filepath.Base(path))}}
	replace := map[string]string{}
	beside := func(what, file string) bool {
		return file != "" && (filepath.Dir(file) == base || writable.problem(what, file) != "")
	}
	add := func(key, file string, data []byte) string {
		replace[key] = filepath.Base(file)
		c := configCopy{from: file, to: filepath.Join(dir, filepath.Base(file)), data: data}
		copies = append(copies, c)
		return c.to
	}
	fallbacks := cfg.Loop.Fallbacks
	if beside("the fallbacks file", fallbacks) {
		add("fallbacks", fallbacks, nil)
	}
	var named []string
	if file := cfg.Loop.PromptFile; file != "" {
		with := beside("the prompt file", file)
		moved, err := movePrompt(file, copies[0].to)
		if err != nil && with {
			return nil, nil, err
		}
		at := file
		if with || moved.generated {
			at = add("prompt_file", file, moved.text)
			if moved.record != nil {
				record := prompt.PolicyRecordPath(file)
				copies = append(copies, configCopy{from: record, to: prompt.PolicyRecordPath(at), data: moved.record})
			}
		}
		if strings.Contains(moved.byHand, filepath.Base(path)) {
			named = append(named, at)
		}
	}
	seen := map[string]bool{}
	for i := range copies {
		c := &copies[i]
		if _, err := os.Lstat(c.to); !errors.Is(err, os.ErrNotExist) || seen[c.to] {
			return nil, nil, fmt.Errorf("%s is already there; choose another folder with --to", c.to)
		}
		seen[c.to] = true
		if c.data != nil {
			continue
		}
		raw, err := snapshot.ReadRegular(c.from, config.MaxFileBytes)
		if err == nil {
			switch c.from {
			case path:
				raw, err = config.AbsolutePaths(config.SourceConfig, raw, base, base, replace)
			case fallbacks:
				raw, err = config.AbsolutePaths(config.SourceFallbacks, raw, filepath.Dir(fallbacks), base, nil)
			}
		}
		if err != nil {
			return nil, nil, err
		}
		c.data = raw
		if strings.Contains(string(raw), path) {
			named = append(named, c.to)
		}
	}
	return copies, named, nil
}

type movedPrompt struct {
	text, record []byte
	byHand       string
	generated    bool
}

func movePrompt(file, newConfig string) (movedPrompt, error) {
	raw, err := config.ReadPromptFile(file)
	if err != nil {
		return movedPrompt{}, fmt.Errorf("the prompt file cannot be used (%s)", config.PromptFileProblem(err))
	}
	m := movedPrompt{text: raw, byHand: string(raw)}
	if b, err := snapshot.ReadRegular(prompt.PolicyRecordPath(file), config.MaxFileBytes); err == nil {
		m.record = b
	} else if !errors.Is(err, os.ErrNotExist) {
		return movedPrompt{}, err
	}
	record, _ := prompt.LoadPolicyRecord(file)
	text, newRecord, task, err := prompt.RelocatePolicy(raw, record, commandQuote(newConfig))
	if err != nil {
		return movedPrompt{}, fmt.Errorf("the prompt with the new path cannot be used (%s)", config.PromptFileProblem(err))
	}
	if text != nil {
		m.text, m.byHand, m.generated = text, task, true
		if newRecord != nil {
			m.record = newRecord
		}
	}
	return m, nil
}

func sameLoopMoved(before *config.Config, path string, copies []configCopy) error {
	after, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("the copy does not load: %w", err)
	}
	was, fallbacks := before.WithAbsoluteArguments()
	for _, c := range copies[1:] {
		for _, p := range []*string{&was.Fallbacks, &was.PromptFile} {
			if *p == c.from {
				*p = c.to
			}
		}
	}
	for _, pair := range [][2]any{{was, after.Loop}, {fallbacks, after.FallbackSet}} {
		a, err1 := yaml.Marshal(pair[0])
		b, err2 := yaml.Marshal(pair[1])
		if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
			return errors.New("the copy would not read the same as the original; make its relative paths absolute by hand, then run this again")
		}
	}
	return nil
}
