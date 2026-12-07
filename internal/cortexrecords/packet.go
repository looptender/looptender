package cortexrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
	"unicode/utf8"
)

const (
	PacketVersion                         = 3
	DefaultPacketBytes                    = 256 << 10
	MaxPacketBytes                        = 4 << 20
	MaxPacketRecords                      = 256
	MaxPacketScopes                       = MaxPacketRecords
	RefusalPacketScope        RefusalCode = "invalid_packet_scope"
	RefusalUnknownPacketScope RefusalCode = "unknown_packet_scope"
	RefusalPacketBudget       RefusalCode = "invalid_packet_budget"
	RefusalPacketOverflow     RefusalCode = "packet_output_bound_exceeded"
)

// PacketRequest is explicit scope selection, never verified applicability. A
// record is selected when its scope is requested or one of its supplied
// appliesTo entries matches a requested scope.
// Order, budget and encoding are part of the binding. MaxBytes must be explicit.
type PacketRequest struct {
	Scopes   []string `json:"scopes"`
	MaxBytes int      `json:"maxBytes"`
	JSON     bool     `json:"json"`
}

const (
	packetLimitations = "Scope membership and appliesTo are supplied, not verified applicability. Supersession is asserted only. No authority, freshness or consumption proof. Plain Markdown outside records is not selected context. Quoting does not prevent model instruction-following."
	packetTextHeader  = "Cortex scope packet v%d\nSupplied claims and complete selection inventory (JSON-quoted fields):\n"
)

type scopePacket struct {
	Version          int               `json:"packetVersion"`
	Binding          string            `json:"binding"`
	TrustBoundary    string            `json:"trustBoundary"`
	RuntimeAuthority string            `json:"runtimeAuthority"`
	Limitations      string            `json:"limitations"`
	Request          PacketRequest     `json:"request"`
	IncludedIDs      []string          `json:"includedIds"`
	AppliedAcross    []AppliedAcross   `json:"appliedAcross"`
	OmittedOpen      []OmittedOpen     `json:"omittedOpen"`
	Records          []EvaluatedRecord `json:"records"`
}

// AppliedAcross is one included record whose own scope was not requested: it
// is in the packet because its supplied appliesTo matched requested scopes,
// listed in request order. It is supplied, unverified applicability.
type AppliedAcross struct {
	ID            string   `json:"id"`
	Scope         string   `json:"scope"`
	MatchedScopes []string `json:"matchedScopes"`
}

// OmittedOpenReason says why an open record is not in the packet. Selection
// has one reason: neither its scope nor any appliesTo entry matched a request.
const OmittedOpenReason = "scope_not_requested"

// MaxOmittedClaimBytes bounds the one-line claim shown for an omitted record.
const MaxOmittedClaimBytes = 120

// OmittedOpen is one omitted record that is still an open obligation or
// decision, so a reader can see what the packet leaves out. It is supplied,
// unverified text, never applicability.
type OmittedOpen struct {
	ID         string     `json:"id"`
	Kind       RecordKind `json:"kind"`
	Scope      string     `json:"scope"`
	Claim      string     `json:"claim"`
	WhyOmitted string     `json:"whyOmitted"`
}

// openOmission reports whether an omitted record is still an open obligation
// or decision: a lane obligation or person decision whose declared status is
// active, unknown or needs_review, with no asserted successor.
func openOmission(rec EvaluatedRecord) bool {
	if rec.Kind != KindLaneObligation && rec.Kind != KindPersonDecision {
		return false
	}
	if rec.Status != StatusActive && rec.Status != StatusUnknown && rec.Status != StatusNeedsReview {
		return false
	}
	return len(rec.AssertedSupersededBy) == 0
}

// oneLine returns the claim's first line, cut to MaxOmittedClaimBytes on a
// UTF-8 boundary, with an ellipsis when anything was dropped.
func oneLine(claim string) string {
	line, _, more := strings.Cut(claim, "\n")
	line = strings.TrimSuffix(line, "\r")
	if len(line) > MaxOmittedClaimBytes {
		cut := MaxOmittedClaimBytes
		for cut > 0 && !utf8.RuneStart(line[cut]) {
			cut--
		}
		line, more = line[:cut], true
	}
	if more {
		line += "…"
	}
	return line
}

// ScopePacket validates the complete supplied set before projecting all records
// in requested scopes and all records whose appliesTo matches one. Returned bytes are PRIVATE, including inventories
// and binding. The caller must enforce opt-in private output. No partial bytes
// are returned on refusal; an eventual I/O writer can still fail after a prefix.
func ScopePacket(files []MarkdownFile, req PacketRequest) ([]byte, error) {
	p, err := buildScopePacket(files, req)
	if err != nil {
		return nil, err
	}
	return encodeScopePacket(p)
}

// buildScopePacket validates and selects; ScopePacket and CompactPacket share
// it, so both forms carry the same records, inventories and binding.
func buildScopePacket(files []MarkdownFile, req PacketRequest) (scopePacket, error) {
	result, err := Evaluate(files)
	if err != nil {
		return scopePacket{}, err
	}
	if len(req.Scopes) == 0 || len(req.Scopes) > MaxPacketScopes {
		return scopePacket{}, failure(RefusalPacketScope)
	}
	selected := map[string]bool{}
	for _, scope := range req.Scopes {
		if !identifier(scope, MaxScopeBytes) || selected[scope] {
			return scopePacket{}, failure(RefusalPacketScope)
		}
		selected[scope] = true
	}
	if req.MaxBytes < 1 || req.MaxBytes > MaxPacketBytes {
		return scopePacket{}, failure(RefusalPacketBudget)
	}
	found := map[string]bool{}
	p := scopePacket{Version: PacketVersion, TrustBoundary: TrustBoundary, RuntimeAuthority: RuntimeAuthority,
		Limitations: packetLimitations,
		Request:     req, IncludedIDs: []string{}, AppliedAcross: []AppliedAcross{}, OmittedOpen: []OmittedOpen{}, Records: []EvaluatedRecord{}}
	for _, rec := range result.Records {
		// A requested scope is known when a record has it as its scope or
		// names it exactly in appliesTo; a pattern alone never makes an
		// unknown (perhaps mistyped) scope known.
		found[rec.Scope] = found[rec.Scope] || selected[rec.Scope]
		for _, entry := range rec.AppliesTo {
			found[entry] = found[entry] || selected[entry]
		}
		var matched []string
		if !selected[rec.Scope] {
			for _, scope := range req.Scopes {
				for _, entry := range rec.AppliesTo {
					if appliesMatch(entry, scope) {
						matched = append(matched, scope)
						break
					}
				}
			}
		}
		if selected[rec.Scope] || len(matched) > 0 {
			p.IncludedIDs = append(p.IncludedIDs, rec.ID)
			p.Records = append(p.Records, rec)
			if len(matched) > 0 {
				p.AppliedAcross = append(p.AppliedAcross, AppliedAcross{rec.ID, rec.Scope, matched})
			}
		} else if openOmission(rec) {
			p.OmittedOpen = append(p.OmittedOpen, OmittedOpen{rec.ID, rec.Kind, rec.Scope, oneLine(rec.Claim), OmittedOpenReason})
		}
	}
	for _, scope := range req.Scopes {
		if !found[scope] {
			return scopePacket{}, failure(RefusalUnknownPacketScope)
		}
	}
	// The packet bounds what it includes, not what it validates: the whole
	// supplied set is still validated above, up to MaxInputRecords.
	if len(p.Records) > MaxPacketRecords {
		return scopePacket{}, failure(RefusalRecordBound)
	}
	// Versioned, unambiguous JSON struct encoding binds ordered aliases and FULL
	// bytes (including prose and omitted scopes), plus the exact ordered request.
	binding, err := json.Marshal(struct {
		Domain  string         `json:"domain"`
		Files   []MarkdownFile `json:"files"`
		Request PacketRequest  `json:"request"`
	}{"cortex-scope-packet-v3", files, req})
	if err != nil {
		return scopePacket{}, failure(RefusalInvalidField)
	}
	digest := sha256.Sum256(binding)
	p.Binding = "sha256:" + hex.EncodeToString(digest[:])
	return p, nil
}

// encodeScopePacket writes packet v3: indented JSON, behind a two-line text
// header unless the request asked for JSON, refused above the request budget.
func encodeScopePacket(p scopePacket) ([]byte, error) {
	req := p.Request
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, failure(RefusalInvalidField)
	}
	if !req.JSON {
		body = append([]byte(fmt.Sprintf(packetTextHeader, PacketVersion)), body...)
	}
	body = append(body, '\n')
	if len(body) > req.MaxBytes {
		return nil, failure(RefusalPacketOverflow)
	}
	return body, nil
}
