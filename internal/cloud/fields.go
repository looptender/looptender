package cloud

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/looptender/looptender/schema"
)

type fieldRule struct {
	ref        string
	typ        string
	konst      any
	enum       []string
	pattern    *regexp.Regexp
	maxLength  int
	minimum    *float64
	maximum    *float64
	maxItems   int
	items      *fieldRule
	properties map[string]*fieldRule
	required   []string
	closed     bool
}

type FieldList struct {
	root *fieldRule
	defs map[string]*fieldRule
}

var knownKeywords = map[string]bool{
	"$schema": true, "$id": true, "title": true, "description": true, "$defs": true,
	"type": true, "additionalProperties": true, "required": true, "properties": true, "$ref": true,
	"const": true, "enum": true, "pattern": true, "maxLength": true, "minimum": true, "maximum": true,
	"maxItems": true, "items": true,
}

var pushFields = mustFieldList(schema.CloudPush)

func PushFields() *FieldList { return pushFields }

func mustFieldList(raw []byte) *FieldList {
	f, err := ParseFieldList(raw)
	if err != nil {
		panic(err)
	}
	return f
}

func ParseFieldList(raw []byte) (*FieldList, error) {
	var doc map[string]any
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := d.Decode(&doc); err != nil {
		return nil, fmt.Errorf("field list: %w", err)
	}
	f := &FieldList{defs: map[string]*fieldRule{}}
	if defs, ok := doc["$defs"].(map[string]any); ok {
		for name, v := range defs {
			m, ok := v.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("field list: $defs.%s is not an object", name)
			}
			r, err := parseRule(m, "$defs."+name)
			if err != nil {
				return nil, err
			}
			f.defs[name] = r
		}
	}
	root, err := parseRule(doc, "")
	if err != nil {
		return nil, err
	}
	f.root = root
	if err := f.checkRefs(root, map[*fieldRule]bool{}); err != nil {
		return nil, err
	}
	for _, r := range f.defs {
		if err := f.checkRefs(r, map[*fieldRule]bool{}); err != nil {
			return nil, err
		}
	}
	return f, nil
}

func (f *FieldList) checkRefs(r *fieldRule, seen map[*fieldRule]bool) error {
	if r == nil || seen[r] {
		return nil
	}
	seen[r] = true
	if r.ref != "" {
		if _, ok := f.defs[r.ref]; !ok {
			return fmt.Errorf("field list: unknown $ref %q", r.ref)
		}
	}
	if err := f.checkRefs(r.items, seen); err != nil {
		return err
	}
	for _, p := range r.properties {
		if err := f.checkRefs(p, seen); err != nil {
			return err
		}
	}
	return nil
}

func parseRule(m map[string]any, at string) (*fieldRule, error) {
	r := &fieldRule{maxLength: -1, maxItems: -1}
	for k := range m {
		if !knownKeywords[k] {
			return nil, fmt.Errorf("field list: %s uses keyword %q this client does not enforce", at, k)
		}
	}
	if v, ok := m["$ref"].(string); ok {
		name, found := strings.CutPrefix(v, "#/$defs/")
		if !found {
			return nil, fmt.Errorf("field list: %s has a non-local $ref", at)
		}
		r.ref = name
		return r, nil
	}
	if v, ok := m["type"].(string); ok {
		r.typ = v
	}
	if v, ok := m["const"]; ok {
		r.konst = v
	}
	if v, ok := m["enum"].([]any); ok {
		for _, e := range v {
			s, ok := e.(string)
			if !ok {
				return nil, fmt.Errorf("field list: %s enum must list strings", at)
			}
			r.enum = append(r.enum, s)
		}
	}
	if v, ok := m["pattern"].(string); ok {
		re, err := regexp.Compile(v)
		if err != nil {
			return nil, fmt.Errorf("field list: %s pattern: %w", at, err)
		}
		r.pattern = re
	}
	var err error
	if r.maxLength, err = intKeyword(m, "maxLength", at); err != nil {
		return nil, err
	}
	if r.maxItems, err = intKeyword(m, "maxItems", at); err != nil {
		return nil, err
	}
	for _, k := range []string{"minimum", "maximum"} {
		if n, ok := m[k].(json.Number); ok {
			x, err := n.Float64()
			if err != nil {
				return nil, fmt.Errorf("field list: %s %s: %w", at, k, err)
			}
			if k == "minimum" {
				r.minimum = &x
			} else {
				r.maximum = &x
			}
		}
	}
	if v, ok := m["additionalProperties"]; ok {
		if b, isBool := v.(bool); !isBool || b {
			return nil, fmt.Errorf("field list: %s must close its properties", at)
		}
		r.closed = true
	}
	if r.typ == "object" && !r.closed {
		return nil, fmt.Errorf("field list: %s is an object without additionalProperties false", at)
	}
	if v, ok := m["required"].([]any); ok {
		for _, e := range v {
			s, _ := e.(string)
			r.required = append(r.required, s)
		}
	}
	if v, ok := m["properties"].(map[string]any); ok {
		r.properties = map[string]*fieldRule{}
		for name, pv := range v {
			pm, ok := pv.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("field list: %s.%s is not an object", at, name)
			}
			pr, err := parseRule(pm, at+"."+name)
			if err != nil {
				return nil, err
			}
			r.properties[name] = pr
		}
	}
	if v, ok := m["items"].(map[string]any); ok {
		ir, err := parseRule(v, at+"[]")
		if err != nil {
			return nil, err
		}
		r.items = ir
	}
	if r.typ == "array" && r.maxItems < 0 {
		return nil, fmt.Errorf("field list: %s is an array without maxItems", at)
	}
	if r.typ == "string" && r.maxLength < 0 {
		return nil, fmt.Errorf("field list: %s is a string without maxLength", at)
	}
	return r, nil
}

func intKeyword(m map[string]any, k, at string) (int, error) {
	n, ok := m[k].(json.Number)
	if !ok {
		return -1, nil
	}
	x, err := n.Int64()
	if err != nil || x < 0 {
		return -1, fmt.Errorf("field list: %s %s must be a non-negative integer", at, k)
	}
	return int(x), nil
}

var ErrOutsideFieldList = errors.New("payload carries something outside the field list")

func (f *FieldList) Check(body []byte) error {
	d := json.NewDecoder(bytes.NewReader(body))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return fmt.Errorf("%w: not JSON", ErrOutsideFieldList)
	}
	if d.More() {
		return fmt.Errorf("%w: trailing data", ErrOutsideFieldList)
	}
	return f.check(f.root, v, "$")
}

func (f *FieldList) check(r *fieldRule, v any, at string) error {
	if r.ref != "" {
		return f.check(f.defs[r.ref], v, at)
	}
	fail := func(why string) error { return fmt.Errorf("%w: %s %s", ErrOutsideFieldList, at, why) }
	if r.konst != nil {
		if fmt.Sprint(r.konst) != fmt.Sprint(v) {
			return fail("is not the constant")
		}
		return nil
	}
	if r.enum != nil {
		s, ok := v.(string)
		if !ok || !contains(r.enum, s) {
			return fail("is not one of the listed values")
		}
		return nil
	}
	switch r.typ {
	case "object":
		m, ok := v.(map[string]any)
		if !ok {
			return fail("is not an object")
		}
		for _, k := range r.required {
			if _, ok := m[k]; !ok {
				return fail("lacks " + k)
			}
		}
		keys := make([]string, 0, len(m))
		for k := range m {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			pr, ok := r.properties[k]
			if !ok {
				return fail("has a field not on the list")
			}
			if err := f.check(pr, m[k], at+"."+k); err != nil {
				return err
			}
		}
	case "array":
		a, ok := v.([]any)
		if !ok {
			return fail("is not an array")
		}
		if len(a) > r.maxItems {
			return fail("has too many items")
		}
		for i, e := range a {
			if err := f.check(r.items, e, fmt.Sprintf("%s[%d]", at, i)); err != nil {
				return err
			}
		}
	case "string":
		s, ok := v.(string)
		if !ok {
			return fail("is not a string")
		}
		if !utf8.ValidString(s) || utf8.RuneCountInString(s) > r.maxLength {
			return fail("is too long")
		}
		if r.pattern != nil && !r.pattern.MatchString(s) {
			return fail("does not match its pattern")
		}
	case "integer":
		n, ok := v.(json.Number)
		if !ok {
			return fail("is not a number")
		}
		x, err := n.Int64()
		if err != nil {
			return fail("is not an integer")
		}
		if (r.minimum != nil && float64(x) < *r.minimum) || (r.maximum != nil && float64(x) > *r.maximum) {
			return fail("is out of range")
		}
	case "boolean":
		if _, ok := v.(bool); !ok {
			return fail("is not a boolean")
		}
	default:
		return fail("has no type the client knows")
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, e := range list {
		if e == s {
			return true
		}
	}
	return false
}

func (f *FieldList) Enum(path ...string) []string {
	r := f.root
	for _, p := range path {
		r = f.resolve(r)
		if p == "[]" {
			r = r.items
		} else {
			r = r.properties[p]
		}
		if r == nil {
			return nil
		}
	}
	return f.resolve(r).enum
}

func (f *FieldList) resolve(r *fieldRule) *fieldRule {
	for r != nil && r.ref != "" {
		r = f.defs[r.ref]
	}
	return r
}
