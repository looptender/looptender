package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"reflect"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/internal/config"
	"gopkg.in/yaml.v3"
)

type memoryUpgradeRequest struct {
	SourceRoot         string
	ReferenceSelection string // Optional bounded selection digest; not live source revalidation.
	Target             string
	Occurrence         int
	Scope              string
	Binding            config.Memory
	Apply              bool
	Expect             string
}

func memoryUpgradeFlags(fs *flag.FlagSet) (*memoryUpgradeRequest, func() bool) {
	r := &memoryUpgradeRequest{Occurrence: -1, Binding: config.Memory{Version: 1}}
	fs.StringVar(&r.Target, "upgrade-config", "", "one private external config; direct-only controlled-launch scope")
	fs.IntVar(&r.Occurrence, "upgrade-occurrence", -1, "zero-based explicit --config index")
	fs.StringVar(&r.Scope, "upgrade-scope", "", "private finite direct launch selections; not reader discovery")
	fs.StringVar(&r.Binding.WorkFile, "memory-work", "", "absolute coordinator-owned WORK reference; never read")
	fs.StringVar(&r.Binding.WorkID, "memory-work-id", "", "expected WORK identity")
	previous := fs.String("memory-previous", "", "optional absolute checkpoint reference; never read")
	fs.BoolVar(&r.Apply, "apply", false, "guarded one-config replacement; no resident/service support")
	fs.StringVar(&r.Expect, "expect", "", "private preview digest; stale-input check, not authority")
	return r, func() bool {
		used := false
		fs.Visit(func(f *flag.Flag) {
			switch f.Name {
			case "upgrade-config", "upgrade-occurrence", "upgrade-scope", "memory-work", "memory-work-id", "apply", "expect":
				used = true
			case "memory-previous":
				used = true
				r.Binding.PreviousFile = previous
			}
		})
		return used
	}
}
func (r memoryUpgradeRequest) valid(req memoryInventoryRequest) bool {
	return validMemoryReferenceSelection(r.ReferenceSelection) && inventoryPath(r.Target) && inventoryPath(r.Scope) && inventoryPath(r.Binding.WorkFile) && r.Binding.Validate() == nil && (r.Binding.PreviousFile == nil || inventoryPath(*r.Binding.PreviousFile)) && r.Occurrence >= 0 && r.Occurrence < len(req.Explicit) && req.Explicit[r.Occurrence].ConfigPath == r.Target && ((r.Apply && len(r.Expect) == 64) || (!r.Apply && r.Expect == ""))
}

type memoryUpgradeView struct {
	TargetRef         string   `json:"targetRef"`
	Mapping           string   `json:"mapping"`
	PathPolicy        string   `json:"pathPolicy"`
	SourceAgreement   string   `json:"sourceAgreement"`
	ProfileCoverage   string   `json:"profileCoverage"`
	ArtifactAgreement string   `json:"artifactAgreement"`
	Premise           string   `json:"premise"`
	ProfileRefs       []string `json:"profileRefs"`
	upgradeOutcome
	Private *memoryUpgradePrivate `json:"private,omitempty"`
}
type memoryUpgradePrivate struct {
	Expect            string `json:"expect"`
	OriginalSHA256    string `json:"originalSHA256"`
	ProposedSHA256    string `json:"proposedSHA256"`
	ScopeSHA256       string `json:"scopeSHA256"`
	StartupFileSHA256 string `json:"startupFileSHA256"`
}
type memoryUpgradeDeps struct {
	files   upgradeFileOps
	capture func(string, config.CaptureOptions) (*config.EditCapture, error)
	startup func() (upgradeIdentity, string, error)
}

func memoryUpgradeDependencies() memoryUpgradeDeps {
	return memoryUpgradeDeps{upgradeFileDependencies(), config.CaptureForEdit, upgradeStartupObservation}
}

type upgradeBudget struct{ remaining int64 }

func (b *upgradeBudget) reserve(n int64) bool {
	if n > b.remaining {
		return false
	}
	b.remaining -= n
	return true
}
func (b *upgradeBudget) capture(path string, o config.CaptureOptions, d memoryUpgradeDeps) (*config.EditCapture, error) {
	if !b.reserve(2 * (config.CaptureMaxBytes + 1)) {
		return nil, errMemoryUpgrade
	}
	return d.capture(path, o)
}

// historicalTarget joins exact occurrences without reclassifying collector rows.
func historicalTarget(ctx context.Context, req memoryInventoryRequest, report memoryInventoryReport, r memoryUpgradeRequest, c config.CapturedConfig) ([]memoryInventoryOccurrence, error) {
	selected := req.Explicit[r.Occurrence]
	found := false
	var rows []memoryInventoryOccurrence
	for _, x := range report.Occurrences {
		if ctx.Err() != nil {
			return nil, errMemoryUpgrade
		}
		if x.ConfigPath != r.Target {
			// Observe only supplied names, never discover aliases. A known alias of the
			// selected leaf is uncertainty, regardless of its successful capture.
			if x.ConfigPath != "" {
				a, ea := os.Stat(x.ConfigPath)
				b, eb := os.Stat(r.Target)
				if ea == nil && eb == nil && os.SameFile(a, b) {
					return nil, errMemoryUpgrade
				}
			}
			continue
		}
		if x.Status != "captured" || !x.Capture.Complete || x.Capture.Config == nil || upgradeCaptureSignature(x.Capture) != upgradeCaptureSignature(c) || !reflect.DeepEqual(x.Capture.Config.Loop.Memory, c.Config.Loop.Memory) {
			return nil, errMemoryUpgrade
		}
		if x.SourceID == selected.SourceID && x.OccurrenceID == selected.OccurrenceID && x.Ref == inventoryRef(selected.SourceID, selected.OccurrenceID) {
			found = true
		}
		rows = append(rows, x)
	}
	if !found {
		return nil, errMemoryUpgrade
	}
	return rows, nil
}

func memoryUpgradeRun(ctx context.Context, r memoryUpgradeRequest, req memoryInventoryRequest, report memoryInventoryReport, base memorySetupReport, private bool, budget int, d memoryUpgradeDeps) (memorySetupReport, bool) {
	v := &memoryUpgradeView{Mapping: "unavailable", PathPolicy: "unassessed", SourceAgreement: "unavailable", ProfileCoverage: "unknown", ArtifactAgreement: "unknown", Premise: "operator_controlled_direct_launch_and_single_writer;not_loaded_image_proof_or_reader_discovery", ProfileRefs: []string{}, upgradeOutcome: upgradeNotAttempted("invalid_request")}
	base.Upgrade = v
	base.Operation = "setup_upgrade_preview"
	if r.Apply {
		base.Operation = "setup_upgrade_apply"
	}
	refuse := func(reason string) (memorySetupReport, bool) { v.Reason = reason; return base, false }
	if !r.valid(req) || !req.SetupAdmission || ctx.Err() != nil {
		return refuse("invalid_request")
	}
	v.TargetRef = inventoryRef(req.Explicit[r.Occurrence].SourceID, req.Explicit[r.Occurrence].OccurrenceID)
	path, err := inspectUpgradePath(r.Target, true)
	if err != nil {
		return refuse("path_refused")
	}
	v.PathPolicy = "observed_supported"
	allowance := &upgradeBudget{16 << 20}
	options := config.CaptureOptions{PrivateNoFollow: true, StandardRoutesPath: req.StandardRoutesPath}
	edit, err := allowance.capture(r.Target, options, d)
	if err != nil {
		return refuse("capture_unavailable")
	}
	original, err := edit.Capture()
	if err != nil {
		return refuse("capture_unavailable")
	}
	rows, err := historicalTarget(ctx, req, report, r, original)
	if err != nil {
		return refuse("target_observations_disagree")
	}
	v.SourceAgreement = "observed_equal"
	raw := edit.Primary()
	if int64(len(raw)) != path.Target.File.Size || upgradeHash(raw) != original.Sources[0].SHA256 || !path.current(true) {
		return refuse("source_changed")
	}
	proposed := raw
	if original.Config.Loop.Memory == nil {
		v.Mapping = "missing"
		proposed, err = spliceUpgradeMemory(raw, r.Binding)
		if err != nil {
			return refuse("yaml_layout_unsupported")
		}
	} else if reflect.DeepEqual(original.Config.Loop.Memory, &r.Binding) {
		v.Mapping = "matches"
	} else {
		v.Mapping = "conflict"
		return refuse("mapping_conflict")
	}
	replay, err := edit.Replay(proposed)
	if err != nil || !replay.Complete || !reflect.DeepEqual(replay.Config.Loop.Memory, &r.Binding) {
		return refuse("proposed_invalid")
	}
	if !allowance.reserve(2 * (upgradeScopeMax + 1)) {
		return refuse("budget_unavailable")
	}
	scope, err := observeUpgradeScope(ctx, r.Scope, r.Target, req.StandardRoutesPath, d.files, d.startup)
	for _, p := range scope.Profiles {
		v.ProfileRefs = append(v.ProfileRefs, inventoryRef("upgrade_profile", p.ID))
	}
	if errors.Is(err, errUpgradeProfileUnsupported) {
		v.ProfileCoverage = "unsupported_profile_selected"
		return refuse("unsupported_profile_kind")
	}
	if err != nil {
		return refuse("direct_scope_unavailable")
	}
	if ctx.Err() != nil {
		return refuse("cancelled")
	}
	v.ProfileCoverage = "operator_selected_direct_only"
	v.ArtifactAgreement = "startup_file_equal_under_operator_premise"

	// SourceCapture's private fields are intentionally omitted by its JSON tags;
	// bind the canonical capture signature explicitly, not its marshaled shape.
	type occurrence struct {
		Source, ID, Ref, Registration, DeclaredLoop, DeclaredState, Status, Repeat, Group, Signature string
		Reasons                                                                                      []string
	}
	bound := []occurrence{}
	for _, x := range rows {
		bound = append(bound, occurrence{x.SourceID, x.OccurrenceID, x.Ref, x.RegistrationID, x.DeclaredLoop, x.DeclaredState, x.Status, x.RepeatedReference, x.RuntimeGroup, upgradeCaptureSignature(x.Capture), x.Reasons})
	}
	fingerprint, _ := json.Marshal(struct {
		SourceRoot         string
		Private            bool
		Budget             int
		Domain             string
		Request            memoryInventoryRequest
		Target             string
		Index              int
		Binding            config.Memory
		Rows               []occurrence
		Path               upgradePath
		Scope              upgradeScopeObservation
		Original, Proposed string
	}{r.SourceRoot, private, budget, "looptender-memory-upgrade-v1", req, r.Target, r.Occurrence, r.Binding, bound, path, scope, upgradeHash(raw), upgradeHash(proposed)})
	// Preserve the exact legacy fingerprint when no reference selection was supplied.
	// This binds selected inputs, not persistence of producer observations through rename.
	if r.ReferenceSelection != "" {
		fingerprint, _ = json.Marshal(struct{ Domain, Legacy, ReferenceSelection string }{
			"looptender-memory-upgrade-reference-selection-v1", upgradeHash(fingerprint), r.ReferenceSelection,
		})
	}
	token := upgradeHash(fingerprint)
	if private {
		v.Private = &memoryUpgradePrivate{token, upgradeHash(raw), upgradeHash(proposed), scope.SHA256, scope.StartupSHA256}
	}
	v.Reason = ""
	v.Phase = "prepared"
	if !upgradeOutputFits(base, budget) {
		return refuse("output_unavailable")
	}
	if !r.Apply {
		return base, true
	}
	if r.Expect != token {
		return refuse("expect_mismatch")
	}
	revalidate := func() error {
		if ctx.Err() != nil || !path.current(true) {
			return errMemoryUpgrade
		}
		fresh, err := allowance.capture(r.Target, options, d)
		if err != nil {
			return errMemoryUpgrade
		}
		facts, err := fresh.Capture()
		if err != nil || upgradeCaptureSignature(facts) != upgradeCaptureSignature(original) || !bytes.Equal(fresh.Primary(), raw) {
			return errMemoryUpgrade
		}
		observed, err := observeUpgradeScope(ctx, r.Scope, r.Target, req.StandardRoutesPath, d.files, d.startup)
		if err != nil || !reflect.DeepEqual(observed, scope) {
			return errMemoryUpgrade
		}
		return nil
	}
	if v.Mapping == "matches" {
		if revalidate() != nil {
			return refuse("source_changed")
		}
		v.upgradeOutcome = upgradeOutcome{"no_change", "complete", "", "none"}
		return base, true
	}
	readback := func() error {
		if ctx.Err() != nil {
			return errMemoryUpgrade
		}
		fresh, err := allowance.capture(r.Target, options, d)
		if err != nil {
			return errMemoryUpgrade
		}
		facts, err := fresh.Capture()
		if err != nil || !bytes.Equal(fresh.Primary(), proposed) || upgradeCaptureSignature(facts) != upgradeCaptureSignature(replay) {
			return errMemoryUpgrade
		}
		return nil
	}
	// Reserve staged-descriptor, closed-temp and published-file readbacks.
	if !allowance.reserve(3 * (config.CaptureMaxBytes + 1)) {
		return refuse("budget_unavailable")
	}
	v.upgradeOutcome = replaceMemoryUpgrade(ctx, path, proposed, revalidate, readback, d.files)
	return base, v.Write == "replaced_verified"
}

func upgradeOutputFits(report memorySetupReport, budget int) bool {
	if budget < 1 || budget > memoryMax {
		return false
	}
	copy := report
	v := *report.Upgrade
	copy.Upgrade = &v
	// Enumerate all finite result sizes before mutation; no post-write clipping.
	for _, w := range []string{"not_attempted", "no_change", "replaced_verified", "outcome_unknown"} {
		v.Write = w
		v.Phase = "revalidation"
		v.Reason = "configuration_readback_unavailable"
		v.Cleanup = "unknown"
		raw, err := json.Marshal(copy)
		if err != nil || len(raw)+1 > budget {
			return false
		}
	}
	return true
}

func spliceUpgradeMemory(raw []byte, m config.Memory) ([]byte, error) {
	if len(raw) > int(config.CaptureMaxBytes) || len(raw) == 0 || raw[len(raw)-1] != '\n' || !utf8.Valid(raw) || bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) || bytes.IndexByte(raw, 0) >= 0 {
		return nil, errMemoryUpgrade
	}
	ending := "\n"
	if bytes.Contains(raw, []byte("\r\n")) {
		ending = "\r\n"
		if bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte{'\r'}) || bytes.Contains(bytes.ReplaceAll(raw, []byte("\r\n"), nil), []byte{'\n'}) {
			return nil, errMemoryUpgrade
		}
	} else if bytes.IndexByte(raw, '\r') >= 0 {
		return nil, errMemoryUpgrade
	}
	var doc yaml.Node
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if dec.Decode(&doc) != nil {
		return nil, errMemoryUpgrade
	}
	var extra yaml.Node
	if dec.Decode(&extra) != io.EOF {
		return nil, errMemoryUpgrade
	}
	var valid func(*yaml.Node) bool
	valid = func(n *yaml.Node) bool {
		if n.Kind == yaml.AliasNode || n.Anchor != "" || n.Style&(yaml.FlowStyle|yaml.TaggedStyle) != 0 {
			return false
		}
		if n.Kind == yaml.MappingNode {
			seen := map[string]bool{}
			for i := 0; i < len(n.Content); i += 2 {
				k := n.Content[i]
				if k.Kind != yaml.ScalarNode || k.Tag != "!!str" || seen[k.Value] {
					return false
				}
				seen[k.Value] = true
			}
		}
		for _, c := range n.Content {
			if !valid(c) {
				return false
			}
		}
		return true
	}
	if !valid(&doc) || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, errMemoryUpgrade
	}
	lines := bytes.SplitAfter(raw, []byte{'\n'})
	for _, line := range lines {
		// Document markers/directives start at column one. Identical text in
		// an indented block scalar is task data and must remain untouched.
		if bytes.HasPrefix(line, []byte("---")) || bytes.HasPrefix(line, []byte("...")) || bytes.HasPrefix(line, []byte{'%'}) {
			return nil, errMemoryUpgrade
		}
	}
	var loop *yaml.Node
	loopLine := 0
	for i := 0; i < len(doc.Content[0].Content); i += 2 {
		k := doc.Content[0].Content[i]
		if k.Value == "loop" {
			if k.Column != 1 || k.Style != 0 {
				return nil, errMemoryUpgrade
			}
			loop = doc.Content[0].Content[i+1]
			loopLine = k.Line
		}
	}
	if loop == nil || loop.Kind != yaml.MappingNode || loopLine < 1 || loopLine > len(lines) || !upgradeHeader(lines[loopLine-1], "loop:", ending) {
		return nil, errMemoryUpgrade
	}
	insert := loopLine
	replace := -1
	header := "  memory:" + ending
	for i := 0; i < len(loop.Content); i += 2 {
		k := loop.Content[i]
		if k.Column != 3 || k.Style != 0 || !bytes.HasPrefix(lines[k.Line-1], []byte("  "+k.Value+":")) {
			return nil, errMemoryUpgrade
		}
		if k.Value == "memory" {
			val := loop.Content[i+1]
			if val.Tag != "!!null" || val.Kind != yaml.ScalarNode {
				return nil, errMemoryUpgrade
			}
			line := strings.TrimSuffix(string(lines[k.Line-1]), ending)
			rest := strings.TrimSpace(strings.TrimPrefix(line, "  memory:"))
			comment := ""
			if j := strings.Index(rest, "#"); j >= 0 {
				comment = " " + rest[j:]
				rest = strings.TrimSpace(rest[:j])
			}
			if rest != "" && rest != "null" && rest != "~" {
				return nil, errMemoryUpgrade
			}
			replace = k.Line - 1
			insert = replace
			header = "  memory:" + comment + ending
		}
	}
	quote := func(s string) string { b, _ := json.Marshal(s); return string(b) }
	block := header + "    version: 1" + ending + "    work_file: " + quote(m.WorkFile) + ending + "    work_id: " + quote(m.WorkID) + ending
	if m.PreviousFile != nil {
		block += "    previous_file: " + quote(*m.PreviousFile) + ending
	}
	var out bytes.Buffer
	for i, line := range lines {
		if i == insert {
			out.WriteString(block)
		}
		if i != replace {
			out.Write(line)
		}
	}
	proposed := out.Bytes()
	if len(proposed) > int(config.CaptureMaxBytes) {
		return nil, errMemoryUpgrade
	}
	a, ea := config.Parse(raw)
	b, eb := config.Parse(proposed)
	if ea != nil || eb != nil || !reflect.DeepEqual(b.Loop.Memory, &m) {
		return nil, errMemoryUpgrade
	}
	a.Loop.Memory = nil
	b.Loop.Memory = nil
	if !reflect.DeepEqual(a, b) {
		return nil, errMemoryUpgrade
	}
	return proposed, nil
}
func upgradeHeader(line []byte, prefix, ending string) bool {
	s := strings.TrimSuffix(string(line), ending)
	if !strings.HasPrefix(s, prefix) {
		return false
	}
	tail := strings.TrimSpace(strings.TrimPrefix(s, prefix))
	return tail == "" || strings.HasPrefix(tail, "#")
}

// Bind size and completeness as well as kind/path/hash, including injected
// incomplete or inconsistent observations; the inventory signature alone omits size.
func upgradeCaptureSignature(c config.CapturedConfig) string {
	parts := []string{strconv.FormatBool(c.Complete)}
	for _, s := range c.Sources {
		parts = append(parts, string(s.Kind), s.Path, s.SHA256, strconv.FormatInt(s.Bytes, 10), s.Problem)
	}
	return inventoryRef(parts...)
}
