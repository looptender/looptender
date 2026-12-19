package evidence

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/looptender/looptender/internal/adapter/capability"
)

const (
	evidenceRepoRoot = "../.."
	evidenceJSONRel  = "docs/evidence-matrix.json"
	evidenceDocRel   = "docs/evidence.md"
	evidenceBegin    = "<!-- BEGIN:EVIDENCE-MATRIX -->\n"
	evidenceEnd      = "<!-- END:EVIDENCE-MATRIX -->"
)

type supportTierDef struct {
	ID                      string `json:"id"`
	Label                   string `json:"label"`
	Criteria                string `json:"criteria"`
	RequiresLiveRun         bool   `json:"requiresLiveRun"`
	RequiresFullWalkthrough bool   `json:"requiresFullWalkthrough"`
}

type platformEvidenceRow struct {
	ID                    string `json:"id"`
	Name                  string `json:"name"`
	Tier                  string `json:"tier"`
	CICoverage            string `json:"ciCoverage"`
	InstallAndService     string `json:"installAndService"`
	LastLiveRunDate       string `json:"lastLiveRunDate"`
	LiveEvidenceLink      string `json:"liveEvidenceLink"`
	LiveEvidenceLabel     string `json:"liveEvidenceLabel"`
	FullWalkthroughPassed bool   `json:"fullWalkthroughPassed"`
	VersionsTested        string `json:"versionsTested"`
	VerificationBoundary  string `json:"verificationBoundary"`
}

type agentEvidenceRow struct {
	PlatformID            string `json:"platformId"`
	AgentID               string `json:"agentId"`
	AgentName             string `json:"agentName"`
	Tier                  string `json:"tier"`
	LastLiveRunDate       string `json:"lastLiveRunDate"`
	LiveEvidenceLink      string `json:"liveEvidenceLink"`
	LiveEvidenceLabel     string `json:"liveEvidenceLabel"`
	FullWalkthroughPassed bool   `json:"fullWalkthroughPassed"`
	VersionsTested        string `json:"versionsTested"`
	VerificationBoundary  string `json:"verificationBoundary"`
}

type evidenceMatrix struct {
	SchemaVersion    int                   `json:"schemaVersion"`
	UpdatedDate      string                `json:"updatedDate"`
	ReleaseReference string                `json:"releaseReference"`
	Tiers            []supportTierDef      `json:"tiers"`
	Platforms        []platformEvidenceRow `json:"platforms"`
	Entries          []agentEvidenceRow    `json:"entries"`
}

var (
	isoDatePattern      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	markdownLinkPattern = regexp.MustCompile(`\[[^\]]+\]\(([^)]+)\)`)
	htmlAnchorPattern   = regexp.MustCompile(`<a\s+id="([^"]+)"`)
	headingLinePattern  = regexp.MustCompile(`^(#{1,6})\s+(.+?)\s*$`)
	inlineLinkPattern   = regexp.MustCompile(`\[([^\]]+)\]\([^)]+\)`)
)

func tierRank(id string) int {
	switch id {
	case "tier-1":
		return 1
	case "tier-2":
		return 2
	case "tier-3":
		return 3
	case "tier-4":
		return 4
	default:
		return 0
	}
}

func decodeEvidenceMatrix(raw []byte) (evidenceMatrix, error) {
	var m evidenceMatrix
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return m, err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return m, fmt.Errorf("unexpected trailing JSON data")
	}
	return m, nil
}

func loadEvidenceMatrix(t *testing.T) evidenceMatrix {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(evidenceRepoRoot, filepath.FromSlash(evidenceJSONRel)))
	if err != nil {
		t.Fatalf("read %s: %v", evidenceJSONRel, err)
	}
	m, err := decodeEvidenceMatrix(raw)
	if err != nil {
		t.Fatalf("decode %s: %v", evidenceJSONRel, err)
	}
	return m
}

func validISODate(s string) bool {
	if !isoDatePattern.MatchString(s) {
		return false
	}
	_, err := time.Parse("2006-01-02", s)
	return err == nil
}

func gfmSlug(heading string) string {
	s := inlineLinkPattern.ReplaceAllString(heading, "$1")
	s = strings.NewReplacer("`", "", "*", "", "_", "", "~", "").Replace(s)
	s = strings.TrimSpace(strings.ToLower(s))
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z':
			b.WriteRune(r)
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == '-' || r == ' ':
			b.WriteRune(r)
		}
	}
	return strings.ReplaceAll(b.String(), " ", "-")
}

func collectAnchors(content string) map[string]bool {
	anchors := map[string]bool{}
	seen := map[string]int{}
	inFence := false
	for _, line := range strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			inFence = !inFence
			continue
		}
		if inFence {
			continue
		}
		for _, match := range htmlAnchorPattern.FindAllStringSubmatch(line, -1) {
			anchors[match[1]] = true
		}
		if m := headingLinePattern.FindStringSubmatch(line); m != nil {
			base := gfmSlug(m[2])
			if base == "" {
				continue
			}
			count := seen[base]
			seen[base] = count + 1
			if count == 0 {
				anchors[base] = true
			} else {
				anchors[fmt.Sprintf("%s-%d", base, count)] = true
			}
		}
	}
	return anchors
}

func resolveRepoLink(baseDir, link string) error {
	if strings.HasPrefix(link, "http://") || strings.HasPrefix(link, "https://") || strings.HasPrefix(link, "mailto:") {
		return nil
	}
	filePart, anchor, hasAnchor := strings.Cut(link, "#")
	if filePart == "" {
		return fmt.Errorf("link %q missing file path", link)
	}
	relPath := filepath.ToSlash(filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(filePart))))
	if strings.HasPrefix(relPath, "../") || relPath == ".." {
		return fmt.Errorf("link %q escapes repository root", link)
	}
	fullPath := filepath.Join(evidenceRepoRoot, filepath.FromSlash(relPath))
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return fmt.Errorf("link %q target %s: %w", link, relPath, err)
	}
	if hasAnchor {
		if anchor == "" {
			return fmt.Errorf("link %q has empty anchor", link)
		}
		anchors := collectAnchors(string(raw))
		if !anchors[anchor] {
			return fmt.Errorf("link %q anchor #%s not found in %s", link, anchor, relPath)
		}
	}
	return nil
}

func expectedRegisteredAgentIDs() []string {
	var ids []string
	for _, a := range capability.Adapters {
		if !a.Registered {
			continue
		}
		if a.ID == "bb" {
			ids = append(ids, "bb-claude", "bb-codex")
			continue
		}
		ids = append(ids, a.ID)
	}
	sort.Strings(ids)
	return ids
}

func validateLiveAndTierFields(where, tier, lastLiveDate, liveLink, liveLabel string, fullWalkthrough bool) []string {
	var errs []string
	if tierRank(tier) == 0 {
		errs = append(errs, fmt.Sprintf("%s: unknown tier %q", where, tier))
		return errs
	}
	if lastLiveDate != "" && !validISODate(lastLiveDate) {
		errs = append(errs, fmt.Sprintf("%s: invalid lastLiveRunDate %q", where, lastLiveDate))
	}
	hasDate := lastLiveDate != ""
	hasLink := liveLink != ""
	hasLabel := liveLabel != ""
	if hasDate != hasLink || hasDate != hasLabel {
		errs = append(errs, fmt.Sprintf("%s: lastLiveRunDate, liveEvidenceLink, and liveEvidenceLabel must be either all set or all empty", where))
	}
	if hasLink {
		if !strings.Contains(liveLink, "#") {
			errs = append(errs, fmt.Sprintf("%s: liveEvidenceLink %q must include a heading anchor", where, liveLink))
		}
		if err := resolveRepoLink(".", liveLink); err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", where, err))
		}
	}
	if tier == "tier-1" {
		if !hasDate || !hasLink || !fullWalkthrough {
			errs = append(errs, fmt.Sprintf("%s: tier-1 requires lastLiveRunDate, liveEvidenceLink, and fullWalkthroughPassed=true", where))
		}
	} else if fullWalkthrough {
		errs = append(errs, fmt.Sprintf("%s: fullWalkthroughPassed=true must be tier-1, got %q", where, tier))
	}
	return errs
}

func validateEvidenceMatrix(m evidenceMatrix) []string {
	var errs []string
	if m.SchemaVersion != 1 {
		errs = append(errs, fmt.Sprintf("schemaVersion must be 1, got %d", m.SchemaVersion))
	}
	if !validISODate(m.UpdatedDate) {
		errs = append(errs, fmt.Sprintf("invalid updatedDate %q", m.UpdatedDate))
	}
	if strings.TrimSpace(m.ReleaseReference) == "" {
		errs = append(errs, "releaseReference must not be empty")
	}
	wantTiers := []string{"tier-1", "tier-2", "tier-3", "tier-4"}
	if len(m.Tiers) != len(wantTiers) {
		errs = append(errs, fmt.Sprintf("expected %d tiers, got %d", len(wantTiers), len(m.Tiers)))
	}
	tiersByID := map[string]supportTierDef{}
	for i, td := range m.Tiers {
		if i < len(wantTiers) && td.ID != wantTiers[i] {
			errs = append(errs, fmt.Sprintf("tier[%d] id is %q, want %q", i, td.ID, wantTiers[i]))
		}
		if strings.TrimSpace(td.Label) == "" || strings.TrimSpace(td.Criteria) == "" {
			errs = append(errs, fmt.Sprintf("tier %q missing label or criteria", td.ID))
		}
		if td.ID == "tier-1" && (!td.RequiresLiveRun || !td.RequiresFullWalkthrough) {
			errs = append(errs, "tier-1 definition must set requiresLiveRun=true and requiresFullWalkthrough=true")
		}
		tiersByID[td.ID] = td
	}

	requiredPlatforms := []string{"macos-arm64", "linux-x86_64", "windows-11-x64", "linux-arm64", "container"}
	platformsByID := map[string]platformEvidenceRow{}
	for _, p := range m.Platforms {
		if p.ID == "" || p.Name == "" || p.CICoverage == "" || p.InstallAndService == "" || p.VersionsTested == "" || p.VerificationBoundary == "" {
			errs = append(errs, fmt.Sprintf("platform %q has an empty required field", p.ID))
		}
		if _, dup := platformsByID[p.ID]; dup {
			errs = append(errs, fmt.Sprintf("duplicate platform id %q", p.ID))
		}
		platformsByID[p.ID] = p
		errs = append(errs, validateLiveAndTierFields("platform/"+p.ID, p.Tier, p.LastLiveRunDate, p.LiveEvidenceLink, p.LiveEvidenceLabel, p.FullWalkthroughPassed)...)
	}
	for _, id := range requiredPlatforms {
		if _, ok := platformsByID[id]; !ok {
			errs = append(errs, fmt.Sprintf("missing required M5 target platform %q", id))
		}
	}

	seenPairs := map[string]bool{}
	agentsByPlatform := map[string]map[string]bool{}
	for _, e := range m.Entries {
		where := fmt.Sprintf("entry/%s/%s", e.PlatformID, e.AgentID)
		if e.PlatformID == "" || e.AgentID == "" || e.AgentName == "" || e.VersionsTested == "" || e.VerificationBoundary == "" {
			errs = append(errs, fmt.Sprintf("%s: empty required field", where))
		}
		plat, ok := platformsByID[e.PlatformID]
		if !ok {
			errs = append(errs, fmt.Sprintf("%s: unknown platformId %q", where, e.PlatformID))
			continue
		}
		pair := e.PlatformID + "/" + e.AgentID
		if seenPairs[pair] {
			errs = append(errs, fmt.Sprintf("%s: duplicate platform/agent row", where))
		}
		seenPairs[pair] = true
		if agentsByPlatform[e.PlatformID] == nil {
			agentsByPlatform[e.PlatformID] = map[string]bool{}
		}
		agentsByPlatform[e.PlatformID][e.AgentID] = true

		errs = append(errs, validateLiveAndTierFields(where, e.Tier, e.LastLiveRunDate, e.LiveEvidenceLink, e.LiveEvidenceLabel, e.FullWalkthroughPassed)...)
		if tierRank(e.Tier) > 0 && tierRank(plat.Tier) > 0 && tierRank(e.Tier) < tierRank(plat.Tier) {
			errs = append(errs, fmt.Sprintf("%s: tier %q outranks host platform %q (%q)", where, e.Tier, plat.ID, plat.Tier))
		}
	}

	registered := expectedRegisteredAgentIDs()
	for _, p := range m.Platforms {
		covered := agentsByPlatform[p.ID]
		if p.Tier == "tier-4" {
			if len(covered) == 0 {
				errs = append(errs, fmt.Sprintf("platform %q has no entry rows", p.ID))
			}
			continue
		}
		for _, agentID := range registered {
			if !covered[agentID] {
				errs = append(errs, fmt.Sprintf("platform %q is missing registered agent %q", p.ID, agentID))
			}
		}
	}
	return errs
}

func docRelativeLink(repoRel string) string {
	filePart, anchor, hasAnchor := strings.Cut(repoRel, "#")
	rel, err := filepath.Rel("docs", filepath.FromSlash(filePart))
	if err != nil {
		return repoRel
	}
	out := filepath.ToSlash(rel)
	if hasAnchor {
		out += "#" + anchor
	}
	return out
}

func formatLiveRunCell(date, link, label string) string {
	if date == "" {
		return "None recorded"
	}
	return fmt.Sprintf("%s ([%s](%s))", date, label, docRelativeLink(link))
}

func escapeCell(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "|", `\|`)
}

func renderEvidenceMatrix(m evidenceMatrix) string {
	tierLabels := map[string]string{}
	for _, td := range m.Tiers {
		tierLabels[td.ID] = td.Label
	}
	platformNames := map[string]string{}
	for _, p := range m.Platforms {
		platformNames[p.ID] = p.Name
	}
	tierCounts := map[string]int{}
	for _, e := range m.Entries {
		tierCounts[e.Tier]++
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Updated: `%s` · Release reference: `%s` · Rows: %d platform × agent entries across %d M5 target platforms (`tier-1`: %d, `tier-2`: %d, `tier-3`: %d, `tier-4`: %d).\n\n",
		m.UpdatedDate,
		m.ReleaseReference,
		len(m.Entries),
		len(m.Platforms),
		tierCounts["tier-1"],
		tierCounts["tier-2"],
		tierCounts["tier-3"],
		tierCounts["tier-4"],
	)

	b.WriteString("### M5 target platforms\n\n")
	b.WriteString("| Platform | Support tier | Last passing live run | Versions tested | CI, install, and verification boundary |\n")
	b.WriteString("| --- | --- | --- | --- | --- |\n")
	for _, p := range m.Platforms {
		boundary := fmt.Sprintf("CI: %s. Install/service: %s. Boundary: %s", p.CICoverage, p.InstallAndService, p.VerificationBoundary)
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s |\n",
			escapeCell(p.Name),
			escapeCell(tierLabels[p.Tier]),
			formatLiveRunCell(p.LastLiveRunDate, p.LiveEvidenceLink, p.LiveEvidenceLabel),
			escapeCell(p.VersionsTested),
			escapeCell(boundary),
		)
	}

	b.WriteString("\n### Platform × agent matrix\n\n")
	b.WriteString("| Platform | Agent | Support tier | Last passing live run | Versions tested | Verification boundary |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, e := range m.Entries {
		fmt.Fprintf(&b, "| %s | %s | %s | %s | %s | %s |\n",
			escapeCell(platformNames[e.PlatformID]),
			escapeCell(e.AgentName),
			escapeCell(tierLabels[e.Tier]),
			formatLiveRunCell(e.LastLiveRunDate, e.LiveEvidenceLink, e.LiveEvidenceLabel),
			escapeCell(e.VersionsTested),
			escapeCell(e.VerificationBoundary),
		)
	}
	return b.String()
}

func TestEvidenceMatrixValid(t *testing.T) {
	m := loadEvidenceMatrix(t)
	if errs := validateEvidenceMatrix(m); len(errs) != 0 {
		t.Fatalf("docs/evidence-matrix.json validation failed:\n- %s", strings.Join(errs, "\n- "))
	}
}

func TestEvidenceDocumentMatchesMatrix(t *testing.T) {
	m := loadEvidenceMatrix(t)
	if errs := validateEvidenceMatrix(m); len(errs) != 0 {
		t.Fatalf("docs/evidence-matrix.json validation failed:\n- %s", strings.Join(errs, "\n- "))
	}
	docPath := filepath.Join(evidenceRepoRoot, filepath.FromSlash(evidenceDocRel))
	body, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", evidenceDocRel, err)
	}
	text := strings.ReplaceAll(string(body), "\r\n", "\n")
	i := strings.Index(text, evidenceBegin)
	if i < 0 {
		t.Fatalf("%s is missing %q marker", evidenceDocRel, strings.TrimSpace(evidenceBegin))
	}
	start := i + len(evidenceBegin)
	relEnd := strings.Index(text[start:], evidenceEnd)
	if relEnd < 0 {
		t.Fatalf("%s is missing %q marker after begin marker", evidenceDocRel, evidenceEnd)
	}
	j := start + relEnd
	want := renderEvidenceMatrix(m)
	got := text[start:j]
	if got != want {
		if os.Getenv("KEEPGOING_UPDATE_EVIDENCE_DOC") == "1" {
			updated := text[:start] + want + text[j:]
			if err := os.WriteFile(docPath, []byte(updated), 0o644); err != nil {
				t.Fatalf("write %s: %v", evidenceDocRel, err)
			}
			return
		}
		t.Fatalf("%s does not match %s. Regenerate it with: KEEPGOING_UPDATE_EVIDENCE_DOC=1 go test ./internal/evidence -run TestEvidenceDocumentMatchesMatrix", evidenceDocRel, evidenceJSONRel)
	}
}

func TestEvidenceDocumentLinksResolve(t *testing.T) {
	docPath := filepath.Join(evidenceRepoRoot, filepath.FromSlash(evidenceDocRel))
	raw, err := os.ReadFile(docPath)
	if err != nil {
		t.Fatalf("read %s: %v", evidenceDocRel, err)
	}
	text := strings.ReplaceAll(string(raw), "\r\n", "\n")
	matches := markdownLinkPattern.FindAllStringSubmatch(text, -1)
	if len(matches) == 0 {
		t.Fatalf("no markdown links found in %s", evidenceDocRel)
	}
	docAnchors := collectAnchors(text)
	for _, match := range matches {
		target := strings.TrimSpace(match[1])
		if strings.HasPrefix(target, "#") {
			if !docAnchors[strings.TrimPrefix(target, "#")] {
				t.Errorf("%s: internal anchor %q not found", evidenceDocRel, target)
			}
			continue
		}
		if err := resolveRepoLink("docs", target); err != nil {
			t.Errorf("%s: %v", evidenceDocRel, err)
		}
	}
}

func TestEvidenceMatrixRejectsViolations(t *testing.T) {
	if _, err := decodeEvidenceMatrix([]byte(`{"schemaVersion":1,"extraField":true}`)); err == nil {
		t.Fatal("expected unknown JSON field to fail decoding")
	}

	base := loadEvidenceMatrix(t)

	badTier1 := base
	badTier1.Entries = append([]agentEvidenceRow(nil), base.Entries...)
	badTier1.Entries[0].Tier = "tier-1"
	badTier1.Entries[0].FullWalkthroughPassed = false
	if errs := validateEvidenceMatrix(badTier1); len(errs) == 0 {
		t.Fatal("expected tier-1 with fullWalkthroughPassed=false to fail validation")
	}

	badDate := base
	badDate.UpdatedDate = "2026-13-45"
	if errs := validateEvidenceMatrix(badDate); len(errs) == 0 {
		t.Fatal("expected invalid updatedDate to fail validation")
	}

	badOutrank := base
	badOutrank.Entries = append([]agentEvidenceRow(nil), base.Entries...)
	for i := range badOutrank.Entries {
		if badOutrank.Entries[i].PlatformID == "windows-11-x64" {
			badOutrank.Entries[i].Tier = "tier-2"
			break
		}
	}
	if errs := validateEvidenceMatrix(badOutrank); len(errs) == 0 {
		t.Fatal("expected agent entry outranking host platform to fail validation")
	}

	badAnchor := base
	badAnchor.Entries = append([]agentEvidenceRow(nil), base.Entries...)
	badAnchor.Entries[0].LiveEvidenceLink = "docs/testing.md#does-not-exist-anchor"
	if errs := validateEvidenceMatrix(badAnchor); len(errs) == 0 {
		t.Fatal("expected broken anchor in liveEvidenceLink to fail validation")
	}
}
