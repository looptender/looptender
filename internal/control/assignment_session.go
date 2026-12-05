package control

import (
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// AssignmentSession describes the evidence source, never control capabilities.
// BB v1/v2 store the same reference in Lane and bind its parent in Binding.
type AssignmentSession struct {
	Backend        string `json:"backend"`
	Reference      string `json:"reference"`
	ExecutionOwner string `json:"executionOwner"`
	Observation    string `json:"observation"`
	Evidence       string `json:"evidence,omitempty"`
}

type AssignmentSelection struct {
	Lane    string             `json:"lane"`
	State   string             `json:"state"` // observed or unavailable
	Session *AssignmentSession `json:"session,omitempty"`
}

type AssignmentDomains struct {
	BB       string               `json:"bbDirectChildren"`
	Selected *AssignmentSelection `json:"selectedRunner,omitempty"`
}

var acpLane = regexp.MustCompile(`^acp_[a-f0-9]{64}$`)

func validAssignmentLaneID(id string) bool {
	return ownerID.MatchString(id) || acpLane.MatchString(id)
}

func (s AssignmentSpec) SessionBinding() AssignmentSession {
	if s.Session != nil {
		return *s.Session
	}
	return AssignmentSession{Backend: "bb", Reference: s.Lane, ExecutionOwner: "bb", Observation: "direct_child"}
}

func (s AssignmentSpec) validSession() bool {
	if s.Session == nil {
		return ownerID.MatchString(s.Lane)
	}
	v := s.Session
	return acpLane.MatchString(s.Lane) && v.Backend == "antigravity_acp" && v.ExecutionOwner == "runner" && v.Observation == "prompt_reservation" && digest.MatchString(v.Evidence) && strings.TrimSpace(v.Reference) != "" && len(v.Reference) <= 256 && utf8.ValidString(v.Reference) && strings.IndexFunc(v.Reference, unicode.IsControl) < 0
}

func validAssignmentDomains(i AssignmentInventory) bool {
	d := i.Domains
	if d == nil {
		return true
	}
	if i.Coverage != "partial" || (d.BB != "partial" && d.BB != "observed_direct_children") {
		return false
	}
	if d.BB == "observed_direct_children" {
		for _, l := range i.Lanes {
			if l.Execution == "unknown" {
				return false
			}
		}
	}
	v := d.Selected
	if v == nil {
		return true
	}
	if !acpLane.MatchString(v.Lane) {
		return false
	}
	if v.State == "unavailable" {
		return v.Session == nil
	}
	return v.State == "observed" && v.Session != nil && (AssignmentSpec{Lane: v.Lane, Session: v.Session}).validSession()
}

func validReviewedSessions(r AssignmentRevision) bool {
	d := r.Inventory.Domains
	matched := false
	for _, row := range r.Rows {
		if row.Spec.Session == nil {
			continue
		}
		if d == nil {
			return false
		}
		if sel := d.Selected; sel != nil && sel.State == "observed" && sel.Lane == row.Spec.Lane {
			if *sel.Session != row.Spec.SessionBinding() {
				return false
			}
			matched = true
		}
	}
	return d == nil || d.Selected == nil || d.Selected.State != "observed" || matched
}

// An unavailable or omitted source may retain its existing obligation. Only a
// matching observation can introduce a binding or replace it. Apply this rule
// both when saving a review and when validating the persisted history.
func validSessionTransitions(history []AssignmentRevision, next AssignmentRevision) bool {
	prior := map[string]AssignmentSpec{}
	if len(history) > 0 {
		for _, row := range history[len(history)-1].Rows {
			prior[row.Spec.ID] = row.Spec
		}
	}
	for _, row := range next.Rows {
		spec := row.Spec
		old, exists := prior[spec.ID]
		if old.Session == nil && spec.Session == nil {
			continue
		}
		if exists && old.Lane == spec.Lane && old.SessionBinding() == spec.SessionBinding() {
			continue
		}
		if spec.Session == nil {
			observed := false
			for _, lane := range next.Inventory.Lanes {
				if lane.Thread == spec.Lane && lane.Execution != "unknown" {
					observed = true
					break
				}
			}
			if !observed {
				return false
			}
			continue
		}
		// A retired ID cannot restart at revision one and accept an old handoff.
		if !exists {
			for _, rev := range history {
				for _, previous := range rev.Rows {
					if previous.Spec.ID == spec.ID {
						return false
					}
				}
			}
		}
		domains := next.Inventory.Domains
		if domains == nil || domains.Selected == nil {
			return false
		}
		selected := domains.Selected
		if selected.State != "observed" || selected.Lane != spec.Lane || selected.Session == nil || *selected.Session != spec.SessionBinding() {
			return false
		}
	}
	return true
}
