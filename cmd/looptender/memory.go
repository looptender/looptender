package main

// This command is a source-only diagnostic bridge. It neither discovers executable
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
	"os/exec"
	"path/filepath"
	"runtime"
	"time"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/registry"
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
	if len(args) == 0 {
		e.errf("memory requires setup, inspect or brief")
		return exitUsage
	}
	op := args[0]
	if op != "setup" && op != "inspect" && op != "brief" {
		return exitUsage
	}
	fs := flag.NewFlagSet("memory "+op, flag.ContinueOnError)
	fs.SetOutput(e.stderr)
	source := fs.String("source-root", "", "explicit trusted Looptender source checkout (required; executed locally)")
	private := fs.Bool("private", false, "include private paths and full structured evidence")
	budget := fs.Int("max-bytes", 256*1024, "complete output budget, at most 1 MiB; overflow refuses whole output")
	var configs memoryConfigs
	var directory string
	var all, preview, asJSON bool
	paths := map[string]*string{}
	if op == "setup" {
		fs.BoolVar(&all, "all", false, "account for all selected registry and explicit references, not global discovery")
		fs.BoolVar(&preview, "preview", false, "read-only setup plan; no configuration or schedule application")
		fs.BoolVar(&asJSON, "json", false, "complete versioned report")
		fs.StringVar(&directory, "directory", "", "select one private registry directory")
		fs.Var(&configs, "config", "additional absolute config reference; repeatable")
	} else {
		for _, k := range []string{"work", "previous", "context", "assignments", "capture", "prior"} {
			paths[k] = fs.String(k, "", "explicit absolute private input")
		}
	}
	if fs.Parse(args[1:]) != nil || fs.NArg() != 0 {
		return exitUsage
	}
	if *budget < 1 || *budget > memoryMax || !filepath.IsAbs(*source) {
		return memoryUnavailable(e, op)
	}
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		return memoryUnavailable(e, op)
	}
	if op == "setup" {
		if !all || !preview || !asJSON {
			return exitUsage
		}
		return memorySetup(e, *source, directory, configs, *private, *budget)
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
	content, err := memoryBridge(ctx, *source, op, argv, *budget, 15*time.Second)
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
func memoryBridge(parent context.Context, root, op string, argv []string, budget int, timeout time.Duration) ([]byte, error) {
	entry, pins, err := memorySource(root)
	if err != nil {
		return nil, err
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		return nil, errMemory
	}
	ctx, cancel := context.WithTimeout(parent, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, python, append([]string{"-I", "-B", entry}, argv...)...)
	cmd.WaitDelay = time.Second
	out := &doctorBuffer{remaining: 8 * memoryMax}
	stderr := &doctorBuffer{remaining: 8192}
	cmd.Stdout = out
	cmd.Stderr = stderr
	if cmd.Run() != nil || ctx.Err() != nil || out.exceeded || stderr.exceeded {
		return nil, errMemory
	}
	for path, pin := range pins {
		raw, err := memoryRead(path, false)
		if err != nil || sha256.Sum256(raw) != pin {
			return nil, errMemory
		}
	}
	return memoryContent(out.Bytes(), op, budget)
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

type memoryLocation struct {
	Ref      string `json:"ref"`
	Path     string `json:"path,omitempty"`
	Status   string `json:"status"`
	Role     string `json:"role"`
	Required bool   `json:"required"`
	Entries  *int   `json:"entries"`
}
type memoryReference struct {
	Ref            string   `json:"ref"`
	Source         string   `json:"source"`
	RegistrationID string   `json:"registrationId,omitempty"`
	Loop           string   `json:"loop,omitempty"`
	ConfigRef      string   `json:"configRef"`
	StateRef       string   `json:"stateRef,omitempty"`
	StateDir       string   `json:"stateDir,omitempty"`
	ParsedLoop     string   `json:"parsedLoop,omitempty"`
	ConfigPath     string   `json:"configPath,omitempty"`
	ConfigStatus   string   `json:"configStatus"`
	ConfigSHA      string   `json:"configSha256,omitempty"`
	Adapter        string   `json:"adapter,omitempty"`
	AliasOf        string   `json:"aliasOf,omitempty"`
	Configured     bool     `json:"configured"`
	Verified       bool     `json:"verified"`
	Degraded       bool     `json:"degraded"`
	Unavailable    bool     `json:"unavailable"`
	Reasons        []string `json:"reasons"`
}

func memoryDigest(s string) string { h := sha256.Sum256([]byte(s)); return hex.EncodeToString(h[:]) }
func memoryLocations(directory string) ([]string, error) {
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
	home, err := userdir.ConfigHome()
	if err != nil {
		return nil, err
	}
	return []string{filepath.Join(home, userdir.Name, "registry"), filepath.Join(home, userdir.LegacyName, "registry")}, nil
}
func memorySetup(e env, source, directory string, configs []string, private bool, budget int) int {
	dirs, selectionErr := memoryLocations(directory)
	selection := "explicit"
	if directory == "" {
		if value, _ := envvar.RegistryDir.Lookup(); value == "" && selectionErr == nil {
			selection = "default"
		}
	}
	return memorySetupSelected(e, source, dirs, selectionErr, configs, private, budget, selection)
}
func memorySetupSelected(e env, source string, dirs []string, selectionErr error, configs []string, private bool, budget int, selection string) int {
	deadline := time.Now().Add(10 * time.Second)
	remaining := 12 * memoryMax
	locations := []memoryLocation{}
	refs := []memoryReference{}
	seen := map[string]string{}
	add := func(ref, origin, id, loop, path, state string) {
		row := memoryReference{Ref: ref, Source: origin, RegistrationID: id, Loop: loop, ConfigRef: memoryDigest(path), ConfigStatus: "unavailable", Degraded: true, Unavailable: true, Reasons: []string{"memory_binding_unconfigured", "recurring_execution_unverified", "runtime_controls_not_read"}}
		if state != "" {
			row.StateRef = memoryDigest(state)
		}
		if private {
			row.ConfigPath = path
			row.StateDir = state
		}
		if earlier, ok := seen[path]; ok {
			row.AliasOf = earlier
			row.Reasons = append(row.Reasons, "duplicate_config_reference")
		} else {
			seen[path] = ref
		}
		var raw []byte
		err := errMemory
		if time.Now().Before(deadline) && remaining > 0 {
			limit := memoryMax
			if remaining < limit {
				limit = remaining
			}
			raw, err = memoryReadLimited(path, true, limit)
			remaining -= len(raw)
			if remaining < 0 {
				err = errMemory
			}
		} else {
			row.Reasons = append(row.Reasons, "inspection_bound")
		}
		if err == nil {
			cfg, parseErr := config.Parse(raw)
			if parseErr == nil {
				row.ConfigStatus = "parsed_base_only"
				row.ConfigSHA = memoryDigest(string(raw))
				row.Adapter = cfg.Loop.Adapter
				row.ParsedLoop = cfg.Loop.Name
				declaredState := cfg.Loop.StateDir
				if !filepath.IsAbs(declaredState) {
					declaredState = filepath.Join(filepath.Dir(path), declaredState)
				}
				if state != "" && filepath.Clean(declaredState) != state {
					row.Reasons = append(row.Reasons, "registered_runtime_path_not_matched")
				}
				if loop != "" && loop != cfg.Loop.Name {
					row.ConfigStatus = "identity_mismatch"
					row.Reasons = append(row.Reasons, "registered_loop_mismatch")
				} else {
					row.Loop = cfg.Loop.Name
				}
				row.Reasons = append(row.Reasons, "prompt_and_external_sources_not_read")
			}
		}
		if row.ConfigStatus == "unavailable" {
			row.Reasons = append(row.Reasons, "config_unavailable")
		}
		refs = append(refs, row)
	}
	if selectionErr != nil {
		locations = append(locations, memoryLocation{Ref: "registry_selection", Status: "unavailable"})
	}
	for i, path := range dirs {
		loc := memoryLocation{Ref: fmt.Sprintf("registry:%d:%s", i, memoryDigest(path)), Status: "unavailable", Role: "explicit_required", Required: true}
		if selection == "default" {
			loc.Required = false
			loc.Role = "current_discovery"
			if i == 1 {
				loc.Role = "legacy_discovery"
			}
		}
		if private {
			loc.Path = path
		}
		dir, err := registryDirectory(path)
		if err == nil && selectionErr == nil {
			before, readErr := memoryRead(filepath.Join(dir, registry.FileName), true)
			_, statErr := os.Lstat(filepath.Join(dir, registry.FileName))
			if os.IsNotExist(statErr) {
				loc.Status = "missing"
				if !loc.Required {
					loc.Status = "absent_optional"
				}
			} else if readErr == nil && memoryJSON(before) == nil {
				f, loadErr := registry.Load(dir)
				after, afterErr := memoryRead(filepath.Join(dir, registry.FileName), true)
				if loadErr == nil && afterErr == nil && bytes.Equal(before, after) {
					loc.Status = "selected_references_only"
					n := len(f.Entries)
					loc.Entries = &n
					for _, entry := range f.Entries {
						add(loc.Ref+":"+entry.ID, loc.Ref, entry.ID, entry.Loop, entry.ConfigPath, entry.StateDir)
					}
				}
			}
		}
		locations = append(locations, loc)
	}
	for i, path := range configs {
		add(fmt.Sprintf("explicit:%d:%s", i, memoryDigest(path)), "explicit_config", "", "", path, "")
	}
	sourceStatus := "unavailable"
	if _, _, err := memorySource(source); err == nil {
		if _, err := exec.LookPath("python3"); err == nil {
			sourceStatus = "source_present_interpreter_unverified"
		}
	}
	report := map[string]any{"version": 1, "operation": "setup_preview", "verdict": "cannot_assess", "autoAction": "none", "objectiveComplete": false, "sourceOnly": true, "sourceStatus": sourceStatus, "inventoryCoverage": "selected_references_only", "globalCoverage": "unavailable", "configuredLoopUniverse": nil, "locations": locations, "references": refs, "periodicOwner": "unknown", "plannedConfigurationOwner": "normal_looptender_setup_upgrade", "semanticWriter": "coordinator", "installation": "unverified", "limitations": []string{"no_persisted_memory_bindings", "no_schedule_owned_or_changed", "registry_optional_not_all_configured_loops", "config_parse_is_not_source_or_runtime_validation", "cooperative_snapshot_not_atomic", "aliases_not_exhaustively_resolved", "macos_linux_python39_source_only"}}
	raw, err := json.Marshal(report)
	if err != nil || len(raw)+1 > budget {
		return memoryUnavailable(e, "setup")
	}
	if _, err = e.stdout.Write(append(raw, '\n')); err != nil {
		return exitFailed
	}
	// Preview has accounted for references, but no loop has installed/verified
	// memory coverage. Never signal a healthy or fully configured setup.
	return exitFailed
}
