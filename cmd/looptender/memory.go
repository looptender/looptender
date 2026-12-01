package main

// This command is a manual diagnostic bridge with binary-owned resources. It neither discovers executable
// code in loop directories nor changes config, controls, WORK or schedules.
import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/userdir"
)

const memoryMax = 1 << 20

var errMemory = errors.New("memory evidence unavailable")

type memoryConfigs []string

func (s *memoryConfigs) String() string { return "explicit config references" }
func (s *memoryConfigs) Set(v string) error {
	if len(*s) >= 256 || len(v) > 4096 || !filepath.IsAbs(v) {
		return errMemory
	}
	*s = append(*s, v)
	return nil
}
func memoryUnavailable(e env, op string) int {
	_ = json.NewEncoder(e.stdout).Encode(map[string]any{"version": 1, "operation": op, "completion": "unavailable", "verdict": "cannot_assess", "autoAction": "none", "objectiveComplete": false, "reason": "invalid_or_unavailable_evidence"})
	return exitFailed
}
func memoryCommand(e env, args []string) int {
	return memoryCommandWithConfig(e, args, memoryConfigDependencies())
}

func memoryCommandWithConfig(e env, args []string, deps memoryConfigDeps) int {
	if len(args) == 0 {
		e.errf("memory requires setup, inspect, brief or migrate")
		return exitUsage
	}
	op := args[0]
	if op == "migrate" {
		return memoryMigrateCommand(e, args[1:], time.Now)
	}
	if op != "setup" && op != "inspect" && op != "brief" {
		return exitUsage
	}
	if op == "setup" {
		return memorySetupCommand(e, args[1:], memorySetupDependencies())
	}
	fs := flag.NewFlagSet("memory "+op, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	source := fs.String("source-root", "", "development override: explicit trusted Looptender source checkout (executed locally)")
	private := fs.Bool("private", false, "include private paths and full structured evidence")
	budget := fs.Int("max-bytes", 256*1024, "complete output budget, at most 1 MiB; overflow refuses whole output")
	cfgPath := fs.String("c", "", configFlagHelp("select configured memory resources"))
	standard := fs.String("standard-routes", "", "explicit standard-route source for selected configuration")
	paths := map[string]*string{}
	for _, k := range []string{"work", "previous", "context", "assignments", "capture", "prior"} {
		paths[k] = fs.String(k, "", "explicit absolute private input")
	}
	parseErr := fs.Parse(args[1:])
	if errors.Is(parseErr, flag.ErrHelp) {
		fs.SetOutput(e.stderr)
		fs.PrintDefaults()
		return exitUsage
	}
	if parseErr != nil || fs.NArg() != 0 {
		return memoryConfigUnavailable(e, op, "invalid_request", *budget)
	}
	visited := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { visited[f.Name] = true })
	configMode := visited["c"] || !visited["work"]
	if configMode {
		for k := range paths {
			if visited[k] {
				return memoryConfigUnavailable(e, op, "invalid_config_selection", *budget)
			}
		}
	} else if *paths["work"] == "" || visited["standard-routes"] {
		return memoryConfigUnavailable(e, op, "invalid_request", *budget)
	}
	if configMode && (*budget < 1 || *budget > memoryMax || (*source != "" && !filepath.IsAbs(*source)) || (op == "brief" && !*private)) {
		return memoryConfigUnavailable(e, op, "invalid_request", *budget)
	}
	if configMode {
		if !memoryPlatformSupported(deps.platform) {
			return memoryConfigUnavailable(e, op, "unsupported_platform", *budget)
		}
		path, err := configPath(fs, *cfgPath)
		if err != nil || (visited["standard-routes"] && *standard == "") {
			return memoryConfigUnavailable(e, op, "invalid_config_selection", *budget)
		}
		return inspectMemoryConfig(e, op, path, *standard, *source, *private, *budget, deps)
	}
	if *budget < 1 || *budget > memoryMax || (*source != "" && !filepath.IsAbs(*source)) {
		return memoryUnavailable(e, op)
	}
	if !memoryPlatformSupported(deps.platform) {
		return memoryUnavailable(e, op)
	}
	if *paths["work"] == "" || (*paths["prior"] != "" && *paths["capture"] == "") || (op == "brief" && !*private) {
		return exitUsage
	}
	argv := []string{op, "--max-bytes", fmt.Sprint(*budget)}
	for _, k := range []string{"work", "previous", "context", "assignments", "capture", "prior"} {
		if v := *paths[k]; v != "" {
			if !filepath.IsAbs(v) {
				return memoryUnavailable(e, op)
			}
			argv = append(argv, "--"+k, v)
		}
	}
	if *private {
		argv = append(argv, "--private")
	}
	ctx := e.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	content, err := deps.bridge(ctx, *source, op, argv, *budget, 15*time.Second)
	if err != nil {
		return memoryUnavailable(e, op)
	}
	if _, err = e.stdout.Write(content); err != nil {
		return exitFailed
	}
	return exitOK
}

// The explicit source checkout and interpreter are trusted executable inputs,
// not an isolation boundary for hostile code. Source files are bracketed for
// cooperative drift detection, not cross-device fencing or an atomic snapshot.
func memorySource(root string) (string, map[string][32]byte, error) {
	if !filepath.IsAbs(root) {
		return "", nil, errMemory
	}
	names := []string{"memory.py", "projection.py", "core/project_work.py", "core/coordinator_coverage.py", "core/files.py", "core/validation.py", "__init__.py", "core/__init__.py", "inspect_projection.py"}
	pins := map[string][32]byte{}
	for _, name := range names {
		path := filepath.Join(root, "tools", "continuity", name)
		raw, err := memoryRead(path, false)
		if err != nil {
			return "", nil, err
		}
		pins[path] = sha256.Sum256(raw)
	}
	return filepath.Join(root, "tools", "continuity", "memory.py"), pins, nil
}
func memoryRead(path string, private bool) ([]byte, error) {
	return memoryReadLimited(path, private, memoryMax)
}
func memoryReadLimited(path string, private bool, limit int) ([]byte, error) {
	f, err := openUsageEvidence(path)
	if err != nil {
		return nil, errMemory
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() || st.Size() > int64(limit) || (private && st.Mode().Perm()&0077 != 0) {
		return nil, errMemory
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(raw) > limit {
		return nil, errMemory
	}
	after, err := f.Stat()
	current, lerr := os.Lstat(path)
	if err != nil || lerr != nil || !os.SameFile(st, current) || st.Size() != after.Size() || !st.ModTime().Equal(after.ModTime()) {
		return nil, errMemory
	}
	return raw, nil
}

// Reject duplicate keys, trailing data and excessive nesting before decoding
// typed envelopes. Canonical semantic validation stays in the Python core.
func memoryJSON(raw []byte) error {
	if !utf8.Valid(raw) {
		return errMemory
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var walk func(int) error
	walk = func(depth int) error {
		if depth > 64 {
			return errMemory
		}
		t, err := d.Token()
		if err != nil {
			return errMemory
		}
		if v, ok := t.(json.Delim); ok {
			switch v {
			case '{':
				seen := map[string]bool{}
				for d.More() {
					k, err := d.Token()
					key, ok := k.(string)
					if err != nil || !ok || seen[key] {
						return errMemory
					}
					seen[key] = true
					if walk(depth+1) != nil {
						return errMemory
					}
				}
				t, err = d.Token()
				if err != nil || t != json.Delim('}') {
					return errMemory
				}
			case '[':
				for d.More() {
					if walk(depth+1) != nil {
						return errMemory
					}
				}
				t, err = d.Token()
				if err != nil || t != json.Delim(']') {
					return errMemory
				}
			default:
				return errMemory
			}
		}
		return nil
	}
	if walk(0) != nil {
		return errMemory
	}
	if _, err := d.Token(); err != io.EOF {
		return errMemory
	}
	return nil
}
func memoryContent(raw []byte, op string, budget int) ([]byte, error) {
	if memoryJSON(raw) != nil {
		return nil, errMemory
	}
	// Required keys are compared separately: absent false/zero fields are invalid.
	var keys map[string]json.RawMessage
	if json.Unmarshal(raw, &keys) != nil || len(keys) != 10 {
		return nil, errMemory
	}
	for _, k := range []string{"version", "operation", "completion", "sourceOnly", "objectiveComplete", "autoAction", "verdict", "mediaType", "content", "contentSha256"} {
		if _, ok := keys[k]; !ok || bytes.Equal(keys[k], []byte("null")) {
			return nil, errMemory
		}
	}
	var r struct {
		Version           int    `json:"version"`
		Operation         string `json:"operation"`
		Completion        string `json:"completion"`
		SourceOnly        bool   `json:"sourceOnly"`
		ObjectiveComplete bool   `json:"objectiveComplete"`
		AutoAction        string `json:"autoAction"`
		Verdict           string `json:"verdict"`
		MediaType         string `json:"mediaType"`
		Content           string `json:"content"`
		SHA               string `json:"contentSha256"`
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if d.Decode(&r) != nil || r.Version != 1 || r.Operation != op || r.Completion != "complete" || !r.SourceOnly || r.ObjectiveComplete || r.AutoAction != "none" || (r.Verdict != "runtime_held" && r.Verdict != "reconciliation_required") || len(r.Content) == 0 || len(r.Content) > budget {
		return nil, errMemory
	}
	sum := sha256.Sum256([]byte(r.Content))
	if r.SHA != hex.EncodeToString(sum[:]) {
		return nil, errMemory
	}
	if op == "inspect" {
		if r.MediaType != "application/json" || memoryJSON([]byte(r.Content)) != nil {
			return nil, errMemory
		}
		var v map[string]json.RawMessage
		if json.Unmarshal([]byte(r.Content), &v) != nil || len(v) != 8 {
			return nil, errMemory
		}
		for _, k := range []string{"version", "operation", "autoAction", "objectiveComplete", "limitations", "inspection", "projection", "representation"} {
			if _, ok := v[k]; !ok {
				return nil, errMemory
			}
		}
		if string(v["version"]) != "1" || string(v["operation"]) != `"inspect"` || string(v["autoAction"]) != `"none"` || string(v["objectiveComplete"]) != "false" {
			return nil, errMemory
		}
		var limits []string
		var report map[string]json.RawMessage
		if json.Unmarshal(v["limitations"], &limits) != nil || len(limits) == 0 || json.Unmarshal(v["inspection"], &report) != nil {
			return nil, errMemory
		}
		for _, k := range []string{"version", "verdict", "objectiveComplete", "assessability", "evidence", "findings", "missingInputs", "limitations"} {
			if raw, ok := report[k]; !ok || bytes.Equal(raw, []byte("null")) {
				return nil, errMemory
			}
		}
		if string(report["version"]) != "1" || string(report["objectiveComplete"]) != "false" || string(report["verdict"]) != fmt.Sprintf("%q", r.Verdict) {
			return nil, errMemory
		}

		if !memoryReportShape(report) {
			return nil, errMemory
		}
	} else if op != "brief" || r.MediaType != "text/plain" {
		return nil, errMemory
	}
	return []byte(r.Content), nil
}

// Structural adapter checks only; findings, bindings and authority predicates
// are produced and validated by the canonical Python layer, never re-decided here.
func memoryReportShape(report map[string]json.RawMessage) bool {
	fields := []string{"version", "verdict", "objectiveComplete", "assessability", "evidence", "findings", "missingInputs", "limitations"}
	if _, full := report["items"]; full {
		fields = append(fields, "items", "coverage")
	} else {
		fields = append(fields, "itemCount")
	}
	if len(report) != len(fields) {
		return false
	}
	for _, k := range fields {
		if _, ok := report[k]; !ok {
			return false
		}
	}
	var assess map[string]string
	if json.Unmarshal(report["assessability"], &assess) != nil || len(assess) != 3 {
		return false
	}
	for _, k := range []string{"localRegister", "runtimeCoverage", "objectiveAcceptance"} {
		if assess[k] == "" {
			return false
		}
	}
	var evidence map[string]json.RawMessage
	if json.Unmarshal(report["evidence"], &evidence) != nil || len(evidence) != 5 {
		return false
	}
	var revision int
	if json.Unmarshal(evidence["registerRevision"], &revision) != nil || revision < 1 {
		return false
	}
	for _, k := range []string{"workSha256", "context", "assignments", "pins"} {
		var digest string
		if json.Unmarshal(evidence[k], &digest) != nil || len(digest) != 64 {
			return false
		}
		b, err := hex.DecodeString(digest)
		if err != nil || len(b) != 32 {
			return false
		}
	}
	var limits []string
	if json.Unmarshal(report["limitations"], &limits) != nil || len(limits) == 0 {
		return false
	}
	for _, k := range []string{"findings", "missingInputs", "items"} {
		if raw, ok := report[k]; ok {
			var list []json.RawMessage
			if json.Unmarshal(raw, &list) != nil || list == nil {
				return false
			}
		}
	}
	if raw, ok := report["itemCount"]; ok {
		var count int
		if json.Unmarshal(raw, &count) != nil || count < 0 {
			return false
		}
	}
	return true
}

func memoryDigest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func memoryLocations(directory string) ([]string, error) {
	home, err := userdir.ConfigHome()
	return memoryLocationsAt(directory, home, err)
}

func memoryLocationsAt(directory, home string, homeErr error) ([]string, error) {
	if directory != "" {
		return []string{directory}, nil
	}
	path, _, err := envvar.RegistryDir.Path()
	if err != nil {
		declared := []string{}
		for _, name := range []string{envvar.RegistryDir.Name(), envvar.RegistryDir.Legacy()} {
			if value := os.Getenv(name); value != "" {
				declared = append(declared, value)
			}
		}
		return declared, err
	}
	if path != "" {
		return []string{path}, nil
	}
	if homeErr != nil {
		return nil, homeErr
	}
	return []string{filepath.Join(home, userdir.Name, "registry"), filepath.Join(home, userdir.LegacyName, "registry")}, nil
}
