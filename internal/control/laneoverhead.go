package control

import (
	"bytes"
	"encoding/json"
	"reflect"
	"time"
)

type LaneOverheadRow struct {
	ID       string
	Lane     string
	Revision uint64
	Since    time.Time
}

func completeLaneOverheadInventory(inv AssignmentInventory, coordinator string) bool {
	if inv.Domains != nil || inv.Coverage != "observed_direct_children" || len(inv.Lanes) >= 200 {
		return false
	}
	for _, lane := range inv.Lanes {
		if lane.Thread == coordinator {
			return false
		}
	}
	return true
}

func LaneOverheadRows(raw []byte, id string, revision int) ([]LaneOverheadRow, error) {
	var r AssignmentRecord
	if len(raw) > AssignmentLimit || !exactJSONShape(json.NewDecoder(bytes.NewReader(raw)), reflect.TypeOf(r), 0, true) || json.Unmarshal(raw, &r) != nil {
		return nil, ErrAssignment
	}
	if r.Version != 1 || !assignmentRecordID.MatchString(id) || r.ID != id || revision < 1 || revision > assignmentHistoryLimit || len(r.Revisions) != revision {
		return nil, ErrAssignment
	}
	since := map[string]time.Time{}
	var prior AssignmentRevision
	for i, rev := range r.Revisions {
		if rev.Revision != uint64(i+1) || rev.Binding.Local() || rev.Binding != r.Revisions[0].Binding || rev.Wake != nil || !completeLaneOverheadInventory(rev.Inventory, rev.Binding.Coordinator) {
			return nil, ErrAssignment
		}
		if !validAssignmentRevision(rev) || (i > 0 && !assignmentTransition(prior, rev)) || !advanceLaneOverheadHistory(prior, rev, since) {
			return nil, ErrAssignment
		}
		prior = rev
	}
	rows := make([]LaneOverheadRow, 0, len(prior.Rows))
	for _, row := range prior.Rows {
		rows = append(rows, LaneOverheadRow{ID: row.Spec.ID, Lane: row.Spec.Lane, Revision: row.Revision, Since: since[row.Spec.ID]})
	}
	return rows, nil
}

func advanceLaneOverheadHistory(prior, current AssignmentRevision, since map[string]time.Time) bool {
	old := make(map[string]AssignmentRow, len(prior.Rows))
	for _, row := range prior.Rows {
		old[row.Spec.ID] = row
	}
	review := len(prior.Rows) != len(current.Rows) || !reflect.DeepEqual(prior.Inventory, current.Inventory)
	changes := 0
	for i, row := range current.Rows {
		id := row.Spec.ID
		prev, exists := old[id]
		if i >= len(prior.Rows) || prior.Rows[i].Spec.ID != id {
			review = true
		}
		switch {
		case !exists:
			if _, seen := since[id]; seen || row.Revision != 1 || row.Handoff != nil {
				return false
			}
			since[id] = current.RecordedAt
		case row.Revision != prev.Revision:
			if reflect.DeepEqual(row.Spec, prev.Spec) {
				return false
			}
			review = true
			since[id] = current.RecordedAt
		case row.HandoffRevision != prev.HandoffRevision:
			if row.Acknowledged != 0 {
				return false
			}
			changes++
		case row.Acknowledged != prev.Acknowledged:
			changes++
		}
	}
	return changes == 0 || (changes == 1 && !review)
}
