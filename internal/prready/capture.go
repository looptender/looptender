package prready

import (
	"context"
	"net/url"
	"time"
)

// Observation is diagnostic evidence, never readiness, authentication or action
// authority. Even admitted endpoints are independent, non-atomic single reads.
type Observation struct {
	Version         int               `json:"version"`
	Started         time.Time         `json:"started"`
	Finished        time.Time         `json:"finished"`
	Consistency     string            `json:"consistency"`
	Revision        string            `json:"revision"`
	TestedTree      string            `json:"testedTree"`
	QueueMembership string            `json:"queueMembership"`
	PR              PREvidence        `json:"pr"`
	HeadChecks      CheckEvidence     `json:"headChecks"`
	HeadStatuses    InventoryEvidence `json:"headStatuses"`
	MergeChecks     CheckEvidence     `json:"mergeChecks"`
	MergeStatuses   InventoryEvidence `json:"mergeStatuses"`
	Policy          PolicyEvidence    `json:"policy"`
}
type Endpoint struct {
	Outcome string `json:"outcome"`
	Key     string `json:"key"`
}
type PREvidence struct {
	Endpoint               Endpoint       `json:"endpoint"`
	ID                     string         `json:"id"`
	Head                   string         `json:"head"`
	Base                   string         `json:"base"`
	BaseTarget             string         `json:"baseTarget"`
	Merge                  string         `json:"merge"`
	Parents                []string       `json:"parents"`
	Identity               string         `json:"identity"`
	State                  string         `json:"state"`
	Draft                  *bool          `json:"draft"`
	Mergeable              string         `json:"mergeable"`
	MergeState             string         `json:"mergeState"`
	ReviewDecision         string         `json:"reviewDecision"`
	ReviewDecisionPresence string         `json:"reviewDecisionPresence"`
	MergePresence          string         `json:"mergePresence"`
	Reviews                ReviewEvidence `json:"reviews"`
	Threads                ThreadEvidence `json:"threads"`
	Comments               *int           `json:"comments"`
}
type CheckRow struct {
	ID                 int64  `json:"id"`
	App                int64  `json:"app"`
	Name               string `json:"name"`
	Result             string `json:"result"`
	ConclusionPresence string `json:"conclusionPresence"`
	CompletionPresence string `json:"completionPresence"`
	StartPresence      string `json:"startPresence"`
}
type CheckEvidence struct {
	Summary      string         `json:"summary"`
	Endpoint     Endpoint       `json:"endpoint"`
	Completeness string         `json:"completeness"`
	Rows         []CheckRow     `json:"rows"`
	Results      map[string]int `json:"results"`
}
type InventoryEvidence struct {
	Endpoint     Endpoint `json:"endpoint"`
	Completeness string   `json:"completeness"`
	Count        int      `json:"count"`
	Result       string   `json:"result"`
}
type ReviewEvidence struct {
	Completeness     string `json:"completeness"`
	Count            int    `json:"count"`
	CurrentApprovals int    `json:"currentApprovals"`
	StaleApprovals   int    `json:"staleApprovals"`
	ChangesRequested int    `json:"changesRequested"`
	Unstructured     int    `json:"unstructured"`
	Unknown          int    `json:"unknown"`
}
type ThreadEvidence struct {
	Completeness string `json:"completeness"`
	Count        int    `json:"count"`
	Unresolved   int    `json:"unresolved"`
}
type PolicyEvidence struct {
	Endpoint         Endpoint `json:"endpoint"`
	Completeness     string   `json:"completeness"`
	QueueRequirement string   `json:"queueRequirement"`
	Rules            []string `json:"rules"`
}

// CaptureObservation makes at most six fixed requests, without retries. Invalid
// PR identity cannot supply request arguments; independent admitted observations
// survive another endpoint's error. now is a clock seam, not supplied authority.
func CaptureObservation(ctx context.Context, gh Query, repo string, number int, now func() time.Time) Observation {
	if now == nil {
		now = time.Now
	}
	o := Observation{Version: 1, Started: now().UTC(), Consistency: "single_read", Revision: "uncompared", TestedTree: "not_collected", QueueMembership: "not_collected"}
	o.PR.Endpoint = Endpoint{"not_attempted", "pr"}
	o.PR.Parents = []string{}
	o.HeadChecks = emptyChecks("")
	o.MergeChecks = emptyChecks("")
	o.HeadStatuses = emptyInventory("")
	o.MergeStatuses = emptyInventory("")
	o.Policy = PolicyEvidence{Endpoint: Endpoint{"not_attempted", "rules"}, Completeness: "unknown", QueueRequirement: "unknown", Rules: []string{}}
	ctx, cancel := context.WithTimeout(ctx, Timeout)
	defer cancel()
	call := func(schema captureSchema, args []string) (any, string) {
		if ctx.Err() != nil {
			return nil, "not_attempted"
		}
		raw, e := gh(ctx, args...)
		if e != nil || ctx.Err() != nil {
			return nil, "error"
		}
		v, e := captureJSON(raw, schema, false)
		if e != nil {
			return nil, "invalid"
		}
		return v, "admitted"
	}
	if !Valid(repo, number) || gh == nil {
		o.Finished = now().UTC()
		return o
	}
	v, out := call(prCaptureSchema, prArguments(repo, number))
	o.PR.Endpoint.Outcome = out
	var p captureObject
	if out == "admitted" {
		env := object(v)
		p = object(object(object(env["data"])["repository"])["pullRequest"])
		errs, exists := env["errors"]
		if exists && errs != nil {
			a, ok := errs.([]any)
			if !ok || len(a) > 0 {
				o.PR.Endpoint.Outcome = "error"
				p = nil
			}
		}
		if o.PR.Endpoint.Outcome == "admitted" {
			if !validPR(p) {
				o.PR.Endpoint.Outcome = "invalid"
				p = nil
			} else {
				o.PR = projectPR(p)
			}
		}
	}
	type acquired struct {
		v       any
		outcome string
		sha     string
	}
	var hc, hs, mc, ms acquired
	if p != nil {
		hc.sha = o.PR.Head
		hs.sha = o.PR.Head
		hc.v, hc.outcome = call(checksCaptureSchema, apiArguments(repo, "commits/"+hc.sha+"/check-runs?filter=all&per_page=100"))
		hs.v, hs.outcome = call(statusesCaptureSchema, apiArguments(repo, "commits/"+hs.sha+"/status?per_page=100"))
		if o.PR.Merge != "" {
			mc.sha = o.PR.Merge
			ms.sha = o.PR.Merge
			mc.v, mc.outcome = call(checksCaptureSchema, apiArguments(repo, "commits/"+mc.sha+"/check-runs?filter=all&per_page=100"))
			ms.v, ms.outcome = call(statusesCaptureSchema, apiArguments(repo, "commits/"+ms.sha+"/status?per_page=100"))
		}
		rv, ro := call(rulesCaptureSchema, apiArguments(repo, "rules/branches/"+url.PathEscape(text(p, "baseRefName"))+"?per_page=100"))
		o.Policy = projectRules(rv, ro)
	}
	o.Finished = now().UTC()
	for _, x := range []struct {
		a   acquired
		dst *CheckEvidence
	}{{hc, &o.HeadChecks}, {mc, &o.MergeChecks}} {
		if x.a.outcome != "" {
			*x.dst = projectChecks(x.a.v, x.a.outcome, x.a.sha, o.Finished)
		}
	}
	for _, x := range []struct {
		a   acquired
		dst *InventoryEvidence
	}{{hs, &o.HeadStatuses}, {ms, &o.MergeStatuses}} {
		if x.a.outcome != "" {
			*x.dst = projectStatuses(x.a.v, x.a.outcome, x.a.sha)
		}
	}
	return o
}
func emptyChecks(key string) CheckEvidence {
	return CheckEvidence{Summary: "unknown", Endpoint: Endpoint{"not_attempted", key}, Completeness: "unknown", Rows: []CheckRow{}, Results: map[string]int{}}
}
func emptyInventory(key string) InventoryEvidence {
	return InventoryEvidence{Endpoint: Endpoint{"not_attempted", key}, Completeness: "unknown", Result: "unknown"}
}
func validTime(t time.Time) bool { return !t.IsZero() && t.Year() >= 2000 && t.Year() <= 9999 }
func instant(v any) (time.Time, bool) {
	s, ok := v.(string)
	if !ok {
		return time.Time{}, false
	}
	t, e := time.Parse(time.RFC3339Nano, s)
	return t, e == nil && validTime(t)
}
func enum(s string, values ...string) string {
	for _, v := range values {
		if s == v {
			return s
		}
	}
	return "unknown"
}
func validPR(p captureObject) bool {
	_, draft := p["isDraft"].(bool)
	_, updated := instant(p["updatedAt"])
	return p != nil && boundedText(text(p, "id"), 256) && shaRE.MatchString(text(p, "headRefOid")) && shaRE.MatchString(text(p, "baseRefOid")) && boundedText(text(p, "baseRefName"), 256) && draft && updated && boundedText(text(p, "state"), 64) && boundedText(text(p, "mergeable"), 64) && boundedText(text(p, "mergeStateStatus"), 64)
}
func connection(v any) ([]any, string) {
	m := object(v)
	a, ok := m["nodes"].([]any)
	n, nok := integer(m["totalCount"], 1000000)
	page := object(m["pageInfo"])
	more, mok := page["hasNextPage"].(bool)
	if !ok || !nok || !mok || len(a) > 100 {
		return nil, "unknown"
	}
	if !more && n == int64(len(a)) {
		return a, "complete"
	}
	return a, "incomplete"
}
func projectPR(p captureObject) PREvidence {
	draft := p["isDraft"].(bool)
	r := PREvidence{Endpoint: Endpoint{"admitted", "pr"}, ID: text(p, "id"), Head: text(p, "headRefOid"), Base: text(p, "baseRefOid"), Parents: []string{}, Identity: "unknown", State: enum(text(p, "state"), "OPEN", "CLOSED", "MERGED"), Draft: &draft, Mergeable: enum(text(p, "mergeable"), "MERGEABLE", "CONFLICTING", "UNKNOWN"), MergeState: enum(text(p, "mergeStateStatus"), "BEHIND", "BLOCKED", "CLEAN", "DIRTY", "DRAFT", "HAS_HOOKS", "UNKNOWN", "UNSTABLE"), ReviewDecision: enum(text(p, "reviewDecision"), "APPROVED", "CHANGES_REQUESTED", "REVIEW_REQUIRED"), ReviewDecisionPresence: presence(p, "reviewDecision"), MergePresence: presence(p, "potentialMergeCommit")}
	target := text(object(object(p["baseRef"])["target"]), "oid")
	if shaRE.MatchString(target) {
		r.BaseTarget = target
		r.Identity = "base_observed"
		if target != r.Base {
			r.Identity = "stale_base"
		}
	}
	merge := object(p["potentialMergeCommit"])
	if shaRE.MatchString(text(merge, "oid")) {
		r.Merge = text(merge, "oid")
		parents, complete := connection(merge["parents"])
		if len(parents) > 3 {
			parents = nil
			complete = "unknown"
		}
		for _, v := range parents {
			s := text(object(v), "oid")
			if !shaRE.MatchString(s) {
				complete = "unknown"
				break
			}
			r.Parents = append(r.Parents, s)
		}
		if complete != "complete" || len(r.Parents) != 2 || r.Parents[0] != r.Base || r.Parents[1] != r.Head {
			r.Identity = "stale_merge"
		}
	}
	r.Reviews = projectReviews(p["reviews"], r.Head)
	r.Threads = projectThreads(p["reviewThreads"])
	if n, ok := integer(object(p["comments"])["totalCount"], 1000000); ok {
		i := int(n)
		r.Comments = &i
	}
	if r.Reviews.Completeness == "unknown" || r.Threads.Completeness == "unknown" || r.Comments == nil || r.BaseTarget == "" || r.ReviewDecisionPresence == "absent" || (r.ReviewDecisionPresence == "value" && !boundedText(text(p, "reviewDecision"), 64)) || r.MergePresence == "absent" || (r.MergePresence == "value" && r.Merge == "") {
		r.Endpoint.Outcome = "invalid"
	}
	return r
}
func projectChecks(v any, out, sha string, finish time.Time) CheckEvidence {
	r := emptyChecks(sha)
	r.Endpoint.Outcome = out
	if out != "admitted" {
		return r
	}
	m := object(v)
	a, ok := m["check_runs"].([]any)
	n, nok := integer(m["total_count"], 1000000)
	if !ok || !nok || len(a) > 100 {
		r.Endpoint.Outcome = "invalid"
		return r
	}
	r.Completeness = "incomplete"
	if n == int64(len(a)) {
		r.Completeness = "complete"
	}
	frequencies := map[int64]int{}
	for _, v := range a {
		id, ok := integer(object(v)["id"], 1<<53-1)
		if ok {
			frequencies[id]++
		}
	}
	ids := map[int64]bool{}
	attempts := map[string]map[int64]bool{}
	for _, v := range a {
		m := object(v)
		id, iok := integer(m["id"], 1<<53-1)
		app, aok := integer(object(m["app"])["id"], 1<<53-1)
		name := text(m, "name")
		if !iok || id == 0 || !aok || app == 0 || !boundedText(name, 256) || text(m, "head_sha") != sha || ids[id] || frequencies[id] > 1 {
			r.Endpoint.Outcome = "invalid"
			r.Completeness = "unknown"
			continue
		}
		ids[id] = true
		if attempts[name] == nil {
			attempts[name] = map[int64]bool{}
		}
		if attempts[name][app] {
			if r.Completeness != "unknown" {
				r.Completeness = "ambiguous"
			}
		}
		attempts[name][app] = true
		result := checkResult(m, finish)
		r.Rows = append(r.Rows, CheckRow{id, app, name, result, presence(m, "conclusion"), presence(m, "completed_at"), presence(m, "started_at")})
		r.Results[result]++
	}
	if len(r.Rows) > 0 {
		r.Summary = "observed"
	} else if r.Completeness == "complete" {
		r.Summary = "none_observed"
	}
	return r
}
func checkResult(m captureObject, finish time.Time) string {
	start, hasStart := instant(m["started_at"])
	sp := presence(m, "started_at")
	if sp == "value" && (!hasStart || start.After(finish)) {
		return "unknown"
	}
	status := text(m, "status")
	if status == "queued" || status == "in_progress" {
		if presence(m, "conclusion") == "value" || presence(m, "completed_at") == "value" {
			return "unknown"
		}
		return "running"
	}
	end, ok := instant(m["completed_at"])
	if status != "completed" || !ok || end.After(finish) || (hasStart && start.After(end)) {
		return "unknown"
	}
	return enum(text(m, "conclusion"), "success", "failure", "cancelled", "skipped", "neutral", "timed_out", "action_required", "stale")
}
func projectStatuses(v any, out, sha string) InventoryEvidence {
	r := emptyInventory(sha)
	r.Endpoint.Outcome = out
	if out != "admitted" {
		return r
	}
	m := object(v)
	a, ok := m["statuses"].([]any)
	n, nok := integer(m["total_count"], 1000000)
	if !ok || !nok || len(a) > 100 {
		r.Endpoint.Outcome = "invalid"
		return r
	}
	r.Completeness = "incomplete"
	if n == int64(len(a)) {
		r.Completeness = "complete"
	}
	ids := map[int64]bool{}
	for _, v := range a {
		id, ok := integer(object(v)["id"], 1<<53-1)
		if !ok || id == 0 || ids[id] {
			r.Endpoint.Outcome = "invalid"
			r.Completeness = "unknown"
			return r
		}
		ids[id] = true
	}
	r.Count = len(a)
	r.Result = "present_unsupported"
	if len(a) == 0 && r.Completeness == "complete" {
		r.Result = "none_observed"
	}
	return r
}
func projectRules(v any, out string) PolicyEvidence {
	r := PolicyEvidence{Endpoint: Endpoint{out, "rules"}, Completeness: "unknown", QueueRequirement: "unknown", Rules: []string{}}
	if out != "admitted" {
		return r
	}
	a, ok := v.([]any)
	if !ok || len(a) > 100 {
		r.Endpoint.Outcome = "invalid"
		return r
	}
	r.Completeness = "incomplete"
	if len(a) < 100 {
		r.Completeness = "complete"
		r.QueueRequirement = "absent_in_complete_rules"
	}
	for _, v := range a {
		typ := text(object(v), "type")
		if !boundedText(typ, 64) {
			r.Endpoint.Outcome = "invalid"
			r.Completeness = "unknown"
			r.QueueRequirement = "unknown"
			return r
		}
		classification := enum(typ, "merge_queue", "required_status_checks", "pull_request")
		if classification == "unknown" {
			classification = "unsupported"
		}
		r.Rules = append(r.Rules, classification)
		if typ == "merge_queue" {
			r.QueueRequirement = "present"
		}
	}
	return r
}
func projectThreads(v any) ThreadEvidence {
	a, c := connection(v)
	r := ThreadEvidence{Completeness: c}
	frequencies := map[string]int{}
	for _, v := range a {
		frequencies[text(object(v), "id")]++
	}
	ids := map[string]bool{}
	for _, v := range a {
		m := object(v)
		id := text(m, "id")
		resolved, ok := m["isResolved"].(bool)
		if !boundedText(id, 256) || ids[id] || frequencies[id] > 1 || !ok {
			r.Completeness = "unknown"
			continue
		}
		ids[id] = true
		r.Count++
		if !resolved {
			r.Unresolved++
		}
	}
	return r
}
func projectReviews(v any, head string) ReviewEvidence {
	a, c := connection(v)
	r := ReviewEvidence{Completeness: c}
	frequencies := map[string]int{}
	for _, v := range a {
		frequencies[text(object(v), "id")]++
	}
	ids := map[string]bool{}
	latest := map[string]captureObject{}
	ambiguous := map[string]bool{}
	for _, v := range a {
		m := object(v)
		id := text(m, "id")
		author := text(object(m["author"]), "login")
		at, ok := instant(m["submittedAt"])
		if !boundedText(id, 256) || ids[id] || frequencies[id] > 1 || !boundedText(author, 256) || !ok || !boundedText(text(m, "state"), 64) || (text(m, "state") == "APPROVED" && !shaRE.MatchString(text(object(m["commit"]), "oid"))) {
			r.Completeness = "unknown"
			continue
		}
		ids[id] = true
		r.Count++
		prior := latest[author]
		pt, _ := instant(prior["submittedAt"])
		if prior == nil || at.After(pt) {
			latest[author] = m
			ambiguous[author] = false
		} else if at.Equal(pt) {
			ambiguous[author] = true
		}
	}
	for author, m := range latest {
		if ambiguous[author] {
			r.Completeness = "ambiguous"
			r.Unknown++
			continue
		}
		switch text(m, "state") {
		case "APPROVED":
			sha := text(object(m["commit"]), "oid")
			if !shaRE.MatchString(sha) {
				r.Unknown++
			} else if sha == head {
				r.CurrentApprovals++
			} else {
				r.StaleApprovals++
			}
		case "CHANGES_REQUESTED":
			r.ChangesRequested++
		case "COMMENTED":
			r.Unstructured++
		case "DISMISSED":
		default:
			r.Unknown++
		}
	}
	return r
}

// AllAdmitted concerns acquisition only: failed CI can be fully admitted.
func (o Observation) AllAdmitted() bool {
	merge := o.MergeChecks.Endpoint.Outcome == "admitted" && o.MergeStatuses.Endpoint.Outcome == "admitted"
	if o.PR.Merge == "" && o.PR.MergePresence == "null" {
		merge = o.MergeChecks.Endpoint.Outcome == "not_attempted" && o.MergeStatuses.Endpoint.Outcome == "not_attempted"
	}
	return o.PR.Endpoint.Outcome == "admitted" && o.HeadChecks.Endpoint.Outcome == "admitted" && o.HeadStatuses.Endpoint.Outcome == "admitted" && merge && o.Policy.Endpoint.Outcome == "admitted"
}

// CompleteCollection additionally refuses partial/ambiguous inventories for the
// command exit status. It does not require successful checks or supported policy.
func (o Observation) CompleteCollection() bool {
	if !o.AllAdmitted() || o.PR.Reviews.Completeness != "complete" || o.PR.Threads.Completeness != "complete" || o.HeadChecks.Completeness != "complete" || o.HeadStatuses.Completeness != "complete" || o.Policy.Completeness != "complete" {
		return false
	}
	return o.PR.Merge == "" || (o.MergeChecks.Completeness == "complete" && o.MergeStatuses.Completeness == "complete")
}
