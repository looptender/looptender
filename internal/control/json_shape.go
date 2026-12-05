package control

import (
	"encoding/json"
	"reflect"
	"strings"
	"time"
)

// Match exact JSON tags recursively rather than approximating encoding/json's
// Unicode case folding. Null is legitimate only for nullable pointer/slice
// fields emitted by existing controls; scalar null must not erase a hold.
func ExactJSONShape(d *json.Decoder, typ reflect.Type) bool {
	return exactJSONShape(d, typ, 0, false)
}

func exactJSONShape(d *json.Decoder, typ reflect.Type, depth int, required bool) bool {
	if depth > 64 {
		return false
	}
	tok, err := d.Token()
	if err != nil {
		return false
	}
	if tok == nil {
		return typ.Kind() == reflect.Pointer || typ.Kind() == reflect.Slice
	}
	for typ.Kind() == reflect.Pointer {
		typ = typ.Elem()
	}
	delim, container := tok.(json.Delim)
	if !container {
		return typ.Kind() != reflect.Struct || typ == reflect.TypeOf(time.Time{})
	}
	switch delim {
	case '{':
		if typ.Kind() != reflect.Struct || typ == reflect.TypeOf(time.Time{}) {
			return false
		}
		fields := map[string]reflect.Type{}
		needed := map[string]bool{}
		for i := 0; i < typ.NumField(); i++ {
			field := typ.Field(i)
			name := strings.Split(field.Tag.Get("json"), ",")[0]
			if field.PkgPath == "" && name != "" && name != "-" {
				fields[name] = field.Type
				if required && !strings.Contains(field.Tag.Get("json"), ",omitempty") {
					needed[name] = true
				}
			}
		}
		seen := map[string]bool{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return false
			}
			name, ok := key.(string)
			if !ok || seen[name] {
				return false
			}
			field, ok := fields[name]
			if !ok {
				return false
			}
			seen[name] = true
			delete(needed, name)
			if !exactJSONShape(d, field, depth+1, required) {
				return false
			}
		}
		if len(needed) != 0 {
			return false
		}
	case '[':
		if typ.Kind() != reflect.Slice {
			return false
		}
		for d.More() {
			if !exactJSONShape(d, typ.Elem(), depth+1, required) {
				return false
			}
		}
	default:
		return false
	}
	_, err = d.Token()
	return err == nil
}
