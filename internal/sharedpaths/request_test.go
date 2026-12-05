package sharedpaths

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func requestFixture(t *testing.T, mode string) map[string]any {
	t.Helper()
	var fixtures map[string]json.RawMessage
	bindingFixture(t, "operations.json", &fixtures)
	v, err := parseBindingValue(fixtures[mode+"Request"])
	if err != nil {
		t.Fatal(err)
	}
	return v.(map[string]any)
}

func requestJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func bindMembership(t *testing.T, v map[string]any) {
	t.Helper()
	digest, err := bindingDigest(v["membership"])
	if err != nil {
		t.Fatal(err)
	}
	v["membershipDigest"] = digest
}

func refuseRequest(t *testing.T, mode string, value any) {
	t.Helper()
	r, err := ParseRequest(mode, requestJSON(t, value))
	if err != errWireValue || !reflect.DeepEqual(r, Request{}) {
		t.Fatalf("invalid request admitted or partial data returned: %v", err)
	}
}

func TestSharedPathsRequestFrozenOperations(t *testing.T) {
	var fixture map[string]json.RawMessage
	bindingFixture(t, "operations.json", &fixture)
	for _, mode := range []string{"describe", "validate", "collect"} {
		t.Run(mode, func(t *testing.T) {
			r, err := ParseRequest(mode, fixture[mode+"Request"])
			if err != nil {
				t.Fatal(err)
			}
			var response struct{ RequestDigest string }
			if err := json.Unmarshal(fixture[mode+"Response"], &response); err != nil {
				t.Fatal(err)
			}
			if r.Mode != mode || r.BudgetMS != 20000 || r.Record.ID != "record-example" || r.Digest() != response.RequestDigest {
				t.Fatal("frozen request fields or binding mismatch")
			}
			for _, other := range []string{"describe", "validate", "collect", "COLLECT", ""} {
				if other == mode {
					continue
				}
				if got, err := ParseRequest(other, fixture[mode+"Request"]); err == nil || got.Digest() != "" {
					t.Fatal("cross-mode request accepted")
				}
			}
		})
	}
}

func TestSharedPathsRequestSchemaVectors(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name, Schema, Expected string
			Value                  json.RawMessage
		}
	}
	bindingFixture(t, "schema-vectors.json", &fixture)
	count := 0
	for _, c := range fixture.Cases {
		mode := strings.TrimSuffix(c.Schema, "Request")
		if mode == c.Schema {
			continue
		} // Descriptor/response admission is separate.
		count++
		t.Run(c.Name, func(t *testing.T) {
			_, err := ParseRequest(mode, c.Value)
			if (err == nil) != (c.Expected == "admit") {
				t.Fatalf("schema admission mismatch: %v", err)
			}
		})
	}
	if count != 8 {
		t.Fatalf("request fixture inventory changed: %d", count)
	}
}

func TestSharedPathsRequestRawVectors(t *testing.T) {
	var fixture struct {
		Cases []struct{ Name, UTF8Hex string }
	}
	bindingFixture(t, "raw-vectors.json", &fixture)
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			raw, err := hex.DecodeString(c.UTF8Hex)
			if err != nil {
				t.Fatal(err)
			}
			// Encoder-only positive roots are not operation requests either.
			if got, err := ParseRequest("describe", raw); err != errWireValue || !reflect.DeepEqual(got, Request{}) {
				t.Fatal("raw/shape refusal failed")
			}
		})
	}
}

func TestSharedPathsRequestExactFields(t *testing.T) {
	for _, mode := range []string{"describe", "validate", "collect"} {
		original := requestFixture(t, mode)
		for key := range original {
			t.Run(mode+"/missing-"+key, func(t *testing.T) {
				v := requestFixture(t, mode)
				delete(v, key)
				refuseRequest(t, mode, v)
			})
			t.Run(mode+"/alias-"+key, func(t *testing.T) {
				v := requestFixture(t, mode)
				v[strings.ToUpper(key)] = v[key]
				delete(v, key)
				refuseRequest(t, mode, v)
			})
			t.Run(mode+"/null-"+key, func(t *testing.T) {
				v := requestFixture(t, mode)
				v[key] = nil
				refuseRequest(t, mode, v)
			})
		}
	}
	v := requestFixture(t, "describe")
	for key := range v["record"].(map[string]any) {
		t.Run("record/missing-"+key, func(t *testing.T) {
			x := requestFixture(t, "describe")
			delete(x["record"].(map[string]any), key)
			refuseRequest(t, "describe", x)
		})
	}
	t.Run("unknown-record-field", func(t *testing.T) {
		x := requestFixture(t, "describe")
		x["record"].(map[string]any)["privateExtra"] = "example"
		refuseRequest(t, "describe", x)
	})
}

func TestSharedPathsRequestReferenceAndBounds(t *testing.T) {
	for _, size := range []int{4096, 4097} {
		v := requestFixture(t, "describe")
		v["record"].(map[string]any)["id"] = strings.Repeat("é", 2048) + strings.Repeat("x", size-4096)
		_, err := ParseRequest("describe", requestJSON(t, v))
		if (err == nil) != (size == 4096) {
			t.Fatal("wrong UTF-8 byte boundary")
		}
	}
	for _, value := range []any{nil, false, uint64(1), "true", []any{}, map[string]any{}} {
		for _, key := range []string{"startJson", "followsStandard"} {
			v := requestFixture(t, "describe")
			v["record"].(map[string]any)[key] = value
			refuseRequest(t, "describe", v)
		}
	}
	for _, pub := range []any{
		nil, map[string]any{"state": "registered", "source": "cli_registry"},
		map[string]any{"state": "repair_needed", "source": "cli_registry", "id": "loop_" + strings.Repeat("a", 32)},
		map[string]any{"state": "registered", "source": "other", "id": "loop_" + strings.Repeat("a", 32)},
		map[string]any{"state": "registered", "source": "cli_registry", "id": "loop_" + strings.Repeat("a", 32) + "\n"},
		map[string]any{"state": []any{}, "source": "cli_registry"},
	} {
		v := requestFixture(t, "describe")
		v["record"].(map[string]any)["publication"] = pub
		refuseRequest(t, "describe", v)
	}
	for _, state := range []string{"registered", "repair_needed"} {
		v := requestFixture(t, "describe")
		r := v["record"].(map[string]any)
		r["startJson"] = true
		r["followsStandard"] = true
		r["registryId"] = "loop_" + strings.Repeat("a", 32)
		r["registryStateDir"] = "/fiction/state"
		r["startJsonBin"] = "looptender"
		pub := map[string]any{"state": state, "source": "cli_registry"}
		if state == "registered" {
			pub["id"] = r["registryId"]
		}
		r["publication"] = pub
		got, err := ParseRequest("describe", requestJSON(t, v))
		if err != nil || !got.Record.FollowsStandard || !got.Record.StartJSON || got.Record.Publication.State != state {
			t.Fatal("valid optional fields refused", err)
		}
	}
	for _, change := range []func(map[string]any){
		func(v map[string]any) { v["host"] = "host_other" },
		func(v map[string]any) { v["attempt"] = "bad\nattempt" },
		func(v map[string]any) { v["attempt"] = strings.Repeat("a", 129) },
		func(v map[string]any) { v["record"].(map[string]any)["registryId"] = "loop_" + strings.Repeat("A", 32) },
		func(v map[string]any) { v["record"].(map[string]any)["registryStateDir"] = nil },
	} {
		v := requestFixture(t, "describe")
		change(v)
		refuseRequest(t, "describe", v)
	}
	for _, budget := range []uint64{1, 20000} {
		v := requestFixture(t, "describe")
		v["budgetMs"] = budget
		if _, err := ParseRequest("describe", requestJSON(t, v)); err != nil {
			t.Fatal("budget equality refused", err)
		}
	}
}

func TestSharedPathsRequestSelectionAndBases(t *testing.T) {
	for _, selection := range []any{[]any{}, []any{uint64(2)}, []any{uint64(1), uint64(1)}, []any{uint64(1), uint64(3)}, []any{true}} {
		v := requestFixture(t, "validate")
		v["selection"] = selection
		refuseRequest(t, "validate", v)
	}
	for _, count := range []int{16, 17} {
		v := requestFixture(t, "collect")
		sel := make([]any, count)
		bases := make([]any, count)
		for i := range sel {
			sel[i] = uint64(i + 1)
			bases[i] = map[string]any{"repo": uint64(i + 1), "oid": strings.Repeat("a", 40)}
		}
		v["selection"] = sel
		v["bases"] = bases
		if _, err := ParseRequest("collect", requestJSON(t, v)); (err == nil) != (count == 16) {
			t.Fatal("selection bound mismatch", err)
		}
	}
	for _, change := range []func(map[string]any){
		func(v map[string]any) { v["bases"] = []any{} },
		func(v map[string]any) { v["selection"] = []any{uint64(1), uint64(2)} },
		func(v map[string]any) { v["bases"].([]any)[0].(map[string]any)["repo"] = uint64(2) },
		func(v map[string]any) { v["bases"].([]any)[0].(map[string]any)["oid"] = strings.Repeat("A", 40) },
		func(v map[string]any) { v["sources"] = strings.Repeat("a", 64) + "\n" },
		func(v map[string]any) { v["describeToken"] = "" },
	} {
		v := requestFixture(t, "collect")
		change(v)
		refuseRequest(t, "collect", v)
	}
}

func TestSharedPathsRequestMembershipVectors(t *testing.T) {
	var fixture struct {
		Cases []struct {
			Name       string
			Membership json.RawMessage
			Expected   struct{ Admitted bool }
		}
	}
	bindingFixture(t, "membership-vectors.json", &fixture)
	for _, c := range fixture.Cases {
		t.Run(c.Name, func(t *testing.T) {
			v := requestFixture(t, "collect")
			m, err := parseBindingValue(c.Membership)
			if err != nil {
				t.Fatal(err)
			}
			v["membership"] = m
			bindMembership(t, v)
			_, err = ParseRequest("collect", requestJSON(t, v))
			if (err == nil) != c.Expected.Admitted {
				t.Fatal("membership vector mismatch", err)
			}
		})
	}
}

func TestSharedPathsRequestMembershipRelations(t *testing.T) {
	changes := map[string]func(map[string]any, []any){
		"primary-identity":    func(_ map[string]any, a []any) { a[0].(map[string]any)["threadId"] = "thr_other" },
		"primary-environment": func(_ map[string]any, a []any) { a[0].(map[string]any)["environmentId"] = "env_other" },
		"primary-role":        func(_ map[string]any, a []any) { a[0].(map[string]any)["role"] = "child" },
		"child-parent":        func(_ map[string]any, a []any) { a[1].(map[string]any)["parentThreadId"] = "thr_other" },
		"child-parent-null":   func(_ map[string]any, a []any) { a[1].(map[string]any)["parentThreadId"] = nil },
		"child-project":       func(_ map[string]any, a []any) { a[1].(map[string]any)["projectId"] = "project_other" },
		"child-host":          func(_ map[string]any, a []any) { a[1].(map[string]any)["hostId"] = "host_other" },
		"label-gap":           func(_ map[string]any, a []any) { a[1].(map[string]any)["label"] = "L3" },
		"duplicate-id":        func(_ map[string]any, a []any) { a[1].(map[string]any)["threadId"] = "thr_parent" },
		"unknown-status":      func(_ map[string]any, a []any) { a[1].(map[string]any)["status"] = "idle" },
		"unknown-row-field":   func(_ map[string]any, a []any) { a[1].(map[string]any)["title"] = "example" },
		"missing-parent":      func(_ map[string]any, a []any) { delete(a[0].(map[string]any), "parentThreadId") },
		"empty-environment":   func(_ map[string]any, a []any) { a[1].(map[string]any)["environmentId"] = "" },
		"unsorted-children": func(m map[string]any, a []any) {
			row := map[string]any{}
			for k, v := range a[1].(map[string]any) {
				row[k] = v
			}
			row["threadId"] = "thr_child_01"
			row["label"] = "L3"
			m["members"] = append(a, row)
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			v := requestFixture(t, "collect")
			m := v["membership"].(map[string]any)
			change(m, m["members"].([]any))
			bindMembership(t, v)
			refuseRequest(t, "collect", v)
		})
	}
	t.Run("wrong-membership-digest", func(t *testing.T) {
		v := requestFixture(t, "collect")
		v["membershipDigest"] = strings.Repeat("a", 64)
		refuseRequest(t, "collect", v)
	})
	t.Run("primary-with-parent-and-linked-path", func(t *testing.T) {
		v := requestFixture(t, "collect")
		m := v["membership"].(map[string]any)["members"].([]any)[0].(map[string]any)
		m["parentThreadId"] = "thr_outer"
		m["path"] = "/fiction/linked-worktree"
		bindMembership(t, v)
		got, err := ParseRequest("collect", requestJSON(t, v))
		if err != nil || *got.Membership.Members[0].ParentThreadID != "thr_outer" {
			t.Fatal("valid primary refused", err)
		}
	})
}

func TestSharedPathsRequestExcluded(t *testing.T) {
	row := func(id string) map[string]any {
		return map[string]any{"threadId": id, "parentThreadId": "thr_parent", "projectId": "project_example", "archivedAt": uint64(0), "deletedAt": nil}
	}
	for _, count := range []int{199, 200} {
		v := requestFixture(t, "collect")
		rows := make([]any, count)
		for i := range rows {
			rows[i] = row(fmt.Sprintf("thr_archived_%03d", i))
		}
		v["membership"].(map[string]any)["excluded"] = rows
		bindMembership(t, v)
		got, err := ParseRequest("collect", requestJSON(t, v))
		if (err == nil) != (count == 199) {
			t.Fatal("listed-child total mismatch", err)
		}
		if err == nil && (got.Membership.Excluded[0].ArchivedAt == nil || *got.Membership.Excluded[0].ArchivedAt != 0) {
			t.Fatal("zero timestamp lost")
		}
	}
	changes := map[string]func(map[string]any){
		"both-null":     func(r map[string]any) { r["archivedAt"] = nil },
		"missing-time":  func(r map[string]any) { delete(r, "deletedAt") },
		"boolean-time":  func(r map[string]any) { r["archivedAt"] = false },
		"unsafe-time":   func(r map[string]any) { r["archivedAt"] = uint64(9007199254740992) },
		"included-id":   func(r map[string]any) { r["threadId"] = "thr_parent" },
		"wrong-parent":  func(r map[string]any) { r["parentThreadId"] = "thr_other" },
		"wrong-project": func(r map[string]any) { r["projectId"] = "project_other" },
		"extra-field":   func(r map[string]any) { r["status"] = "open" },
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			v := requestFixture(t, "collect")
			r := row("thr_archived_001")
			change(r)
			v["membership"].(map[string]any)["excluded"] = []any{r}
			bindMembership(t, v)
			refuseRequest(t, "collect", v)
		})
	}
	for _, ids := range [][]string{{"thr_archived_002", "thr_archived_001"}, {"thr_archived_001", "thr_archived_001"}} {
		v := requestFixture(t, "collect")
		v["membership"].(map[string]any)["excluded"] = []any{row(ids[0]), row(ids[1])}
		bindMembership(t, v)
		refuseRequest(t, "collect", v)
	}
}
