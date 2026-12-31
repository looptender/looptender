package adapter

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
)

const (
	ShapeField     = "field"
	ShapeEventType = "event_type"
	missingField   = "missing."
	changedType    = "type."
)

type Field struct {
	Name     string
	Types    string
	Required bool
}

func JSONKind(raw json.RawMessage) string {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 {
		return ""
	}
	switch raw[0] {
	case '{':
		return "object"
	case '[':
		return "array"
	case '"':
		return "string"
	case 't', 'f':
		return "boolean"
	case 'n':
		return "null"
	}
	return "number"
}

func MissingField(source, path string) UnrecognizedShape {
	return UnrecognizedShape{Source: source, Kind: ShapeField, Key: missingField + path}
}

func CodexEndMissing() UnrecognizedShape { return MissingField("codex_events", "turn.completed") }

func FormatShapes(shapes []UnrecognizedShape) []UnrecognizedShape {
	noEnd := slices.Contains(shapes, CodexEndMissing())
	var out []UnrecognizedShape
	for _, s := range shapes {
		if s.Kind == ShapeField || s.Kind == ShapeEventType && noEnd {
			out = append(out, s)
		}
	}
	return out
}

func CheckFields(source, path string, raw json.RawMessage, fields ...Field) []UnrecognizedShape {
	var got map[string]json.RawMessage
	if json.Unmarshal(raw, &got) != nil || got == nil {
		return nil
	}
	if path != "" {
		path += "."
	}
	var out []UnrecognizedShape
	for _, f := range fields {
		kind := JSONKind(got[f.Name])
		switch {
		case kind == "" && f.Required:
			out = append(out, MissingField(source, path+f.Name))
		case kind == "" || kind == "null" && !f.Required:
		case !strings.Contains(" "+f.Types+" ", " "+kind+" "):
			out = append(out, UnrecognizedShape{Source: source, Kind: ShapeField, Key: changedType + path + f.Name + ":" + kind})
		}
	}
	return out
}

func FieldChange(key string) (field, kind string, ok bool) {
	if name, found := strings.CutPrefix(key, missingField); found {
		return name, "", name != ""
	}
	if rest, found := strings.CutPrefix(key, changedType); found {
		if name, kind, found := strings.Cut(rest, ":"); found && name != "" && kind != "" {
			return name, kind, true
		}
	}
	return "", "", false
}
