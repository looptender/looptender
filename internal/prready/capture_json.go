package prready

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"
)

// External extension values are skipped, still under byte/depth/token bounds.
// Only exact supported member names contribute evidence. Owned records instead
// reject every unknown member. Presence survives as missing versus nil versus value.
type captureObject map[string]any
type captureSchema map[string]captureSchema

var captureInvalid = errors.New("invalid_evidence")

func captureJSON(raw []byte, schema captureSchema, owned bool) (any, error) {
	if len(raw) > MaxBytes || !utf8.Valid(raw) {
		return nil, captureInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	tokens := 0
	var value func(captureSchema, int, bool) (any, error)
	next := func() (json.Token, error) {
		tokens++
		if tokens > 65536 {
			return nil, captureInvalid
		}
		return d.Token()
	}
	value = func(s captureSchema, depth int, ignore bool) (any, error) {
		if depth > 32 {
			return nil, captureInvalid
		}
		t, e := next()
		if e != nil {
			return nil, captureInvalid
		}
		delim, ok := t.(json.Delim)
		if !ok {
			return t, nil
		}
		switch delim {
		case '{':
			m := captureObject{}
			for d.More() {
				kt, e := next()
				k, ok := kt.(string)
				if e != nil || !ok {
					return nil, captureInvalid
				}
				child, known := s[k]
				if !ignore {
					for recognized := range s {
						if k != recognized && strings.EqualFold(k, recognized) {
							return nil, captureInvalid
						}
					}
					if owned && !known {
						return nil, captureInvalid
					}
					if _, dup := m[k]; known && dup {
						return nil, captureInvalid
					}
				}
				v, e := value(child, depth+1, ignore || !known)
				if e != nil {
					return nil, e
				}
				if known && !ignore {
					m[k] = v
				}
			}
			end, e := next()
			if e != nil || end != json.Delim('}') {
				return nil, captureInvalid
			}
			return m, nil
		case '[':
			a := []any{}
			for d.More() {
				v, e := value(s, depth+1, ignore)
				if e != nil {
					return nil, e
				}
				if !ignore {
					a = append(a, v)
				}
			}
			end, e := next()
			if e != nil || end != json.Delim(']') {
				return nil, captureInvalid
			}
			return a, nil
		}
		return nil, captureInvalid
	}
	v, e := value(schema, 0, false)
	if e != nil {
		return nil, e
	}
	if _, e = d.Token(); e != io.EOF {
		return nil, captureInvalid
	}
	return v, nil
}
func object(v any) captureObject            { m, _ := v.(captureObject); return m }
func text(m captureObject, k string) string { s, _ := m[k].(string); return s }
func boundedText(s string, n int) bool {
	return s != "" && len(s) <= n && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}
func integer(v any, max int64) (int64, bool) {
	n, ok := v.(json.Number)
	if !ok {
		return 0, false
	}
	s := string(n)
	if strings.ContainsAny(s, ".eE+") {
		return 0, false
	}
	i, e := strconv.ParseInt(s, 10, 64)
	return i, e == nil && i >= 0 && i <= max
}
func presence(m captureObject, k string) string {
	v, ok := m[k]
	if !ok {
		return "absent"
	}
	if v == nil {
		return "null"
	}
	return "value"
}
func fields(names ...string) captureSchema {
	s := captureSchema{}
	for _, n := range names {
		s[n] = nil
	}
	return s
}
func connectionSchema(row captureSchema) captureSchema {
	return captureSchema{"totalCount": nil, "pageInfo": fields("hasNextPage"), "nodes": row}
}

var oidSchema = fields("oid")
var prCaptureSchema = func() captureSchema {
	p := fields("id", "state", "isDraft", "headRefOid", "baseRefOid", "baseRefName", "updatedAt", "mergeable", "mergeStateStatus", "reviewDecision")
	p["baseRef"] = captureSchema{"target": oidSchema, "branchProtectionRule": {"requiresStatusChecks": nil, "requiredStatusChecks": {"context": nil, "app": fields("databaseId")}}}
	p["potentialMergeCommit"] = captureSchema{"oid": nil, "parents": connectionSchema(oidSchema)}
	p["reviewThreads"] = connectionSchema(fields("id", "isResolved"))
	r := fields("id", "state", "submittedAt", "updatedAt")
	r["author"] = fields("login")
	r["commit"] = oidSchema
	p["reviews"] = connectionSchema(r)
	p["comments"] = fields("totalCount")
	return captureSchema{"errors": nil, "data": {"repository": {"pullRequest": p}}}
}()
var checksCaptureSchema = captureSchema{"total_count": nil, "check_runs": {"id": nil, "name": nil, "status": nil, "conclusion": nil, "started_at": nil, "completed_at": nil, "head_sha": nil, "app": fields("id"), "check_suite": fields("id"), "external_id": nil, "details_url": nil}}
var statusesCaptureSchema = captureSchema{"total_count": nil, "statuses": {"id": nil, "context": nil, "state": nil, "sha": nil}}
var rulesCaptureSchema = captureSchema{"type": nil, "parameters": nil}
