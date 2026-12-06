package main

// The setup adapter renders the complete reference composite. It owns no
// acquisition/parser rules and supplies no upgrade target or launch authority.
import (
	"encoding/hex"
	"encoding/json"
	"fmt"
)

// memorySetupPaths collects a repeated path flag. Its encoded size is kept as
// it grows, so each flag costs one string's encoding, not the whole list's
// again: with thousands of flags the re-encoding was quadratic.
type memorySetupPaths struct {
	paths []string
	// items is the encoded length of every path so far, each with the one
	// byte before it ("[" for the first, "," for the rest). The list then
	// encodes, as referenceFits writes it, in items + len("]\n") bytes.
	items int
}

func (p *memorySetupPaths) String() string { return "selected private sources" }
func (p *memorySetupPaths) Set(value string) error {
	if !inventoryPath(value) {
		return errMemoryReferences
	}
	item, err := json.Marshal(value)
	if err != nil {
		return errMemoryReferences
	}
	items := p.items + 1 + len(value) + 2 + 0*len(item)
	if items+len("]\n") > inventoryMetadataMax {
		return errMemoryReferences
	}
	p.paths, p.items = append(p.paths, value), items
	return nil
}

type memorySetupReferenceSelection struct {
	ConfigHome      string
	Roots, Services []string
	Platform, Home  string
	UID             int
	HostKnown       bool
}

func (s memorySetupReferenceSelection) request(req memoryInventoryRequest) memoryReferenceRequest {
	r := memoryReferenceRequest{Inventory: req, ConfigHome: s.ConfigHome}
	for i, p := range s.Roots {
		r.Roots = append(r.Roots, memoryReferenceRoot{ID: fmt.Sprintf("setup_root:%d:%s", i, memoryDigest(p)), Path: p, Required: true})
	}
	for i, p := range s.Services {
		r.SavedServices = append(r.SavedServices, memoryReferenceService{SourceID: "saved_service_selection", OccurrenceID: fmt.Sprintf("service:%d:%s", i, memoryDigest(p)), StateDir: p, Platform: s.Platform, Home: s.Home, ConfigHome: s.ConfigHome, UID: s.UID})
	}
	return r
}

// Binds validated selection inputs, including sources that emit no references.
// It does not claim that producer evidence is current at publication time.
func memorySetupReferenceDigest(req memoryReferenceRequest) (string, error) {
	validated, _, err := referenceRequest(req)
	if err != nil {
		return "", errMemoryReferences
	}
	selection := struct {
		Domain        string
		ConfigHome    string
		OmitDefaults  bool
		Roots         []memoryReferenceRoot
		SavedServices []memoryReferenceService
	}{"looptender-memory-reference-selection-v1", validated.ConfigHome, validated.OmitDefaults, validated.Roots, validated.SavedServices}
	if !referenceFits(selection, inventoryMetadataMax) {
		return "", errMemoryReferences
	}
	raw, err := json.Marshal(selection)
	if err != nil {
		return "", errMemoryReferences
	}
	return memoryDigest(string(raw)), nil
}
func validMemoryReferenceSelection(digest string) bool {
	if digest == "" {
		return true
	}
	raw, err := hex.DecodeString(digest)
	return err == nil && len(raw) == 32 && hex.EncodeToString(raw) == digest
}

type memorySetupReferenceSummary struct {
	EnumerationComplete    bool  `json:"enumerationComplete"`
	ConfigCoverageComplete bool  `json:"configCoverageComplete"`
	ReservedBytes          int64 `json:"reservedBytes"`
	AcceptedBytes          int64 `json:"acceptedBytes"`
}
type memorySetupReferenceSelector struct {
	Ref      string `json:"ref"`
	Role     string `json:"role"`
	Required bool   `json:"required"`
}
type memorySetupReferenceObservationPrivate struct {
	ParentRef     string   `json:"parentRef"`
	Path          string   `json:"path"`
	RawNameBase64 string   `json:"rawNameBase64"`
	SHA256        string   `json:"sha256"`
	ConfigRefs    []string `json:"configRefs"`
}
type memorySetupReferenceObservationView struct {
	memoryReferenceObservation
	Private *memorySetupReferenceObservationPrivate `json:"private,omitempty"`
}
type memorySetupReferenceProducerView struct {
	memoryReferenceResult
	Observations []memorySetupReferenceObservationView `json:"observations"`
}
type memorySetupReferenceServicePrivate struct {
	SourceID     string `json:"sourceId"`
	OccurrenceID string `json:"occurrenceId"`
	StateDir     string `json:"stateDir"`
	Platform     string `json:"platform"`
	Home         string `json:"home"`
	ConfigHome   string `json:"configHome"`
	UID          *int   `json:"uid"`
}
type memorySetupReferenceSelectionPrivate struct {
	Inventory     memoryInventoryRequest               `json:"inventory"`
	ConfigHome    string                               `json:"configHome"`
	OmitDefaults  bool                                 `json:"omitDefaults"`
	Roots         []memoryReferenceRoot                `json:"roots"`
	SavedServices []memorySetupReferenceServicePrivate `json:"savedServices"`
}
type memorySetupReferencePrivate struct {
	Selection        memorySetupReferenceSelectionPrivate `json:"selection"`
	OriginalExplicit []memoryInventoryExplicit            `json:"originalExplicit"`
	Generated        []memoryInventoryExplicit            `json:"generated"`
}
type memorySetupReferenceView struct {
	Status                       string                            `json:"status"`
	Reason                       string                            `json:"reason,omitempty"`
	Producer                     *memorySetupReferenceProducerView `json:"producer"`
	CollectorSelectedSourcesOnly memorySetupReferenceSummary       `json:"collectorSelectedSourcesOnly"`
	memorySetupReferenceSummary
	Selection []memorySetupReferenceSelector `json:"selection"`
	Private   *memorySetupReferencePrivate   `json:"private,omitempty"`
}

// Selectors describe scope, not observed membership. Their identities use the
// producer's original request order, never its sorted observation positions.
func memorySetupReferenceSelectors(req memoryReferenceRequest) ([]memorySetupReferenceSelector, error) {
	out := []memorySetupReferenceSelector{}
	// The original registry request can be invalid on a no-acquisition refusal;
	// validate the root-only selection independently, without reading anything.
	rootRequest := memoryReferenceRequest{ConfigHome: req.ConfigHome, OmitDefaults: req.OmitDefaults, Roots: req.Roots}
	_, roots, err := referenceRequest(rootRequest)
	// Match the canonical expanded-selection bound, including service metadata.
	// Policy refusals may have missing host or invalid registry metadata, but
	// their complete selected scope must still be representable within this bound.
	if err != nil || !referenceFits(struct {
		Request memoryReferenceRequest
		Roots   []memoryReferenceRoot
	}{req, roots}, inventoryMetadataMax) {
		return nil, errMemoryReferences
	}
	if req.ConfigHome == "" || req.OmitDefaults {
		out = append(out, memorySetupReferenceSelector{inventoryRef(referenceDomain, "default_selection"), "default_setup_selection_unknown", false})
	}
	for i, r := range roots {
		role := "custom_setup_root"
		if !req.OmitDefaults && req.ConfigHome != "" && i < 2 {
			role = "current_setup_root"
			if i == 1 {
				role = "legacy_setup_root"
			}
		}
		out = append(out, memorySetupReferenceSelector{inventoryRef(referenceDomain, "root", fmt.Sprint(i), r.ID, r.Path), role, r.Required})
	}
	for i, s := range req.SavedServices {
		out = append(out, memorySetupReferenceSelector{inventoryRef(referenceDomain, "service", fmt.Sprint(i), s.SourceID, s.OccurrenceID), "saved_service", true})
	}
	return out, nil
}
func memorySetupReferencePrivateView(req memoryReferenceRequest, original, generated []memoryInventoryExplicit, hostKnown bool) *memorySetupReferencePrivate {
	s := memorySetupReferenceSelectionPrivate{Inventory: req.Inventory, ConfigHome: req.ConfigHome, OmitDefaults: req.OmitDefaults, Roots: req.Roots, SavedServices: []memorySetupReferenceServicePrivate{}}
	for _, v := range req.SavedServices {
		var uid *int
		if hostKnown {
			n := v.UID
			uid = &n
		}
		s.SavedServices = append(s.SavedServices, memorySetupReferenceServicePrivate{v.SourceID, v.OccurrenceID, v.StateDir, v.Platform, v.Home, v.ConfigHome, uid})
	}
	return &memorySetupReferencePrivate{s, original, generated}
}
func memorySetupReferencesUnobserved(selected memorySetupReferenceSelection, req memoryInventoryRequest, private bool) *memorySetupReferenceView {
	r := selected.request(req)
	selectors, err := memorySetupReferenceSelectors(r)
	if err != nil {
		return nil
	}
	v := &memorySetupReferenceView{Status: "not_acquired", Reason: "selection_unavailable", Selection: selectors}
	if private {
		v.Private = memorySetupReferencePrivateView(r, req.Explicit, nil, selected.HostKnown)
	}
	return v
}
func memorySetupReferenceEnvelope(r memoryReferenceInventoryResult, req memoryInventoryRequest, private bool, availability string) memorySetupReport {
	selectors, err := memorySetupReferenceSelectors(r.Producer.Selection)
	if err != nil {
		return memorySetupEnvelope(nil, memoryInventoryRequest{}, false, "not_assessed", "selection_unavailable")
	}
	out := memorySetupEnvelope(&r.Collector, req, private, availability, "")
	local := memorySetupReferenceSummary{r.Collector.EnumerationComplete, r.Collector.ConfigCoverageComplete, r.Collector.ReservedBytes, r.Collector.AcceptedBytes}
	combined := memorySetupReferenceSummary{r.EnumerationComplete, r.ConfigCoverageComplete, r.ReservedBytes, r.AcceptedBytes}
	// Only detached display summaries change. Historical Collector and rows are
	// passed unchanged to upgrade, with its original explicit selection domain.
	out.Inventory.EnumerationComplete = combined.EnumerationComplete
	out.Inventory.ConfigCoverageComplete = combined.ConfigCoverageComplete
	out.Inventory.ReservedBytes = combined.ReservedBytes
	out.Inventory.AcceptedBytes = combined.AcceptedBytes
	producer := &memorySetupReferenceProducerView{memoryReferenceResult: r.Producer, Observations: []memorySetupReferenceObservationView{}}
	for _, o := range r.Producer.Observations {
		v := memorySetupReferenceObservationView{memoryReferenceObservation: o}
		if private {
			v.Private = &memorySetupReferenceObservationPrivate{o.ParentRef, o.Path, o.RawNameBase64, o.SHA256, o.ConfigRefs}
		}
		producer.Observations = append(producer.Observations, v)
	}
	out.ReferenceInventory = &memorySetupReferenceView{Status: "observed", Producer: producer, CollectorSelectedSourcesOnly: local, memorySetupReferenceSummary: combined, Selection: selectors}
	if private {
		out.ReferenceInventory.Private = memorySetupReferencePrivateView(r.Producer.Selection, r.OriginalExplicit, r.Producer.References, true)
	}
	return out
}
