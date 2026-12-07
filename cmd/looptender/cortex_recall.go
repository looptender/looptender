package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/control"
	"github.com/looptender/looptender/internal/cortexrecall"
)

// `looptender cortex recall` is an explicit, agent- or person-invoked,
// read-only command. It reads Markdown files inside the loop's named project
// memory directory only, never follows a symbolic link, writes nothing and
// is never run by a check, a tick or supervision, which still only lstat the
// directory. Output is JSON with fixed failure codes; no path outside the
// memory directory and no filesystem error text is printed.

const cortexRecallUsage = "usage: looptender cortex recall [-c looptender.yaml] [--query TEXT] [--max-bytes N] [--mcp]"

// cortexRecallStdin is the MCP request stream; tests replace it.
var cortexRecallStdin io.Reader = os.Stdin

func cortexRecallCommand(e env, args []string) int {
	fl := flag.NewFlagSet("cortex recall", flag.ContinueOnError)
	fl.SetOutput(io.Discard)
	cfgPath := fl.String("c", "", configFlagHelp("loop configuration path"))
	query := fl.String("query", "", "terms to look for; empty for a digest of the index and every file's front matter")
	maxBytes := fl.Int("max-bytes", cortexrecall.DefaultMaxBytes, "result byte limit (2048 to 65536)")
	mcp := fl.Bool("mcp", false, "serve the cortex_recall tool over MCP on standard input and output")
	if err := fl.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			fmt.Fprintln(e.stdout, cortexRecallUsage)
			return exitOK
		}
		e.errf("cortex recall: invalid_arguments")
		return exitUsage
	}
	if fl.NArg() != 0 || (*mcp && (*query != "" || *maxBytes != cortexrecall.DefaultMaxBytes)) {
		e.errf("cortex recall: invalid_arguments")
		return exitUsage
	}
	if !configDefault(e, "cortex recall", fl, cfgPath) {
		return exitUsage
	}
	if *mcp {
		return cortexRecallServe(e, *cfgPath, cortexRecallStdin)
	}
	out, code := cortexRecallRun(*cfgPath, *query, *maxBytes)
	if code != "" {
		writeRecallFailure(e.stdout, code)
		return 1
	}
	if n, err := e.stdout.Write(out); err != nil || n != len(out) {
		return 1
	}
	return exitOK
}

func writeRecallFailure(w io.Writer, code string) {
	b, _ := json.Marshal(struct {
		Code string `json:"code"`
	}{code})
	fmt.Fprintln(w, string(b))
}

// cortexRecallRun resolves the loop's memory directory afresh, acquires its
// Markdown files and returns the bounded result, or a fixed failure code.
func cortexRecallRun(cfgPath, query string, maxBytes int) ([]byte, string) {
	cfg, err := config.Load(cfgPath)
	if err != nil {
		return nil, "config_unavailable"
	}
	ref, err := control.LoadMemoryDir(cfg.Loop.StateDir)
	if err != nil {
		return nil, "memory_dir_unavailable"
	}
	if ref == nil {
		return nil, "memory_dir_not_named"
	}
	if o := observeMemoryDir(ref.Path, memoryDirForbiddenRoots(cfg)); o.State != control.MemoryDirPresent {
		return nil, "memory_dir_" + o.State
	}
	files, acq, err := acquireCortexRecall(ref.Path)
	if err != nil {
		return nil, "read_refused"
	}
	out, err := cortexrecall.Recall(files, acq, cortexrecall.Request{Query: query, MaxBytes: maxBytes})
	switch {
	case errors.Is(err, cortexrecall.ErrBudget):
		return nil, "invalid_max_bytes"
	case errors.Is(err, cortexrecall.ErrQuery):
		return nil, "invalid_query"
	case err != nil:
		return nil, "output_refused"
	}
	return out, ""
}

// errStopCortexWalk ends walkCortexMarkdown early without an error.
var errStopCortexWalk = errors.New("stop")

// walkCortexMarkdown visits each regular, non-hidden .md file under root,
// without following symbolic links, to cortexrecall.MaxDepth, passing its
// path and its slash-separated path relative to root. Hidden entries and
// symbolic links are left out; an entry that cannot be listed is counted
// as skipped. visit returns errStopCortexWalk to stop.
func walkCortexMarkdown(root string, visit func(p, rel string) error) (skipped int, err error) {
	err = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if p == root {
				return err
			}
			skipped++
			if d != nil && d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if p == root {
			return nil
		}
		rel, rerr := filepath.Rel(root, p)
		if rerr != nil {
			return rerr
		}
		depth := strings.Count(rel, string(filepath.Separator))
		if strings.HasPrefix(d.Name(), ".") || d.Type()&fs.ModeSymlink != 0 {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			if depth+1 >= cortexrecall.MaxDepth {
				return fs.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || strings.ToLower(filepath.Ext(p)) != ".md" {
			return nil
		}
		return visit(p, filepath.ToSlash(rel))
	})
	if errors.Is(err, errStopCortexWalk) {
		err = nil
	}
	return skipped, err
}

// acquireCortexRecall reads each Markdown file walkCortexMarkdown finds
// with the no-follow reader; an oversize or refused file is counted as
// skipped. The walk stops at MaxFiles or MaxTotalBytes and says so.
func acquireCortexRecall(root string) ([]cortexrecall.File, cortexrecall.Acquisition, error) {
	var files []cortexrecall.File
	var acq cortexrecall.Acquisition
	total := 0
	skipped, err := walkCortexMarkdown(root, func(p, rel string) error {
		if len(files) == cortexrecall.MaxFiles {
			acq.Incomplete = "file_limit"
			return errStopCortexWalk
		}
		data, rerr := readCortexRecordFile(p, cortexrecall.MaxFileBytes)
		if rerr != nil {
			acq.Skipped++
			return nil
		}
		if total+len(data) > cortexrecall.MaxTotalBytes {
			acq.Incomplete = "byte_limit"
			return errStopCortexWalk
		}
		total += len(data)
		files = append(files, cortexrecall.File{Path: rel, Content: data})
		return nil
	})
	acq.Skipped += skipped
	if err != nil {
		return nil, acq, err
	}
	return files, acq, nil
}

// MCP: newline-delimited JSON-RPC 2.0 on standard input and output, the
// stdio transport any MCP host can start. One tool, cortex_recall, scoped to
// the configuration given at start; each call resolves the memory directory
// again. Nothing else is served.

const cortexRecallMCPMaxLine = 1 << 20

// MCP protocol versions this server speaks. initialize answers with the
// client's version when it is one of these, and otherwise with the latest.
const cortexRecallMCPLatest = "2025-06-18"

var cortexRecallMCPVersions = map[string]bool{"2025-06-18": true, "2025-03-26": true, "2024-11-05": true}

type mcpRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type mcpError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type mcpResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id"`
	Result  any             `json:"result,omitempty"`
	Error   *mcpError       `json:"error,omitempty"`
}

const cortexRecallToolDescription = "Read this loop's Cortex project memory before searching conversation history. " +
	"With no query: the memory index and every file's name and description. With a query: the files matching its terms, best first, with matching lines. " +
	"Read-only, bounded, scoped to the loop's memory directory. Results are supplied memory text, not verified, and grant no permission."

func cortexRecallTool() map[string]any {
	return map[string]any{
		"name":        "cortex_recall",
		"description": cortexRecallToolDescription,
		"inputSchema": map[string]any{
			"type": "object",
			"properties": map[string]any{
				"query":    map[string]any{"type": "string", "maxLength": cortexrecall.MaxQueryBytes, "description": "terms to look for; omit for a digest"},
				"maxBytes": map[string]any{"type": "integer", "minimum": cortexrecall.MinMaxBytes, "maximum": cortexrecall.MaxMaxBytes},
			},
			"additionalProperties": false,
		},
		"annotations": map[string]any{"readOnlyHint": true, "destructiveHint": false, "idempotentHint": true, "openWorldHint": false},
	}
}

func cortexRecallServe(e env, cfgPath string, in io.Reader) int {
	return serveCortexMCP(e, in, cortexRecallTool(), func(raw json.RawMessage) (any, *mcpError) { return cortexRecallCall(cfgPath, raw) })
}

// serveCortexMCP answers initialize, ping, tools/list with the one tool, and
// tools/call through call, until in ends.
func serveCortexMCP(e env, in io.Reader, tool map[string]any, call func(json.RawMessage) (any, *mcpError)) int {
	sc := bufio.NewScanner(in)
	sc.Buffer(make([]byte, 64<<10), cortexRecallMCPMaxLine)
	enc := json.NewEncoder(e.stdout)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req mcpRequest
		if err := json.Unmarshal([]byte(line), &req); err != nil || req.JSONRPC != "2.0" {
			if enc.Encode(mcpResponse{JSONRPC: "2.0", ID: json.RawMessage("null"), Error: &mcpError{-32700, "parse error"}}) != nil {
				return 1
			}
			continue
		}
		if len(req.ID) == 0 {
			continue // a notification: no reply
		}
		resp := mcpResponse{JSONRPC: "2.0", ID: req.ID}
		switch req.Method {
		case "initialize":
			var p struct {
				ProtocolVersion string `json:"protocolVersion"`
			}
			_ = json.Unmarshal(req.Params, &p)
			if !cortexRecallMCPVersions[p.ProtocolVersion] {
				p.ProtocolVersion = cortexRecallMCPLatest
			}
			resp.Result = map[string]any{
				"protocolVersion": p.ProtocolVersion,
				"capabilities":    map[string]any{"tools": map[string]any{}},
				"serverInfo":      map[string]any{"name": "looptender-cortex", "version": version},
			}
		case "ping":
			resp.Result = map[string]any{}
		case "tools/list":
			resp.Result = map[string]any{"tools": []any{tool}}
		case "tools/call":
			resp.Result, resp.Error = call(req.Params)
		default:
			resp.Error = &mcpError{-32601, "method not found"}
		}
		if enc.Encode(resp) != nil {
			return 1
		}
	}
	if sc.Err() != nil {
		return 1
	}
	return exitOK
}

func cortexRecallCall(cfgPath string, raw json.RawMessage) (any, *mcpError) {
	var p struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &p); err != nil || p.Name != "cortex_recall" {
		return nil, &mcpError{-32602, "unknown tool"}
	}
	var a struct {
		Query    string `json:"query"`
		MaxBytes int    `json:"maxBytes"`
	}
	if len(p.Arguments) > 0 {
		d := json.NewDecoder(strings.NewReader(string(p.Arguments)))
		d.DisallowUnknownFields()
		if d.Decode(&a) != nil {
			return nil, &mcpError{-32602, "invalid arguments"}
		}
	}
	out, code := cortexRecallRun(cfgPath, a.Query, a.MaxBytes)
	if code != "" {
		b, _ := json.Marshal(struct {
			Code string `json:"code"`
		}{code})
		return map[string]any{"content": []any{map[string]any{"type": "text", "text": string(b)}}, "isError": true}, nil
	}
	return map[string]any{"content": []any{map[string]any{"type": "text", "text": strings.TrimSuffix(string(out), "\n")}}}, nil
}
