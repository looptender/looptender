package cortexrecords

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
)

const (
	PacketVersion                         = 1
	DefaultPacketBytes                    = 256 << 10
	MaxPacketBytes                        = 4 << 20
	MaxPacketRecords                      = 256
	MaxPacketScopes                       = MaxPacketRecords
	RefusalPacketScope        RefusalCode = "invalid_packet_scope"
	RefusalUnknownPacketScope RefusalCode = "unknown_packet_scope"
	RefusalPacketBudget       RefusalCode = "invalid_packet_budget"
	RefusalPacketOverflow     RefusalCode = "packet_output_bound_exceeded"
)

// PacketRequest is explicit exact-scope selection, never verified applicability.
// Order, budget and encoding are part of the binding. MaxBytes must be explicit.
type PacketRequest struct {
	Scopes   []string `json:"scopes"`
	MaxBytes int      `json:"maxBytes"`
	JSON     bool     `json:"json"`
}

type scopePacket struct {
	Version          int               `json:"packetVersion"`
	Binding          string            `json:"binding"`
	TrustBoundary    string            `json:"trustBoundary"`
	RuntimeAuthority string            `json:"runtimeAuthority"`
	Limitations      string            `json:"limitations"`
	Request          PacketRequest     `json:"request"`
	IncludedIDs      []string          `json:"includedIds"`
	OmittedIDs       []string          `json:"omittedIds"`
	Records          []EvaluatedRecord `json:"records"`
}

// ScopePacket validates the complete supplied set before projecting all records
// in exact requested scopes. Returned bytes are PRIVATE, including inventories
// and binding. The caller must enforce opt-in private output. No partial bytes
// are returned on refusal; an eventual I/O writer can still fail after a prefix.
func ScopePacket(files []MarkdownFile, req PacketRequest) ([]byte, error) {
	result, err := Evaluate(files)
	if err != nil {
		return nil, err
	}
	if len(req.Scopes) == 0 || len(req.Scopes) > MaxPacketScopes {
		return nil, failure(RefusalPacketScope)
	}
	selected := map[string]bool{}
	for _, scope := range req.Scopes {
		if !identifier(scope, MaxScopeBytes) || selected[scope] {
			return nil, failure(RefusalPacketScope)
		}
		selected[scope] = true
	}
	if req.MaxBytes < 1 || req.MaxBytes > MaxPacketBytes {
		return nil, failure(RefusalPacketBudget)
	}
	found := map[string]bool{}
	p := scopePacket{Version: PacketVersion, TrustBoundary: TrustBoundary, RuntimeAuthority: RuntimeAuthority,
		Limitations: "Scope membership is supplied, not verified applicability. Supersession is asserted only. No authority, freshness or consumption proof. Plain Markdown outside records is not selected context. Quoting does not prevent model instruction-following.",
		Request:     req, IncludedIDs: []string{}, OmittedIDs: []string{}, Records: []EvaluatedRecord{}}
	for _, rec := range result.Records {
		if selected[rec.Scope] {
			found[rec.Scope] = true
			p.IncludedIDs = append(p.IncludedIDs, rec.ID)
			p.Records = append(p.Records, rec)
		} else {
			p.OmittedIDs = append(p.OmittedIDs, rec.ID)
		}
	}
	for _, scope := range req.Scopes {
		if !found[scope] {
			return nil, failure(RefusalUnknownPacketScope)
		}
	}
	// The packet bounds what it includes, not what it validates: the whole
	// supplied set is still validated above, up to MaxInputRecords.
	if len(p.Records) > MaxPacketRecords {
		return nil, failure(RefusalRecordBound)
	}
	// Versioned, unambiguous JSON struct encoding binds ordered aliases and FULL
	// bytes (including prose and omitted scopes), plus the exact ordered request.
	binding, err := json.Marshal(struct {
		Domain  string         `json:"domain"`
		Files   []MarkdownFile `json:"files"`
		Request PacketRequest  `json:"request"`
	}{"cortex-scope-packet-v1", files, req})
	if err != nil {
		return nil, failure(RefusalInvalidField)
	}
	digest := sha256.Sum256(binding)
	p.Binding = "sha256:" + hex.EncodeToString(digest[:])
	body, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return nil, failure(RefusalInvalidField)
	}
	if !req.JSON {
		body = append([]byte(fmt.Sprintf("Cortex exact-scope packet v%d\nSupplied claims and complete selection inventory (JSON-quoted fields):\n", PacketVersion)), body...)
	}
	body = append(body, '\n')
	if len(body) > req.MaxBytes {
		return nil, failure(RefusalPacketOverflow)
	}
	return body, nil
}
