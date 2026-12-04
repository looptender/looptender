package prready

import (
	"encoding/json"
	"reflect"
	"testing"
)

// Marshal directly: the decoder must refuse contradictory persisted bytes,
// independently of the encoder's validation of newly created records.
func TestDeliveryCacheRejectsContradictoryRelations(t *testing.T) {
	cases := []struct {
		name string
		edit func(*Observation)
	}{
		{"policy error empty complete", func(o *Observation) {
			o.Policy = PolicyEvidence{Endpoint: Endpoint{"error", "rules"}, Completeness: "complete", QueueRequirement: "absent_in_complete_rules", Rules: []string{}}
		}},
		{"policy not attempted retained rules", func(o *Observation) {
			o.Policy.Endpoint.Outcome = "not_attempted"
			o.Policy.Completeness = "unknown"
			o.Policy.QueueRequirement = "unknown"
		}},
		{"policy error retained rules", func(o *Observation) {
			o.Policy.Endpoint.Outcome = "error"
			o.Policy.Completeness = "unknown"
			o.Policy.QueueRequirement = "unknown"
		}},
		{"policy invalid complete", func(o *Observation) { o.Policy.Endpoint.Outcome = "invalid" }},
		{"policy invalid claims present", func(o *Observation) { o.Policy.Endpoint.Outcome = "invalid"; o.Policy.Completeness = "unknown" }},
		{"policy queue erased", func(o *Observation) { o.Policy.QueueRequirement = "absent_in_complete_rules" }},
		{"policy queue invented", func(o *Observation) { o.Policy.Rules = []string{} }},
		{"policy absent changed unknown", func(o *Observation) { o.Policy.Rules = []string{}; o.Policy.QueueRequirement = "unknown" }},
		{"policy short inventory incomplete", func(o *Observation) { o.Policy.Completeness = "incomplete" }},
		{"policy full page complete", func(o *Observation) {
			o.Policy.Rules = make([]string, 100)
			for i := range o.Policy.Rules {
				o.Policy.Rules[i] = "unsupported"
			}
			o.Policy.QueueRequirement = "absent_in_complete_rules"
		}},
		{"status none with nonzero count", func(o *Observation) { o.HeadStatuses.Count = 1 }},
		{"status present empty complete", func(o *Observation) { o.HeadStatuses.Result = "present_unsupported" }},
		{"status none partial", func(o *Observation) { o.HeadStatuses.Completeness = "incomplete" }},
		{"status admitted unknown", func(o *Observation) { o.HeadStatuses.Completeness = "unknown"; o.HeadStatuses.Result = "unknown" }},
		{"checks complete empty unknown result", func(o *Observation) {
			o.HeadChecks.Rows = []CheckRow{}
			o.HeadChecks.Results = map[string]int{}
			o.HeadChecks.Summary = "unknown"
		}},
	}
	for _, out := range []string{"not_attempted", "error", "invalid"} {
		outcome := out
		cases = append(cases, struct {
			name string
			edit func(*Observation)
		}{"status " + out + " complete empty", func(o *Observation) { o.HeadStatuses.Endpoint.Outcome = outcome }})
		cases = append(cases, struct {
			name string
			edit func(*Observation)
		}{"status " + out + " attributed count", func(o *Observation) {
			o.HeadStatuses.Endpoint.Outcome = outcome
			o.HeadStatuses.Completeness = "unknown"
			o.HeadStatuses.Result = "unknown"
			o.HeadStatuses.Count = 1
		}})
	}
	for _, c := range []string{"complete", "incomplete"} {
		complete := c
		cases = append(cases, struct {
			name string
			edit func(*Observation)
		}{"duplicate attempts " + c, func(o *Observation) {
			r := o.HeadChecks.Rows[0]
			r.ID++
			o.HeadChecks.Rows = append(o.HeadChecks.Rows, r)
			o.HeadChecks.Results[r.Result]++
			o.HeadChecks.Completeness = complete
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := recordFixture(t)
			tc.edit(&r.Settled.Observation)
			raw, e := json.Marshal(r)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = DecodeDeliveryRecord(raw); e == nil {
				t.Fatal("contradictory cache admitted")
			}
		})
	}
}

func TestDeliveryCacheActualProjectorRoundtrips(t *testing.T) {
	cases := []struct {
		name string
		edit func([][]byte)
	}{
		{"admitted", func(a [][]byte) {}},
		{"failed PR", func(a [][]byte) { a[0] = nil }},
		{"failed endpoints", func(a [][]byte) { a[1] = nil; a[2] = nil; a[5] = nil }},
		{"invalid endpoints", func(a [][]byte) { a[1] = []byte(`null`); a[2] = []byte(`null`); a[5] = []byte(`null`) }},
		{"invalid partial rules", func(a [][]byte) { a[5] = []byte(`[{"type":"merge_queue"},{"type":null}]`) }},
		{"complete empty statuses", func(a [][]byte) { a[2] = []byte(`{"total_count":0,"statuses":[]}`) }},
		{"partial empty statuses", func(a [][]byte) { a[2] = []byte(`{"total_count":2,"statuses":[]}`) }},
		{"partial populated statuses", func(a [][]byte) { a[2] = []byte(`{"total_count":2,"statuses":[{"id":1}]}`) }},
		{"invalid status after valid row", func(a [][]byte) { a[2] = []byte(`{"total_count":2,"statuses":[{"id":1},{"id":null}]}`) }},
		{"complete no queue", func(a [][]byte) { a[5] = []byte(`[{"type":"pull_request"}]`) }},
	}
	for _, queue := range []bool{false, true} {
		q := queue
		name := "full rules without queue"
		if q {
			name = "full rules with queue"
		}
		cases = append(cases, struct {
			name string
			edit func([][]byte)
		}{name, func(a [][]byte) {
			rules := make([]map[string]string, 100)
			for i := range rules {
				rules[i] = map[string]string{"type": "pull_request"}
			}
			if q {
				rules[0]["type"] = "merge_queue"
			}
			a[5], _ = json.Marshal(rules)
		}})
	}
	for _, invalid := range []bool{false, true} {
		bad := invalid
		name := "ambiguous checks"
		if bad {
			name = "invalid partial ambiguous checks"
		}
		cases = append(cases, struct {
			name string
			edit func([][]byte)
		}{name, func(a [][]byte) {
			var m map[string]any
			json.Unmarshal(a[1], &m)
			rows := m["check_runs"].([]any)
			raw, _ := json.Marshal(rows[0])
			var row map[string]any
			json.Unmarshal(raw, &row)
			row["id"] = 2
			rows = append(rows, row)
			if bad {
				rows = append(rows, map[string]any{"id": nil})
			}
			m["check_runs"] = rows
			m["total_count"] = len(rows)
			a[1], _ = json.Marshal(m)
		}})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := captureFixture(t)
			tc.edit(a)
			o, _ := captureRun(t, a)
			r := recordFixture(t)
			r.Settled.Observation = o
			raw, e := EncodeDeliveryRecord(r)
			if e != nil {
				t.Fatal("actual projector refused", e)
			}
			got, e := DecodeDeliveryRecord(raw)
			if e != nil || !reflect.DeepEqual(got, r) {
				t.Fatal("projector roundtrip", e)
			}
			switch tc.name {
			case "ambiguous checks":
				if o.HeadChecks.Completeness != "ambiguous" {
					t.Fatal(o.HeadChecks)
				}
			case "invalid partial ambiguous checks":
				if o.HeadChecks.Endpoint.Outcome != "invalid" || len(o.HeadChecks.Rows) != 2 || o.HeadChecks.Completeness != "unknown" {
					t.Fatal(o.HeadChecks)
				}
			case "invalid partial rules":
				if len(o.Policy.Rules) != 1 || o.Policy.Endpoint.Outcome != "invalid" {
					t.Fatal(o.Policy)
				}
			}
		})
	}
}
