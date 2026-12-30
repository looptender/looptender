package config

import (
	"bytes"
	"errors"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

var (
	agentFolderKeys = []string{"cursor.workdir", "antigravity.workdir", "antigravity.add_dir.*", "acp.workdir", "sessionpipe.events_file", "claude.workdir", "codex.workdir", "custom.workdir"}
	agentExecKeys   = []string{"cursor.cli", "antigravity.cli", "acp.command.0", "sessionpipe.cli", "bb.cli", "process.status_command.0", "process.resume_command.0", "process.stop_command.0", "claude.cli", "codex.cli",
		"custom.definition.start.0", "custom.definition.resume.0", "custom.definition.probe.argv.0", "custom.definition.limits.argv.0"}
	probeExecKeys = []string{"probe.cli", "probe.command.0"}
	loopPathKeys  = []string{"state_dir", "prompt_file", "handoff_file", "fallbacks", "report.secret_file", "progress.repositories.*", "probe.workdir", "memory.work_file", "memory.previous_file"}
	loopExecKeys  = []string{"network.command.0", "yield.busy_command.0"}
)

func AbsolutePaths(kind SourceKind, raw []byte, base string, replace map[string]string) ([]byte, error) {
	var prefix string
	var paths, execs []string
	switch kind {
	case SourceConfig:
		prefix = "loop."
		paths = append(append(paths, loopPathKeys...), agentFolderKeys...)
		execs = append(append(append(execs, loopExecKeys...), probeExecKeys...), agentExecKeys...)
	case SourceFallbacks:
		prefix = "candidates.*."
		paths = append(append(paths, "probe.workdir"), agentFolderKeys...)
		execs = append(append(execs, probeExecKeys...), agentExecKeys...)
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
