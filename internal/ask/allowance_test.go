package ask

import (
	"encoding/json"
	"testing"
)

func TestASendAllowanceRequestOnlyLowers(t *testing.T) {
	cat := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).WithRecords(Records{SendAllowances: map[string]int64{
		"l000000000001": 100,
		"l000000000002": 0,
		"l000000000003": 100,
		"l000000000009": 100,
	}}).Saying("example-api, example-docs, example-gone and l000000000009 to 40, 99, 500, 101, 5000, 100, 0, 1000001 sends")
	const capped, unlimited, archived = "l000000000001", "l000000000002", "l000000000003"
	request := func(key, rest string) string {
		return `{"kind":"loop","action":"set_send_allowance","key":"` + key + `"` + rest + `}`
	}
	accepted := []struct {
		name, raw, key, title, prepare string
		want                           int64
	}{
		{"lower a set allowance", request(capped, `,"allowance":40`), capped, "Lower the send allowance for example-api to 40", `{"action":"set_send_allowance","allowance":40,"loop":"l000000000001","lowerOnly":true}`, 40},
		{"lower by one", request(capped, `,"allowance":99`), capped, "Lower the send allowance for example-api to 99", `{"action":"set_send_allowance","allowance":99,"loop":"l000000000001","lowerOnly":true}`, 99},
		{"set an allowance where there was none", request(unlimited, `,"allowance":500`), unlimited, "Lower the send allowance for example-docs to 500", `{"action":"set_send_allowance","allowance":500,"loop":"l000000000002","lowerOnly":true}`, 500},
	}
	for _, tc := range accepted {
		t.Run(tc.name, func(t *testing.T) {
			p := ValidateProposal(json.RawMessage(tc.raw), cat)
			if p == nil {
				t.Fatal("dropped")
			}
			prepare, _ := json.Marshal(p.PrepareBody)
			confirm, _ := json.Marshal(p.ConfirmBody)
			if p.Kind != "loop" || p.Action != "set_send_allowance" || p.Key != tc.key || p.Allowance == nil || *p.Allowance != tc.want || p.Title != tc.title || !p.RequiresAllowChanges || p.PreparePath != "api/v2/routes/prepare" || p.ConfirmPath != "api/v2/routes/confirm" || string(prepare) != tc.prepare || string(confirm) != `{"action":"set_send_allowance","loop":"`+tc.key+`"}` {
				t.Fatalf("%+v with %s and %s", p, prepare, confirm)
			}
		})
	}
	noRecords := ParseCatalog(json.RawMessage(proposalFixtureSnapshot)).Saying("example-api, example-docs, example-gone and l000000000009 to 40, 99, 500, 101, 5000, 100, 0, 1000001 sends")
	refused := []struct {
		name, raw string
		cat       Catalog
	}{
		{"raise", request(capped, `,"allowance":101`), cat},
		{"raise far", request(capped, `,"allowance":5000`), cat},
		{"the same number", request(capped, `,"allowance":100`), cat},
		{"zero, which means no limit", request(capped, `,"allowance":0`), cat},
		{"a negative number", request(capped, `,"allowance":-1`), cat},
		{"no number", request(capped, ``), cat},
		{"a number as text", request(capped, `,"allowance":"40"`), cat},
		{"a fraction", request(capped, `,"allowance":40.5`), cat},
		{"more than any allowance", request(unlimited, `,"allowance":1000001`), cat},
		{"a renewal beside it", request(capped, `,"allowance":40,"renew":true`), cat},
		{"a mode beside it", request(capped, `,"allowance":40,"mode":"own"`), cat},
		{"a name beside it", request(capped, `,"allowance":40,"name":"example"`), cat},
		{"a switch beside it", request(capped, `,"allowance":40,"enabled":true`), cat},
		{"an archived loop", request(archived, `,"allowance":40`), cat},
		{"a loop nobody has", request("l000000000009", `,"allowance":40`), cat},
		{"a loop whose allowance was not read", request(capped, `,"allowance":40`), noRecords},
		{"an allowance on a pause", `{"kind":"loop","action":"pause","key":"` + capped + `","allowance":40}`, cat},
		{"an allowance on an account request", `{"kind":"account","action":"set_default_route_order","enabled":true,"allowance":40}`, cat},
		{"an allowance kind", `{"kind":"allowance","action":"set_send_allowance","key":"` + capped + `","allowance":40}`, cat},
		{"a renewal", `{"kind":"loop","action":"renew_send_allowance","key":"` + capped + `"}`, cat},
		{"a number the person did not give", request(capped, `,"allowance":40`), cat.Saying("lower the send allowance of example-api")},
		{"another number than the one they gave", request(capped, `,"allowance":40`), cat.Saying("lower the send allowance of example-api to 60")},
		{"a number inside another number", request(capped, `,"allowance":40`), cat.Saying("lower the send allowance of example-api to 400")},
		{"a loop the person did not name", request(capped, `,"allowance":40`), cat.Saying("lower the send allowance to 40")},
		{"another loop than the one they named", request(capped, `,"allowance":40`), cat.Saying("lower the send allowance of example-docs to 40")},
	}
	for _, tc := range refused {
		t.Run(tc.name, func(t *testing.T) {
			if !json.Valid([]byte(tc.raw)) {
				t.Fatalf("the example is not JSON: %s", tc.raw)
			}
			if p := ValidateProposal(json.RawMessage(tc.raw), tc.cat); p != nil {
				t.Fatalf("became a card: %+v", p)
			}
		})
	}
}
