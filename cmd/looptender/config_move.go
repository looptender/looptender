package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"gopkg.in/yaml.v3"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/prompt"
	"github.com/looptender/looptender/internal/registry"
)

const configUsage = "usage: looptender config move -c looptender.yaml --to DIR [--json]"

type configMoveOut struct {
	SchemaVersion    int      `json:"schemaVersion"`
	Outcome          string   `json:"outcome"`
	Config           string   `json:"config"`
	Previous         string   `json:"previous"`
	Copied           []string `json:"copied"`
	RegistryUpdated  bool     `json:"registryUpdated"`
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
	if out.RegistryUpdated {
		fmt.Fprintln(e.stdout, "The loop registry now names the new file.")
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
	if p := writable.problem("the new folder", dir); p != "" {
		return out, errors.New(p + ", so nothing would change; choose a folder the agent does not write")
	}
	copies, err := planConfigCopies(cfg, dir, writable)
	if err != nil {
		return out, err
	}
	if err := cfg.CheckSources(); err != nil {
		return out, err
	}
	registryDir, err = registryDirectory(registryDir)
	if err != nil {
		return out, err
	}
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
	old, _ := os.Stat(cfg.Path())
	changed, err := registry.Rebase(registryDir, func(p string) string {
		info, err := os.Stat(p)
		if p == cfg.Path() || err == nil && old != nil && os.SameFile(info, old) {
			return out.Config
		}
		return p
	}, false)
	if err != nil {
		undo()
		return out, fmt.Errorf("the loop registry could not be updated: %w", err)
	}
	out.RegistryUpdated = changed > 0
	if state, err := canonicalFuturePath(cfg.Loop.StateDir); err == nil {
		_, out.ServiceInstalled, _ = readServicePlan(doctorServiceHostFn(), state)
	}
	return out, nil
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

func planConfigCopies(cfg *config.Config, dir string, writable serviceFolders) ([]configCopy, error) {
	path := cfg.Path()
	base := filepath.Dir(path)
	copies := []configCopy{{from: path, to: filepath.Join(dir, filepath.Base(path))}}
	replace := map[string]string{}
	add := func(key, what, file string) bool {
		if file == "" || filepath.Dir(file) != base && writable.problem(what, file) == "" {
			return false
		}
		replace[key] = filepath.Base(file)
		copies = append(copies, configCopy{from: file, to: filepath.Join(dir, filepath.Base(file))})
		return true
	}
	fallbacks := cfg.Loop.Fallbacks
	add("fallbacks", "the fallbacks file", fallbacks)
	if file := cfg.Loop.PromptFile; add("prompt_file", "the prompt file", file) {
		record := prompt.PolicyRecordPath(file)
		if _, err := os.Lstat(record); err == nil {
			copies = append(copies, configCopy{from: record, to: filepath.Join(dir, filepath.Base(record))})
		}
	}
	seen := map[string]bool{}
	for i := range copies {
		c := &copies[i]
		if _, err := os.Lstat(c.to); !errors.Is(err, os.ErrNotExist) || seen[c.to] {
			return nil, fmt.Errorf("%s is already there; choose another folder with --to", c.to)
		}
		seen[c.to] = true
		raw, err := os.ReadFile(c.from)
		if err == nil {
			switch c.from {
			case path:
				raw, err = config.AbsolutePaths(config.SourceConfig, raw, base, replace)
			case fallbacks:
				raw, err = config.AbsolutePaths(config.SourceFallbacks, raw, filepath.Dir(fallbacks), nil)
			}
		}
		if err != nil {
			return nil, err
		}
		c.data = raw
	}
	return copies, nil
}

func sameLoopMoved(before *config.Config, path string, copies []configCopy) error {
	after, err := config.Load(path)
	if err != nil {
		return fmt.Errorf("the copy does not load: %w", err)
	}
	was := before.Loop
	for _, c := range copies[1:] {
		for _, p := range []*string{&was.Fallbacks, &was.PromptFile} {
			if *p == c.from {
				*p = c.to
			}
		}
	}
	for _, pair := range [][2]any{{was, after.Loop}, {before.FallbackSet, after.FallbackSet}} {
		a, err1 := yaml.Marshal(pair[0])
		b, err2 := yaml.Marshal(pair[1])
		if err1 != nil || err2 != nil || !bytes.Equal(a, b) {
			return errors.New("the copy would not read the same as the original; make its relative paths absolute by hand, then run this again")
		}
	}
	return nil
}
