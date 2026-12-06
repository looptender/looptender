package cortexref

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// Exact key sets. Keys are case-sensitive; any other key refuses.
var (
	documentKeys     = keySet("referenceVersion", "revision", "asOf", "coverage", "records", "omissions")
	documentRequired = []string{"referenceVersion", "revision", "asOf", "coverage", "records"}
	recordKeys       = keySet("id", "kind", "scope", "appliesTo", "claim", "status", "observedAt", "validUntil", "provenance", "verification", "supersedes", "conflictsWith", "revokes", "incomplete")
	recordRequired   = []string{"id", "kind", "scope", "claim", "status"}
	provenanceKeys   = keySet("kind", "sourceRef", "recordedBy", "verbatimStatement")
	provenanceReq    = []string{"kind", "sourceRef"}
	verificationKeys = keySet("kind", "ref")
	verificationReq  = []string{"kind"}
	omissionKeys     = keySet("id", "scope", "kind", "reason")
	omissionRequired = []string{"id", "scope", "kind", "reason"}
	listKeys         = []string{"appliesTo", "supersedes", "conflictsWith", "revokes", "incomplete"}
)

func keySet(keys ...string) map[string]bool {
	m := make(map[string]bool, len(keys))
	for _, k := range keys {
		m[k] = true
	}
	return m
}

// Decode strictly parses and validates one reference document. It returns the
// semantic Document value or a *RefusalError; nothing partial escapes.
func Decode(raw []byte) (Document, error) {
	if len(raw) > MaxDocumentBytes {
		return Document{}, refuse(RefusalInputBound)
	}
	if !utf8.Valid(raw) {
		return Document{}, refuse(RefusalInvalidUTF8)
	}
	tree, err := strictTree(raw)
	if err != nil {
		return Document{}, err
	}
	top, ok := tree.(map[string]any)
	if !ok {
		return Document{}, refuse(RefusalInvalidField)
	}
	if err := checkObject(top, documentKeys, documentRequired); err != nil {
		return Document{}, err
	}
	if v, ok := top["referenceVersion"].(json.Number); !ok || v.String() != "1" {
		if _, isNum := top["referenceVersion"].(json.Number); isNum {
			return Document{}, refuse(RefusalUnsupportedVersion)
		}
		return Document{}, refuse(RefusalInvalidField)
	}
	recs, ok := top["records"].([]any)
	if !ok {
		return Document{}, refuse(RefusalInvalidField)
	}
	var oms []any
	if v, present := top["omissions"]; present {
		if oms, ok = v.([]any); !ok || len(oms) == 0 {
			return Document{}, refuse(RefusalInvalidField)
		}
	}
	if len(recs)+len(oms) > MaxEntries {
		return Document{}, refuse(RefusalRecordBound)
	}
	for _, r := range recs {
		obj, ok := r.(map[string]any)
		if !ok {
			return Document{}, refuse(RefusalInvalidField)
		}
		if err := checkObject(obj, recordKeys, recordRequired); err != nil {
			return Document{}, err
		}
		for _, k := range listKeys {
			if v, present := obj[k]; present {
				list, ok := v.([]any)
				if !ok || len(list) == 0 {
					return Document{}, refuse(RefusalInvalidField)
				}
				if len(list) > MaxRefsPerList {
					return Document{}, refuse(RefusalInputBound)
				}
			}
		}
		for key, nested := range map[string]struct {
			keys     map[string]bool
			required []string
		}{"provenance": {provenanceKeys, provenanceReq}, "verification": {verificationKeys, verificationReq}} {
			if v, present := obj[key]; present {
				sub, ok := v.(map[string]any)
				if !ok {
					return Document{}, refuse(RefusalInvalidField)
				}
				if err := checkObject(sub, nested.keys, nested.required); err != nil {
					return Document{}, err
				}
			}
		}
	}
	for _, o := range oms {
		obj, ok := o.(map[string]any)
		if !ok {
			return Document{}, refuse(RefusalInvalidField)
		}
		if err := checkObject(obj, omissionKeys, omissionRequired); err != nil {
			return Document{}, err
		}
	}
	// The tree has exact keys, no nulls and the right container shapes, so
	// a typed decode only has scalar type mismatches left to refuse.
	var doc Document
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Document{}, refuse(RefusalInvalidField)
	}
	doc.AsOf = doc.AsOf.UTC()
	for i := range doc.Records {
		r := &doc.Records[i]
		for _, t := range []*time.Time{r.ObservedAt, r.ValidUntil} {
			if t != nil {
				*t = t.UTC()
			}
		}
	}
	if err := validateFields(doc, recs); err != nil {
		return Document{}, err
	}
	return doc, nil
}

// strictTree decodes raw into a generic tree, refusing duplicate keys,
// nesting beyond MaxJSONDepth, null values and trailing data.
func strictTree(raw []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	v, err := strictValue(dec, 0)
	if err != nil {
		return nil, err
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return nil, refuse(RefusalTrailingData)
	}
	return v, nil
}

func strictValue(dec *json.Decoder, depth int) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, refuse(RefusalMalformedJSON)
	}
	switch t := tok.(type) {
	case json.Delim:
		if depth+1 > MaxJSONDepth {
			return nil, refuse(RefusalJSONDepth)
		}
		switch t {
		case '{':
			obj := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, refuse(RefusalMalformedJSON)
				}
				key, ok := kt.(string)
				if !ok {
					return nil, refuse(RefusalMalformedJSON)
				}
				if _, dup := obj[key]; dup {
					return nil, refuse(RefusalDuplicateKey)
				}
				val, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				obj[key] = val
			}
			if _, err := dec.Token(); err != nil {
				return nil, refuse(RefusalMalformedJSON)
			}
			return obj, nil
		case '[':
			list := []any{}
			for dec.More() {
				val, err := strictValue(dec, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, val)
			}
			if _, err := dec.Token(); err != nil {
				return nil, refuse(RefusalMalformedJSON)
			}
			return list, nil
		}
		return nil, refuse(RefusalMalformedJSON)
	case nil:
		// Absence is the only encoding of "not supplied"; null would be a
		// second spelling of the same value.
		return nil, refuse(RefusalInvalidField)
	default:
		return t, nil
	}
}

func checkObject(obj map[string]any, allowed map[string]bool, required []string) error {
	for k := range obj {
		if !allowed[k] {
			return refuse(RefusalUnknownField)
		}
	}
	for _, k := range required {
		if _, ok := obj[k]; !ok {
			return refuse(RefusalMissingField)
		}
	}
	return nil
}

func validateFields(doc Document, rawRecords []any) error {
	if !identifier(doc.Revision, MaxRevisionBytes) || !member(doc.Coverage, Coverages) {
		return refuse(RefusalInvalidField)
	}
	for i, r := range doc.Records {
		obj := rawRecords[i].(map[string]any)
		if !identifier(r.ID, MaxIDBytes) || !identifier(r.Scope, MaxScopeBytes) || !validText(r.Claim, MaxClaimBytes, true) ||
			!member(r.Kind, Kinds) || !member(r.Status, Statuses) || !validAppliesTo(r.AppliesTo, r.Scope) {
			return refuseRecord(RefusalInvalidField, r.ID)
		}
		for _, refs := range [][]string{r.Supersedes, r.ConflictsWith, r.Revokes} {
			for _, id := range refs {
				if !identifier(id, MaxIDBytes) {
					return refuseRecord(RefusalInvalidField, r.ID)
				}
			}
		}
		declared := map[Facet]bool{}
		for _, f := range r.Incomplete {
			if !member(f, Facets) || declared[f] {
				return refuseRecord(RefusalInvalidField, r.ID)
			}
			declared[f] = true
			if _, present := obj[string(f)]; present {
				return refuseRecord(RefusalContradictoryIncomplete, r.ID)
			}
		}
		// Silence never means unknown: a required facet is present or
		// explicitly declared incomplete. validUntil may be absent (no
		// declared expiry) or declared incomplete (expiry unknown).
		if r.ObservedAt == nil && !declared[FacetObservedAt] || r.Provenance == nil && !declared[FacetProvenance] {
			return refuseRecord(RefusalMissingField, r.ID)
		}
		if r.Kind == KindPersonDecision && declared[FacetProvenance] {
			return refuseRecord(RefusalIncompletePersonChoice, r.ID)
		}
		if p := r.Provenance; p != nil {
			if !member(p.Kind, ProvenanceKinds) || !validText(p.SourceRef, MaxSourceRefBytes, false) ||
				p.RecordedBy != "" && !validText(p.RecordedBy, MaxRecordedByBytes, false) ||
				p.VerbatimStatement != "" && !validText(p.VerbatimStatement, MaxStatementBytes, true) {
				return refuseRecord(RefusalInvalidField, r.ID)
			}
			if (r.Kind == KindPersonDecision || p.Kind == ProvenanceRecordedPersonStatement) && p.VerbatimStatement == "" {
				return refuseRecord(RefusalMissingVerbatim, r.ID)
			}
		}
		if v := r.Verification; v != nil {
			if !member(v.Kind, EvidenceKinds) || v.Ref != "" && !validText(v.Ref, MaxEvidenceRefBytes, false) {
				return refuseRecord(RefusalInvalidField, r.ID)
			}
		}
		if r.ObservedAt != nil && r.ValidUntil != nil && !r.ValidUntil.After(*r.ObservedAt) {
			return refuseRecord(RefusalInvalidValidityWindow, r.ID)
		}
	}
	for _, o := range doc.Omissions {
		if !identifier(o.ID, MaxIDBytes) || !identifier(o.Scope, MaxScopeBytes) || !member(o.Kind, Kinds) || !member(o.Reason, OmissionReasons) {
			return refuse(RefusalInvalidField)
		}
	}
	if doc.Coverage == CoverageComplete && len(doc.Omissions) > 0 {
		return refuse(RefusalCompleteWithOmissions)
	}
	return nil
}

func member[T comparable](v T, set []T) bool {
	for _, s := range set {
		if v == s {
			return true
		}
	}
	return false
}

func validText(s string, max int, multiline bool) bool {
	if len(s) == 0 || len(s) > max || strings.TrimSpace(s) == "" {
		return false
	}
	for _, c := range s {
		if !unicode.IsGraphic(c) && !(multiline && (c == '\n' || c == '\t' || c == '\r')) {
			return false
		}
	}
	return true
}

func identifier(s string, max int) bool {
	if !validText(s, max, false) {
		return false
	}
	for _, c := range s {
		if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("._:/-", c)) {
			return false
		}
	}
	return true
}

// validAppliesTo mirrors the cortexrecords rule: exact scopes or "<prefix>/*"
// patterns, nonempty, no duplicates, never the record's own scope.
func validAppliesTo(entries []string, own string) bool {
	seen := make(map[string]bool, len(entries))
	for _, e := range entries {
		if seen[e] || e == own || len(e) > MaxScopeBytes {
			return false
		}
		seen[e] = true
		if strings.HasSuffix(e, "/*") {
			prefix := strings.TrimSuffix(e, "*")
			if len(prefix) < 2 || !identifier(prefix, MaxScopeBytes) {
				return false
			}
		} else if !identifier(e, MaxScopeBytes) {
			return false
		}
	}
	return true
}
