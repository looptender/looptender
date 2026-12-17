package control

import (
	"bytes"
	"encoding/json"
	"reflect"
)

func LaneOverheadRows(raw []byte, id string, revision int) ([]AssignmentRow, error) {
	var r AssignmentRecord
	if len(raw) > AssignmentLimit || !exactJSONShape(json.NewDecoder(bytes.NewReader(raw)), reflect.TypeOf(r), 0, true) || json.Unmarshal(raw, &r) != nil {
		return nil, ErrAssignment
	}
	if r.Version != 1 || !assignmentRecordID.MatchString(id) || r.ID != id || revision < 1 || revision > assignmentHistoryLimit || len(r.Revisions) != revision {
		return nil, ErrAssignment
	}
	last := map[string]uint64{}
	for i, rev := range r.Revisions {
		if rev.Revision != uint64(i+1) || rev.Binding.Local() || rev.Binding != r.Revisions[0].Binding || rev.Wake != nil || rev.Inventory.Domains != nil || rev.Inventory.Coverage != "observed_direct_children" {
			return nil, ErrAssignment
		}
		if !validAssignmentRevision(rev) || (i > 0 && !assignmentTransition(r.Revisions[i-1], rev)) {
			return nil, ErrAssignment
		}
		for _, row := range rev.Rows {
			prev, seen := last[row.Spec.ID]
			if (!seen && row.Revision != 1) || (seen && prev+1 != rev.Revision) {
				return nil, ErrAssignment
			}
			last[row.Spec.ID] = rev.Revision
		}
	}
	return r.Revisions[revision-1].Rows, nil
}
