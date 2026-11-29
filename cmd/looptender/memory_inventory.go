package main

// This unwired collector accounts for explicit source occurrences only. It is
// not a registry, enrollment mechanism, WORK validator or runtime observation.
import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"path/filepath"
	"runtime"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/textfile"
)

const inventoryMetadataMax = 1 << 20
const inventoryAcquireMax int64 = 12 << 20
const inventoryRegistryMax int64 = 1 << 20

var errMemoryInventory = errors.New("memory inventory request or complete output unavailable")

type memoryInventoryRegistry struct {
	ID        string
	Directory string
	Required  bool
}
type memoryInventoryExplicit struct {
	SourceID     string
	OccurrenceID string
	ConfigPath   string
}
type memoryInventoryRequest struct {
	Registries         []memoryInventoryRegistry
	Explicit           []memoryInventoryExplicit
	StandardRoutesPath string
	MaxAcquireBytes    int64 // zero defaults to 12 MiB; only lower limits allowed
	MaxOutputBytes     int   // zero defaults to 1 MiB; whole report refusal on overflow
	SetupAdmission     bool  // private/no-follow primary/fallback and strict same-buffer registry JSON
}
type memoryInventorySource struct {
	Ref      string `json:"ref"`
	ID       string `json:"-"`
	Path     string `json:"-"`
	SHA256   string `json:"-"`
	Required bool   `json:"required"`
	Status   string `json:"status"`
	Entries  *int   `json:"entries"` // nil means membership unknown, not empty
}
type memoryInventoryOccurrence struct {
	Ref               string                `json:"ref"`
	SourceRef         string                `json:"sourceRef"`
	SourceID          string                `json:"-"`
	OccurrenceID      string                `json:"-"`
	RegistrationID    string                `json:"-"`
	DeclaredLoop      string                `json:"-"`
	DeclaredState     string                `json:"-"`
	ConfigPath        string                `json:"-"`
	Capture           config.CapturedConfig `json:"-"`
	Status            string                `json:"status"`
	Reasons           []string              `json:"reasons"`
	RepeatedReference string                `json:"repeatedReference,omitempty"`
	RuntimeGroup      string                `json:"runtimeGroup,omitempty"`
}
type memoryInventoryReport struct {
	Sources                []memoryInventorySource     `json:"sources"`
	Occurrences            []memoryInventoryOccurrence `json:"occurrences"`
	EnumerationComplete    bool                        `json:"enumerationComplete"`
	ConfigCoverageComplete bool                        `json:"configCoverageComplete"`
	GlobalCoverage         string                      `json:"globalCoverage"`
	WorkMapping            string                      `json:"workMapping"`
	RuntimeCoverage        string                      `json:"runtimeCoverage"`
	DeploymentVerified     bool                        `json:"deploymentVerified"`
	AutoAction             string                      `json:"autoAction"`
	ReservedBytes          int64                       `json:"reservedBytes"`
	AcceptedBytes          int64                       `json:"acceptedBytes"`
	Limitations            []string                    `json:"limitations"`
}
type memoryInventoryIO struct {
	registry func(string) ([]byte, error)
	config   func(string, config.CaptureOptions) (config.CapturedConfig, error)
}

// captureMemoryInventory has no environment discovery or command side effects.
// Private fields remain caller-owned inspection evidence; they must not become
// runtime authority. No output writer receives a prefix on metadata overflow.
func captureMemoryInventory(ctx context.Context, req memoryInventoryRequest) (memoryInventoryReport, error) {
	read := readInventoryRegistry
	if req.SetupAdmission {
		read = func(dir string) ([]byte, error) { return readInventoryRegistryAdmission(dir, true) }
	}
	return collectMemoryInventory(ctx, req, memoryInventoryIO{read, config.LoadCaptured})
}

func inventoryRef(parts ...string) string {
	b, _ := json.Marshal(parts)
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}
func inventoryText(s string, max int) bool {
	return s != "" && len(s) <= max && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}

// Require an explicit clean spelling; never normalize a parent check separately
// from acquisition, especially across symlink/.. aliases.
func inventoryPath(s string) bool {
	return inventoryText(s, 4096) && filepath.IsAbs(s) && filepath.Clean(s) == s
}

func validateInventoryRequest(req *memoryInventoryRequest) error {
	if req.MaxAcquireBytes == 0 {
		req.MaxAcquireBytes = inventoryAcquireMax
	}
	if req.MaxOutputBytes == 0 {
		req.MaxOutputBytes = inventoryMetadataMax
	}
	if req.MaxAcquireBytes < 1 || req.MaxAcquireBytes > inventoryAcquireMax || req.MaxOutputBytes < 1 || req.MaxOutputBytes > inventoryMetadataMax {
		return errMemoryInventory
	}
	if req.StandardRoutesPath != "" && !inventoryPath(req.StandardRoutesPath) {
		return errMemoryInventory
	}
	// Bound encoded metadata incrementally, including escaping, without first
	// allocating a huge serialized request. No item-count limit or prefix success.
	budget := inventoryMetadataMax
	charge := func(v any) bool { b, e := json.Marshal(v); budget -= len(b) + 1; return e == nil && budget >= 0 }
	if !charge(req.StandardRoutesPath) {
		return errMemoryInventory
	}
	sources := map[string]bool{}
	for _, s := range req.Registries {
		if !inventoryText(s.ID, 256) || !inventoryPath(s.Directory) || sources[s.ID] || !charge(s) {
			return errMemoryInventory
		}
		sources[s.ID] = true
	}
	seen := map[string]bool{}
	for _, r := range req.Explicit {
		if !inventoryText(r.SourceID, 256) || !inventoryText(r.OccurrenceID, 256) || !inventoryPath(r.ConfigPath) || sources[r.SourceID] || !charge(r) {
			return errMemoryInventory
		}
		key := inventoryRef(r.SourceID, r.OccurrenceID)
		if seen[key] {
			return errMemoryInventory
		}
		seen[key] = true
	}
	return nil
}

func collectMemoryInventory(ctx context.Context, req memoryInventoryRequest, access memoryInventoryIO) (memoryInventoryReport, error) {
	if ctx == nil || validateInventoryRequest(&req) != nil {
		return memoryInventoryReport{}, errMemoryInventory
	}
	report := memoryInventoryReport{Sources: []memoryInventorySource{}, Occurrences: []memoryInventoryOccurrence{}, EnumerationComplete: true, ConfigCoverageComplete: true, GlobalCoverage: "unavailable", WorkMapping: "not_assessed", RuntimeCoverage: "unavailable", AutoAction: "none", Limitations: []string{"selected_sources_only", "external_configurations_unknown", "cooperative_observation_not_atomic", "alias_equivalence_unassessed", "no_work_or_runtime_read", "no_packaging_or_deployment_verification"}}
	reserve := func(n int64) string {
		if ctx.Err() != nil {
			return "cancelled"
		}
		if n > req.MaxAcquireBytes-report.ReservedBytes {
			return "budget_unavailable"
		}
		report.ReservedBytes += n // charge failures and overflow sentinels, not just successes
		return ""
	}
	add := func(source, key, id, loop, path, state string) {
		report.Occurrences = append(report.Occurrences, memoryInventoryOccurrence{Ref: inventoryRef(source, key), SourceRef: inventoryRef(source), SourceID: source, OccurrenceID: key, RegistrationID: id, DeclaredLoop: loop, ConfigPath: path, DeclaredState: state, Status: "unprocessed", Reasons: []string{"alias_equivalence_unassessed"}})
	}
	for _, s := range req.Registries {
		loc := memoryInventorySource{Ref: inventoryRef(s.ID), ID: s.ID, Path: filepath.Join(s.Directory, registry.FileName), Required: s.Required, Status: "unprocessed"}
		if reason := reserve(inventoryRegistryMax + 1); reason != "" {
			loc.Status = reason
		} else {
			raw, err := access.registry(s.Directory)
			switch {
			case errors.Is(err, textfile.ErrNotExist) && !errors.Is(err, textfile.ErrClose) && len(raw) == 0:
				loc.Status = "missing_required"
				if !s.Required {
					loc.Status = "absent_optional"
					n := 0
					loc.Entries = &n
				}
			case err != nil || int64(len(raw)) > inventoryRegistryMax:
				loc.Status = "unavailable"
			case req.SetupAdmission && memoryJSON(raw) != nil:
				loc.Status = "invalid"
			default:
				f, err := registry.Parse(raw)
				if err != nil {
					loc.Status = "invalid"
				} else {
					h := sha256.Sum256(raw)
					loc.SHA256 = hex.EncodeToString(h[:])
					report.AcceptedBytes += int64(len(raw))
					loc.Status = "captured"
					n := len(f.Entries)
					loc.Entries = &n
					for _, e := range f.Entries {
						add(s.ID, e.ID, e.ID, e.Loop, e.ConfigPath, e.StateDir)
					}
				}
			}
		}
		if loc.Status != "captured" && loc.Status != "absent_optional" {
			report.EnumerationComplete = false
		}
		report.Sources = append(report.Sources, loc)
	}
	// Explicit references remain known even when every acquisition was cancelled.
	for _, r := range req.Explicit {
		add(r.SourceID, r.OccurrenceID, "", "", r.ConfigPath, "")
	}
	if len(req.Registries) == 0 && len(req.Explicit) == 0 {
		report.EnumerationComplete = false
		report.Limitations = append(report.Limitations, "no_sources_selected")
	}
	for i := range report.Occurrences {
		r := &report.Occurrences[i]
		if reason := reserve(2 * (config.CaptureMaxBytes + 1)); reason != "" {
			r.Reasons = append(r.Reasons, reason)
			continue
		}
		captured, err := access.config(r.ConfigPath, config.CaptureOptions{StandardRoutesPath: req.StandardRoutesPath, PrivateNoFollow: req.SetupAdmission})
		r.Capture = captured
		for _, s := range captured.Sources {
			report.AcceptedBytes += s.Bytes
		}
		if err != nil || captured.Config == nil {
			r.Status = "unavailable"
			r.Reasons = append(r.Reasons, "configuration_unavailable")
			continue
		}
		r.Status = "captured"
		if !captured.Complete {
			r.Status = "incomplete"
			r.Reasons = append(r.Reasons, "configuration_sources_unavailable")
		}
		if r.DeclaredLoop != "" && r.DeclaredLoop != captured.Config.Loop.Name {
			r.Reasons = append(r.Reasons, "registered_loop_mismatch")
			r.Status = "mismatch"
		}
		if r.DeclaredState != "" && r.DeclaredState != captured.Config.Loop.StateDir {
			r.Reasons = append(r.Reasons, "registered_runtime_path_not_matched")
			r.Status = "mismatch"
		}
	}
	// Group in linear passes. Never collapse occurrences or certify alias meaning.
	type group struct {
		first     string
		signature string
		count     int
		changed   bool
		unknown   bool
	}
	paths := map[string]*group{}
	states := map[string]*group{}
	for _, r := range report.Occurrences {
		key := r.ConfigPath
		g := paths[key]
		sig := ""
		if r.Capture.Config != nil && r.Capture.Complete {
			sig = inventoryCaptureSignature(r.Capture)
		}
		if g == nil {
			paths[key] = &group{first: r.Ref, signature: sig, count: 1, unknown: sig == ""}
		} else {
			g.count++
			g.unknown = g.unknown || sig == ""
			if sig != "" {
				if g.signature != "" && g.signature != sig {
					g.changed = true
				}
				if g.signature == "" {
					g.signature = sig
				}
			}
		}
		if r.Capture.Config != nil {
			state := r.Capture.Config.Loop.StateDir
			if g := states[state]; g == nil {
				states[state] = &group{count: 1}
			} else {
				g.count++
			}
		}
	}
	for i := range report.Occurrences {
		r := &report.Occurrences[i]
		g := paths[r.ConfigPath]
		if g.count > 1 {
			r.RepeatedReference = g.first
			r.Reasons = append(r.Reasons, "repeated_config_reference")
			if g.unknown {
				r.Reasons = append(r.Reasons, "reference_comparison_unavailable")
			}
		}
		if g.changed {
			r.Reasons = append(r.Reasons, "reference_capture_drift")
			// Group drift does not change whether this occurrence was acquired,
			// failed, incomplete, or mismatched its declared registry identity.
			if r.Status == "captured" {
				r.Status = "unreconciled"
			}
		}
		if r.Capture.Config != nil {
			state := r.Capture.Config.Loop.StateDir
			if states[state].count > 1 {
				r.RuntimeGroup = inventoryRef("runtime", state)
				r.Reasons = append(r.Reasons, "shared_runtime_requires_reconciliation")
			}
		}
		if r.Status != "captured" {
			report.ConfigCoverageComplete = false
		}
	}
	report.ConfigCoverageComplete = report.ConfigCoverageComplete && report.EnumerationComplete
	if !inventoryOutputFits(report, req.MaxOutputBytes) {
		return memoryInventoryReport{}, errMemoryInventory
	}
	return report, nil
}

func inventoryCaptureSignature(c config.CapturedConfig) string {
	parts := []string{}
	for _, s := range c.Sources {
		parts = append(parts, string(s.Kind), s.Path, s.SHA256, s.Problem)
	}
	return inventoryRef(parts...)
}

type inventoryCountWriter struct{ remaining int }

func (w *inventoryCountWriter) Write(p []byte) (int, error) {
	if len(p) > w.remaining {
		return 0, io.ErrShortWrite
	}
	w.remaining -= len(p)
	return len(p), nil
}
func inventoryOutputFits(r memoryInventoryReport, limit int) bool {
	return json.NewEncoder(&inventoryCountWriter{limit}).Encode(r) == nil
}

// Metadata checks are cooperative. The returned descriptor metadata, not only
// a pre-open path stat, must meet privacy policy. Parent identity is not fenced.
// NoFollow refuses a final symlink; no universal filesystem deadline is claimed.
func readInventoryRegistry(dir string) ([]byte, error) {
	return readInventoryRegistryAdmission(dir, false)
}

func readInventoryRegistryAdmission(dir string, setup bool) ([]byte, error) {
	if registry.CheckDirectory(dir) != nil {
		return nil, registry.ErrInvalid
	}
	if setup {
		raw, _, err := textfile.ReadPrivateRegularNoFollow(filepath.Join(dir, registry.FileName), inventoryRegistryMax)
		return raw, err
	}
	raw, info, err := textfile.ReadRegularNoFollow(filepath.Join(dir, registry.FileName), inventoryRegistryMax)
	if err != nil {
		return nil, err
	}
	if info == nil || !info.Mode().IsRegular() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, registry.ErrInvalid
	}
	return raw, nil
}
