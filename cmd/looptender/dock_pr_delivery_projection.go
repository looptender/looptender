package main

import (
	"strconv"

	"github.com/looptender/looptender/internal/prready"
)

// Browser-only allowlist. Never embed a raw observation or persisted stamp.
type dockPRDeliveryResponse struct {
	SchemaVersion int                `json:"schemaVersion"`
	LoopKey       string             `json:"loopKey"`
	ReadAt        string             `json:"readAt"`
	View          dockPRDeliveryView `json:"view"`
}
type dockPRDeliveryView struct {
	State       string                  `json:"state"`
	Attribution string                  `json:"attribution"`
	Binding     *dockPRDeliveryBinding  `json:"binding"`
	Latest      *dockPRDeliveryCapture  `json:"latest"`
	Historical  []dockPRDeliveryCapture `json:"historical"`
}
type dockPRDeliveryBinding struct {
	Repo     *string `json:"repo"`
	Pr       *string `json:"pr"`
	Revision string  `json:"revision"`
	Attempt  string  `json:"attempt"`
}
type dockPRDeliveryCapture struct {
	FinishedAt      string                 `json:"finishedAt"`
	FreshnessAtRead string                 `json:"freshnessAtRead"`
	Attribution     string                 `json:"attribution"`
	CallerKind      string                 `json:"callerKind"`
	Consistency     string                 `json:"consistency"`
	RemoteRevision  string                 `json:"remoteRevision"`
	TestedTree      string                 `json:"testedTree"`
	QueueMembership string                 `json:"queueMembership"`
	Pr              dockPRDeliveryPR       `json:"pr"`
	HeadChecks      dockPRDeliveryChecks   `json:"headChecks"`
	MergeChecks     dockPRDeliveryChecks   `json:"mergeChecks"`
	HeadStatuses    dockPRDeliveryStatuses `json:"headStatuses"`
	MergeStatuses   dockPRDeliveryStatuses `json:"mergeStatuses"`
	Policy          dockPRDeliveryPolicy   `json:"policy"`
}
type dockPRDeliveryPR struct {
	Endpoint               string                `json:"endpoint"`
	State                  string                `json:"state"`
	Draft                  *bool                 `json:"draft"`
	Head                   *string               `json:"head"`
	Base                   *string               `json:"base"`
	BaseTarget             *string               `json:"baseTarget"`
	PotentialMerge         *string               `json:"potentialMerge"`
	Identity               string                `json:"identity"`
	Mergeable              string                `json:"mergeable"`
	MergeState             string                `json:"mergeState"`
	MergePresence          string                `json:"mergePresence"`
	ReviewDecision         string                `json:"reviewDecision"`
	ReviewDecisionPresence string                `json:"reviewDecisionPresence"`
	GeneralComments        *int                  `json:"generalComments"`
	Reviews                dockPRDeliveryReviews `json:"reviews"`
	Threads                dockPRDeliveryThreads `json:"threads"`
}
type dockPRDeliveryChecks struct {
	Endpoint      string                `json:"endpoint"`
	QueriedCommit *string               `json:"queriedCommit"`
	Completeness  string                `json:"completeness"`
	Summary       string                `json:"summary"`
	ObservedCount int                   `json:"observedCount"`
	Results       dockPRDeliveryResults `json:"results"`
}
type dockPRDeliveryResults struct {
	Running        int `json:"running"`
	Success        int `json:"success"`
	Failure        int `json:"failure"`
	Cancelled      int `json:"cancelled"`
	Skipped        int `json:"skipped"`
	Neutral        int `json:"neutral"`
	TimedOut       int `json:"timed_out"`
	ActionRequired int `json:"action_required"`
	Stale          int `json:"stale"`
	Unknown        int `json:"unknown"`
}
type dockPRDeliveryStatuses struct {
	Endpoint      string  `json:"endpoint"`
	QueriedCommit *string `json:"queriedCommit"`
	Completeness  string  `json:"completeness"`
	ObservedCount int     `json:"observedCount"`
	Result        string  `json:"result"`
}
type dockPRDeliveryReviews struct {
	Completeness     string `json:"completeness"`
	ObservedCount    int    `json:"observedCount"`
	CurrentApprovals int    `json:"currentApprovals"`
	StaleApprovals   int    `json:"staleApprovals"`
	ChangesRequested int    `json:"changesRequested"`
	Unstructured     int    `json:"unstructured"`
	Unknown          int    `json:"unknown"`
}
type dockPRDeliveryThreads struct {
	Completeness  string `json:"completeness"`
	ObservedCount int    `json:"observedCount"`
	Unresolved    int    `json:"unresolved"`
}
type dockPRDeliveryPolicy struct {
	Endpoint         string `json:"endpoint"`
	Completeness     string `json:"completeness"`
	QueueRequirement string `json:"queueRequirement"`
}

func dockPRDeliveryEmpty(state, attribution string) dockPRDeliveryView {
	return dockPRDeliveryView{State: state, Attribution: attribution, Historical: []dockPRDeliveryCapture{}}
}
func dockPRDeliveryNullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}
func dockPRDeliveryUnknown(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}
func dockPRDeliveryPresence(s string) string {
	if s == "" {
		return "unavailable"
	}
	return s
}
func dockPRDeliveryOneOf(s string, allowed ...string) bool {
	for _, a := range allowed {
		if s == a {
			return true
		}
	}
	return false
}
func dockPRDeliveryProject(v *deliveryView) (dockPRDeliveryView, error) {
	bad := func() (dockPRDeliveryView, error) { return dockPRDeliveryView{}, errDockPRDelivery }
	if v == nil {
		return dockPRDeliveryEmpty("not_recorded", "not_captured"), nil
	}
	if v.State == "unavailable" {
		if v.Attribution != "unknown" || v.Latest != nil || len(v.Historical) != 0 || v.Repo != "" || v.PR != 0 || v.Revision != 0 || v.Attempt != 0 {
			return bad()
		}
		return dockPRDeliveryEmpty("unavailable", "unknown"), nil
	}
	if v.Revision == 0 || len(v.Historical) > 2 {
		return bad()
	}
	out := dockPRDeliveryEmpty(v.State, v.Attribution)
	out.Binding = &dockPRDeliveryBinding{Revision: strconv.FormatUint(v.Revision, 10), Attempt: strconv.FormatUint(v.Attempt, 10)}
	if v.State == "cleared" {
		if v.Repo != "" || v.PR != 0 || v.Attribution != "not_captured" || v.Latest != nil || len(v.Historical) != 0 {
			return bad()
		}
	} else {
		if !prready.Valid(v.Repo, v.PR) || len(v.Repo) > 201 {
			return bad()
		}
		pr := strconv.Itoa(v.PR)
		out.Binding.Repo, out.Binding.Pr = &v.Repo, &pr
		switch v.State {
		case "tracked":
			if v.Latest != nil || len(v.Historical) != 0 || v.Attribution != "not_captured" {
				return bad()
			}
		case "pending":
			if v.Latest != nil || len(v.Historical) > 1 || v.Attribution != "historical_only" {
				return bad()
			}
		case "cached":
			if v.Latest == nil || len(v.Historical) > 1 || v.Attribution != "local_binding_matches_remote_uncompared" || v.Freshness != "fresh" {
				return bad()
			}
		case "historical":
			if v.Latest != nil || len(v.Historical) < 1 || v.Attribution != "historical_only" {
				return bad()
			}
		default:
			return bad()
		}
	}
	if _, err := dockPRDeliveryJSON(out.Binding, 512, false); err != nil {
		return bad()
	}
	if v.Latest != nil {
		c, err := dockPRDeliveryCaptureOf(*v.Latest, v.Freshness, v.Attribution, v.CallerKind)
		if err != nil {
			return bad()
		}
		out.Latest = &c
	}
	for _, h := range v.Historical {
		if h.Attribution != "historical_only" {
			return bad()
		}
		c, err := dockPRDeliveryCaptureOf(h.Observation, h.Freshness, h.Attribution, h.CallerKind)
		if err != nil {
			return bad()
		}
		out.Historical = append(out.Historical, c)
	}
	return out, nil
}
func dockPRDeliveryChecksOf(c prready.CheckEvidence) dockPRDeliveryChecks {
	r := c.Results
	return dockPRDeliveryChecks{c.Endpoint.Outcome, dockPRDeliveryNullable(c.Endpoint.Key), c.Completeness, c.Summary, len(c.Rows), dockPRDeliveryResults{r["running"], r["success"], r["failure"], r["cancelled"], r["skipped"], r["neutral"], r["timed_out"], r["action_required"], r["stale"], r["unknown"]}}
}
func dockPRDeliveryStatusesOf(c prready.InventoryEvidence) dockPRDeliveryStatuses {
	return dockPRDeliveryStatuses{c.Endpoint.Outcome, dockPRDeliveryNullable(c.Endpoint.Key), c.Completeness, c.Count, c.Result}
}
func dockPRDeliveryCaptureOf(o prready.Observation, freshness, attribution, caller string) (dockPRDeliveryCapture, error) {
	var c dockPRDeliveryCapture
	// Reuse existing semantic admission; no new cache decoding or raw lifecycle
	// classification. Future source enums unsupported by this adapter must refuse.
	if o.Validate() != nil || !dockPRDeliveryOneOf(freshness, "fresh", "stale", "unknown") || !dockPRDeliveryOneOf(attribution, "historical_only", "local_binding_matches_remote_uncompared") || !dockPRDeliveryOneOf(caller, "manual", "bb") {
		return c, errDockPRDelivery
	}
	finished, ok := dockPRDeliveryTime(o.Finished)
	if !ok {
		return c, errDockPRDelivery
	}
	p := o.PR
	c = dockPRDeliveryCapture{
		FinishedAt: finished, FreshnessAtRead: freshness, Attribution: attribution, CallerKind: caller,
		Consistency: o.Consistency, RemoteRevision: o.Revision, TestedTree: o.TestedTree, QueueMembership: o.QueueMembership,
		Pr: dockPRDeliveryPR{
			Endpoint: p.Endpoint.Outcome, State: dockPRDeliveryUnknown(p.State), Draft: p.Draft,
			Head: dockPRDeliveryNullable(p.Head), Base: dockPRDeliveryNullable(p.Base), BaseTarget: dockPRDeliveryNullable(p.BaseTarget), PotentialMerge: dockPRDeliveryNullable(p.Merge),
			Identity: dockPRDeliveryUnknown(p.Identity), Mergeable: dockPRDeliveryUnknown(p.Mergeable), MergeState: dockPRDeliveryUnknown(p.MergeState), MergePresence: dockPRDeliveryPresence(p.MergePresence), ReviewDecision: dockPRDeliveryUnknown(p.ReviewDecision), ReviewDecisionPresence: dockPRDeliveryPresence(p.ReviewDecisionPresence), GeneralComments: p.Comments,
			Reviews: dockPRDeliveryReviews{dockPRDeliveryUnknown(p.Reviews.Completeness), p.Reviews.Count, p.Reviews.CurrentApprovals, p.Reviews.StaleApprovals, p.Reviews.ChangesRequested, p.Reviews.Unstructured, p.Reviews.Unknown},
			Threads: dockPRDeliveryThreads{dockPRDeliveryUnknown(p.Threads.Completeness), p.Threads.Count, p.Threads.Unresolved},
		},
		HeadChecks: dockPRDeliveryChecksOf(o.HeadChecks), MergeChecks: dockPRDeliveryChecksOf(o.MergeChecks), HeadStatuses: dockPRDeliveryStatusesOf(o.HeadStatuses), MergeStatuses: dockPRDeliveryStatusesOf(o.MergeStatuses), Policy: dockPRDeliveryPolicy{o.Policy.Endpoint.Outcome, o.Policy.Completeness, o.Policy.QueueRequirement},
	}
	if _, err := dockPRDeliveryJSON(c, 32<<10, false); err != nil {
		return dockPRDeliveryCapture{}, err
	}
	return c, nil
}
