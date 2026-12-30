package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	agentFolderKeys = []string{"cursor.workdir", "antigravity.workdir", "antigravity.add_dir.*", "acp.workdir", "sessionpipe.events_file", "claude.workdir", "codex.workdir", "custom.workdir"}
	agentExecKeys   = []string{"cursor.cli", "antigravity.cli", "acp.command.0", "sessionpipe.cli", "bb.cli", "process.status_command.0", "process.resume_command.0", "process.stop_command.0", "claude.cli", "codex.cli",
		"custom.definition.start.0", "custom.definition.resume.0", "custom.definition.probe.argv.0", "custom.definition.limits.argv.0"}
	probeExecKeys     = []string{"probe.cli", "probe.command.0"}
	loopPathKeys      = []string{"state_dir", "prompt_file", "handoff_file", "fallbacks", "report.secret_file", "progress.repositories.*", "probe.workdir", "memory.work_file", "memory.previous_file"}
	inheritedArgvKeys = []string{"process.status_command", "process.resume_command", "process.stop_command"}
	loopArgvKeys      = []string{"network.command", "yield.busy_command"}
	loopExecKeys      = []string{"network.command.0", "yield.busy_command.0"}
)

func AbsolutePaths(kind SourceKind, raw []byte, base, argBase string, replace map[string]string) ([]byte, error) {
	var prefix string
	var paths, execs, argvs []string
	switch kind {
	case SourceConfig:
		prefix = "loop."
		paths = append(append(paths, loopPathKeys...), agentFolderKeys...)
		execs = append(append(append(execs, loopExecKeys...), probeExecKeys...), agentExecKeys...)
		argvs = append(append(argvs, loopArgvKeys...), inheritedArgvKeys...)
	case SourceFallbacks:
		prefix = "candidates.*."
		paths = append(append(paths, "probe.workdir"), agentFolderKeys...)
		execs = append(append(execs, probeExecKeys...), agentExecKeys...)
		argvs = inheritedArgvKeys
	default:
		return nil, errors.New("this file has no paths to rewrite")
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		return nil, err
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, errors.New("the file is not one YAML document")
	}
	set := func(keys []string, rewrite func(base, p string) string) {
		for _, key := range keys {
			for _, n := range nodesAt(doc.Content[0], strings.Split(prefix+key, ".")) {
				if n.Kind == yaml.ScalarNode && n.Value != "" && n.Tag != "!!null" {
					n.SetString(rewrite(base, n.Value))
				}
			}
		}
	}
	args := func(key string, n *yaml.Node) error {
		if n.Kind != yaml.SequenceNode {
			return nil
		}
		for _, a := range n.Content[min(1, len(n.Content)):] {
			if a.Kind == yaml.AliasNode {
				a = a.Alias
			}
			next := absoluteArgument(argBase, a.Value)
			if next != a.Value {
				a.SetString(next)
			} else if named := namedInside(argBase, a.Value); named != "" {
				return fmt.Errorf("%s has an argument that names %q by a relative path inside a longer text; make that path absolute, then run this again", key, named)
			}
		}
		return nil
	}
	for _, key := range argvs {
		for _, n := range nodesAt(doc.Content[0], strings.Split(prefix+key, ".")) {
			if err := args(prefix+key, n); err != nil {
				return nil, err
			}
		}
	}
	for _, p := range nodesAt(doc.Content[0], strings.Split(prefix+"probe", ".")) {
		if dir := nodesAt(p, []string{"workdir"}); len(dir) > 0 && dir[0].Value != "" {
			continue
		}
		for _, n := range nodesAt(p, []string{"command"}) {
			if err := args(prefix+"probe.command", n); err != nil {
				return nil, err
			}
		}
	}
	set(paths, resolve)
	set(execs, resolveExec)
	for key, value := range replace {
		for _, n := range nodesAt(doc.Content[0], strings.Split(prefix+key, ".")) {
			n.SetString(value)
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

func absoluteArgument(base, arg string) string {
	if arg == "" || filepath.IsAbs(arg) || strings.HasPrefix(arg, "-") || strings.HasPrefix(arg, "~") {
		return arg
	}
	at := filepath.Join(base, arg)
	info, err := os.Stat(at)
	if err != nil || !info.Mode().IsRegular() && filepath.Base(arg) == arg && arg != "." && arg != ".." {
		return arg
	}
	return at
}

func namedInside(base, arg string) string {
	for _, word := range strings.FieldsFunc(arg, func(r rune) bool { return strings.ContainsRune(" \t\r\n=;&|<>'\"(),:", r) }) {
		if absoluteArgument(base, word) != word && word != "." && word != ".." && word != arg {
			return word
		}
	}
	return ""
}

func absoluteArgv(base string, argv []string) []string {
	out := slices.Clone(argv)
	for i := 1; i < len(out); i++ {
		out[i] = absoluteArgument(base, out[i])
	}
	return out
}

func absoluteAgentArgv(base string, p *Probe, process **Process) {
	if p.Workdir == "" {
		p.Command = absoluteArgv(base, p.Command)
	}
	if *process != nil {
		next := **process
		next.StatusCommand, next.ResumeCommand, next.StopCommand = absoluteArgv(base, next.StatusCommand), absoluteArgv(base, next.ResumeCommand), absoluteArgv(base, next.StopCommand)
		*process = &next
	}
}

func (c *Config) WithAbsoluteArguments() (Loop, *Fallbacks) {
	base, l, set := filepath.Dir(c.Path()), c.Loop, c.FallbackSet
	absoluteAgentArgv(base, &l.Probe, &l.Agent.Process)
	l.Network.Command = absoluteArgv(base, l.Network.Command)
	if l.Yield != nil {
		y := *l.Yield
		y.BusyCommand = absoluteArgv(base, y.BusyCommand)
		l.Yield = &y
	}
	if set != nil {
		next := *set
		next.Candidates = slices.Clone(set.Candidates)
		for i := range next.Candidates {
			absoluteAgentArgv(base, &next.Candidates[i].Probe, &next.Candidates[i].Agent.Process)
		}
		set = &next
	}
	return l, set
}

func nodesAt(n *yaml.Node, keys []string) []*yaml.Node {
	if n.Kind == yaml.AliasNode {
		n = n.Alias
	}
	if len(keys) == 0 {
		return []*yaml.Node{n}
	}
	var out []*yaml.Node
	switch n.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Value == keys[0] {
				out = append(out, nodesAt(n.Content[i+1], keys[1:])...)
			}
		}
	case yaml.SequenceNode:
		for i, c := range n.Content {
			if keys[0] == "*" || keys[0] == strconv.Itoa(i) {
				out = append(out, nodesAt(c, keys[1:])...)
			}
		}
	}
	return out
}
