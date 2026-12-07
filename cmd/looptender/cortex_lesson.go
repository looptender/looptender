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
	"regexp"
	"strings"

	"github.com/looptender/looptender/internal/cortexlesson"
)

const cortexLessonUsage = "usage: looptender cortex lesson probe [-c looptender.yaml] --proposal NAME [--mcp]"

const cortexLessonProposalsDir = ".proposals"

var cortexLessonStdin io.Reader = os.Stdin

var cortexLessonName = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,79}$`)

func cortexLessonCommand(e env, args []string) int {
	if len(args) == 0 || args[0] != "probe" {
		e.errf(cortexLessonUsage)
		return exitUsage
	}
	fl := flag.NewFlagSet("cortex lesson probe", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	proposal := fl.String("proposal", "", "name of the proposal in the memory directory's .proposals/: NAME.md and NAME.probes.json")
	mcp := fl.Bool("mcp", false, "serve the cortex_lesson_probe tool over MCP on standard input and output")
	if err := fl.Parse(args[1:]); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexLessonUsage)
			return exitOK
		}
		e.errf("cortex lesson probe: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || (*mcp == (*proposal != "")) {
		e.errf("cortex lesson probe: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "cortex lesson probe", fl, cfgPath) {
		return exitUsage
	}
	if *mcp {
		return serveCortexMCP(e, cortexLessonStdin, cortexLessonTool(), func(raw json.RawMessage) (any, *mcpError) {
			return cortexLessonCall(*cfgPath, raw)
		})
	}
	out, pass, code := cortexLessonProbeRun(*cfgPath, *proposal)
	if code != "" {
		writeRecallFailure(e.stdout, code)
		return 1
	}
	if n, err := e.stdout.Write(out); err != nil || n != len(out) {
		return 1
	}
	if !pass {
		return 1
	}
	return exitOK
}

func cortexLessonProbeRun(cfgPath, name string) ([]byte, bool, string) {
	if !cortexLessonName.MatchString(name) {
		return nil, false, "invalid_proposal_name"
	}
	dir, code := resolveCortexMemoryDir(cfgPath)
	if code != "" {
		return nil, false, code
	}
	base := filepath.Join(dir, cortexLessonProposalsDir, name)
	content, err := readCortexRecordFile(base+".md", cortexlesson.MaxCandidateSize)
	if err != nil {
		return nil, false, "proposal_unreadable"
	}
	raw, err := readCortexRecordFile(base+".probes.json", cortexlesson.MaxProbesBytes)
	if err != nil {
		return nil, false, "probes_unreadable"
	}
	probes, err := cortexlesson.ParseProbes(raw)
	if err != nil {
		return nil, false, err.Error()
	}
	files, acq, err := acquireCortexRecall(dir)
	if err != nil {
		return nil, false, "read_refused"
	}
	res, err := cortexlesson.Probe(files, acq, cortexlesson.Candidate{Name: name, Content: content}, probes)
	if err != nil {
		return nil, false, err.Error()
	}
	b, err := json.Marshal(res)
	if err != nil {
		return nil, false, "output_refused"
	}
	return append(b, '\n'), res.Pass, ""
}

const cortexLessonToolDescription = "Check a proposed Cortex lesson before it is offered for acceptance: whether recall finds it in the top results for the work it governs and does not rank it first for unrelated work. " +
	"The proposal is NAME.md with NAME.probes.json in the memory directory's hidden .proposals/ folder. " +
	"Read-only. It says nothing about whether an agent reads or follows the lesson, and grants no permission."

func cortexLessonTool() map[string]any {
	return map[string]any{
		"name":        "cortex_lesson_probe",
		"description": cortexLessonToolDescription,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"proposal": map[string]any{"type": "string", "pattern": cortexLessonName.String(), "description": "proposal name in .proposals/"},
			},
			"required":             []string{"proposal"},
			"additionalProperties": false,
		},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func cortexLessonCall(cfgPath string, raw json.RawMessage) (any, *mcpError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Name != "cortex_lesson_probe" {
		return nil, &mcpError{-32602, "unknown tool"}
	}
	var a struct {
		Proposal string `json:"proposal"`
	}
	d := json.NewDecoder(bytes.NewReader(p.Arguments))
	d.DisallowUnknownFields()
	if len(p.Arguments) == 0 || d.Decode(&a) != nil {
		return nil, &mcpError{-32602, "invalid arguments"}
	}
	out, _, code := cortexLessonProbeRun(cfgPath, a.Proposal)
	if code != "" {
		b, _ := json.Marshal(struct {
			Code string `json:"code"`
		}{code})
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(b)}}, "isError": true}, nil
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": strings.TrimSuffix(string(out), "\n")}}}, nil
}
