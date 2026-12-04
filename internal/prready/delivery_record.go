package prready

import (
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"strings"
	"time"
)

const DeliveryMaxBytes = 256 << 10
const ProjectionMaxBytes = 96 << 10
const StampMaxBytes = 8 << 10
const DeliveryFile = "pr-delivery.json"

var digestRE = regexp.MustCompile(`^[0-9a-f]{64}$`)
var ErrDeliveryRecord = errors.New("delivery_record_unavailable")

// DeliveryRecord is a private diagnostic cache. Stamps bind cooperating local
// operations, not authenticated acquisition, a person, or remote currentness.
type DeliveryRecord struct {
	Schema     int              `json:"schema"`
	Loop       string           `json:"loop"`
	Revision   uint64           `json:"revision"`
	Repo       string           `json:"repo"`
	PR         int              `json:"pr"`
	Cleared    bool             `json:"cleared"`
	Attempt    uint64           `json:"attempt"`
	Pending    *DeliveryStamp   `json:"pending"`
	Settled    *DeliveryCapture `json:"settled"`
	Historical *DeliveryCapture `json:"historical"`
}
type DeliveryStamp struct {
	Attempt         uint64    `json:"attempt"`
	Started         time.Time `json:"started"`
	SourcesDigest   string    `json:"sourcesDigest"`
	AddressDigest   string    `json:"addressDigest"`
	ControlDigest   string    `json:"controlDigest"`
	OwnerThread     string    `json:"ownerThread"`
	OwnerGeneration uint64    `json:"ownerGeneration"`
	CallerKind      string    `json:"callerKind"`
	Caller          string    `json:"caller"`
}
type DeliveryCapture struct {
	Stamp       DeliveryStamp `json:"stamp"`
	Observation Observation   `json:"observation"`
}

var results = fields("running", "success", "failure", "cancelled", "skipped", "neutral", "timed_out", "action_required", "stale", "unknown")
var timeType = reflect.TypeOf(time.Time{})

func ownedSchema(t reflect.Type) captureSchema {
	if t == timeType {
		return nil
	}
	for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice {
		t = t.Elem()
	}
	if t.Kind() == reflect.Map {
		return results
	}
	if t.Kind() != reflect.Struct {
		return nil
	}
	s := captureSchema{}
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		name := strings.Split(f.Tag.Get("json"), ",")[0]
		s[name] = ownedSchema(f.Type)
	}
	return s
}
func ownedShape(v any, t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		return v == nil || ownedShape(v, t.Elem())
	}
	if t == timeType {
		_, ok := v.(string)
		return ok
	}
	switch t.Kind() {
	case reflect.Struct:
		m := object(v)
		if m == nil {
			return false
		}
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			name := strings.Split(f.Tag.Get("json"), ",")[0]
			x, ok := m[name]
			if !ok || !ownedShape(x, f.Type) {
				return false
			}
		}
	case reflect.Slice:
		a, ok := v.([]any)
		if !ok {
			return false
		}
		for _, x := range a {
			if !ownedShape(x, t.Elem()) {
				return false
			}
		}
	case reflect.Map:
		m := object(v)
		if m == nil {
			return false
		}
		for _, x := range m {
			if !ownedShape(x, t.Elem()) {
				return false
			}
		}
	default:
		if v == nil {
			return false
		}
	}
	return true
}
func DecodeDeliveryRecord(raw []byte) (DeliveryRecord, error) {
	var r DeliveryRecord
	t := reflect.TypeOf(r)
	v, e := captureJSON(raw, ownedSchema(t), true)
	if e != nil || !ownedShape(v, t) || json.Unmarshal(raw, &r) != nil || r.Validate() != nil {
		return DeliveryRecord{}, ErrDeliveryRecord
	}
	return r, nil
}
func EncodeDeliveryRecord(r DeliveryRecord) ([]byte, error) {
	return encodeDeliveryRecordLimit(r, DeliveryMaxBytes)
}
func encodeDeliveryRecordLimit(r DeliveryRecord, limit int) ([]byte, error) {
	if r.Validate() != nil {
		return nil, ErrDeliveryRecord
	}
	b, e := json.Marshal(r)
	if e != nil {
		return nil, ErrDeliveryRecord
	}
	b = append(b, '\n')
	if len(b) > limit {
		return nil, ErrDeliveryRecord
	}
	return b, nil
}
func (s DeliveryStamp) valid() bool {
	b, _ := json.Marshal(s)
	return len(b) <= StampMaxBytes && s.Attempt > 0 && validTime(s.Started) && digestRE.MatchString(s.SourcesDigest) && digestRE.MatchString(s.AddressDigest) && digestRE.MatchString(s.ControlDigest) && ((s.OwnerThread == "" && s.OwnerGeneration == 0) || (boundedText(s.OwnerThread, 256) && s.OwnerGeneration > 0)) && ((s.CallerKind == "manual" && s.Caller == "") || (s.CallerKind == "bb" && boundedText(s.Caller, 256)))
}
func (r DeliveryRecord) Validate() error {
	if r.Schema != 1 || !boundedText(r.Loop, 256) || r.Revision == 0 {
		return ErrDeliveryRecord
	}
	if r.Cleared {
		if r.Repo != "" || r.PR != 0 || r.Pending != nil || r.Settled != nil || r.Historical != nil {
			return ErrDeliveryRecord
		}
	} else if !Valid(r.Repo, r.PR) {
		return ErrDeliveryRecord
	}
	binding, _ := json.Marshal(struct {
		Loop, Repo string
		PR         int
	}{r.Loop, r.Repo, r.PR})
	if len(binding) > StampMaxBytes {
		return ErrDeliveryRecord
	}
	if r.Pending != nil && (!r.Pending.valid() || r.Pending.Attempt != r.Attempt || r.Settled != nil) {
		return ErrDeliveryRecord
	}
	for _, c := range []*DeliveryCapture{r.Settled, r.Historical} {
		if c == nil {
			continue
		}
		if !c.Stamp.valid() || c.Stamp.Attempt > r.Attempt || c.Observation.Validate() != nil || c.Observation.Started.Before(c.Stamp.Started) {
			return ErrDeliveryRecord
		}
		b, _ := json.Marshal(c)
		if len(b) > ProjectionMaxBytes {
			return ErrDeliveryRecord
		}
	}
	if r.Settled != nil && r.Settled.Stamp.Attempt != r.Attempt {
		return ErrDeliveryRecord
	}
	if r.Historical != nil && r.Historical.Stamp.Attempt >= r.Attempt {
		return ErrDeliveryRecord
	}
	return nil
}
func validEndpoint(e Endpoint) bool {
	return enum(e.Outcome, "not_attempted", "error", "invalid", "admitted") != "unknown" && len(e.Key) <= 256
}
func completeness(s string) bool {
	return enum(s, "complete", "incomplete", "ambiguous", "unknown") != "unknown" || s == "unknown"
}
func validPresence(s string) bool { return s == "absent" || s == "null" || s == "value" }
func (o Observation) Validate() error {
	bad := ErrDeliveryRecord
	if o.Version != 1 || o.Consistency != "single_read" || o.Revision != "uncompared" || o.TestedTree != "not_collected" || o.QueueMembership != "not_collected" || !validTime(o.Started) || !validTime(o.Finished) || o.Finished.Before(o.Started) || o.Finished.After(o.Started.Add(Timeout)) {
		return bad
	}
	p := o.PR
	if !validEndpoint(p.Endpoint) || p.Endpoint.Key != "pr" {
		return bad
	}
	for _, s := range []string{p.Head, p.Base, p.BaseTarget, p.Merge} {
		if s != "" && !shaRE.MatchString(s) {
			return bad
		}
	}
	if len(p.ID) > 256 || len(p.Parents) > 3 {
		return bad
	}
	for _, s := range p.Parents {
		if !shaRE.MatchString(s) {
			return bad
		}
	}
	if p.Endpoint.Outcome == "admitted" {
		if !boundedText(p.ID, 256) || !shaRE.MatchString(p.Head) || !shaRE.MatchString(p.Base) || p.Draft == nil || !validPresence(p.ReviewDecisionPresence) || !validPresence(p.MergePresence) {
			return bad
		}
	}
	for _, entry := range []struct {
		s       string
		allowed []string
	}{
		{p.Identity, []string{"", "unknown", "base_observed", "stale_base", "stale_merge"}},
		{p.State, []string{"", "unknown", "OPEN", "CLOSED", "MERGED"}},
		{p.Mergeable, []string{"", "unknown", "MERGEABLE", "CONFLICTING", "UNKNOWN"}},
		{p.MergeState, []string{"", "unknown", "BEHIND", "BLOCKED", "CLEAN", "DIRTY", "DRAFT", "HAS_HOOKS", "UNKNOWN", "UNSTABLE"}},
		{p.ReviewDecision, []string{"", "unknown", "APPROVED", "CHANGES_REQUESTED", "REVIEW_REQUIRED"}},
		{p.ReviewDecisionPresence, []string{"", "absent", "null", "value"}},
		{p.MergePresence, []string{"", "absent", "null", "value"}},
	} {
		found := false
		for _, s := range entry.allowed {
			found = found || s == entry.s
		}
		if !found {
			return bad
		}
	}
	if p.Comments != nil && (*p.Comments < 0 || *p.Comments > 1000000) {
		return bad
	}
	for _, n := range []int{p.Reviews.Count, p.Reviews.CurrentApprovals, p.Reviews.StaleApprovals, p.Reviews.ChangesRequested, p.Reviews.Unstructured, p.Reviews.Unknown, p.Threads.Count, p.Threads.Unresolved} {
		if n < 0 || n > 100 {
			return bad
		}
	}
	if p.Threads.Unresolved > p.Threads.Count || p.Reviews.CurrentApprovals+p.Reviews.StaleApprovals+p.Reviews.ChangesRequested+p.Reviews.Unstructured+p.Reviews.Unknown > p.Reviews.Count {
		return bad
	}
	if (!completeness(p.Reviews.Completeness) && !(p.Endpoint.Outcome != "admitted" && p.Reviews.Completeness == "")) || (!completeness(p.Threads.Completeness) && !(p.Endpoint.Outcome != "admitted" && p.Threads.Completeness == "")) {
		return bad
	}
	for _, c := range []CheckEvidence{o.HeadChecks, o.MergeChecks} {
		if !validEndpoint(c.Endpoint) || !completeness(c.Completeness) || len(c.Rows) > 100 || c.Rows == nil || c.Results == nil {
			return bad
		}
		if enum(c.Summary, "unknown", "observed", "none_observed") != c.Summary {
			return bad
		}
		if c.Summary == "none_observed" && (len(c.Rows) != 0 || c.Completeness != "complete") {
			return bad
		}
		if (len(c.Rows) > 0) != (c.Summary == "observed") {
			return bad
		}
		counts := map[string]int{}
		ids := map[int64]bool{}
		attempts := map[struct {
			name string
			app  int64
		}]bool{}
		duplicateAttempt := false
		for _, row := range c.Rows {
			if row.ID <= 0 || row.ID > 1<<53-1 || row.App <= 0 || row.App > 1<<53-1 || ids[row.ID] || !boundedText(row.Name, 256) || !validPresence(row.ConclusionPresence) || !validPresence(row.CompletionPresence) || !validPresence(row.StartPresence) {
				return bad
			}
			ids[row.ID] = true
			key := struct {
				name string
				app  int64
			}{row.Name, row.App}
			duplicateAttempt = duplicateAttempt || attempts[key]
			attempts[key] = true
			if row.Result == "running" && (row.ConclusionPresence == "value" || row.CompletionPresence == "value") {
				return bad
			}
			if row.Result != "running" && row.Result != "unknown" && (row.ConclusionPresence != "value" || row.CompletionPresence != "value") {
				return bad
			}
			if _, ok := results[row.Result]; !ok {
				return bad
			}
			counts[row.Result]++
		}
		if duplicateAttempt && c.Completeness != "ambiguous" && c.Completeness != "unknown" {
			return bad
		}
		if !reflect.DeepEqual(counts, c.Results) {
			return bad
		}
	}
	for _, c := range []CheckEvidence{o.HeadChecks, o.MergeChecks} {
		if (c.Endpoint.Key != "" || c.Endpoint.Outcome != "not_attempted") && !shaRE.MatchString(c.Endpoint.Key) {
			return bad
		}
		if c.Endpoint.Outcome == "not_attempted" || c.Endpoint.Outcome == "error" {
			if len(c.Rows) != 0 || c.Completeness != "unknown" {
				return bad
			}
		}
		if c.Endpoint.Outcome == "admitted" && c.Completeness == "unknown" {
			return bad
		}
		if len(c.Rows) == 0 {
			want := "unknown"
			if c.Completeness == "complete" {
				want = "none_observed"
			}
			if c.Summary != want {
				return bad
			}
		}
		if c.Endpoint.Outcome == "invalid" && c.Completeness != "unknown" {
			return bad
		}
	}
	if o.HeadChecks.Endpoint.Key != "" && o.HeadChecks.Endpoint.Key != p.Head {
		return bad
	}
	if o.MergeChecks.Endpoint.Key != "" && o.MergeChecks.Endpoint.Key != p.Merge {
		return bad
	}
	for _, s := range []InventoryEvidence{o.HeadStatuses, o.MergeStatuses} {
		if (s.Endpoint.Key != "" || s.Endpoint.Outcome != "not_attempted") && !shaRE.MatchString(s.Endpoint.Key) {
			return bad
		}
		if !validEndpoint(s.Endpoint) || !completeness(s.Completeness) || s.Count < 0 || s.Count > 100 || enum(s.Result, "unknown", "present_unsupported", "none_observed") != s.Result {
			return bad
		}

		if s.Endpoint.Outcome != "admitted" {
			if s.Completeness != "unknown" || s.Result != "unknown" || s.Count != 0 {
				return bad
			}
		} else {
			if s.Completeness != "complete" && s.Completeness != "incomplete" {
				return bad
			}
			want := "present_unsupported"
			if s.Count == 0 && s.Completeness == "complete" {
				want = "none_observed"
			}
			// The projector also uses present_unsupported for an empty partial
			// page: its nonzero total is not retained as an attributed count.
			if s.Result != want {
				return bad
			}
		}
	}
	if o.HeadStatuses.Endpoint.Key != "" && o.HeadStatuses.Endpoint.Key != p.Head {
		return bad
	}
	if o.MergeStatuses.Endpoint.Key != "" && o.MergeStatuses.Endpoint.Key != p.Merge {
		return bad
	}
	if !validEndpoint(o.Policy.Endpoint) || o.Policy.Endpoint.Key != "rules" || !completeness(o.Policy.Completeness) || len(o.Policy.Rules) > 100 || o.Policy.Rules == nil || enum(o.Policy.QueueRequirement, "unknown", "present", "absent_in_complete_rules") != o.Policy.QueueRequirement {
		return bad
	}
	hasQueue := false
	for _, s := range o.Policy.Rules {
		hasQueue = hasQueue || s == "merge_queue"
		if enum(s, "merge_queue", "required_status_checks", "pull_request", "unsupported") != s {
			return bad
		}
	}

	switch o.Policy.Endpoint.Outcome {
	case "not_attempted", "error":
		if len(o.Policy.Rules) != 0 || o.Policy.Completeness != "unknown" || o.Policy.QueueRequirement != "unknown" {
			return bad
		}
	case "invalid":
		// A malformed later rule may leave earlier classifications retained.
		if o.Policy.Completeness != "unknown" || o.Policy.QueueRequirement != "unknown" {
			return bad
		}
	case "admitted":
		complete := "complete"
		if len(o.Policy.Rules) == 100 {
			complete = "incomplete"
		}
		queue := "unknown"
		if complete == "complete" {
			queue = "absent_in_complete_rules"
		}
		if hasQueue {
			queue = "present"
		}
		if o.Policy.Completeness != complete || o.Policy.QueueRequirement != queue {
			return bad
		}
	}
	return nil
}

// DisplayFreshness never refreshes the captured timestamp. Boundary equality
// is fresh by the five-minute display policy, not remote-current evidence.
func (o Observation) DisplayFreshness(asOf time.Time) string {
	if o.Validate() != nil || !validTime(asOf) || o.Finished.After(asOf) {
		return "unknown"
	}
	lower := asOf.Add(-5 * time.Minute)
	if !validTime(lower) {
		return "unknown"
	}
	if o.Finished.Before(lower) {
		return "stale"
	}
	return "fresh"
}
