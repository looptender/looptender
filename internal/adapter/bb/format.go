package bb

import (
	"encoding/json"
	"slices"

	"github.com/looptender/looptender/internal/adapter"
)

const formatSource = "bb_status"

func (a *Adapter) UnrecognizedShapes() []adapter.UnrecognizedShape { return slices.Clone(a.shapes) }

func (a *Adapter) noteFormat(shapes []adapter.UnrecognizedShape) {
	for _, s := range shapes {
		if !slices.Contains(a.shapes, s) {
			a.shapes = append(a.shapes, s)
		}
	}
}

func (a *Adapter) checkThreadFormat(out []byte) {
	var said struct {
		Thread json.RawMessage `json:"thread"`
	}
	_ = json.Unmarshal(out, &said)
	a.noteFormat(adapter.CheckFields(formatSource, "", out, adapter.Field{Name: "thread", Types: "object", Required: true}))
	a.noteFormat(adapter.CheckFields(formatSource, "thread", said.Thread,
		adapter.Field{Name: "status", Types: "string", Required: true},
		adapter.Field{Name: "providerId", Types: "string"},
		adapter.Field{Name: "queuedMessageCount", Types: "number"},
		adapter.Field{Name: "activeBackgroundAgentCount", Types: "number"}))
}

func (a *Adapter) checkLogFormat(out []byte) {
	var rows []json.RawMessage
	if json.Unmarshal(out, &rows) != nil {
		if kind := adapter.JSONKind(out); json.Valid(out) && kind != "array" {
			a.noteFormat([]adapter.UnrecognizedShape{{Source: formatSource, Kind: adapter.ShapeField, Key: "type.log:" + kind}})
		}
		return
	}
	for _, row := range rows {
		a.noteFormat(adapter.CheckFields(formatSource, "event", row,
			adapter.Field{Name: "seq", Types: "number", Required: true},
			adapter.Field{Name: "type", Types: "string", Required: true}))
	}
}

func (a *Adapter) checkEventFormat(e event) {
	var said struct {
		Info   json.RawMessage `json:"errorInfo"`
		Limits json.RawMessage `json:"rateLimits"`
	}
	_ = json.Unmarshal(e.Data, &said)
	switch e.Type {
	case "provider/error":
		a.noteFormat(adapter.CheckFields(formatSource, e.Type, e.Data,
			adapter.Field{Name: "errorInfo", Types: "object"},
			adapter.Field{Name: "willRetry", Types: "boolean"}))
		a.noteFormat(adapter.CheckFields(formatSource, "errorInfo", said.Info,
			adapter.Field{Name: "category", Types: "string", Required: true},
			adapter.Field{Name: "httpStatusCode", Types: "number"},
			adapter.Field{Name: "providerCode", Types: "string"}))
	case "turn/completed":
		a.noteFormat(adapter.CheckFields(formatSource, e.Type, e.Data, adapter.Field{Name: "status", Types: "string", Required: true}))
	case "provider/rateLimits/updated":
		a.noteFormat(adapter.CheckFields(formatSource, "", e.Data, adapter.Field{Name: "rateLimits", Types: "object", Required: true}))
		a.noteFormat(adapter.CheckFields(formatSource, "rateLimits", said.Limits,
			adapter.Field{Name: "status", Types: "string", Required: true},
			adapter.Field{Name: "windows", Types: "array"}))
	}
}
