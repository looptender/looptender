package cortexrecords

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"
)

var (
	allowedRecordKeys = map[string]struct{}{
		"schemaVersion": {},
		"id":            {},
		"kind":          {},
		"scope":         {},
		"appliesTo":     {},
		"fireOn":        {},
		"claim":         {},
		"status":        {},
		"observedAt":    {},
		"provenance":    {},
		"supersedes":    {},
		"conflictsWith": {},
		"verification":  {},
	}
	allowedProvenanceKeys = map[string]struct{}{
		"kind":              {},
		"sourceRef":         {},
		"recordedBy":        {},
		"verbatimStatement": {},
	}
	allowedVerificationKeys = map[string]struct{}{
		"kind": {},
		"ref":  {},
	}
)

// decodeStrictRecord parses a single JSON object into a Record, rejecting
// duplicate keys, case-aliased or unknown fields, excess nesting depth,
// trailing values, and unsupported schema versions.
func decodeStrictRecord(raw []byte, relPath string, blockIndex int) (Record, error) {
	if len(raw) > MaxBlockBytes {
		return Record{}, refuse(
			RefusalInputBound,
			"record block exceeds maximum byte bound",
			fmt.Sprintf("%s block %d exceeds %d bytes", relPath, blockIndex, MaxBlockBytes),
		)
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()

	val, err := decodeStrictValue(dec, 0, relPath, blockIndex)
	if err != nil {
		return Record{}, err
	}
	if _, err := dec.Token(); err != io.EOF {
		return Record{}, refuse(
			RefusalTrailingData,
			"record block contains trailing JSON data",
			fmt.Sprintf("%s block %d has trailing tokens after JSON object", relPath, blockIndex),
		)
	}
	obj, ok := val.(map[string]any)
	if !ok {
		return Record{}, refuse(
			RefusalMalformedJSON,
			"record block must be a JSON object",
			fmt.Sprintf("%s block %d top-level value is not an object", relPath, blockIndex),
		)
	}

	allowed := allowedRecordKeys
	if sv, ok := parseStrictInt(obj["schemaVersion"]); ok && sv == FeedbackSchemaVersion {
		allowed = make(map[string]struct{}, len(allowedRecordKeys)+1)
		for k := range allowedRecordKeys {
			allowed[k] = struct{}{}
		}
		allowed["feedback"] = struct{}{}
	}
	if err := checkExactKeys(obj, allowed, "record", relPath, blockIndex); err != nil {
		return Record{}, err
	}

	// schemaVersion (required exact integer; v2 additionally requires feedback)
	svRaw, hasSV := obj["schemaVersion"]
	if !hasSV {
		return Record{}, refuse(
			RefusalUnsupportedSchema,
			"record is missing required schemaVersion",
			fmt.Sprintf("%s block %d missing schemaVersion", relPath, blockIndex),
		)
	}
	sv, ok := parseStrictInt(svRaw)
	if !ok {
		return Record{}, refuse(
			RefusalUnsupportedSchema,
			"record schemaVersion must be an integer",
			fmt.Sprintf("%s block %d has non-integer schemaVersion", relPath, blockIndex),
		)
	}
	if sv != SchemaVersion && (sv != FeedbackSchemaVersion || obj["feedback"] == nil) {
		return Record{}, refuse(
			RefusalUnsupportedSchema,
			"unsupported record schemaVersion",
			fmt.Sprintf("%s block %d has unsupported schemaVersion %d", relPath, blockIndex, sv),
		)
	}

	rec := Record{SchemaVersion: sv}

	var rerr error
	if rec.ID, rerr = requireStringField(obj, "id", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	kindStr, rerr := requireStringField(obj, "kind", relPath, blockIndex)
	if rerr != nil {
		return Record{}, rerr
	}
	rec.Kind = RecordKind(kindStr)

	if rec.Scope, rerr = requireStringField(obj, "scope", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	if rec.AppliesTo, rerr = optionalStringSliceField(obj, "appliesTo", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	if fv, has := obj["fireOn"]; has {
		if rec.FireOn, rerr = decodeFireOn(fv, relPath, blockIndex); rerr != nil {
			return Record{}, rerr
		}
	}
	if rec.Claim, rerr = requireStringField(obj, "claim", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	statusStr, rerr := requireStringField(obj, "status", relPath, blockIndex)
	if rerr != nil {
		return Record{}, rerr
	}
	rec.Status = RecordStatus(statusStr)

	obsStr, rerr := requireStringField(obj, "observedAt", relPath, blockIndex)
	if rerr != nil {
		return Record{}, rerr
	}
	obsTime, perr := time.Parse(time.RFC3339, obsStr)
	if perr != nil {
		return Record{}, refuse(
			RefusalInvalidField,
			"observedAt must be a valid RFC3339 timestamp",
			fmt.Sprintf("%s block %d (%s) has invalid observedAt", relPath, blockIndex, rec.ID),
		)
	}
	rec.ObservedAt = obsTime.UTC()

	// provenance (required object)
	provVal, hasProv := obj["provenance"]
	if !hasProv {
		return Record{}, refuse(
			RefusalInvalidField,
			"record is missing required provenance object",
			fmt.Sprintf("%s block %d (%s) missing provenance", relPath, blockIndex, rec.ID),
		)
	}
	provObj, ok := provVal.(map[string]any)
	if !ok {
		return Record{}, refuse(
			RefusalInvalidField,
			"provenance must be a JSON object",
			fmt.Sprintf("%s block %d (%s) provenance is not an object", relPath, blockIndex, rec.ID),
		)
	}
	if err := checkExactKeys(provObj, allowedProvenanceKeys, "provenance", relPath, blockIndex); err != nil {
		return Record{}, err
	}
	provKindStr, rerr := requireStringField(provObj, "kind", relPath, blockIndex)
	if rerr != nil {
		return Record{}, rerr
	}
	rec.Provenance.Kind = ProvenanceKind(provKindStr)
	if rec.Provenance.SourceRef, rerr = requireStringField(provObj, "sourceRef", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	if rec.Provenance.RecordedBy, rerr = optionalStringField(provObj, "recordedBy", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	if rec.Provenance.VerbatimStatement, rerr = optionalStringField(provObj, "verbatimStatement", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}

	// optional arrays: supersedes, conflictsWith
	if rec.Supersedes, rerr = optionalStringSliceField(obj, "supersedes", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}
	if rec.ConflictsWith, rerr = optionalStringSliceField(obj, "conflictsWith", relPath, blockIndex); rerr != nil {
		return Record{}, rerr
	}

	// optional object: verification
	if verVal, hasVer := obj["verification"]; hasVer {
		verObj, ok := verVal.(map[string]any)
		if !ok {
			return Record{}, refuse(
				RefusalInvalidField,
				"verification must be a JSON object",
				fmt.Sprintf("%s block %d (%s) verification is not an object", relPath, blockIndex, rec.ID),
			)
		}
		if err := checkExactKeys(verObj, allowedVerificationKeys, "verification", relPath, blockIndex); err != nil {
			return Record{}, err
		}
		verKindStr, rerr := requireStringField(verObj, "kind", relPath, blockIndex)
		if rerr != nil {
			return Record{}, rerr
		}
		ver := &Verification{
			Kind: EvidenceKind(verKindStr),
		}
		if ver.Ref, rerr = optionalStringField(verObj, "ref", relPath, blockIndex); rerr != nil {
			return Record{}, rerr
		}
		rec.Verification = ver
	}

	if sv == FeedbackSchemaVersion {
		rec.Feedback, rerr = decodeFeedback(obj["feedback"], relPath, blockIndex)
		if rerr != nil {
			return Record{}, rerr
		}
	}
	return rec, nil
}

func decodeStrictValue(dec *json.Decoder, depth int, relPath string, blockIndex int) (any, error) {
	if depth > MaxJSONDepth {
		return nil, refuse(
			RefusalJSONDepth,
			"record JSON exceeds maximum nesting depth",
			fmt.Sprintf("%s block %d exceeds JSON depth %d", relPath, blockIndex, MaxJSONDepth),
		)
	}
	tok, err := dec.Token()
	if err != nil {
		return nil, refuse(
			RefusalMalformedJSON,
			"record block contains malformed JSON",
			fmt.Sprintf("%s block %d malformed JSON", relPath, blockIndex),
		)
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			if depth+1 > MaxJSONDepth {
				return nil, refuse(
					RefusalJSONDepth,
					"record JSON exceeds maximum nesting depth",
					fmt.Sprintf("%s block %d exceeds JSON depth %d", relPath, blockIndex, MaxJSONDepth),
				)
			}
			m := make(map[string]any)
			seen := make(map[string]bool)
			for dec.More() {
				keyTok, err := dec.Token()
				if err != nil {
					return nil, refuse(
						RefusalMalformedJSON,
						"record block contains malformed JSON",
						fmt.Sprintf("%s block %d malformed object key", relPath, blockIndex),
					)
				}
				key, ok := keyTok.(string)
				if !ok {
					return nil, refuse(
						RefusalMalformedJSON,
						"record block contains non-string JSON key",
						fmt.Sprintf("%s block %d non-string object key", relPath, blockIndex),
					)
				}
				if seen[strings.ToLower(key)] {
					return nil, refuse(
						RefusalDuplicateKey,
						"record block contains a duplicate JSON key",
						fmt.Sprintf("%s block %d duplicate key %q", relPath, blockIndex, key),
					)
				}
				seen[strings.ToLower(key)] = true
				v, err := decodeStrictValue(dec, depth+1, relPath, blockIndex)
				if err != nil {
					return nil, err
				}
				m[key] = v
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim('}') {
				return nil, refuse(
					RefusalMalformedJSON,
					"record block contains unterminated JSON object",
					fmt.Sprintf("%s block %d unterminated object", relPath, blockIndex),
				)
			}
			return m, nil
		case '[':
			if depth+1 > MaxJSONDepth {
				return nil, refuse(
					RefusalJSONDepth,
					"record JSON exceeds maximum nesting depth",
					fmt.Sprintf("%s block %d exceeds JSON depth %d", relPath, blockIndex, MaxJSONDepth),
				)
			}
			arr := make([]any, 0)
			for dec.More() {
				if len(arr) >= MaxRefsPerRecord {
					return nil, refuse(
						RefusalInputBound,
						"record array exceeds maximum element bound",
						fmt.Sprintf("%s block %d array exceeds %d items", relPath, blockIndex, MaxRefsPerRecord),
					)
				}
				v, err := decodeStrictValue(dec, depth+1, relPath, blockIndex)
				if err != nil {
					return nil, err
				}
				arr = append(arr, v)
			}
			endTok, err := dec.Token()
			if err != nil || endTok != json.Delim(']') {
				return nil, refuse(
					RefusalMalformedJSON,
					"record block contains unterminated JSON array",
					fmt.Sprintf("%s block %d unterminated array", relPath, blockIndex),
				)
			}
			return arr, nil
		default:
			return nil, refuse(
				RefusalMalformedJSON,
				"record block contains unexpected JSON delimiter",
				fmt.Sprintf("%s block %d unexpected delimiter", relPath, blockIndex),
			)
		}
	default:
		return tok, nil
	}
}

func checkExactKeys(obj map[string]any, allowed map[string]struct{}, section, relPath string, blockIndex int) error {
	for k := range obj {
		if _, ok := allowed[k]; !ok {
			return refuse(
				RefusalUnknownField,
				"record contains an unknown or improperly cased field",
				fmt.Sprintf("%s block %d unknown field %q in %s", relPath, blockIndex, k, section),
			)
		}
	}
	return nil
}

func parseStrictInt(v any) (int, bool) {
	num, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := num.String()
	if strings.ContainsAny(s, ".eE") {
		return 0, false
	}
	n, err := strconv.Atoi(s)
	if err != nil {
		return 0, false
	}
	return n, true
}

func requireStringField(obj map[string]any, key, relPath string, blockIndex int) (string, error) {
	v, ok := obj[key]
	if !ok {
		return "", refuse(
			RefusalInvalidField,
			"record is missing a required string field",
			fmt.Sprintf("%s block %d missing required field %q", relPath, blockIndex, key),
		)
	}
	s, ok := v.(string)
	if !ok {
		return "", refuse(
			RefusalInvalidField,
			"record field must be a string",
			fmt.Sprintf("%s block %d field %q is not a string", relPath, blockIndex, key),
		)
	}
	return s, nil
}

func optionalStringField(obj map[string]any, key, relPath string, blockIndex int) (string, error) {
	v, ok := obj[key]
	if !ok {
		return "", nil
	}
	s, ok := v.(string)
	if !ok {
		return "", refuse(
			RefusalInvalidField,
			"optional record field must be a string",
			fmt.Sprintf("%s block %d field %q is not a string", relPath, blockIndex, key),
		)
	}
	return s, nil
}

func optionalStringSliceField(obj map[string]any, key, relPath string, blockIndex int) ([]string, error) {
	v, ok := obj[key]
	if !ok {
		return nil, nil
	}
	arr, ok := v.([]any)
	if !ok {
		return nil, refuse(
			RefusalInvalidField,
			"record reference list must be an array of strings",
			fmt.Sprintf("%s block %d field %q is not an array", relPath, blockIndex, key),
		)
	}
	if len(arr) > MaxRefsPerRecord {
		return nil, refuse(
			RefusalInputBound,
			"record reference list exceeds maximum bound",
			fmt.Sprintf("%s block %d field %q exceeds %d items", relPath, blockIndex, key, MaxRefsPerRecord),
		)
	}
	out := make([]string, len(arr))
	for i, elem := range arr {
		s, ok := elem.(string)
		if !ok {
			return nil, refuse(
				RefusalInvalidField,
				"record reference list entry must be a string",
				fmt.Sprintf("%s block %d field %q[%d] is not a string", relPath, blockIndex, key, i),
			)
		}
		out[i] = s
	}
	return out, nil
}
