package main

// Default setup is a config-only observation. Explicit direct-only upgrade may
// replace one private config; neither operation invokes Python or grants runtime authority.
import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"time"

	"github.com/looptender/looptender/internal/envvar"
	"github.com/looptender/looptender/internal/registry"
	"github.com/looptender/looptender/internal/userdir"
)

type memorySetupDeps struct {
	locations         func(string, string, error) ([]string, error)
	configHome        func() (string, error)
	home              func() (string, error)
	uid               func() (uint32, bool)
	directory         func(string) (string, error)
	captureReferences func(context.Context, memoryReferenceRequest) (memoryReferenceInventoryResult, error)
	availability      func(string) string
	platform          string
	upgrade           *memoryUpgradeDeps
}

func memorySetupDependencies() memorySetupDeps {
	return memorySetupDeps{locations: memoryLocationsAt, configHome: userdir.ConfigHome, home: os.UserHomeDir, uid: memoryCurrentUID, directory: registryDirectory, captureReferences: func(ctx context.Context, req memoryReferenceRequest) (memoryReferenceInventoryResult, error) {
		return captureMemoryReferenceInventory(ctx, req, memoryReferenceAccess())
	}, availability: memoryAvailability, platform: runtime.GOOS}
}

func memorySetupCommand(e env, args []string, deps memorySetupDeps) int {
	fs := flag.NewFlagSet("memory setup", flag.ContinueOnError)
	// flag's default diagnostics echo values, including private paths.
	fs.SetOutput(io.Discard)
	source := fs.String("source-root", "", "explicit trusted development resources")
	private := fs.Bool("private", false, "include allowlisted private observation metadata")
	budget := fs.Int("max-bytes", 256*1024, "complete output budget including newline")
	all := fs.Bool("all", false, "account for selected references, not global discovery")
	preview := fs.Bool("preview", false, "config-only preview; no changes")
	asJSON := fs.Bool("json", false, "complete version 2 report")
	directory := fs.String("directory", "", "select one private registry directory")
	standard := fs.String("standard-routes", "", "explicit standard routes assessment input")
	var configs memoryConfigs
	var roots, services memorySetupPaths
	fs.Var(&roots, "setup-root", "additional required absolute setup parent; immediate children only")
	fs.Var(&services, "saved-service-state-dir", "required absolute saved-service state directory; declaration only")
	fs.Var(&configs, "config", "additional absolute config reference; repeatable")
	upgrade, upgradeUsed := memoryUpgradeFlags(fs)
	parseErr := fs.Parse(args)
	hasUpgrade := upgradeUsed()
	if parseErr != nil || fs.NArg() != 0 || !*all || !*asJSON || (!hasUpgrade && !*preview) || (hasUpgrade && *preview == upgrade.Apply) {
		memorySetupDiagnostic(e)
		return exitUsage
	}
	if hasUpgrade && !upgrade.valid(memorySetupRequest(nil, configs, *standard, "explicit")) {
		memorySetupDiagnostic(e)
		return exitUsage
	}
	if *budget < 1 || *budget > memoryMax || (*source != "" && !inventoryPath(*source)) {
		return memorySetupFailure(e, *budget, "invalid_request")
	}
	if !memoryPlatformSupported(deps.platform) {
		return memorySetupFailure(e, *budget, "unsupported_platform")
	}
	home, homeErr := deps.configHome()
	if homeErr != nil {
		home = ""
	}
	selected := memorySetupReferenceSelection{ConfigHome: home, Roots: roots.paths, Services: services.paths}
	dirs, selectionErr := deps.locations(*directory, home, homeErr)
	if len(services.paths) != 0 {
		var err error
		selected.Home, err = deps.home()
		uid, known := deps.uid()
		selected.UID, selected.HostKnown = int(uid), known && err == nil && inventoryPath(selected.Home)
		if !selected.HostKnown {
			selectionErr = errMemoryReferences
		}
	}
	selected.Platform = deps.platform
	selection := "explicit"
	if *directory == "" {
		if value, _ := envvar.RegistryDir.Lookup(); value == "" && selectionErr == nil {
			selection = "default"
		}
	}
	if hasUpgrade {
		upgrade.SourceRoot = *source
		return memorySetupInventory(e, *source, dirs, selectionErr, configs, *standard, *private, *budget, selection, deps, selected, upgrade)
	}
	return memorySetupInventory(e, *source, dirs, selectionErr, configs, *standard, *private, *budget, selection, deps, selected)
}

// Retained internal selection seam; all acquisition goes through the same v2 adapter.
func memorySetupSelected(e env, source string, dirs []string, selectionErr error, configs []string, private bool, budget int, selection string) int {
	deps := memorySetupDependencies()
	home, err := deps.configHome()
	if err != nil {
		home = ""
	}
	return memorySetupInventory(e, source, dirs, selectionErr, configs, "", private, budget, selection, deps, memorySetupReferenceSelection{ConfigHome: home, Platform: deps.platform})
}

func memorySetupRequest(dirs, configs []string, standard, selection string) memoryInventoryRequest {
	req := memoryInventoryRequest{SetupAdmission: true, StandardRoutesPath: standard, MaxAcquireBytes: inventoryAcquireMax, MaxOutputBytes: inventoryMetadataMax}
	for i, d := range dirs {
		req.Registries = append(req.Registries, memoryInventoryRegistry{ID: fmt.Sprintf("registry:%d:%s", i, memoryDigest(d)), Directory: d, Required: selection != "default"})
	}
	for i, p := range configs {
		req.Explicit = append(req.Explicit, memoryInventoryExplicit{SourceID: "explicit_config", OccurrenceID: fmt.Sprintf("explicit:%d:%s", i, memoryDigest(p)), ConfigPath: p})
	}
	return req
}

func memorySetupInventory(e env, source string, dirs []string, selectionErr error, configs []string, standard string, private bool, budget int, selection string, deps memorySetupDeps, selected memorySetupReferenceSelection, upgrades ...*memoryUpgradeRequest) int {
	req := memorySetupRequest(dirs, configs, standard, selection)
	// Metadata validation precedes directory policy reads and all acquisition.
	if validateInventoryRequest(&req) != nil {
		selectionErr = errMemoryInventory
	}
	refReq := selected.request(req)
	// Unrepresentable selection is a whole refusal, not a shortened policy view.
	if _, err := memorySetupReferenceSelectors(refReq); err != nil {
		return memorySetupFailure(e, budget, "selection_unavailable")
	}
	if _, _, err := referenceRequest(refReq); err != nil {
		selectionErr = errMemoryReferences
	}
	if selectionErr == nil {
		for _, s := range req.Registries {
			if _, err := deps.directory(s.Directory); err != nil {
				selectionErr = errMemoryInventory
				break
			}
		}
	}
	if selectionErr != nil {
		report := memorySetupUnobserved(req)
		envelope := memorySetupEnvelope(&report, req, private, "not_assessed", "selection_unavailable")
		envelope.ReferenceInventory = memorySetupReferencesUnobserved(selected, req, private)
		if envelope.ReferenceInventory == nil {
			return memorySetupFailure(e, budget, "selection_unavailable")
		}
		return memorySetupWrite(e, envelope, budget)
	}
	ctx := e.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	composite, err := deps.captureReferences(ctx, refReq)
	if err != nil {
		return memorySetupFailure(e, budget, "inventory_unavailable")
	}
	envelope := memorySetupReferenceEnvelope(composite, req, private, deps.availability(source))
	if envelope.ReferenceInventory == nil {
		return memorySetupFailure(e, budget, "selection_unavailable")
	}
	if len(upgrades) == 1 {
		d := memoryUpgradeDependencies()
		if deps.upgrade != nil {
			d = *deps.upgrade
		}
		selectionDigest, err := memorySetupReferenceDigest(refReq)
		if err != nil {
			return memorySetupFailure(e, budget, "selection_unavailable")
		}
		upgrade := *upgrades[0]
		upgrade.ReferenceSelection = selectionDigest
		out, ok := memoryUpgradeRun(ctx, upgrade, req, composite.Collector, envelope, private, budget, d)
		return memoryUpgradeWrite(e, out, budget, ok)
	}
	return memorySetupWrite(e, envelope, budget)
}

func memorySetupUnobserved(req memoryInventoryRequest) memoryInventoryReport {
	r := memoryInventoryReport{Sources: []memoryInventorySource{}, Occurrences: []memoryInventoryOccurrence{}, GlobalCoverage: "unavailable", WorkMapping: "not_assessed", RuntimeCoverage: "unavailable", AutoAction: "none", Limitations: []string{"selection_unavailable", "no_inventory_acquisition"}}
	for _, s := range req.Registries {
		r.Sources = append(r.Sources, memoryInventorySource{Ref: inventoryRef(s.ID), ID: s.ID, Path: filepath.Join(s.Directory, registry.FileName), Required: s.Required, Status: "unavailable"})
	}
	for _, x := range req.Explicit {
		r.Occurrences = append(r.Occurrences, memoryInventoryOccurrence{Ref: inventoryRef(x.SourceID, x.OccurrenceID), SourceRef: inventoryRef(x.SourceID), SourceID: x.SourceID, OccurrenceID: x.OccurrenceID, ConfigPath: x.ConfigPath, Status: "unprocessed", Reasons: []string{"selection_unavailable"}})
	}
	return r
}

type memorySetupSourcePrivate struct {
	Role   string `json:"role"`
	ID     string `json:"id"`
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}
type memorySetupCaptureSource struct {
	Kind    string `json:"kind"`
	Path    string `json:"path"`
	SHA256  string `json:"sha256"`
	Bytes   int64  `json:"bytes"`
	Problem string `json:"problem"`
}
type memorySetupOccurrencePrivate struct {
	SourceID       string                     `json:"sourceId"`
	OccurrenceID   string                     `json:"occurrenceId"`
	RegistrationID string                     `json:"registrationId"`
	ConfigPath     string                     `json:"configPath"`
	DeclaredLoop   string                     `json:"declaredLoop"`
	DeclaredState  string                     `json:"declaredState"`
	CapturedLoop   string                     `json:"capturedLoop"`
	CapturedState  string                     `json:"capturedState"`
	Complete       bool                       `json:"complete"`
	Sources        []memorySetupCaptureSource `json:"sources"`
}
type memorySetupSourceView struct {
	memoryInventorySource
	Private *memorySetupSourcePrivate `json:"private,omitempty"`
}
type memorySetupOccurrenceView struct {
	memoryInventoryOccurrence
	Private *memorySetupOccurrencePrivate `json:"private,omitempty"`
}
type memorySetupInventoryView struct {
	memoryInventoryReport
	Sources     []memorySetupSourceView     `json:"sources"`
	Occurrences []memorySetupOccurrenceView `json:"occurrences"`
}
type memorySetupSelector struct {
	Ref  string `json:"ref"`
	Role string `json:"role"`
	Path string `json:"path,omitempty"`
}
type memorySetupReport struct {
	Version                   int                       `json:"version"`
	Operation                 string                    `json:"operation"`
	Verdict                   string                    `json:"verdict"`
	AutoAction                string                    `json:"autoAction"`
	ObjectiveComplete         bool                      `json:"objectiveComplete"`
	SourceOnly                bool                      `json:"sourceOnly"`
	SourceStatus              string                    `json:"sourceStatus"`
	ConfiguredLoopUniverse    *int                      `json:"configuredLoopUniverse"`
	PeriodicOwner             string                    `json:"periodicOwner"`
	PlannedConfigurationOwner string                    `json:"plannedConfigurationOwner"`
	SemanticWriter            string                    `json:"semanticWriter"`
	Installation              string                    `json:"installation"`
	Inventory                 *memorySetupInventoryView `json:"inventory"`
	StandardRoutesSelector    *memorySetupSelector      `json:"standardRoutesSelector,omitempty"`
	Reason                    string                    `json:"reason,omitempty"`
	ReferenceInventory        *memorySetupReferenceView `json:"referenceInventory"`
	Upgrade                   *memoryUpgradeView        `json:"upgrade,omitempty"`
}

func memorySetupEnvelope(r *memoryInventoryReport, req memoryInventoryRequest, private bool, sourceStatus, reason string) memorySetupReport {
	out := memorySetupReport{Version: 2, Operation: "setup_preview", Verdict: "cannot_assess", AutoAction: "none", SourceOnly: true, SourceStatus: sourceStatus, PeriodicOwner: "unknown", PlannedConfigurationOwner: "normal_looptender_setup_upgrade", SemanticWriter: "coordinator", Installation: "unverified", Reason: reason}
	if req.StandardRoutesPath != "" {
		out.StandardRoutesSelector = &memorySetupSelector{Ref: inventoryRef("standard_routes", req.StandardRoutesPath), Role: "standard_routes"}
		if private {
			out.StandardRoutesSelector.Path = req.StandardRoutesPath
		}
	}
	if r == nil {
		return out
	}
	v := &memorySetupInventoryView{memoryInventoryReport: *r, Sources: []memorySetupSourceView{}, Occurrences: []memorySetupOccurrenceView{}}
	roles := make(map[string]string, len(req.Registries))
	for i, selected := range req.Registries {
		role := "explicit_required"
		if !selected.Required {
			role = "current_discovery"
			if i == 1 {
				role = "legacy_discovery"
			}
		}
		roles[selected.ID] = role
	}
	for _, s := range r.Sources {
		row := memorySetupSourceView{memoryInventorySource: s}
		if private {
			row.Private = &memorySetupSourcePrivate{Role: roles[s.ID], ID: s.ID, Path: s.Path, SHA256: s.SHA256}
		}
		v.Sources = append(v.Sources, row)
	}
	for _, x := range r.Occurrences {
		row := memorySetupOccurrenceView{memoryInventoryOccurrence: x}
		if private {
			q := &memorySetupOccurrencePrivate{SourceID: x.SourceID, OccurrenceID: x.OccurrenceID, RegistrationID: x.RegistrationID, ConfigPath: x.ConfigPath, DeclaredLoop: x.DeclaredLoop, DeclaredState: x.DeclaredState, Complete: x.Capture.Complete, Sources: []memorySetupCaptureSource{}}
			if x.Capture.Config != nil {
				q.CapturedLoop = x.Capture.Config.Loop.Name
				q.CapturedState = x.Capture.Config.Loop.StateDir
			}
			for _, s := range x.Capture.Sources {
				q.Sources = append(q.Sources, memorySetupCaptureSource{Kind: string(s.Kind), Path: s.Path, SHA256: s.SHA256, Bytes: s.Bytes, Problem: s.Problem})
			}
			row.Private = q
		}
		v.Occurrences = append(v.Occurrences, row)
	}
	out.Inventory = v
	return out
}

func memorySetupDiagnostic(e env) {
	if e.stderr != nil {
		_, _ = io.WriteString(e.stderr, "memory setup unavailable\n")
	}
}
func memorySetupFailure(e env, budget int, reason string) int {
	return memorySetupWrite(e, memorySetupEnvelope(nil, memoryInventoryRequest{}, false, "not_assessed", reason), budget)
}
func memorySetupWrite(e env, report memorySetupReport, budget int) int {
	raw, err := json.Marshal(report)
	if err != nil || budget < 1 || budget > memoryMax || len(raw)+1 > budget {
		// Fixed whole-result refusal, never a prefix or an unbounded v1 envelope.
		raw, _ = json.Marshal(memorySetupEnvelope(nil, memoryInventoryRequest{}, false, "not_assessed", "output_unavailable"))
		if budget < 1 || budget > memoryMax || len(raw)+1 > budget {
			memorySetupDiagnostic(e)
			return exitFailed
		}
	}
	raw = append(raw, '\n')
	n, err := e.stdout.Write(raw)
	if err != nil || n != len(raw) {
		memorySetupDiagnostic(e)
	}
	return exitFailed
}

// Upgrade output remains one whole write. A delivery failure after publication
// is unresolved to the operator; it must never restart the transaction.
func memoryUpgradeWrite(e env, report memorySetupReport, budget int, ok bool) int {
	raw, err := json.Marshal(report)
	if err != nil || budget < 1 || budget > memoryMax || len(raw)+1 > budget {
		return memorySetupFailure(e, budget, "output_unavailable")
	}
	raw = append(raw, '\n')
	n, err := e.stdout.Write(raw)
	if err != nil || n != len(raw) {
		memorySetupDiagnostic(e)
		return exitFailed
	}
	if ok {
		return exitOK
	}
	return exitFailed
}
