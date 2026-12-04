package prready

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var captureAt = time.Date(2026, 1, 1, 0, 0, 1, 0, time.UTC)

func captureFixture(t *testing.T) [][]byte {
	t.Helper()
	var a [][]byte
	for _, name := range []string{"pr", "head-checks", "head-statuses", "merge-checks", "merge-statuses", "rules"} {
		b, e := os.ReadFile(filepath.Join("testdata", "delivery", name+".json"))
		if e != nil {
			t.Fatal(e)
		}
		a = append(a, b)
	}
	return a
}
func captureRun(t *testing.T, a [][]byte) (Observation, int) {
	t.Helper()
	calls := 0
	o := CaptureObservation(context.Background(), func(_ context.Context, args ...string) ([]byte, error) {
		i := calls
		calls++
		if i >= len(a) {
			t.Fatal("extra query")
		}
		if a[i] == nil {
			return nil, errors.New("fictional secret error")
		}
		return a[i], nil
	}, "example-org/example-app", 42, func() time.Time { return captureAt })
	return o, calls
}
func TestDeliveryCaptureIndependentDimensions(t *testing.T) {
	o, n := captureRun(t, captureFixture(t))
	if n != 6 || !o.AllAdmitted() || o.HeadChecks.Results["failure"] != 1 || o.MergeChecks.Results["success"] != 1 || o.Policy.QueueRequirement != "present" || o.PR.Reviews.CurrentApprovals != 1 || o.PR.Threads.Unresolved != 1 || o.Validate() != nil {
		t.Fatalf("%+v calls=%d validate=%v", o, n, o.Validate())
	}
	b, _ := json.Marshal(o)
	for _, s := range []string{"ready", "canMerge", "example-reviewer", "parameters"} {
		if bytes.Contains(b, []byte(s)) {
			t.Fatalf("retained unsupported %s", s)
		}
	}
}
func TestDeliveryCaptureRawAdmission(t *testing.T) {
	for _, tc := range []struct {
		name, old, new string
		admitted       bool
	}{
		{"duplicate review", "\"state\":\"APPROVED\"", "\"state\":\"CHANGES_REQUESTED\",\"state\":\"APPROVED\"", false},
		{"same duplicate", "\"state\":\"APPROVED\"", "\"state\":\"APPROVED\",\"state\":\"APPROVED\"", false},
		{"case alias", "\"state\":\"APPROVED\"", "\"State\":\"APPROVED\"", false},
		{"extension", "\"id\":\"PR_example\"", "\"future_extension\":{\"same\":1,\"same\":2},\"id\":\"PR_example\"", true},
		{"missing PR id", "\"id\":\"PR_example\",", "", false},
		{"null PR id", "\"id\":\"PR_example\"", "\"id\":null", false},
		{"null PR", "\"pullRequest\":{", "\"pullRequest\":null,\"extension\":{", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := captureFixture(t)
			a[0] = bytes.Replace(a[0], []byte(tc.old), []byte(tc.new), 1)
			o, n := captureRun(t, a)
			if (o.PR.Endpoint.Outcome == "admitted") != tc.admitted {
				t.Fatal(o.PR.Endpoint)
			}
			if !tc.admitted && n != 1 {
				t.Fatalf("invalid PR queried %d", n)
			}
		})
	}
	for _, bad := range [][]byte{[]byte(`{} {}`), []byte(`null`), []byte(`{"data":null}`), []byte(`{"errors":[{"message":"private"}],"data":null}`), bytes.Repeat([]byte(" "), MaxBytes+1), []byte(`{"extension":` + strings.Repeat("[", 33) + `0` + strings.Repeat("]", 33) + `}`)} {
		a := captureFixture(t)
		a[0] = bad
		o, n := captureRun(t, a)
		if n != 1 || o.PR.Endpoint.Outcome == "admitted" {
			t.Fatal(o)
		}
	}
}
func TestDeliveryCaptureLifecycleAndIdentity(t *testing.T) {
	for _, tc := range []struct{ name, status, conclusion, completed, start, result string }{
		{"queued", "queued", "null", "null", "null", "running"}, {"absent running", "in_progress", "ABSENT", "ABSENT", "ABSENT", "running"},
		{"success", "completed", `"success"`, `"2026-01-01T00:00:00Z"`, "null", "success"},
		{"contradiction", "in_progress", `"success"`, "null", "null", "unknown"},
		{"empty", "queued", `""`, "null", "null", "unknown"}, {"missing completion", "completed", `"success"`, "null", "null", "unknown"},
		{"future", "completed", `"success"`, `"2026-01-02T00:00:00Z"`, "null", "unknown"},
		{"start after end", "completed", `"success"`, `"2026-01-01T00:00:00Z"`, `"2026-01-01T00:00:00.5Z"`, "unknown"},
		{"future running", "queued", "null", "null", `"2026-01-02T00:00:00Z"`, "unknown"},
		{"invalid start", "completed", `"failure"`, `"2026-01-01T00:00:00Z"`, `"bad"`, "unknown"},
		{"timeout", "completed", `"timed_out"`, `"2026-01-01T00:00:00Z"`, "null", "timed_out"},
		{"unknown enum", "completed", `"future"`, `"2026-01-01T00:00:00Z"`, "null", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a := captureFixture(t)
			var m map[string]any
			json.Unmarshal(a[1], &m)
			row := m["check_runs"].([]any)[0].(map[string]any)
			row["status"] = tc.status
			for k, s := range map[string]string{"conclusion": tc.conclusion, "completed_at": tc.completed, "started_at": tc.start} {
				if s == "ABSENT" {
					delete(row, k)
				} else {
					var v any
					json.Unmarshal([]byte(s), &v)
					row[k] = v
				}
			}
			a[1], _ = json.Marshal(m)
			o, _ := captureRun(t, a)
			if o.HeadChecks.Completeness != "complete" || o.HeadChecks.Results[tc.result] != 1 {
				t.Fatal(o.HeadChecks)
			}
		})
	}
	for _, bad := range []string{`null`, `0`, `-1`, `1.0`, `1e0`, `"1"`} {
		a := captureFixture(t)
		a[1] = bytes.Replace(a[1], []byte(`"id":1,`), []byte(`"id":`+bad+`,`), 1)
		o, _ := captureRun(t, a)
		if len(o.HeadChecks.Rows) != 0 || o.HeadChecks.Endpoint.Outcome != "invalid" {
			t.Fatal(o.HeadChecks)
		}
	}
	a := captureFixture(t)
	a[1] = bytes.Replace(a[1], []byte(head), []byte(base), 1)
	o, _ := captureRun(t, a)
	if len(o.HeadChecks.Rows) != 0 {
		t.Fatal("wrong SHA counted")
	}
}
func TestDeliveryCaptureUnavailableMergeAndPartialEndpoints(t *testing.T) {
	a := captureFixture(t)
	var m map[string]any
	json.Unmarshal(a[0], &m)
	p := m["data"].(map[string]any)["repository"].(map[string]any)["pullRequest"].(map[string]any)
	p["potentialMergeCommit"] = nil
	p["state"] = "CLOSED"
	p["mergeable"] = "CONFLICTING"
	p["reviews"].(map[string]any)["totalCount"] = 2
	a[0], _ = json.Marshal(m)
	a = append(a[:3], a[5])
	o, n := captureRun(t, a)
	if n != 4 || o.PR.State != "CLOSED" || o.PR.Mergeable != "CONFLICTING" || o.HeadChecks.Results["failure"] != 1 || o.PR.Reviews.Completeness != "incomplete" || o.MergeChecks.Endpoint.Outcome != "not_attempted" || !o.AllAdmitted() {
		t.Fatal(o)
	}
	a = captureFixture(t)
	a[2] = nil
	o, n = captureRun(t, a)
	if n != 6 || o.HeadStatuses.Endpoint.Outcome != "error" || o.HeadChecks.Results["failure"] != 1 || o.AllAdmitted() {
		t.Fatal(o)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	calls := 0
	o = CaptureObservation(ctx, func(context.Context, ...string) ([]byte, error) { calls++; return nil, nil }, "example-org/example-app", 42, func() time.Time { return captureAt })
	if calls != 0 || o.AllAdmitted() {
		t.Fatal("cancelled query")
	}
}
func recordFixture(t *testing.T) DeliveryRecord {
	o, _ := captureRun(t, captureFixture(t))
	s := DeliveryStamp{Attempt: 1, Started: captureAt, SourcesDigest: strings.Repeat("a", 64), AddressDigest: strings.Repeat("b", 64), ControlDigest: strings.Repeat("c", 64), CallerKind: "manual"}
	return DeliveryRecord{Schema: 1, Loop: "example", Revision: 1, Repo: "example-org/example-app", PR: 42, Attempt: 1, Settled: &DeliveryCapture{Stamp: s, Observation: o}}
}
func TestDeliveryRecordStrictBoundsAndFreshness(t *testing.T) {
	r := recordFixture(t)
	b, e := EncodeDeliveryRecord(r)
	if e != nil {
		t.Fatal(e)
	}
	copy, e := DecodeDeliveryRecord(b)
	if e != nil || !reflect.DeepEqual(copy, r) {
		t.Fatalf("roundtrip %v", e)
	}
	for _, bad := range [][]byte{append(append([]byte(nil), b...), []byte("{}")...), bytes.Replace(b, []byte(`"schema":1`), []byte(`"schema":1,"Schema":1`), 1), bytes.Replace(b, []byte(`"schema":1`), []byte(`"schema":1,"extra":1`), 1), bytes.Replace(b, []byte(`"schema":1`), []byte(`"schema":2`), 1), bytes.Replace(b, []byte(`"revision":1`), []byte(`"revision":null`), 1)} {
		if _, e = DecodeDeliveryRecord(bad); e == nil {
			t.Fatal("invalid cache accepted")
		}
	}
	padded := append(append([]byte(nil), b...), bytes.Repeat([]byte(" "), DeliveryMaxBytes-len(b))...)
	if _, e = DecodeDeliveryRecord(padded); e != nil {
		t.Fatal("equality", e)
	}
	if _, e = DecodeDeliveryRecord(append(padded, ' ')); e == nil {
		t.Fatal("overflow")
	}
	for _, tc := range []struct {
		at   time.Time
		want string
	}{{captureAt.Add(5 * time.Minute), "fresh"}, {captureAt.Add(5*time.Minute + 1), "stale"}, {captureAt.Add(-1), "unknown"}, {time.Date(9999, 1, 1, 0, 0, 0, 0, time.UTC), "stale"}} {
		if got := r.Settled.Observation.DisplayFreshness(tc.at); got != tc.want {
			t.Fatalf("%s != %s", got, tc.want)
		}
	}
	r.Settled.Observation.HeadChecks.Rows[0].Name = strings.Repeat("x", 257)
	if _, e = EncodeDeliveryRecord(r); e == nil {
		t.Fatal("name bound")
	}
}

func TestDeliverySerializedLimitIncludesNewlineAndHistory(t *testing.T) {
	r := recordFixture(t)
	r.Attempt = 2
	r.Historical = r.Settled
	copy := *r.Settled
	copy.Stamp.Attempt = 2
	r.Settled = &copy
	b, e := EncodeDeliveryRecord(r)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = encodeDeliveryRecordLimit(r, len(b)); e != nil {
		t.Fatal("equality", e)
	}
	if _, e = encodeDeliveryRecordLimit(r, len(b)-1); e == nil {
		t.Fatal("one-byte overflow accepted")
	}
	if r.Historical == nil || r.Historical.Stamp.Attempt != 1 {
		t.Fatal("history trimmed")
	}
}
func TestDeliveryRawTokenLimitAndDuplicatesInChecks(t *testing.T) {
	a := captureFixture(t)
	a[0] = bytes.Replace(a[0], []byte(`"id":"PR_example"`), []byte(`"extension":[`+strings.Repeat(`0,`, 66000)+`0],"id":"PR_example"`), 1)
	o, n := captureRun(t, a)
	if n != 1 || o.PR.Endpoint.Outcome != "invalid" {
		t.Fatal("token bound")
	}
	for _, edit := range []string{`"id":1,"id":1`, `"ID":1`, `"id":null`} {
		a = captureFixture(t)
		a[1] = bytes.Replace(a[1], []byte(`"id":1`), []byte(edit), 1)
		o, _ = captureRun(t, a)
		if o.HeadChecks.Endpoint.Outcome != "invalid" || len(o.HeadChecks.Rows) != 0 {
			t.Fatal(o.HeadChecks)
		}
	}
	a = captureFixture(t)
	var m map[string]any
	json.Unmarshal(a[1], &m)
	rows := m["check_runs"].([]any)
	b, _ := json.Marshal(rows[0])
	var second map[string]any
	json.Unmarshal(b, &second)
	second["id"] = 9
	m["check_runs"] = append(rows, second)
	m["total_count"] = 2
	a[1], _ = json.Marshal(m)
	o, _ = captureRun(t, a)
	if o.HeadChecks.Completeness != "ambiguous" || o.HeadChecks.Results["failure"] != 2 {
		t.Fatal(o.HeadChecks)
	}
}

func TestDeliveryProjectionEscapingBoundAndRawEquality(t *testing.T) {
	a := captureFixture(t)
	a[0] = append(a[0], bytes.Repeat([]byte(" "), MaxBytes-len(a[0]))...)
	o, n := captureRun(t, a)
	if !o.AllAdmitted() || n != 6 {
		t.Fatal("raw equality refused")
	}
	a[0] = append(a[0], ' ')
	o, n = captureRun(t, a)
	if n != 1 || o.PR.Endpoint.Outcome != "invalid" {
		t.Fatal("raw byte overflow")
	}
	r := recordFixture(t)
	c := &r.Settled.Observation.HeadChecks
	row := c.Rows[0]
	c.Rows = nil
	c.Results = map[string]int{"failure": 100}
	c.Completeness = "ambiguous"
	for i := 0; i < 100; i++ {
		row.ID = int64(i + 1)
		row.Name = strings.Repeat("<", 256)
		c.Rows = append(c.Rows, row)
	}
	if r.Settled.Observation.Validate() != nil {
		t.Fatal("invalid size fixture")
	}
	encoded, _ := json.Marshal(r.Settled)
	if len(encoded) <= ProjectionMaxBytes {
		t.Fatal("fixture not over projection bound")
	}
	if _, e := EncodeDeliveryRecord(r); e == nil {
		t.Fatal("escaped projection overflow accepted")
	}
}
func TestDeliveryCaptureRequestOrderAndDeadline(t *testing.T) {
	a := captureFixture(t)
	var seen [][]string
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	calls := 0
	o := CaptureObservation(ctx, func(callCtx context.Context, args ...string) ([]byte, error) {
		d, ok := callCtx.Deadline()
		outer, _ := ctx.Deadline()
		if !ok || d.After(outer) {
			t.Fatal("caller deadline widened")
		}
		seen = append(seen, append([]string(nil), args...))
		b := a[calls]
		calls++
		return b, nil
	}, "example-org/example-app", 42, func() time.Time { return captureAt })
	if !o.AllAdmitted() || len(seen) != 6 {
		t.Fatal(o)
	}
	if !reflect.DeepEqual(seen[0], prArguments("example-org/example-app", 42)) {
		t.Fatal("PR request")
	}
	paths := []string{"commits/" + head + "/check-runs?filter=all&per_page=100", "commits/" + head + "/status?per_page=100", "commits/" + merge + "/check-runs?filter=all&per_page=100", "commits/" + merge + "/status?per_page=100", "rules/branches/main?per_page=100"}
	for i, p := range paths {
		if !reflect.DeepEqual(seen[i+1], apiArguments("example-org/example-app", p)) {
			t.Fatal("changed fixed request", i)
		}
	}
}

func TestDeliveryEmptyAndPartialCollection(t *testing.T) {
	a := captureFixture(t)
	a[1] = []byte(`{"total_count":0,"check_runs":[]}`)
	o, _ := captureRun(t, a)
	if o.HeadChecks.Summary != "none_observed" || !o.CompleteCollection() {
		t.Fatal(o.HeadChecks)
	}
	a[1] = []byte(`{"total_count":2,"check_runs":[]}`)
	o, _ = captureRun(t, a)
	if o.CompleteCollection() || o.HeadChecks.Summary != "unknown" {
		t.Fatal("incomplete treated as complete")
	}
}

func TestDeliveryDuplicateIDsContributeNoAttributedRows(t *testing.T) {
	a := captureFixture(t)
	var checks map[string]any
	json.Unmarshal(a[1], &checks)
	row := checks["check_runs"].([]any)[0]
	checks["check_runs"] = []any{row, row}
	checks["total_count"] = 2
	a[1], _ = json.Marshal(checks)
	var root map[string]any
	json.Unmarshal(a[0], &root)
	p := root["data"].(map[string]any)["repository"].(map[string]any)["pullRequest"].(map[string]any)
	for _, key := range []string{"reviews", "reviewThreads"} {
		c := p[key].(map[string]any)
		row := c["nodes"].([]any)[0]
		c["nodes"] = []any{row, row}
		c["totalCount"] = 2
	}
	a[0], _ = json.Marshal(root)
	o, _ := captureRun(t, a)
	if len(o.HeadChecks.Rows) != 0 || o.PR.Reviews.Count != 0 || o.PR.Threads.Count != 0 || o.CompleteCollection() {
		t.Fatal("duplicate identity counted", o)
	}
}

func TestDeliveryOversizedParentInventoryDoesNotEraseHead(t *testing.T) {
	a := captureFixture(t)
	var root map[string]any
	json.Unmarshal(a[0], &root)
	p := root["data"].(map[string]any)["repository"].(map[string]any)["pullRequest"].(map[string]any)
	parents := p["potentialMergeCommit"].(map[string]any)["parents"].(map[string]any)
	parents["nodes"] = []any{map[string]any{"oid": base}, map[string]any{"oid": head}, map[string]any{"oid": base}, map[string]any{"oid": head}}
	parents["totalCount"] = 4
	a[0], _ = json.Marshal(root)
	o, _ := captureRun(t, a)
	if o.Validate() != nil || o.HeadChecks.Results["failure"] != 1 || o.PR.Identity != "stale_merge" || len(o.PR.Parents) != 0 {
		t.Fatal(o)
	}
}

func TestDeliveryUnavailableCacheStillRejectsUnknownCodes(t *testing.T) {
	r := recordFixture(t)
	a := captureFixture(t)
	a[0] = nil
	o, _ := captureRun(t, a)
	r.Settled.Observation = o
	if _, e := EncodeDeliveryRecord(r); e != nil {
		t.Fatal("error projection refused", e)
	}
	r.Settled.Observation.PR.Reviews.Completeness = "unrecognized_private_text"
	if _, e := EncodeDeliveryRecord(r); e == nil {
		t.Fatal("unknown cache code admitted")
	}
}
