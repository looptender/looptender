package adapter

import (
	"encoding/json"
	"reflect"
	"testing"
)

func TestCheckFieldsComparesNamesAndTypesOnly(t *testing.T) {
	fields := []Field{{Name: "status", Types: "string", Required: true}, {Name: "count", Types: "number"}, {Name: "code", Types: "number string"}}
	for name, c := range map[string]struct {
		raw  string
		want []string
	}{
		"as expected":                {`{"status":"example","count":2,"code":"x"}`, nil},
		"any value":                  {`{"status":"never seen before","count":-9e9,"code":7}`, nil},
		"an added field":             {`{"status":"example","example_new":{"a":1}}`, nil},
		"an optional field left out": {`{"status":"example"}`, nil},
		"an optional field null":     {`{"status":"example","count":null}`, nil},
		"a required field left out":  {`{"count":2}`, []string{"missing.example.status"}},
		"a required field null":      {`{"status":null}`, []string{"type.example.status:null"}},
		"other types":                {`{"status":{"a":"private"},"count":"private","code":[1]}`, []string{"type.example.status:object", "type.example.count:string", "type.example.code:array"}},
		"not an object":              {`["example"]`, nil},
		"no field at all":            {``, nil},
	} {
		t.Run(name, func(t *testing.T) {
			var got []string
			for _, s := range CheckFields("bb_status", "example", json.RawMessage(c.raw), fields...) {
				if s.Source != "bb_status" || s.Kind != ShapeField {
					t.Errorf("%+v", s)
				}
				got = append(got, s.Key)
			}
			if !reflect.DeepEqual(got, c.want) {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestFieldChangeReadsWhatCheckFieldsWrites(t *testing.T) {
	for key, want := range map[string][3]string{
		"missing.thread.status":      {"thread.status", "", "true"},
		"type.usage.count:string":    {"usage.count", "string", "true"},
		"missing.":                   {"", "", "false"},
		"type.usage.count":           {"", "", "false"},
		"redacted:0123456789ab":      {"", "", "false"},
		"example.event/with:a_colon": {"", "", "false"},
	} {
		field, kind, ok := FieldChange(key)
		if field != want[0] || kind != want[1] || ok != (want[2] == "true") {
			t.Errorf("%s: %q %q %v", key, field, kind, ok)
		}
	}
}
