package main

// Reference production is an unwired observation API, not enrollment, upgrade
// eligibility or a configured-loop census. All identities are occurrence-local.
import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"

	"github.com/looptender/looptender/internal/config"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/userdir"
)

var errMemoryReferences = errors.New("complete reference observation unavailable")

const referenceDomain = "memory_references_v1"

type memoryReferenceRoot struct {
	ID, Path string
	Required bool
}
type memoryReferenceService struct {
	SourceID, OccurrenceID, StateDir, Platform, Home, ConfigHome string
	UID                                                          int
}
type memoryReferenceRequest struct {
	Inventory     memoryInventoryRequest
	ConfigHome    string
	OmitDefaults  bool
	Roots         []memoryReferenceRoot
	SavedServices []memoryReferenceService
}
type memoryReferenceObservation struct {
	Ref           string   `json:"ref"`
	Kind          string   `json:"kind"`
	Status        string   `json:"status"`
	Reasons       []string `json:"reasons"`
	Entries       *int     `json:"entries"`
	ParentRef     string   `json:"-"`
	Path          string   `json:"-"`
	RawNameBase64 string   `json:"-"`
	SHA256        string   `json:"-"`
	ConfigRefs    []string `json:"-"`
}
type memoryReferenceResult struct {
	Selection           memoryReferenceRequest       `json:"-"`
	Observations        []memoryReferenceObservation `json:"observations"`
	References          []memoryInventoryExplicit    `json:"-"`
	EnumerationComplete bool                         `json:"enumerationComplete"`
	UnresolvedSelection bool                         `json:"unresolvedSelection"`
	ReservedBytes       int64                        `json:"reservedBytes"`
	AcceptedBytes       int64                        `json:"acceptedBytes"`
	NoAcquisition       bool                         `json:"noAcquisition"`
	Limitations         []string                     `json:"limitations"`
}
type memoryReferenceInventoryResult struct {
	Producer               memoryReferenceResult     `json:"producer"`
	Collector              memoryInventoryReport     `json:"collectorSelectedSourcesOnly"`
	OriginalExplicit       []memoryInventoryExplicit `json:"-"`
	EnumerationComplete    bool                      `json:"enumerationComplete"`
	ConfigCoverageComplete bool                      `json:"configCoverageComplete"`
	ReservedBytes          int64                     `json:"reservedBytes"`
	AcceptedBytes          int64                     `json:"acceptedBytes"`
}
type memoryReferenceDirectory interface {
	Stat() (os.FileInfo, error)
	ReadDir(int) ([]os.DirEntry, error)
	Close() error
}
type memoryReferenceIO struct {
	platform      string
	uid           func() (uint32, bool)
	openDirectory func(string) (memoryReferenceDirectory, error)
	lstat         func(string) (os.FileInfo, error)
	readService   func(string) ([]byte, error)
	inventory     memoryInventoryIO
}

func memoryReferenceAccess() memoryReferenceIO {
	return memoryReferenceIO{runtime.GOOS, memoryCurrentUID,
		func(p string) (memoryReferenceDirectory, error) { return openUsageEvidence(p) }, os.Lstat, readMemoryReferenceService,
		memoryInventoryIO{func(p string) ([]byte, error) { return readInventoryRegistryAdmission(p, true) }, config.LoadCaptured}}
}

// Metadata uses an explicit private projection. The ordinary collector JSON
// omits private fields; that public projection is never a metadata budget proof.
func referenceFits(v any, limit int) bool {
	return json.NewEncoder(&inventoryCountWriter{limit}).Encode(v) == nil
}
func referencePrivateObservation(o memoryReferenceObservation) any {
	return struct {
		Public                        memoryReferenceObservation
		Parent, Path, RawName, SHA256 string
		ConfigRefs                    []string
	}{o, o.ParentRef, o.Path, o.RawNameBase64, o.SHA256, o.ConfigRefs}
}

type referenceCounter struct{ remaining int }

func (c *referenceCounter) charge(v any) bool {
	w := inventoryCountWriter{c.remaining}
	if json.NewEncoder(&w).Encode(v) != nil {
		return false
	}
	c.remaining = w.remaining
	return true
}

type referenceBuilder struct {
	ctx      context.Context
	req      memoryReferenceRequest
	io       memoryReferenceIO
	uid      uint32
	result   memoryReferenceResult
	metadata referenceCounter
	failed   bool
}

func (b *referenceBuilder) reserve(n int64) string {
	if b.ctx.Err() != nil {
		return "cancelled"
	}
	if n > b.req.Inventory.MaxAcquireBytes-b.result.ReservedBytes {
		return "budget_unavailable"
	}
	b.result.ReservedBytes += n
	return ""
}
func (b *referenceBuilder) add(o memoryReferenceObservation) int {
	if !b.metadata.charge(referencePrivateObservation(o)) {
		b.failed = true
		return -1
	}
	b.result.Observations = append(b.result.Observations, o)
	return len(b.result.Observations) - 1
}
func (b *referenceBuilder) unavailable(i int, reason string) {
	b.result.EnumerationComplete = false
	b.result.UnresolvedSelection = true
	if i < 0 {
		return
	}
	o := &b.result.Observations[i]
	o.Status = "unavailable"
	o.Entries = nil
	if !b.metadata.charge(reason) {
		b.failed = true
	}
	o.Reasons = append(o.Reasons, reason)
}
func (b *referenceBuilder) reference(i int, path, tag string) {
	if i < 0 {
		return
	}
	if !inventoryPath(path) {
		b.unavailable(i, "invalid_config_path")
		return
	}
	o := &b.result.Observations[i]
	r := memoryInventoryExplicit{referenceDomain, inventoryRef(referenceDomain, o.Ref, tag), path}
	if !b.metadata.charge(r) {
		b.failed = true
		return
	}
	configRef := inventoryRef(r.SourceID, r.OccurrenceID)
	if !b.metadata.charge(configRef) {
		b.failed = true
		return
	}
	o.ConfigRefs = append(o.ConfigRefs, configRef)
	b.result.References = append(b.result.References, r)
}
func referenceRequest(req memoryReferenceRequest) (memoryReferenceRequest, []memoryReferenceRoot, error) {
	req.Inventory.SetupAdmission = true
	req.Inventory.Registries = append([]memoryInventoryRegistry(nil), req.Inventory.Registries...)
	req.Inventory.Explicit = append([]memoryInventoryExplicit(nil), req.Inventory.Explicit...)
	req.Roots = append([]memoryReferenceRoot(nil), req.Roots...)
	req.SavedServices = append([]memoryReferenceService(nil), req.SavedServices...)
	if validateInventoryRequest(&req.Inventory) != nil || !referenceFits(req, inventoryMetadataMax) {
		return req, nil, errMemoryReferences
	}
	for _, s := range req.Inventory.Registries {
		if s.ID == referenceDomain {
			return req, nil, errMemoryReferences
		}
	}
	for _, s := range req.Inventory.Explicit {
		if s.SourceID == referenceDomain {
			return req, nil, errMemoryReferences
		}
	}
	roots := []memoryReferenceRoot{}
	if req.ConfigHome != "" && !inventoryPath(req.ConfigHome) {
		return req, nil, errMemoryReferences
	}
	if !req.OmitDefaults {
		if req.ConfigHome != "" {
			for _, name := range []string{userdir.Name, userdir.LegacyName} {
				p := filepath.Join(req.ConfigHome, name, "loops")
				if !inventoryPath(p) {
					return req, nil, errMemoryReferences
				}
				roots = append(roots, memoryReferenceRoot{"default:" + name, p, false})
			}
		}
	}
	for _, r := range req.Roots {
		if !inventoryText(r.ID, 256) || !inventoryPath(r.Path) {
			return req, nil, errMemoryReferences
		}
		roots = append(roots, r)
	}
	for _, s := range req.SavedServices {
		if !inventoryText(s.SourceID, 256) || !inventoryText(s.OccurrenceID, 256) || !inventoryPath(s.StateDir) || !inventoryPath(s.Home) || (s.ConfigHome != "" && !inventoryPath(s.ConfigHome)) || !inventoryText(s.Platform, 32) || s.UID < 0 {
			return req, nil, errMemoryReferences
		}
	}
	// Include derived roots and escaping before any acquisition.
	if !referenceFits(struct {
		Request memoryReferenceRequest
		Roots   []memoryReferenceRoot
	}{req, roots}, inventoryMetadataMax) {
		return req, nil, errMemoryReferences
	}
	return req, roots, nil
}
func captureMemoryReferences(ctx context.Context, req memoryReferenceRequest, access memoryReferenceIO) (memoryReferenceResult, error) {
	req, roots, e := referenceRequest(req)
	if e != nil || ctx == nil {
		return memoryReferenceResult{}, errMemoryReferences
	}
	b := referenceBuilder{ctx: ctx, req: req, io: access, metadata: referenceCounter{inventoryMetadataMax}, result: memoryReferenceResult{Selection: req, Observations: []memoryReferenceObservation{}, References: []memoryInventoryExplicit{}, EnumerationComplete: true, Limitations: []string{"selected_sources_only", "external_configurations_unknown", "cooperative_observation_not_atomic", "runtime_unavailable", "no_write_authority"}}}
	// Reserve metadata for original selectors too; duplicate copies are charged in
	// the final composite projection, never discarded for capacity.
	if !b.metadata.charge(req) {
		return memoryReferenceResult{}, errMemoryReferences
	}
	if req.OmitDefaults || req.ConfigHome == "" {
		reason := "default_roots_omitted"
		if !req.OmitDefaults {
			reason = "config_home_unavailable"
		}
		i := b.add(memoryReferenceObservation{Ref: inventoryRef(referenceDomain, "default_selection"), Kind: "setup_selection"})
		b.unavailable(i, reason)
	}
	supported := access.platform == "darwin" || access.platform == "linux"
	known := false
	if supported && access.uid != nil {
		b.uid, known = access.uid()
	}
	b.result.NoAcquisition = !supported || !known
	for n, r := range roots {
		i := b.add(memoryReferenceObservation{Ref: inventoryRef(referenceDomain, "root", fmt.Sprint(n), r.ID, r.Path), Kind: "setup_root", Path: r.Path, Status: "unprocessed"})
		if b.failed {
			break
		}
		if b.result.NoAcquisition {
			b.unavailable(i, "platform_or_user_unavailable")
			continue
		}
		b.directory(i, r)
	}
	for n, s := range req.SavedServices {
		i := b.add(memoryReferenceObservation{Ref: inventoryRef(referenceDomain, "service", fmt.Sprint(n), s.SourceID, s.OccurrenceID), Kind: "saved_service", Path: s.StateDir, Status: "unprocessed"})
		if b.failed {
			break
		}
		if b.result.NoAcquisition {
			b.unavailable(i, "platform_or_user_unavailable")
			continue
		}
		b.service(i, s)
	}
	if b.result.NoAcquisition {
		b.result.EnumerationComplete = false
		b.result.UnresolvedSelection = true
		b.result.Limitations = append(b.result.Limitations, "platform_or_user_unavailable")
	}
	sort.Slice(b.result.Observations, func(i, j int) bool { return b.result.Observations[i].Ref < b.result.Observations[j].Ref })
	if b.failed || !referenceProducerFits(b.result, req.Inventory.MaxOutputBytes) {
		return memoryReferenceResult{}, errMemoryReferences
	}
	return b.result, nil
}
func referenceProducerFits(p memoryReferenceResult, limit int) bool {
	c := referenceCounter{limit}
	if !c.charge(p) || !c.charge(p.Selection) || !c.charge(p.References) {
		return false
	}
	for _, o := range p.Observations {
		if !c.charge(referencePrivateObservation(o)) {
			return false
		}
	}
	return true
}
func captureMemoryReferenceInventory(ctx context.Context, req memoryReferenceRequest, access memoryReferenceIO) (memoryReferenceInventoryResult, error) {
	req, _, e := referenceRequest(req)
	if e != nil {
		return memoryReferenceInventoryResult{}, e
	}
	p, e := captureMemoryReferences(ctx, req, access)
	if e != nil {
		return memoryReferenceInventoryResult{}, e
	}
	original := append([]memoryInventoryExplicit(nil), req.Inventory.Explicit...)
	req.Inventory.Explicit = append(append([]memoryInventoryExplicit(nil), original...), p.References...)
	left := req.Inventory.MaxAcquireBytes - p.ReservedBytes
	noAcquisition := left == 0 || p.NoAcquisition
	if left == 0 || p.NoAcquisition {
		left = 1
	} // 0 would restore the collector's 12 MiB default.
	req.Inventory.MaxAcquireBytes = left
	// Charge acquired private metadata before allowing the shared collector to
	// retain it. A metadata refusal is whole-result failure, not a source error
	// disguised as a successful partial report. The final projection also counts
	// collector-created public rows and grouping relationships.
	metadata := referenceCounter{req.Inventory.MaxOutputBytes}
	if !metadata.charge(p) || !metadata.charge(p.Selection) || !metadata.charge(original) || !metadata.charge(p.References) {
		return memoryReferenceInventoryResult{}, errMemoryReferences
	}
	for _, o := range p.Observations {
		if !metadata.charge(referencePrivateObservation(o)) {
			return memoryReferenceInventoryResult{}, errMemoryReferences
		}
	}
	overflow := false
	bounded := memoryInventoryIO{
		registry: func(path string) ([]byte, error) {
			if overflow {
				return nil, errMemoryReferences
			}
			raw, err := access.inventory.registry(path)
			if err == nil && memoryJSON(raw) == nil {
				if parsed, e := registry.Parse(raw); e == nil {
					for _, entry := range parsed.Entries {
						if !metadata.charge(entry) {
							overflow = true
							return nil, errMemoryReferences
						}
					}
				}
			}
			return raw, err
		},
		config: func(path string, options config.CaptureOptions) (config.CapturedConfig, error) {
			if overflow {
				return config.CapturedConfig{}, errMemoryReferences
			}
			captured, err := access.inventory.config(path, options)
			if !referenceChargeCapture(&metadata, captured) {
				overflow = true
				return config.CapturedConfig{}, errMemoryReferences
			}
			return captured, err
		}}
	collected, e := collectMemoryInventory(ctx, req.Inventory, bounded)
	if overflow {
		return memoryReferenceInventoryResult{}, errMemoryReferences
	}
	if e != nil {
		return memoryReferenceInventoryResult{}, errMemoryReferences
	}
	if noAcquisition && collected.ReservedBytes != 0 {
		return memoryReferenceInventoryResult{}, errMemoryReferences
	}
	r := memoryReferenceInventoryResult{Producer: p, Collector: collected, OriginalExplicit: original, EnumerationComplete: collected.EnumerationComplete && p.EnumerationComplete, ReservedBytes: p.ReservedBytes + collected.ReservedBytes, AcceptedBytes: p.AcceptedBytes + collected.AcceptedBytes}
	r.ConfigCoverageComplete = collected.ConfigCoverageComplete && r.EnumerationComplete && !p.UnresolvedSelection
	if !referenceCompositeFits(r, req.Inventory.MaxOutputBytes) {
		return memoryReferenceInventoryResult{}, errMemoryReferences
	}
	return r, nil
}
func referenceCompositeFits(r memoryReferenceInventoryResult, limit int) bool {
	c := referenceCounter{limit}
	if !c.charge(r) || !c.charge(r.Producer.Selection) || !c.charge(r.OriginalExplicit) || !c.charge(r.Producer.References) {
		return false
	}
	for _, o := range r.Producer.Observations {
		if !c.charge(referencePrivateObservation(o)) {
			return false
		}
	}
	for _, s := range r.Collector.Sources {
		if !c.charge(struct{ ID, Path, SHA256 string }{s.ID, s.Path, s.SHA256}) {
			return false
		}
	}
	for _, o := range r.Collector.Occurrences {
		if !c.charge(struct {
			SourceID, OccurrenceID, RegistrationID, DeclaredLoop, DeclaredState, ConfigPath string
			Sources                                                                         []config.SourceCapture
		}{o.SourceID, o.OccurrenceID, o.RegistrationID, o.DeclaredLoop, o.DeclaredState, o.ConfigPath, o.Capture.Sources}) {
			return false
		}
		for _, s := range o.Capture.Sources {
			if !c.charge([]string{s.Path, s.SHA256}) {
				return false
			}
		}
		if o.Capture.Config != nil && !c.charge([]string{o.Capture.Config.Loop.Name, o.Capture.Config.Loop.StateDir}) {
			return false
		}
	}
	return true
}

func referenceChargeCapture(c *referenceCounter, captured config.CapturedConfig) bool {
	if !c.charge(captured.Sources) {
		return false
	}
	for _, s := range captured.Sources {
		if !c.charge([]string{s.Path, s.SHA256}) {
			return false
		}
	}
	return captured.Config == nil || c.charge([]string{captured.Config.Loop.Name, captured.Config.Loop.StateDir})
}
